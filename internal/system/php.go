package system

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/arief05652/chunk-panel/internal/validate"
)

const phpUnitName = "hosting-php@.service"

// PHPSocketPath mengembalikan path socket FastCGI PHP-FPM milik user.
func PHPSocketPath(username string) string {
	return filepath.Join("/run/hosting-php", username+".sock")
}

func findPHPFPM() (string, error) {
	for _, name := range []string{"php-fpm", "php-fpm8.4", "php-fpm8.3", "php-fpm8.2", "php-fpm8.1", "php-fpm8.0"} {
		if path, err := exec.LookPath(name); err == nil {
			return path, nil
		}
	}
	for _, dir := range []string{"/usr/sbin", "/usr/local/sbin"} {
		matches, _ := filepath.Glob(filepath.Join(dir, "php-fpm*"))
		sort.Sort(sort.Reverse(sort.StringSlice(matches)))
		for _, path := range matches {
			info, err := os.Stat(path)
			if err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
				return path, nil
			}
		}
	}
	return "", errors.New("binary php-fpm tidak ditemukan; pasang paket php-fpm distro")
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}

// ApplyPHP menulis konfigurasi PHP-FPM per user, memasang unit template, lalu start/reload service.
func (m *Manager) ApplyPHP(ctx context.Context, username string, ramMB int) error {
	if err := validate.Username(username); err != nil {
		return err
	}
	if ramMB < validate.MinRAMMB || ramMB > validate.MaxRAMMB {
		return fmt.Errorf("RAM harus %d-%d MB", validate.MinRAMMB, validate.MaxRAMMB)
	}
	binary, err := m.phpBinary()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(m.unitDir, 0o755); err != nil {
		return fmt.Errorf("buat direktori unit: %w", err)
	}
	if err := os.MkdirAll(m.phpRunDir, 0o1777); err != nil {
		return fmt.Errorf("buat direktori socket PHP: %w", err)
	}
	_ = os.Chmod(m.phpRunDir, 0o1777)
	home := m.HomeDir(username)
	osName := OSUsername(username)
	for _, sub := range []string{".php-tmp", ".php-logs"} {
		if _, err := m.runner.Run(ctx, "install", "-d", "-m", "0700", "-o", osName, "-g", osName, filepath.Join(home, sub)); err != nil {
			return fmt.Errorf("siapkan folder PHP %s: %w", username, err)
		}
	}

	phpConfigRoot := filepath.Join(m.configDir, "php")
	if err := os.MkdirAll(phpConfigRoot, 0o755); err != nil {
		return fmt.Errorf("buat direktori config PHP: %w", err)
	}
	configDir := filepath.Join(phpConfigRoot, username)
	if err := os.MkdirAll(configDir, 0o750); err != nil {
		return fmt.Errorf("buat config PHP %s: %w", username, err)
	}
	if err := m.setConfigOwnerMode(ctx, configDir, osName, 0o750); err != nil {
		return fmt.Errorf("atur izin config PHP %s: %w", username, err)
	}

	phpIni := fmt.Sprintf(`; Dibuat otomatis oleh Chunk Panel untuk %s
memory_limit = %dM
upload_max_filesize = 64M
post_max_size = 64M
max_execution_time = 60
max_input_time = 60
display_errors = Off
log_errors = On
expose_php = Off
`, username, ramMB)
	phpIniPath := filepath.Join(configDir, "php.ini")
	if err := writeFileAtomic(phpIniPath, []byte(phpIni), 0o640); err != nil {
		return fmt.Errorf("tulis php.ini %s: %w", username, err)
	}
	if err := m.setConfigOwnerMode(ctx, phpIniPath, osName, 0o640); err != nil {
		return fmt.Errorf("atur izin php.ini %s: %w", username, err)
	}

	socket := filepath.Join(m.phpRunDir, username+".sock")
	pid := filepath.Join(m.phpRunDir, username+".pid")
	logPath := filepath.Join(home, ".php-logs", "fpm.log")
	openBasedir := strings.Join([]string{home, "/tmp"}, ":")
	fpmConf := fmt.Sprintf(`[global]
pid = %s
error_log = %s
daemonize = no

[%s]
user = %s
group = %s
listen = %s
listen.owner = %s
listen.group = %s
listen.mode = 0660
pm = ondemand
pm.max_children = 5
pm.process_idle_timeout = 10s
pm.max_requests = 500
chdir = %s
catch_workers_output = yes
decorate_workers_output = no
php_admin_value[error_log] = %s
php_admin_flag[log_errors] = on
php_admin_value[open_basedir] = %s
php_admin_value[upload_tmp_dir] = %s
php_admin_value[session.save_path] = %s
`, pid, logPath, username, osName, osName, socket, osName, osName, home, logPath, openBasedir,
		filepath.Join(home, ".php-tmp"), filepath.Join(home, ".php-tmp"))
	fpmConfPath := filepath.Join(configDir, "php-fpm.conf")
	if err := writeFileAtomic(fpmConfPath, []byte(fpmConf), 0o640); err != nil {
		return fmt.Errorf("tulis php-fpm.conf %s: %w", username, err)
	}
	if err := m.setConfigOwnerMode(ctx, fpmConfPath, osName, 0o640); err != nil {
		return fmt.Errorf("atur izin php-fpm.conf %s: %w", username, err)
	}

	unit := fmt.Sprintf(`[Unit]
Description=Chunk Panel PHP-FPM untuk %%i
After=network.target

[Service]
Type=simple
User=web_%%i
Group=web_%%i
Slice=hosting-%%i.slice
RuntimeDirectory=%s
RuntimeDirectoryMode=1777
RuntimeDirectoryPreserve=yes
ExecStart=%s --nodaemonize --fpm-config %s/php/%%i/php-fpm.conf -c %s/php/%%i/php.ini
ExecReload=/bin/kill -USR2 $MAINPID
Restart=on-failure
RestartSec=2
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=full
ProtectHome=false
ProtectControlGroups=true
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectKernelLogs=true
RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6 AF_NETLINK
RestrictRealtime=true
RestrictSUIDSGID=true
RestrictNamespaces=true
LockPersonality=true
CapabilityBoundingSet=
AmbientCapabilities=
UMask=0027

[Install]
WantedBy=multi-user.target
`, filepath.Base(m.phpRunDir), binary, filepath.ToSlash(m.configDir), filepath.ToSlash(m.configDir))
	unitPath := filepath.Join(m.unitDir, phpUnitName)
	if err := writeFileAtomic(unitPath, []byte(unit), 0o644); err != nil {
		return fmt.Errorf("tulis unit PHP: %w", err)
	}

	service := "hosting-php@" + username + ".service"
	if _, err := m.runner.Run(ctx, "systemctl", "daemon-reload"); err != nil {
		return fmt.Errorf("systemctl daemon-reload: %w", err)
	}
	if _, err := m.runner.Run(ctx, "systemctl", "enable", "--now", service); err != nil {
		return fmt.Errorf("start PHP-FPM %s: %w", username, err)
	}
	if _, err := m.runner.Run(ctx, "systemctl", "reload-or-restart", service); err != nil {
		return fmt.Errorf("reload PHP-FPM %s: %w", username, err)
	}
	if err := m.waitSocket(socket, 5*time.Second); err != nil {
		return fmt.Errorf("PHP-FPM %s gagal menyiapkan socket: %w", username, err)
	}
	return nil
}

func (m *Manager) setConfigOwnerMode(ctx context.Context, path, group string, mode os.FileMode) error {
	if err := os.Chmod(path, mode); err != nil {
		return err
	}
	_, err := m.runner.Run(ctx, "chown", "root:"+group, path)
	return err
}

func waitUnixSocket(path string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		conn, err := net.DialTimeout("unix", path, 200*time.Millisecond)
		if err == nil {
			_ = conn.Close()
			return nil
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("socket %s tidak tersedia: %w", path, err)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

// DisablePHP menghentikan dan menonaktifkan PHP-FPM user.
func (m *Manager) DisablePHP(ctx context.Context, username string) error {
	if err := validate.Username(username); err != nil {
		return err
	}
	if _, err := m.runner.Run(ctx, "systemctl", "disable", "--now", "hosting-php@"+username+".service"); err != nil {
		return fmt.Errorf("stop PHP-FPM %s: %w", username, err)
	}
	return nil
}

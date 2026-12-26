package system

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/arief05652/chunk-panel/internal/validate"
)

// PHPSocketPath mengembalikan path socket FastCGI PHP-FPM milik user.
// Versi kosong berarti layout lama (satu service per user).
func PHPSocketPath(username string, version ...string) string {
	ver := ""
	if len(version) > 0 {
		ver = version[0]
	}
	return phpSocketPathIn("/run/hosting-php", username, ver)
}

// phpUserRunDir adalah folder socket per user (0750) agar user lain tidak bisa menanam socket.
func phpUserRunDir(runDir, username string) string {
	return filepath.Join(runDir, username)
}

func phpRunName(version string) string {
	if version == "" {
		return "default"
	}
	return version
}

func phpSocketPathIn(runDir, username, version string) string {
	return filepath.Join(phpUserRunDir(runDir, username), phpRunName(version)+".sock")
}

func phpPIDPathIn(runDir, username, version string) string {
	return filepath.Join(phpUserRunDir(runDir, username), phpRunName(version)+".pid")
}

func (m *Manager) phpSocketPath(username, version string) string {
	return phpSocketPathIn(m.phpRunDir, username, version)
}

// PHPUnitName mengembalikan nama service PHP-FPM user (opsional per versi).
func PHPUnitName(username, version string) string {
	if version == "" {
		return "hosting-php@" + username + ".service"
	}
	return "hosting-php-" + username + "-" + version + ".service"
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

func (m *Manager) phpBinaryFor(version string) (string, string, error) {
	binaries := map[string]string{}
	if m.phpBinaries != nil {
		binaries = m.phpBinaries()
	}
	if version == "" {
		versions := make([]string, 0, len(binaries))
		for v := range binaries {
			versions = append(versions, v)
		}
		sort.Slice(versions, func(i, j int) bool {
			return compareVersions(versions[i], versions[j]) > 0
		})
		if len(versions) == 0 {
			return "", "", fmt.Errorf("binary php-fpm tidak ditemukan; pasang paket php-fpm distro")
		}
		version = versions[0]
	}
	if !validRuntimeVersion(version) {
		return "", "", fmt.Errorf("versi PHP tidak valid: %q", version)
	}
	binary := binaries[version]
	if binary == "" {
		return "", "", fmt.Errorf("binary php-fpm untuk PHP %s tidak ditemukan; pasang paket php%s-fpm", version, version)
	}
	return version, binary, nil
}

// ApplyPHP menulis konfigurasi PHP-FPM per user+versi, memasang unit, lalu start/reload service.
func (m *Manager) ApplyPHP(ctx context.Context, username string, ramMB int, version string) error {
	if err := validate.Username(username); err != nil {
		return err
	}
	if ramMB < validate.MinRAMMB || ramMB > validate.MaxRAMMB {
		return fmt.Errorf("RAM harus %d-%d MB", validate.MinRAMMB, validate.MaxRAMMB)
	}
	resolvedVersion, binary, err := m.phpBinaryFor(version)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(m.unitDir, 0o755); err != nil {
		return fmt.Errorf("buat direktori unit: %w", err)
	}
	if err := os.MkdirAll(m.phpRunDir, 0o755); err != nil {
		return fmt.Errorf("buat direktori socket PHP: %w", err)
	}
	if err := os.Chmod(m.phpRunDir, 0o755); err != nil {
		return fmt.Errorf("atur izin direktori socket PHP: %w", err)
	}
	if _, err := m.runner.Run(ctx, "chown", "root:root", m.phpRunDir); err != nil {
		return fmt.Errorf("atur pemilik direktori socket PHP: %w", err)
	}
	home := m.HomeDir(username)
	osName := OSUsername(username)
	userRunDir := phpUserRunDir(m.phpRunDir, username)
	if _, err := m.runner.Run(ctx, "install", "-d", "-m", "0750", "-o", osName, "-g", osName, userRunDir); err != nil {
		return fmt.Errorf("siapkan direktori socket PHP %s: %w", username, err)
	}
	for _, sub := range []string{".php-tmp", ".php-logs"} {
		if _, err := m.runner.Run(ctx, "install", "-d", "-m", "0700", "-o", osName, "-g", osName, filepath.Join(home, sub)); err != nil {
			return fmt.Errorf("siapkan folder PHP %s: %w", username, err)
		}
	}

	phpConfigRoot := filepath.Join(m.configDir, "php")
	if err := os.MkdirAll(phpConfigRoot, 0o755); err != nil {
		return fmt.Errorf("buat direktori config PHP: %w", err)
	}
	if err := os.Chmod(phpConfigRoot, 0o755); err != nil {
		return fmt.Errorf("atur izin direktori config PHP: %w", err)
	}
	userConfigDir := filepath.Join(phpConfigRoot, username)
	if err := os.MkdirAll(userConfigDir, 0o750); err != nil {
		return fmt.Errorf("buat config PHP %s: %w", username, err)
	}
	if err := m.setConfigOwnerMode(ctx, userConfigDir, osName, 0o750); err != nil {
		return fmt.Errorf("atur izin config PHP %s: %w", username, err)
	}
	configDir := filepath.Join(userConfigDir, resolvedVersion)
	if err := os.MkdirAll(configDir, 0o750); err != nil {
		return fmt.Errorf("buat config PHP %s %s: %w", username, resolvedVersion, err)
	}
	if err := m.setConfigOwnerMode(ctx, configDir, osName, 0o750); err != nil {
		return fmt.Errorf("atur izin config PHP %s: %w", username, err)
	}

	phpIni := fmt.Sprintf(`; Dibuat otomatis oleh Chunk Panel untuk %s (PHP %s)
memory_limit = %dM
upload_max_filesize = 64M
post_max_size = 64M
max_execution_time = 60
max_input_time = 60
display_errors = Off
log_errors = On
expose_php = Off
`, username, resolvedVersion, ramMB)
	phpIniPath := filepath.Join(configDir, "php.ini")
	if err := writeFileAtomic(phpIniPath, []byte(phpIni), 0o640); err != nil {
		return fmt.Errorf("tulis php.ini %s: %w", username, err)
	}
	if err := m.setConfigOwnerMode(ctx, phpIniPath, osName, 0o640); err != nil {
		return fmt.Errorf("atur izin php.ini %s: %w", username, err)
	}

	socket := m.phpSocketPath(username, resolvedVersion)
	pid := phpPIDPathIn(m.phpRunDir, username, resolvedVersion)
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
Description=Chunk Panel PHP-FPM untuk %s (PHP %s)
After=network.target

[Service]
Type=simple
User=%s
Group=%s
Slice=%s
ExecStartPre=+/usr/bin/install -d -m 0750 -o %s -g %s %s
ExecStart=%s --nodaemonize --fpm-config %s -c %s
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
`, username, resolvedVersion, osName, osName, SliceName(username), osName, osName, systemdEscape(userRunDir),
		binary, filepath.ToSlash(fpmConfPath), filepath.ToSlash(phpIniPath))
	unitPath := filepath.Join(m.unitDir, PHPUnitName(username, resolvedVersion))
	if err := writeFileAtomic(unitPath, []byte(unit), 0o644); err != nil {
		return fmt.Errorf("tulis unit PHP: %w", err)
	}

	service := PHPUnitName(username, resolvedVersion)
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

// DisablePHPVersion menghentikan PHP-FPM user untuk satu versi (versi kosong = layout lama).
func (m *Manager) DisablePHPVersion(ctx context.Context, username, version string) error {
	if err := validate.Username(username); err != nil {
		return err
	}
	if version != "" && !validRuntimeVersion(version) {
		return fmt.Errorf("versi PHP tidak valid: %q", version)
	}
	service := PHPUnitName(username, version)
	if _, err := m.runner.Run(ctx, "systemctl", "disable", "--now", service); err != nil {
		return fmt.Errorf("stop PHP-FPM %s: %w", username, err)
	}
	if version != "" {
		_ = os.Remove(filepath.Join(m.unitDir, service))
		_ = os.RemoveAll(filepath.Join(m.configDir, "php", username, version))
		_ = os.Remove(m.phpSocketPath(username, version))
		_ = os.Remove(phpPIDPathIn(m.phpRunDir, username, version))
		_, _ = m.runner.Run(ctx, "systemctl", "daemon-reload")
	} else {
		_ = os.Remove(m.phpSocketPath(username, ""))
		_ = os.Remove(phpPIDPathIn(m.phpRunDir, username, ""))
	}
	_ = os.Remove(phpUserRunDir(m.phpRunDir, username))
	return nil
}

// DisablePHP menghentikan dan menonaktifkan semua PHP-FPM milik user.
func (m *Manager) DisablePHP(ctx context.Context, username string) error {
	if err := validate.Username(username); err != nil {
		return err
	}
	_, _ = m.runner.Run(ctx, "systemctl", "disable", "--now", PHPUnitName(username, ""))
	entries, _ := os.ReadDir(m.unitDir)
	prefix := "hosting-php-" + username + "-"
	removed := false
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasPrefix(name, prefix) || !strings.HasSuffix(name, ".service") {
			continue
		}
		if _, err := m.runner.Run(ctx, "systemctl", "disable", "--now", name); err != nil {
			return fmt.Errorf("stop PHP-FPM %s: %w", username, err)
		}
		_ = os.Remove(filepath.Join(m.unitDir, name))
		removed = true
	}
	_ = os.RemoveAll(filepath.Join(m.configDir, "php", username))
	for _, pattern := range []string{username + ".sock", username + ".pid", username + "-*.sock", username + "-*.pid"} {
		matches, _ := filepath.Glob(filepath.Join(m.phpRunDir, pattern))
		for _, path := range matches {
			_ = os.Remove(path)
		}
	}
	_ = os.RemoveAll(phpUserRunDir(m.phpRunDir, username))
	if removed {
		if _, err := m.runner.Run(ctx, "systemctl", "daemon-reload"); err != nil {
			return fmt.Errorf("systemctl daemon-reload: %w", err)
		}
	}
	return nil
}

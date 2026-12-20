package system

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/arief05652/chunk-panel/internal/validate"
)

func (m *Manager) phpCLIPath(version string) (string, error) {
	if !validRuntimeVersion(version) {
		return "", fmt.Errorf("versi PHP tidak valid: %q", version)
	}
	binaries := map[string]string{}
	if m.phpCLIBinaries != nil {
		binaries = m.phpCLIBinaries()
	}
	path := binaries[version]
	if path == "" {
		return "", fmt.Errorf("PHP CLI versi %s tidak tersedia; pasang package php%s-cli", version, version)
	}
	return path, nil
}

// ensurePHPWrapperDir membuat direktori berisi symlink `php` ke versi PHP terpilih.
func (m *Manager) ensurePHPWrapperDir(version string) (string, error) {
	cli, err := m.phpCLIPath(version)
	if err != nil {
		return "", err
	}
	dir := filepath.Join(m.configDir, "php-bin", version)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", fmt.Errorf("buat wrapper PHP: %w", err)
	}
	link := filepath.Join(dir, "php")
	if target, err := os.Readlink(link); err == nil && target == cli {
		return dir, nil
	}
	_ = os.Remove(link)
	if err := os.Symlink(cli, link); err != nil {
		return "", fmt.Errorf("buat symlink PHP: %w", err)
	}
	return dir, nil
}

func validateSiteCommand(command string) error {
	command = strings.TrimSpace(command)
	if command == "" {
		return errors.New("perintah wajib diisi")
	}
	if len(command) > 2048 || strings.ContainsAny(command, "\x00\r\n") {
		return errors.New("perintah tidak valid")
	}
	return nil
}

func (m *Manager) siteWorkdir(username, label string) string {
	return filepath.Join("sites", label)
}

// RunSiteCommand menjalankan perintah PHP/framework sebagai user situs.
func (m *Manager) RunSiteCommand(ctx context.Context, username, label, phpVersion, command string) (string, error) {
	if err := validate.Username(username); err != nil {
		return "", err
	}
	if err := validate.Subdomain(label); err != nil {
		return "", err
	}
	if err := validateSiteCommand(command); err != nil {
		return "", err
	}
	workdir := m.siteWorkdir(username, label)
	workdirAbs := filepath.Join(m.HomeDir(username), filepath.FromSlash(workdir))
	if info, err := os.Stat(workdirAbs); err != nil || !info.IsDir() {
		return "", fmt.Errorf("folder situs %s tidak ditemukan", workdir)
	}
	binDir, err := m.ensurePHPWrapperDir(phpVersion)
	if err != nil {
		return "", err
	}
	home := m.HomeDir(username)
	env := []string{
		"HOME=" + home,
		"PATH=" + binDir + ":/usr/local/bin:/usr/bin:/bin",
		"COMPOSER_HOME=" + filepath.Join(home, ".composer"),
		"COMPOSER_CACHE_DIR=" + filepath.Join(home, ".cache", "composer"),
		"COMPOSER_NO_INTERACTION=1",
	}
	return m.runAsWebUser(ctx, username, workdir, env, "/bin/sh", "-c", command)
}

// InstallSiteDependencies menjalankan composer install di folder situs.
func (m *Manager) InstallSiteDependencies(ctx context.Context, username, label, phpVersion string) (string, error) {
	if err := validate.Username(username); err != nil {
		return "", err
	}
	if err := validate.Subdomain(label); err != nil {
		return "", err
	}
	workdirAbs := filepath.Join(m.HomeDir(username), filepath.FromSlash(m.siteWorkdir(username, label)))
	if info, err := os.Stat(filepath.Join(workdirAbs, "composer.json")); err != nil || info.IsDir() {
		return "", errors.New("composer.json tidak ditemukan di folder situs")
	}
	if info, err := os.Lstat(filepath.Join(workdirAbs, "vendor")); err == nil && !info.IsDir() {
		return "", errors.New("vendor ada tetapi bukan folder. Hapus file vendor lewat File Manager atau SFTP, lalu ulangi Composer Install.")
	}
	return m.RunSiteCommand(ctx, username, label, phpVersion, "composer install --no-interaction --prefer-dist --optimize-autoloader")
}

// PrepareSite membuat folder writable standar framework.
func (m *Manager) PrepareSite(ctx context.Context, username, label, phpVersion, framework string) (string, error) {
	var command string
	switch framework {
	case "laravel":
		command = "mkdir -p storage/framework/cache storage/framework/sessions storage/framework/views storage/logs bootstrap/cache && chmod -R u+rwX storage bootstrap/cache"
	case "codeigniter4":
		command = "mkdir -p writable/cache writable/logs writable/session writable/uploads writable/debugbar && chmod -R u+rwX writable"
	case "codeigniter3":
		command = "mkdir -p application/cache application/logs && chmod -R u+rwX application/cache application/logs"
	default:
		return "", errors.New("framework ini tidak membutuhkan persiapan folder khusus")
	}
	return m.RunSiteCommand(ctx, username, label, phpVersion, command)
}

func SiteQueueUnitName(username, label string) string {
	return "hosting-queue-" + username + "-" + label + ".service"
}

func SiteSchedulerUnitName(username, label string) string {
	return "hosting-scheduler-" + username + "-" + label + ".service"
}

func SiteSchedulerTimerName(username, label string) string {
	return "hosting-scheduler-" + username + "-" + label + ".timer"
}

func siteServiceUnit(username, label, phpCLI, workdirAbs, artisanAbs, args string, oneshot bool) string {
	serviceType := "simple"
	restart := "always"
	if oneshot {
		serviceType = "oneshot"
		restart = "no"
	}
	return fmt.Sprintf(`[Unit]
Description=Chunk Panel layanan situs untuk %s/%s
After=network.target

[Service]
Type=%s
User=%s
Group=%s
Slice=%s
WorkingDirectory=%s
ExecStart=%s %s
Restart=%s
RestartSec=5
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
`, username, label, serviceType,
		OSUsername(username), OSUsername(username), SliceName(username), systemdEscape(workdirAbs),
		systemdEscape(phpCLI), systemdEscape(artisanAbs)+" "+args, restart)
}

func siteSchedulerTimerUnit(username, label string) string {
	return fmt.Sprintf(`[Unit]
Description=Chunk Panel scheduler untuk %s/%s

[Timer]
OnCalendar=*-*-* *:*:00
Persistent=true
Unit=%s

[Install]
WantedBy=timers.target
`, username, label, SiteSchedulerUnitName(username, label))
}

// ApplySiteServices menulis/menghapus unit queue worker dan scheduler situs.
func (m *Manager) ApplySiteServices(ctx context.Context, username, label, phpVersion string, queue, scheduler bool) error {
	if err := validate.Username(username); err != nil {
		return err
	}
	if err := validate.Subdomain(label); err != nil {
		return err
	}
	if err := os.MkdirAll(m.unitDir, 0o755); err != nil {
		return fmt.Errorf("buat direktori unit: %w", err)
	}
	home := m.HomeDir(username)
	workdirAbs := filepath.Join(home, filepath.FromSlash(m.siteWorkdir(username, label)))
	artisan := filepath.Join(workdirAbs, "artisan")
	phpCLI := ""
	if queue || scheduler {
		if info, err := os.Stat(artisan); err != nil || info.IsDir() {
			return errors.New("artisan tidak ditemukan di folder situs")
		}
		var err error
		phpCLI, err = m.phpCLIPath(phpVersion)
		if err != nil {
			return err
		}
	}
	changed := false
	enableQueue, disableQueue := false, false
	enableSched, disableSched := false, false
	queuePath := filepath.Join(m.unitDir, SiteQueueUnitName(username, label))
	schedPath := filepath.Join(m.unitDir, SiteSchedulerUnitName(username, label))
	timerPath := filepath.Join(m.unitDir, SiteSchedulerTimerName(username, label))
	if queue {
		unit := siteServiceUnit(username, label, phpCLI, workdirAbs, artisan, "queue:work --sleep=3 --tries=3 --max-time=3600", false)
		if err := writeFileAtomic(queuePath, []byte(unit), 0o644); err != nil {
			return err
		}
		changed, enableQueue = true, true
	} else if _, err := os.Stat(queuePath); err == nil {
		disableQueue, changed = true, true
	}
	if scheduler {
		unit := siteServiceUnit(username, label, phpCLI, workdirAbs, artisan, "schedule:run", true)
		if err := writeFileAtomic(schedPath, []byte(unit), 0o644); err != nil {
			return err
		}
		if err := writeFileAtomic(timerPath, []byte(siteSchedulerTimerUnit(username, label)), 0o644); err != nil {
			return err
		}
		changed, enableSched = true, true
	} else if _, err := os.Stat(schedPath); err == nil {
		disableSched, changed = true, true
	}
	if changed {
		if _, err := m.runner.Run(ctx, "systemctl", "daemon-reload"); err != nil {
			return fmt.Errorf("systemctl daemon-reload: %w", err)
		}
	}
	if enableQueue {
		if _, err := m.runner.Run(ctx, "systemctl", "enable", "--now", SiteQueueUnitName(username, label)); err != nil {
			return fmt.Errorf("aktifkan queue worker: %w", err)
		}
	}
	if disableQueue {
		_, _ = m.runner.Run(ctx, "systemctl", "disable", "--now", SiteQueueUnitName(username, label))
		_ = os.Remove(queuePath)
	}
	if enableSched {
		if _, err := m.runner.Run(ctx, "systemctl", "enable", "--now", SiteSchedulerTimerName(username, label)); err != nil {
			return fmt.Errorf("aktifkan scheduler: %w", err)
		}
	}
	if disableSched {
		_, _ = m.runner.Run(ctx, "systemctl", "disable", "--now", SiteSchedulerTimerName(username, label))
		_, _ = m.runner.Run(ctx, "systemctl", "disable", "--now", SiteSchedulerUnitName(username, label))
		_ = os.Remove(timerPath)
		_ = os.Remove(schedPath)
	}
	return nil
}

// RemoveSiteServices menghapus unit queue/scheduler situs secara best-effort.
func (m *Manager) RemoveSiteServices(ctx context.Context, username, label string) error {
	if err := validate.Username(username); err != nil {
		return err
	}
	if err := validate.Subdomain(label); err != nil {
		return err
	}
	changed := false
	for _, unit := range []string{SiteSchedulerTimerName(username, label), SiteSchedulerUnitName(username, label), SiteQueueUnitName(username, label)} {
		path := filepath.Join(m.unitDir, unit)
		if _, err := os.Stat(path); err == nil {
			_, _ = m.runner.Run(ctx, "systemctl", "disable", "--now", unit)
			_ = os.Remove(path)
			changed = true
		}
	}
	if changed {
		if _, err := m.runner.Run(ctx, "systemctl", "daemon-reload"); err != nil {
			return fmt.Errorf("systemctl daemon-reload: %w", err)
		}
	}
	return nil
}

func (m *Manager) validateSitePHP(username, version string) error {
	if err := validate.Username(username); err != nil {
		return err
	}
	if version != "" && !validRuntimeVersion(version) {
		return fmt.Errorf("versi PHP tidak valid: %q", version)
	}
	return nil
}

// SitePHPStatus mengembalikan status service PHP-FPM user untuk versi PHP situs.
func (m *Manager) SitePHPStatus(ctx context.Context, username, version string) (string, error) {
	if err := m.validateSitePHP(username, version); err != nil {
		return "", err
	}
	out, err := m.runner.Run(ctx, "systemctl", "show", PHPUnitName(username, version), "-p", "ActiveState", "--value", "--no-pager")
	if err != nil {
		return "", fmt.Errorf("status PHP-FPM %s: %w", username, err)
	}
	status := strings.TrimSpace(out)
	if _, value, ok := strings.Cut(status, "ActiveState="); ok {
		status = strings.TrimSpace(value)
	}
	if status == "" {
		return "unknown", nil
	}
	return status, nil
}

// StopSitePHP menghentikan service PHP-FPM user untuk versi PHP situs.
func (m *Manager) StopSitePHP(ctx context.Context, username, version string) error {
	if err := m.validateSitePHP(username, version); err != nil {
		return err
	}
	if _, err := m.runner.Run(ctx, "systemctl", "stop", PHPUnitName(username, version)); err != nil {
		return fmt.Errorf("stop PHP-FPM %s: %w", username, err)
	}
	return nil
}

// RestartSitePHP me-restart service PHP-FPM user untuk versi PHP situs.
func (m *Manager) RestartSitePHP(ctx context.Context, username, version string) error {
	if err := m.validateSitePHP(username, version); err != nil {
		return err
	}
	if _, err := m.runner.Run(ctx, "systemctl", "restart", PHPUnitName(username, version)); err != nil {
		return fmt.Errorf("restart PHP-FPM %s: %w", username, err)
	}
	return nil
}

func tailLogFileFrom(path string, offset, maxBytes int64) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	start := offset
	if start < 0 || start > info.Size() {
		start = 0
	}
	if info.Size()-start > maxBytes {
		start = info.Size() - maxBytes
	}
	if start > 0 {
		if _, err := f.Seek(start, io.SeekStart); err != nil {
			return "", err
		}
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes))
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(data)), nil
}

// SitePHPLogs membaca log PHP-FPM dari journal dan file .php-logs/fpm.log.
// since dan fpmOffset dipakai untuk hanya menampilkan log baru setelah log ditutup.
func (m *Manager) SitePHPLogs(ctx context.Context, username, version string, lines int, since time.Time, fpmOffset int64) (string, error) {
	if err := m.validateSitePHP(username, version); err != nil {
		return "", err
	}
	if lines <= 0 {
		lines = 100
	}
	if lines > 500 {
		lines = 500
	}
	unit := PHPUnitName(username, version)
	args := []string{"-u", unit, "-n", strconv.Itoa(lines), "--no-pager"}
	if !since.IsZero() {
		args = append(args, "--since=@"+strconv.FormatInt(since.Unix(), 10))
	}
	out, journalErr := m.runner.Run(ctx, "journalctl", args...)
	var sections []string
	if journalErr == nil && strings.TrimSpace(out) != "" {
		sections = append(sections, "== journalctl "+unit+" ==\n"+strings.TrimSpace(out))
	}
	logPath := filepath.Join(m.HomeDir(username), ".php-logs", "fpm.log")
	if data, err := tailLogFileFrom(logPath, fpmOffset, 64<<10); err == nil && data != "" {
		sections = append(sections, "== .php-logs/fpm.log ==\n"+data)
	}
	if len(sections) == 0 {
		if journalErr != nil {
			return "", fmt.Errorf("baca log PHP-FPM %s: %w", username, journalErr)
		}
		return "", nil
	}
	return strings.Join(sections, "\n\n"), nil
}

func (m *Manager) SiteServiceLogs(ctx context.Context, username, label, kind string, lines int, since time.Time) (string, error) {
	if err := validate.Username(username); err != nil {
		return "", err
	}
	if err := validate.Subdomain(label); err != nil {
		return "", err
	}
	if lines <= 0 {
		lines = 100
	}
	if lines > 500 {
		lines = 500
	}
	unit := SiteQueueUnitName(username, label)
	if kind == "scheduler" {
		unit = SiteSchedulerUnitName(username, label)
	}
	args := []string{"-u", unit, "-n", strconv.Itoa(lines), "--no-pager"}
	if !since.IsZero() {
		args = append(args, "--since=@"+strconv.FormatInt(since.Unix(), 10))
	}
	out, err := m.runner.Run(ctx, "journalctl", args...)
	if err != nil {
		return "", fmt.Errorf("baca log layanan situs %s: %w", kind, err)
	}
	return out, nil
}

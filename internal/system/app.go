package system

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/arief05652/chunk-panel/internal/validate"
)

// AppUnitName mengembalikan nama systemd unit untuk app milik user.
func AppUnitName(username, label string) string {
	return "hosting-app-" + username + "-" + label + ".service"
}

func validateAppWorkdir(workdir string) error {
	if workdir == "" || workdir == "." || strings.HasPrefix(workdir, "/") || strings.ContainsAny(workdir, "\x00\r\n") {
		return errors.New("working directory tidak valid")
	}
	for _, part := range strings.Split(workdir, "/") {
		if part == "" || part == "." || part == ".." {
			return errors.New("working directory tidak valid")
		}
	}
	return nil
}

func validateAppCommand(command string) error {
	command = strings.TrimSpace(command)
	if command == "" {
		return errors.New("start command wajib diisi")
	}
	if len(command) > 1024 || strings.ContainsAny(command, "\x00\r\n") {
		return errors.New("start command tidak valid")
	}
	return nil
}

func systemdEscape(value string) string {
	return strings.ReplaceAll(value, "%", "%%")
}

func (m *Manager) appScriptPath(username, label string) string {
	return filepath.Join(m.configDir, "apps", username, label+".sh")
}

func (m *Manager) appUnitPath(username, label string) string {
	return filepath.Join(m.unitDir, AppUnitName(username, label))
}

// ApplyApp menulis script env/run dan unit systemd app, lalu enable dan start.
func (m *Manager) ApplyApp(ctx context.Context, username, label, workdir, command string, port int) error {
	if err := validate.Username(username); err != nil {
		return err
	}
	if err := validate.Subdomain(label); err != nil {
		return err
	}
	if err := validateAppWorkdir(workdir); err != nil {
		return err
	}
	if err := validateAppCommand(command); err != nil {
		return err
	}
	if port < 1 || port > 65535 {
		return fmt.Errorf("port aplikasi tidak valid: %d", port)
	}

	scriptPath := m.appScriptPath(username, label)
	script := fmt.Sprintf("#!/bin/sh\nset -eu\nexport PORT=%d\nexport HOST=127.0.0.1\nexec %s\n", port, strings.TrimSpace(command))
	if err := writeFileAtomic(scriptPath, []byte(script), 0o755); err != nil {
		return fmt.Errorf("tulis script app %s: %w", label, err)
	}

	home := m.HomeDir(username)
	workdirAbs := filepath.Join(home, filepath.FromSlash(workdir))
	unit := fmt.Sprintf(`[Unit]
Description=Chunk Panel app %s/%s
After=network.target

[Service]
Type=simple
User=%s
Group=%s
Slice=%s
WorkingDirectory=%s
ExecStart=/bin/sh %s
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
`, username, label, OSUsername(username), OSUsername(username), SliceName(username),
		systemdEscape(workdirAbs), systemdEscape(scriptPath))
	unitPath := m.appUnitPath(username, label)
	if err := writeFileAtomic(unitPath, []byte(unit), 0o644); err != nil {
		return fmt.Errorf("tulis unit app %s: %w", label, err)
	}

	if _, err := m.runner.Run(ctx, "systemctl", "daemon-reload"); err != nil {
		return fmt.Errorf("systemctl daemon-reload: %w", err)
	}
	service := AppUnitName(username, label)
	if _, err := m.runner.Run(ctx, "systemctl", "enable", "--now", service); err != nil {
		return fmt.Errorf("start app %s: %w", label, err)
	}
	return nil
}

func (m *Manager) StartApp(ctx context.Context, username, label string) error {
	if err := validate.Username(username); err != nil {
		return err
	}
	if err := validate.Subdomain(label); err != nil {
		return err
	}
	if _, err := m.runner.Run(ctx, "systemctl", "start", AppUnitName(username, label)); err != nil {
		return fmt.Errorf("start app %s: %w", label, err)
	}
	return nil
}

func (m *Manager) StopApp(ctx context.Context, username, label string) error {
	if err := validate.Username(username); err != nil {
		return err
	}
	if err := validate.Subdomain(label); err != nil {
		return err
	}
	if _, err := m.runner.Run(ctx, "systemctl", "stop", AppUnitName(username, label)); err != nil {
		return fmt.Errorf("stop app %s: %w", label, err)
	}
	return nil
}

func (m *Manager) RestartApp(ctx context.Context, username, label string) error {
	if err := validate.Username(username); err != nil {
		return err
	}
	if err := validate.Subdomain(label); err != nil {
		return err
	}
	if _, err := m.runner.Run(ctx, "systemctl", "restart", AppUnitName(username, label)); err != nil {
		return fmt.Errorf("restart app %s: %w", label, err)
	}
	return nil
}

func (m *Manager) DisableApp(ctx context.Context, username, label string) error {
	if err := validate.Username(username); err != nil {
		return err
	}
	if err := validate.Subdomain(label); err != nil {
		return err
	}
	service := AppUnitName(username, label)
	if _, err := m.runner.Run(ctx, "systemctl", "disable", "--now", service); err != nil {
		return fmt.Errorf("stop app %s: %w", label, err)
	}
	_ = os.Remove(m.appUnitPath(username, label))
	_ = os.Remove(m.appScriptPath(username, label))
	_ = os.Remove(filepath.Dir(m.appScriptPath(username, label)))
	if _, err := m.runner.Run(ctx, "systemctl", "daemon-reload"); err != nil {
		return fmt.Errorf("systemctl daemon-reload: %w", err)
	}
	return nil
}

func (m *Manager) AppStatus(ctx context.Context, username, label string) (string, error) {
	if err := validate.Username(username); err != nil {
		return "", err
	}
	if err := validate.Subdomain(label); err != nil {
		return "", err
	}
	out, err := m.runner.Run(ctx, "systemctl", "show", AppUnitName(username, label), "-p", "ActiveState", "--value", "--no-pager")
	if err != nil {
		return "", fmt.Errorf("status app %s: %w", label, err)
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

func (m *Manager) AppLogs(ctx context.Context, username, label string, lines int) (string, error) {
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
	out, err := m.runner.Run(ctx, "journalctl", "-u", AppUnitName(username, label), "-n", strconv.Itoa(lines), "--no-pager")
	if err != nil {
		return "", fmt.Errorf("baca log app %s: %w", label, err)
	}
	return out, nil
}

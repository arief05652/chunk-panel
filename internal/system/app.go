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

// RefreshApp menulis ulang script env/run dan unit systemd app tanpa start/restart.
func (m *Manager) RefreshApp(ctx context.Context, username, label, workdir, command string, port int, runtime, runtimeVersion string) error {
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
	var binDir string
	switch runtime {
	case "", "custom":
		if runtimeVersion != "" {
			return errors.New("runtime custom tidak memakai versi")
		}
	case "node", "python", "php":
		if runtimeVersion == "" {
			return errors.New("versi runtime wajib diisi")
		}
		if !validRuntimeVersion(runtimeVersion) {
			return fmt.Errorf("versi runtime tidak valid: %q", runtimeVersion)
		}
		var err error
		if runtime == "php" {
			binDir, err = m.ensurePHPWrapperDir(runtimeVersion)
		} else {
			binDir, err = m.runtimeBinDir(runtime, runtimeVersion)
		}
		if err != nil {
			return err
		}
	default:
		return fmt.Errorf("runtime aplikasi tidak dikenal: %q", runtime)
	}
	if runtime == "python" {
		if err := m.ensurePythonVenv(ctx, username, workdir, runtimeVersion); err != nil {
			return err
		}
	}

	osName := OSUsername(username)
	appsRoot := filepath.Join(m.configDir, "apps")
	if err := os.MkdirAll(appsRoot, 0o755); err != nil {
		return fmt.Errorf("buat direktori config app: %w", err)
	}
	if err := os.Chmod(appsRoot, 0o755); err != nil {
		return fmt.Errorf("atur izin direktori config app: %w", err)
	}
	userAppDir := filepath.Join(appsRoot, username)
	if err := os.MkdirAll(userAppDir, 0o750); err != nil {
		return fmt.Errorf("buat direktori script app %s: %w", username, err)
	}
	if err := m.setConfigOwnerMode(ctx, userAppDir, osName, 0o750); err != nil {
		return fmt.Errorf("atur izin direktori script app %s: %w", username, err)
	}

	scriptPath := m.appScriptPath(username, label)
	var script strings.Builder
	script.WriteString("#!/bin/sh\nset -eu\n")
	if binDir != "" {
		fmt.Fprintf(&script, "export PATH=%s:$PATH\n", shellQuote(binDir))
		if runtime == "python" {
			script.WriteString("export UV_PYTHON_INSTALL_DIR=/opt/uv/python\n")
			script.WriteString("if [ -x .venv/bin/python ]; then\n  export VIRTUAL_ENV=\"$PWD/.venv\"\n  export PATH=\"$PWD/.venv/bin:$PATH\"\nfi\n")
		}
	}
	fmt.Fprintf(&script, "export PORT=%d\nexport HOST=127.0.0.1\nexec %s\n", port, strings.TrimSpace(command))
	if err := writeFileAtomic(scriptPath, []byte(script.String()), 0o750); err != nil {
		return fmt.Errorf("tulis script app %s: %w", label, err)
	}
	if err := m.setConfigOwnerMode(ctx, scriptPath, osName, 0o750); err != nil {
		return fmt.Errorf("atur izin script app %s: %w", label, err)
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
`, username, label, osName, osName, SliceName(username),
		systemdEscape(workdirAbs), systemdEscape(scriptPath))
	unitPath := m.appUnitPath(username, label)
	if err := writeFileAtomic(unitPath, []byte(unit), 0o644); err != nil {
		return fmt.Errorf("tulis unit app %s: %w", label, err)
	}

	if _, err := m.runner.Run(ctx, "systemctl", "daemon-reload"); err != nil {
		return fmt.Errorf("systemctl daemon-reload: %w", err)
	}
	return nil
}

// ApplyApp menulis script env/run dan unit systemd app, lalu enable dan start.
func (m *Manager) ApplyApp(ctx context.Context, username, label, workdir, command string, port int, runtime, runtimeVersion string) error {
	if err := m.RefreshApp(ctx, username, label, workdir, command, port, runtime, runtimeVersion); err != nil {
		return err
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

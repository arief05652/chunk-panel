package system

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/arief05652/chunk-panel/internal/validate"
)

// Runner menjalankan command host. Dipisah agar bisa di-fake saat test.
type Runner interface {
	Run(ctx context.Context, name string, args ...string) (string, error)
}

type ExecRunner struct{}

func (ExecRunner) Run(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	if err != nil {
		msg := strings.TrimSpace(out.String())
		if msg != "" {
			return msg, fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, msg)
		}
		return "", fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return out.String(), nil
}

type Manager struct {
	hostingRoot string
	unitDir     string
	runner      Runner
}

func NewManager(hostingRoot string, runner Runner) *Manager {
	if runner == nil {
		runner = ExecRunner{}
	}
	return &Manager{
		hostingRoot: hostingRoot,
		unitDir:     "/etc/systemd/system",
		runner:      runner,
	}
}

func OSUsername(username string) string {
	return "web_" + username
}

func SliceName(username string) string {
	return "hosting-" + username + ".slice"
}

func (m *Manager) HomeDir(username string) string {
	return filepath.Join(m.hostingRoot, username)
}

// ProvisionUser membuat OS user web_<username> tanpa shell dan home 0750.
func (m *Manager) ProvisionUser(ctx context.Context, username string) error {
	osName := OSUsername(username)
	home := m.HomeDir(username)

	if err := os.MkdirAll(m.hostingRoot, 0o755); err != nil {
		return fmt.Errorf("buat hosting root: %w", err)
	}

	if _, err := m.runner.Run(ctx, "id", "-u", osName); err != nil {
		if _, err := m.runner.Run(ctx,
			"useradd",
			"--system",
			"--create-home",
			"--home-dir", home,
			"--shell", "/usr/sbin/nologin",
			"--user-group",
			osName,
		); err != nil {
			return fmt.Errorf("buat OS user %s: %w", osName, err)
		}
	}

	if _, err := m.runner.Run(ctx, "install", "-d", "-m", "0750", "-o", osName, "-g", osName, home); err != nil {
		return fmt.Errorf("siapkan home %s: %w", home, err)
	}
	return nil
}

// ApplySlice menulis systemd slice user dan menjalankan daemon-reload.
func (m *Manager) ApplySlice(ctx context.Context, username string, ramMB, cpuPercent int) error {
	if err := validate.Limits(ramMB, cpuPercent); err != nil {
		return err
	}
	if err := os.MkdirAll(m.unitDir, 0o755); err != nil {
		return fmt.Errorf("buat direktori unit: %w", err)
	}

	content := fmt.Sprintf(`[Unit]
Description=Chunk Panel slice untuk %s

[Slice]
MemoryAccounting=yes
CPUAccounting=yes
MemoryMax=%dM
CPUQuota=%d%%
TasksMax=512
`, username, ramMB, cpuPercent)

	path := filepath.Join(m.unitDir, SliceName(username))
	tmp, err := os.CreateTemp(m.unitDir, ".hosting-slice-*")
	if err != nil {
		return fmt.Errorf("buat file slice sementara: %w", err)
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)

	if _, err := tmp.WriteString(content); err != nil {
		tmp.Close()
		return fmt.Errorf("tulis slice %s: %w", path, err)
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return fmt.Errorf("chmod slice %s: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("tutup slice %s: %w", path, err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("pasang slice %s: %w", path, err)
	}

	if _, err := m.runner.Run(ctx, "systemctl", "daemon-reload"); err != nil {
		return fmt.Errorf("systemctl daemon-reload: %w", err)
	}
	return nil
}

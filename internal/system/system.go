package system

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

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
	configDir   string
	phpRunDir   string
	phpBinary   func() (string, error)
	runner      Runner
	mu          sync.Mutex
	samples     map[string]cpuSample
	now         func() time.Time
}

type cpuSample struct {
	nsec uint64
	at   time.Time
}

func NewManager(hostingRoot string, runner Runner) *Manager {
	if runner == nil {
		runner = ExecRunner{}
	}
	return &Manager{
		hostingRoot: hostingRoot,
		unitDir:     "/etc/systemd/system",
		configDir:   "/etc/hosting-panel",
		phpRunDir:   "/run/hosting-php",
		phpBinary:   findPHPFPM,
		runner:      runner,
		samples:     map[string]cpuSample{},
		now:         time.Now,
	}
}

// Usage adalah snapshot pemakaian resource satu slice user.
type Usage struct {
	Available   bool
	ActiveState string
	CPUKnown    bool
	CPUPercent  float64
	MemoryKnown bool
	MemoryBytes int64
	TasksKnown  bool
	Tasks       int
}

// Usage membaca metrik slice systemd. CPU persen dihitung dari selisih dua sampel CPUUsageNSec.
func (m *Manager) Usage(ctx context.Context, username string) (Usage, error) {
	out, err := m.runner.Run(ctx, "systemctl", "show", SliceName(username),
		"-p", "LoadState", "-p", "ActiveState", "-p", "CPUUsageNSec",
		"-p", "MemoryCurrent", "-p", "TasksCurrent", "--no-pager")
	if err != nil {
		return Usage{}, fmt.Errorf("baca usage %s: %w", username, err)
	}
	usage, cpuNSec, cpuOK, err := parseUsage(out)
	if err != nil {
		return Usage{}, err
	}
	if !usage.Available {
		return usage, nil
	}

	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.samples == nil {
		m.samples = map[string]cpuSample{}
	}
	prev, hasPrev := m.samples[username]
	if !cpuOK {
		delete(m.samples, username)
		return usage, nil
	}
	m.samples[username] = cpuSample{nsec: cpuNSec, at: now}
	if hasPrev && now.After(prev.at) && cpuNSec >= prev.nsec {
		elapsed := now.Sub(prev.at).Nanoseconds()
		if elapsed > 0 {
			usage.CPUKnown = true
			usage.CPUPercent = float64(cpuNSec-prev.nsec) / float64(elapsed) * 100
		}
	}
	return usage, nil
}

func parseUsage(output string) (Usage, uint64, bool, error) {
	fields := map[string]string{}
	for _, line := range strings.Split(output, "\n") {
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		fields[strings.TrimSpace(key)] = strings.TrimSpace(value)
	}
	usage := Usage{ActiveState: fields["ActiveState"]}
	if fields["LoadState"] != "loaded" {
		return usage, 0, false, nil
	}
	usage.Available = true
	if v, ok := parseSystemdUint(fields["MemoryCurrent"]); ok && v <= math.MaxInt64 {
		usage.MemoryKnown = true
		usage.MemoryBytes = int64(v)
	}
	if v, ok := parseSystemdUint(fields["TasksCurrent"]); ok && v <= math.MaxInt {
		usage.TasksKnown = true
		usage.Tasks = int(v)
	}
	cpuNSec, cpuOK := parseSystemdUint(fields["CPUUsageNSec"])
	return usage, cpuNSec, cpuOK, nil
}

func parseSystemdUint(value string) (uint64, bool) {
	if value == "" || value == "[not set]" {
		return 0, false
	}
	v, err := strconv.ParseUint(value, 10, 64)
	if err != nil || v == math.MaxUint64 {
		return 0, false
	}
	return v, true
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

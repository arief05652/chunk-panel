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

// SQLRunner menjalankan SQL lewat stdin agar password tidak muncul di argumen proses.
type SQLRunner interface {
	RunSQL(ctx context.Context, name, input string, args ...string) (string, error)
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

func (ExecRunner) RunSQL(ctx context.Context, name, input string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdin = strings.NewReader(input)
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
	hostingRoot      string
	unitDir          string
	configDir        string
	phpRunDir        string
	cgroupRoot       string
	phpBinaries      func() map[string]string
	phpCLIBinaries   func() map[string]string
	runtimeVersions  func() RuntimeVersions
	runtimeBinDir    func(runtime, version string) (string, error)
	nvmDir           string
	uvPythonDir      string
	uvBinary         string
	defaultNodeMajor string
	waitSocket       func(string, time.Duration) error
	runner           Runner
	mu               sync.Mutex
	samples          map[string]cpuSample
	now              func() time.Time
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
		hostingRoot:      hostingRoot,
		unitDir:          "/etc/systemd/system",
		configDir:        "/etc/hosting-panel",
		phpRunDir:        "/run/hosting-php",
		cgroupRoot:       "/sys/fs/cgroup",
		phpBinaries:      discoverPHPBinaries,
		phpCLIBinaries:   discoverPHPCLIBinaries,
		runtimeVersions:  discoverRuntimeVersions,
		runtimeBinDir:    resolveRuntimeBinDir,
		nvmDir:           "/opt/nvm",
		uvPythonDir:      "/opt/uv/python",
		uvBinary:         "/usr/local/bin/uv",
		defaultNodeMajor: "24",
		waitSocket:       waitUnixSocket,
		runner:           runner,
		samples:          map[string]cpuSample{},
		now:              time.Now,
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

// Usage membaca metrik slice systemd dengan fallback cgroup v2.
// CPU persen dihitung dari selisih dua sampel CPUUsageNSec.
func (m *Manager) Usage(ctx context.Context, username string) (Usage, error) {
	out, err := m.runner.Run(ctx, "systemctl", "show", SliceName(username),
		"-p", "LoadState", "-p", "ActiveState", "-p", "CPUUsageNSec",
		"-p", "MemoryCurrent", "-p", "TasksCurrent", "-p", "ControlGroup", "--no-pager")
	if err != nil {
		return Usage{}, fmt.Errorf("baca usage %s: %w", username, err)
	}
	usage, cpuNSec, cpuOK, cgroup, err := parseUsage(out)
	if err != nil {
		return Usage{}, err
	}
	if !usage.Available {
		return usage, nil
	}

	idle := usage.ActiveState != "" && usage.ActiveState != "active" && usage.ActiveState != "activating" && usage.ActiveState != "reloading"
	if !usage.MemoryKnown || !usage.TasksKnown || !cpuOK {
		cg := cgroup
		if cg == "" {
			cg = "/" + SliceName(username)
		}
		mem, memOK, tasks, tasksOK, nsec, nsecOK := m.readCgroupUsage(cg)
		if !usage.MemoryKnown && memOK {
			usage.MemoryKnown = true
			usage.MemoryBytes = mem
		}
		if !usage.TasksKnown && tasksOK {
			usage.TasksKnown = true
			usage.Tasks = tasks
		}
		if !cpuOK && nsecOK {
			cpuNSec, cpuOK = nsec, true
		}
	}
	if idle && !usage.MemoryKnown {
		usage.MemoryKnown = true
		usage.MemoryBytes = 0
	}
	if idle && !usage.TasksKnown {
		usage.TasksKnown = true
		usage.Tasks = 0
	}
	zeroIdleCPU := idle && (!cpuOK || cpuNSec == 0)
	if idle && !cpuOK {
		cpuNSec, cpuOK = 0, true
	}

	now := m.now()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.samples == nil {
		m.samples = map[string]cpuSample{}
	}
	if zeroIdleCPU {
		delete(m.samples, username)
		usage.CPUKnown = true
		usage.CPUPercent = 0
		return usage, nil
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
	if idle && !usage.CPUKnown {
		usage.CPUKnown = true
		usage.CPUPercent = 0
	}
	return usage, nil
}

func (m *Manager) readCgroupUsage(cgroup string) (memBytes int64, memOK bool, tasks int, tasksOK bool, cpuNSec uint64, cpuOK bool) {
	root := m.cgroupRoot
	if root == "" {
		root = "/sys/fs/cgroup"
	}
	clean := strings.TrimPrefix(filepath.Clean("/"+cgroup), "/")
	dir := filepath.Join(root, filepath.FromSlash(clean))
	if clean == "" || strings.Contains(clean, "..") {
		return 0, false, 0, false, 0, false
	}
	if data, err := os.ReadFile(filepath.Join(dir, "memory.current")); err == nil {
		if v, err := strconv.ParseUint(strings.TrimSpace(string(data)), 10, 64); err == nil && v <= math.MaxInt64 {
			memBytes, memOK = int64(v), true
		}
	}
	if data, err := os.ReadFile(filepath.Join(dir, "pids.current")); err == nil {
		if v, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil && v >= 0 {
			tasks, tasksOK = v, true
		}
	}
	if data, err := os.ReadFile(filepath.Join(dir, "cpu.stat")); err == nil {
		for _, line := range strings.Split(string(data), "\n") {
			fields := strings.Fields(line)
			if len(fields) != 2 || fields[0] != "usage_usec" {
				continue
			}
			if usec, err := strconv.ParseUint(fields[1], 10, 64); err == nil && usec <= math.MaxUint64/1000 {
				cpuNSec, cpuOK = usec*1000, true
			}
		}
	}
	return memBytes, memOK, tasks, tasksOK, cpuNSec, cpuOK
}

func parseUsage(output string) (Usage, uint64, bool, string, error) {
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
		return usage, 0, false, fields["ControlGroup"], nil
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
	return usage, cpuNSec, cpuOK, fields["ControlGroup"], nil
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

func isMissingUnitError(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "not loaded") || strings.Contains(msg, "not found") || strings.Contains(msg, "not-found") || strings.Contains(msg, "no such file")
}

// FreezeUser membekukan seluruh proses user lewat systemd slice.
func (m *Manager) FreezeUser(ctx context.Context, username string) error {
	if err := validate.Username(username); err != nil {
		return err
	}
	slice := SliceName(username)
	if _, err := m.runner.Run(ctx, "systemctl", "freeze", slice); err == nil {
		return nil
	} else if isMissingUnitError(err) {
		return nil
	}
	if _, err := m.runner.Run(ctx, "systemctl", "stop", slice); err != nil && !isMissingUnitError(err) {
		return fmt.Errorf("freeze user %s: %w", username, err)
	}
	return nil
}

// UnfreezeUser mencairkan proses user dan menyalakan kembali service yang sebelumnya berhenti.
func (m *Manager) UnfreezeUser(ctx context.Context, username string) error {
	if err := validate.Username(username); err != nil {
		return err
	}
	slice := SliceName(username)
	if _, err := m.runner.Run(ctx, "systemctl", "thaw", slice); err == nil {
		return nil
	} else if isMissingUnitError(err) {
		return nil
	}
	_, _ = m.runner.Run(ctx, "systemctl", "start", slice)
	entries, _ := os.ReadDir(m.unitDir)
	appPrefix := "hosting-app-" + username + "-"
	phpPrefix := "hosting-php-" + username + "-"
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".service") {
			continue
		}
		if strings.HasPrefix(name, appPrefix) || strings.HasPrefix(name, phpPrefix) {
			if _, err := m.runner.Run(ctx, "systemctl", "start", name); err != nil && !isMissingUnitError(err) {
				return fmt.Errorf("start service %s: %w", name, err)
			}
		}
	}
	return nil
}

// RemoveUser menghapus slice, unit app/PHP, konfigurasi, socket, home, dan OS user milik user panel.
func (m *Manager) RemoveUser(ctx context.Context, username string) error {
	if err := validate.Username(username); err != nil {
		return err
	}
	osName := OSUsername(username)
	slice := SliceName(username)
	_, _ = m.runner.Run(ctx, "systemctl", "stop", slice)
	_ = m.DisablePHP(ctx, username)

	entries, _ := os.ReadDir(m.unitDir)
	prefixes := []string{
		"hosting-app-" + username + "-",
		"hosting-queue-" + username + "-",
		"hosting-scheduler-" + username + "-",
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() {
			continue
		}
		matched := false
		for _, prefix := range prefixes {
			if strings.HasPrefix(name, prefix) && (strings.HasSuffix(name, ".service") || strings.HasSuffix(name, ".timer")) {
				matched = true
				break
			}
		}
		if !matched {
			continue
		}
		_, _ = m.runner.Run(ctx, "systemctl", "disable", "--now", name)
		_ = os.Remove(filepath.Join(m.unitDir, name))
	}
	_ = os.Remove(filepath.Join(m.unitDir, slice))
	_ = os.RemoveAll(filepath.Join(m.configDir, "php", username))
	_ = os.RemoveAll(filepath.Join(m.configDir, "apps", username))
	for _, pattern := range []string{username + ".sock", username + ".pid", username + "-*.sock", username + "-*.pid"} {
		matches, _ := filepath.Glob(filepath.Join(m.phpRunDir, pattern))
		for _, path := range matches {
			_ = os.Remove(path)
		}
	}
	_ = os.RemoveAll(phpUserRunDir(m.phpRunDir, username))
	if _, err := m.runner.Run(ctx, "id", "-u", osName); err == nil {
		if _, err := m.runner.Run(ctx, "userdel", osName); err != nil {
			return fmt.Errorf("hapus OS user %s: %w", osName, err)
		}
	}
	_ = os.RemoveAll(m.HomeDir(username))
	if _, err := m.runner.Run(ctx, "systemctl", "daemon-reload"); err != nil {
		return fmt.Errorf("systemctl daemon-reload: %w", err)
	}
	return nil
}

// ApplyDiskQuota menerapkan user quota kernel jika filesystem mendukung.
// Jika quota tidak aktif, fungsi ini no-op dan panel memakai fallback pemakaian.
func (m *Manager) ApplyDiskQuota(ctx context.Context, username string, diskMB int) error {
	if err := validate.Username(username); err != nil {
		return err
	}
	if err := validate.DiskMB(diskMB); err != nil {
		return err
	}
	out, err := m.runner.Run(ctx, "findmnt", "-n", "-o", "FSTYPE,OPTIONS,TARGET", "-T", m.hostingRoot)
	if err != nil {
		return nil
	}
	fields := strings.Fields(strings.TrimSpace(out))
	if len(fields) < 3 {
		return nil
	}
	fs, opts, target := fields[0], fields[1], strings.Join(fields[2:], " ")
	kb := strconv.FormatInt(int64(diskMB)*1024, 10)
	switch fs {
	case "ext4":
		if !hasAnyOption(opts, "usrquota", "quota") {
			return nil
		}
		if _, err := m.runner.Run(ctx, "setquota", "-u", OSUsername(username), kb, kb, "0", "0", target); err != nil {
			return fmt.Errorf("terapkan quota disk %s: %w", username, err)
		}
	case "xfs":
		if !hasAnyOption(opts, "uquota", "usrquota", "prjquota", "pquota") {
			return nil
		}
		spec := fmt.Sprintf("limit -u bsoft=%sk bhard=%sk %s", kb, kb, OSUsername(username))
		if _, err := m.runner.Run(ctx, "xfs_quota", "-x", "-c", spec, target); err != nil {
			return fmt.Errorf("terapkan quota disk %s: %w", username, err)
		}
	}
	return nil
}

func hasAnyOption(opts string, want ...string) bool {
	for _, opt := range strings.Split(opts, ",") {
		for _, w := range want {
			if opt == w {
				return true
			}
		}
	}
	return false
}

// RuntimeVersions mengembalikan daftar versi PHP, Node, dan Python yang terdeteksi.
func (m *Manager) RuntimeVersions() RuntimeVersions {
	if m.runtimeVersions != nil {
		return m.runtimeVersions()
	}
	return discoverRuntimeVersions()
}

// ApplySlice menulis systemd slice user dan menjalankan daemon-reload.
func (m *Manager) ApplySlice(ctx context.Context, username string, ramMB, cpuPercent, maxTasks int) error {
	if err := validate.Limits(ramMB, cpuPercent); err != nil {
		return err
	}
	if err := validate.MaxTasks(maxTasks); err != nil {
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
TasksMax=%d
`, username, ramMB, cpuPercent, maxTasks)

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

package system

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeRunner struct {
	calls         []string
	userExists    bool
	failPrefix    string
	showOutput    string
	journalOutput string
	findmntOutput string
	findmntErr    error
}

func (f *fakeRunner) Run(_ context.Context, name string, args ...string) (string, error) {
	call := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, call)
	if f.failPrefix != "" && strings.HasPrefix(call, f.failPrefix) {
		return "", errors.New("gagal disengaja")
	}
	if name == "id" {
		if f.userExists {
			return "1001\n", nil
		}
		return "", errors.New("no such user")
	}
	if name == "systemctl" && len(args) > 0 && args[0] == "show" {
		return f.showOutput, nil
	}
	if name == "journalctl" {
		return f.journalOutput, nil
	}
	if name == "findmnt" {
		if f.findmntErr != nil {
			return "", f.findmntErr
		}
		return f.findmntOutput, nil
	}
	return "", nil
}

func TestProvisionUserCreatesOSUserAndHome(t *testing.T) {
	root := t.TempDir()
	runner := &fakeRunner{}
	m := NewManager(root, runner)
	if err := m.ProvisionUser(context.Background(), "alice"); err != nil {
		t.Fatalf("ProvisionUser: %v", err)
	}
	home := filepath.Join(root, "alice")
	joined := strings.Join(runner.calls, "\n")
	wantUseradd := "useradd --system --create-home --home-dir " + home + " --shell /usr/sbin/nologin --user-group web_alice"
	if !strings.Contains(joined, wantUseradd) {
		t.Fatalf("useradd tidak dipanggil dengan benar:\n%s", joined)
	}
	wantInstall := "install -d -m 0750 -o web_alice -g web_alice " + home
	if !strings.Contains(joined, wantInstall) {
		t.Fatalf("install home tidak dipanggil dengan benar:\n%s", joined)
	}
}

func TestProvisionUserExistingSkipsUseradd(t *testing.T) {
	runner := &fakeRunner{userExists: true}
	m := NewManager(t.TempDir(), runner)
	if err := m.ProvisionUser(context.Background(), "alice"); err != nil {
		t.Fatalf("ProvisionUser: %v", err)
	}
	joined := strings.Join(runner.calls, "\n")
	if strings.Contains(joined, "useradd") {
		t.Fatalf("useradd tidak boleh dipanggil untuk user yang sudah ada:\n%s", joined)
	}
	if !strings.Contains(joined, "install -d -m 0750") {
		t.Fatalf("home harus tetap dipastikan:\n%s", joined)
	}
}

func TestProvisionUserPropagatesFailure(t *testing.T) {
	runner := &fakeRunner{failPrefix: "useradd"}
	m := NewManager(t.TempDir(), runner)
	if err := m.ProvisionUser(context.Background(), "alice"); err == nil {
		t.Fatal("error useradd harus diteruskan")
	}
}

func TestApplySliceWritesFileAndReloads(t *testing.T) {
	runner := &fakeRunner{}
	m := NewManager(t.TempDir(), runner)
	m.unitDir = t.TempDir()

	if err := m.ApplySlice(context.Background(), "alice", 512, 150); err != nil {
		t.Fatalf("ApplySlice: %v", err)
	}

	path := filepath.Join(m.unitDir, "hosting-alice.slice")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	for _, want := range []string{"[Slice]", "MemoryMax=512M", "CPUQuota=150%", "TasksMax=512"} {
		if !strings.Contains(content, want) {
			t.Errorf("slice tidak memuat %q:\n%s", want, content)
		}
	}
	if !strings.Contains(strings.Join(runner.calls, "\n"), "systemctl daemon-reload") {
		t.Fatalf("daemon-reload tidak dipanggil: %v", runner.calls)
	}
}

func TestApplyDiskQuotaExt4AndXFS(t *testing.T) {
	runner := &fakeRunner{findmntOutput: "ext4 rw,relatime,usrquota /home/hosting\n"}
	m := NewManager(t.TempDir(), runner)
	if err := m.ApplyDiskQuota(context.Background(), "alice", 1024); err != nil {
		t.Fatalf("ApplyDiskQuota ext4: %v", err)
	}
	if !strings.Contains(strings.Join(runner.calls, "\n"), "setquota -u web_alice 1048576 1048576 0 0 /home/hosting") {
		t.Fatalf("setquota tidak dipanggil benar: %v", runner.calls)
	}

	runner = &fakeRunner{findmntOutput: "xfs rw,prjquota /home/hosting\n"}
	m = NewManager(t.TempDir(), runner)
	if err := m.ApplyDiskQuota(context.Background(), "bob", 512); err != nil {
		t.Fatalf("ApplyDiskQuota xfs: %v", err)
	}
	joined := strings.Join(runner.calls, "\n")
	if !strings.Contains(joined, "xfs_quota -x -c limit -u bsoft=524288k bhard=524288k web_bob /home/hosting") {
		t.Fatalf("xfs_quota tidak dipanggil benar: %v", runner.calls)
	}
}

func TestApplyDiskQuotaFallbackAndErrors(t *testing.T) {
	for _, out := range []string{"ext4 rw,relatime /home/hosting\n", "xfs rw /home/hosting\n", "tmpfs rw /home/hosting\n", ""} {
		runner := &fakeRunner{findmntOutput: out}
		m := NewManager(t.TempDir(), runner)
		if err := m.ApplyDiskQuota(context.Background(), "alice", 1024); err != nil {
			t.Fatalf("fallback %q: %v", out, err)
		}
		if strings.Contains(strings.Join(runner.calls, "\n"), "setquota") || strings.Contains(strings.Join(runner.calls, "\n"), "xfs_quota") {
			t.Fatalf("fallback tidak boleh memanggil quota: %v", runner.calls)
		}
	}

	runner := &fakeRunner{findmntErr: errors.New("findmnt tidak ada")}
	m := NewManager(t.TempDir(), runner)
	if err := m.ApplyDiskQuota(context.Background(), "alice", 1024); err != nil {
		t.Fatalf("findmnt error harus fallback: %v", err)
	}

	runner = &fakeRunner{findmntOutput: "ext4 rw,usrquota /home/hosting\n", failPrefix: "setquota"}
	m = NewManager(t.TempDir(), runner)
	if err := m.ApplyDiskQuota(context.Background(), "alice", 1024); err == nil {
		t.Fatal("error setquota harus diteruskan")
	}
	if err := m.ApplyDiskQuota(context.Background(), "alice", 0); err == nil {
		t.Fatal("diskMB invalid harus ditolak")
	}
}

func TestUsageComputesCPUFromSampleDelta(t *testing.T) {
	runner := &fakeRunner{showOutput: "LoadState=loaded\nActiveState=active\nCPUUsageNSec=1000000000\nMemoryCurrent=134217728\nTasksCurrent=4\n"}
	m := NewManager(t.TempDir(), runner)
	now := time.Unix(1000, 0)
	m.now = func() time.Time { return now }

	first, err := m.Usage(context.Background(), "alice")
	if err != nil {
		t.Fatalf("Usage pertama: %v", err)
	}
	if !first.Available || !first.MemoryKnown || first.MemoryBytes != 134217728 || !first.TasksKnown || first.Tasks != 4 {
		t.Fatalf("snapshot pertama salah: %+v", first)
	}
	if first.CPUKnown {
		t.Fatalf("sampel pertama CPU harus belum diketahui: %+v", first)
	}

	now = now.Add(2 * time.Second)
	runner.showOutput = "LoadState=loaded\nActiveState=active\nCPUUsageNSec=3000000000\nMemoryCurrent=67108864\nTasksCurrent=2\n"
	second, err := m.Usage(context.Background(), "alice")
	if err != nil {
		t.Fatalf("Usage kedua: %v", err)
	}
	if !second.CPUKnown || second.CPUPercent != 100 {
		t.Fatalf("CPU persen = %+v, mau 100%%", second)
	}
	if second.MemoryBytes != 67108864 || second.Tasks != 2 {
		t.Fatalf("snapshot kedua salah: %+v", second)
	}
	joined := strings.Join(runner.calls, "\n")
	if !strings.Contains(joined, "systemctl show hosting-alice.slice") {
		t.Fatalf("systemctl show tidak dipanggil benar: %v", runner.calls)
	}
}

func TestUsageMissingSliceAndNotSetValues(t *testing.T) {
	runner := &fakeRunner{showOutput: "LoadState=not-found\nActiveState=inactive\n"}
	m := NewManager(t.TempDir(), runner)
	usage, err := m.Usage(context.Background(), "bob")
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	if usage.Available {
		t.Fatalf("slice not-found tidak boleh Available: %+v", usage)
	}

	runner.showOutput = "LoadState=loaded\nActiveState=inactive\nCPUUsageNSec=[not set]\nMemoryCurrent=[not set]\nTasksCurrent=[not set]\n"
	usage, err = m.Usage(context.Background(), "carol")
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	if !usage.Available || usage.MemoryKnown || usage.TasksKnown || usage.CPUKnown {
		t.Fatalf("nilai [not set] harus aman: %+v", usage)
	}
}

func TestUsagePropagatesRunnerError(t *testing.T) {
	runner := &fakeRunner{failPrefix: "systemctl show"}
	m := NewManager(t.TempDir(), runner)
	if _, err := m.Usage(context.Background(), "alice"); err == nil {
		t.Fatal("error systemctl harus diteruskan")
	}
}

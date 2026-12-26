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
	sqlCalls      []string
	userExists    bool
	failPrefix    string
	showOutput    string
	journalOutput string
	findmntOutput string
	findmntErr    error
	sqlOutput     string
	outputs       map[string]string
}

func (f *fakeRunner) RunSQL(_ context.Context, name, input string, args ...string) (string, error) {
	call := name + " " + strings.Join(args, " ")
	f.sqlCalls = append(f.sqlCalls, call+"\n"+input)
	if f.failPrefix != "" && strings.HasPrefix(call, f.failPrefix) {
		return "", errors.New("gagal disengaja")
	}
	return f.sqlOutput, nil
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
	for prefix, out := range f.outputs {
		if strings.HasPrefix(call, prefix) {
			return out, nil
		}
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

	if err := m.ApplySlice(context.Background(), "alice", 512, 150, 256); err != nil {
		t.Fatalf("ApplySlice: %v", err)
	}

	path := filepath.Join(m.unitDir, "hosting-alice.slice")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	content := string(data)
	for _, want := range []string{"[Slice]", "MemoryMax=512M", "CPUQuota=150%", "TasksMax=256"} {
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
	if !usage.Available || !usage.MemoryKnown || usage.MemoryBytes != 0 || !usage.TasksKnown || usage.Tasks != 0 || !usage.CPUKnown || usage.CPUPercent != 0 {
		t.Fatalf("slice idle [not set] harus dianggap nol: %+v", usage)
	}
}

func TestUsageFallsBackToCgroupV2(t *testing.T) {
	runner := &fakeRunner{showOutput: "LoadState=loaded\nActiveState=active\nCPUUsageNSec=[not set]\nMemoryCurrent=[not set]\nTasksCurrent=[not set]\nControlGroup=/hosting-alice.slice\n"}
	m := NewManager(t.TempDir(), runner)
	m.cgroupRoot = t.TempDir()
	cgDir := filepath.Join(m.cgroupRoot, "hosting-alice.slice")
	if err := os.MkdirAll(cgDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cgDir, "memory.current"), []byte("1048576\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cgDir, "pids.current"), []byte("3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cgDir, "cpu.stat"), []byte("usage_usec 5000000\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	now := time.Unix(2000, 0)
	m.now = func() time.Time { return now }

	first, err := m.Usage(context.Background(), "alice")
	if err != nil {
		t.Fatalf("Usage pertama: %v", err)
	}
	if !first.MemoryKnown || first.MemoryBytes != 1048576 || !first.TasksKnown || first.Tasks != 3 {
		t.Fatalf("fallback cgroup salah: %+v", first)
	}
	if first.CPUKnown {
		t.Fatalf("sampel pertama CPU belum diketahui: %+v", first)
	}
	if err := os.WriteFile(filepath.Join(cgDir, "cpu.stat"), []byte("usage_usec 7000000\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Second)
	second, err := m.Usage(context.Background(), "alice")
	if err != nil {
		t.Fatalf("Usage kedua: %v", err)
	}
	if !second.CPUKnown || second.CPUPercent != 200 {
		t.Fatalf("CPU fallback cgroup = %+v, mau 200%%", second)
	}
}

func TestDatabaseSQLWrapper(t *testing.T) {
	runner := &fakeRunner{}
	m := NewManager(t.TempDir(), runner)
	ctx := context.Background()

	if err := m.EnsureDatabaseUser(ctx, "alice", "password-rahasia-123"); err != nil {
		t.Fatalf("EnsureDatabaseUser: %v", err)
	}
	if err := m.CreateDatabase(ctx, "alice", "toko", "password-rahasia-123"); err != nil {
		t.Fatalf("CreateDatabase: %v", err)
	}
	if err := m.DropDatabase(ctx, "alice", "toko"); err != nil {
		t.Fatalf("DropDatabase: %v", err)
	}
	if len(runner.sqlCalls) != 4 {
		t.Fatalf("jumlah panggilan SQL = %d", len(runner.sqlCalls))
	}
	joined := strings.Join(runner.sqlCalls, "\n")
	for _, want := range []string{
		"mariadb --batch --skip-column-names",
		"CREATE USER IF NOT EXISTS 'cp_alice'@'localhost'",
		"CREATE DATABASE IF NOT EXISTS `cp_alice_toko`",
		"GRANT ALL PRIVILEGES ON `cp_alice_toko`.* TO 'cp_alice'@'localhost'",
		"DROP DATABASE IF EXISTS `cp_alice_toko`",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("SQL tidak memuat %q:\n%s", want, joined)
		}
	}
	if err := m.CreateDatabase(ctx, "alice", "Bad-Label", "password-rahasia-123"); err == nil {
		t.Fatal("label invalid harus ditolak")
	}
	if err := m.EnsureDatabaseUser(ctx, "alice", "x' OR 1=1 --"); err == nil {
		t.Fatal("password dengan kutip harus ditolak")
	}
	if err := m.SetDatabasePassword(ctx, "alice", "password-baru-123"); err != nil {
		t.Fatalf("SetDatabasePassword: %v", err)
	}
	if !strings.Contains(runner.sqlCalls[len(runner.sqlCalls)-1], "ALTER USER 'cp_alice'@'localhost' IDENTIFIED BY 'password-baru-123'") {
		t.Fatalf("SQL ganti password salah: %s", runner.sqlCalls[len(runner.sqlCalls)-1])
	}
}

func TestUsagePropagatesRunnerError(t *testing.T) {
	runner := &fakeRunner{failPrefix: "systemctl show"}
	m := NewManager(t.TempDir(), runner)
	if _, err := m.Usage(context.Background(), "alice"); err == nil {
		t.Fatal("error systemctl harus diteruskan")
	}
}

func TestRemoveUserAndDropDatabaseUser(t *testing.T) {
	root := t.TempDir()
	runner := &fakeRunner{userExists: true}
	m := NewManager(root, runner)
	m.configDir = t.TempDir()
	m.unitDir = t.TempDir()
	m.phpRunDir = t.TempDir()
	home := filepath.Join(root, "alice")
	if err := os.MkdirAll(filepath.Join(home, "sites"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "sites", "index.html"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := m.RemoveUser(ctx, "alice"); err != nil {
		t.Fatalf("RemoveUser: %v", err)
	}
	joined := strings.Join(runner.calls, "\n")
	for _, want := range []string{"systemctl stop hosting-alice.slice", "userdel web_alice", "systemctl daemon-reload"} {
		if !strings.Contains(joined, want) {
			t.Errorf("RemoveUser tidak memanggil %q:\n%s", want, joined)
		}
	}
	if _, err := os.Stat(home); !os.IsNotExist(err) {
		t.Fatalf("home harus dihapus: %v", err)
	}
	if err := m.DropDatabaseUser(ctx, "alice"); err != nil {
		t.Fatalf("DropDatabaseUser: %v", err)
	}
	if len(runner.sqlCalls) == 0 || !strings.Contains(runner.sqlCalls[len(runner.sqlCalls)-1], "DROP USER IF EXISTS 'cp_alice'@'localhost'") {
		t.Fatalf("SQL drop user salah: %v", runner.sqlCalls)
	}
}

func TestFreezeAndUnfreezeUser(t *testing.T) {
	runner := &fakeRunner{}
	m := NewManager(t.TempDir(), runner)
	if err := m.FreezeUser(context.Background(), "alice"); err != nil {
		t.Fatalf("FreezeUser: %v", err)
	}
	if err := m.UnfreezeUser(context.Background(), "alice"); err != nil {
		t.Fatalf("UnfreezeUser: %v", err)
	}
	joined := strings.Join(runner.calls, "\n")
	for _, want := range []string{
		"systemctl freeze hosting-alice.slice",
		"systemctl thaw hosting-alice.slice",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("runner tidak memanggil %q:\n%s", want, joined)
		}
	}
}

func TestRemoveUserCleansLeftoverUnitsAndFiles(t *testing.T) {
	root := t.TempDir()
	runner := &fakeRunner{userExists: true}
	m := NewManager(root, runner)
	m.unitDir = t.TempDir()
	m.configDir = t.TempDir()
	m.phpRunDir = t.TempDir()
	write := func(path string) {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(m.unitDir, "hosting-alice.slice"))
	write(filepath.Join(m.unitDir, "hosting-app-alice-toko.service"))
	write(filepath.Join(m.unitDir, "hosting-php-alice-8.3.service"))
	write(filepath.Join(m.configDir, "apps", "alice", "toko.sh"))
	write(filepath.Join(m.configDir, "php", "alice", "8.3", "php-fpm.conf"))
	write(filepath.Join(m.phpRunDir, "alice-8.3.sock"))
	write(filepath.Join(m.phpRunDir, "alice.sock"))
	write(filepath.Join(m.phpRunDir, "alice", "8.3.sock"))
	home := filepath.Join(root, "alice")
	write(filepath.Join(home, "sites", "blog", "index.php"))
	if err := m.RemoveUser(context.Background(), "alice"); err != nil {
		t.Fatalf("RemoveUser: %v", err)
	}
	joined := strings.Join(runner.calls, "\n")
	for _, want := range []string{
		"systemctl disable --now hosting-php-alice-8.3.service",
		"systemctl disable --now hosting-app-alice-toko.service",
		"userdel web_alice",
		"systemctl daemon-reload",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("RemoveUser tidak memanggil %q:\n%s", want, joined)
		}
	}
	for _, path := range []string{
		filepath.Join(m.unitDir, "hosting-alice.slice"),
		filepath.Join(m.unitDir, "hosting-app-alice-toko.service"),
		filepath.Join(m.unitDir, "hosting-php-alice-8.3.service"),
		filepath.Join(m.configDir, "apps", "alice"),
		filepath.Join(m.configDir, "php", "alice"),
		filepath.Join(m.phpRunDir, "alice-8.3.sock"),
		filepath.Join(m.phpRunDir, "alice.sock"),
		filepath.Join(m.phpRunDir, "alice"),
		home,
	} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("path harus terhapus %s: %v", path, err)
		}
	}
}

func TestDatabaseUsageSumsOnlyUserDatabases(t *testing.T) {
	runner := &fakeRunner{sqlOutput: "cp_alice_toko\t1024\ncp_alice_blog\t2048\ncp_bob_toko\t999\nmysql\t100\n"}
	m := NewManager(t.TempDir(), runner)
	size, err := m.DatabaseUsage(context.Background(), "alice")
	if err != nil || size != 3072 {
		t.Fatalf("DatabaseUsage = %d, %v; mau 3072", size, err)
	}
	joined := strings.Join(runner.sqlCalls, "\n")
	if !strings.Contains(joined, "information_schema.TABLES") {
		t.Fatalf("SQL tidak membaca information_schema.TABLES:\n%s", joined)
	}
	if _, err := m.DatabaseUsage(context.Background(), "Bad"); err == nil {
		t.Fatal("username invalid harus ditolak")
	}
}

func TestDropAllUserDatabasesDropsOnlyPrefix(t *testing.T) {
	runner := &fakeRunner{sqlOutput: "cp_alice_toko\ncp_alice_blog\ncp_bob_toko\nmysql\n"}
	m := NewManager(t.TempDir(), runner)
	if err := m.DropAllUserDatabases(context.Background(), "alice"); err != nil {
		t.Fatalf("DropAllUserDatabases: %v", err)
	}
	if len(runner.sqlCalls) < 2 {
		t.Fatalf("SQL calls kurang: %v", runner.sqlCalls)
	}
	last := runner.sqlCalls[len(runner.sqlCalls)-1]
	for _, want := range []string{"DROP DATABASE IF EXISTS `cp_alice_toko`", "DROP DATABASE IF EXISTS `cp_alice_blog`"} {
		if !strings.Contains(last, want) {
			t.Errorf("SQL tidak memuat %q:\n%s", want, last)
		}
	}
	if strings.Contains(last, "cp_bob_toko") || strings.Contains(last, "mysql") {
		t.Fatalf("database user lain tidak boleh dihapus:\n%s", last)
	}
}

func TestRuntimeAdminCommandsAndVersions(t *testing.T) {
	root := t.TempDir()
	nvmDir := filepath.Join(root, "nvm")
	uvDir := filepath.Join(root, "uv")
	runner := &fakeRunner{outputs: map[string]string{
		"/usr/local/bin/uv --version": "uv 0.9.5 (abc)\n",
	}}
	m := NewManager(root, runner)
	m.nvmDir = nvmDir
	m.uvPythonDir = uvDir
	if err := os.MkdirAll(nvmDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nvmDir, "package.json"), []byte(`{"version":"0.40.1"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	uv, nvm := m.RuntimeToolVersions(context.Background())
	if uv != "0.9.5" || nvm != "0.40.1" {
		t.Fatalf("tool versions = %q %q", uv, nvm)
	}
	if err := m.InstallRuntime(context.Background(), "node", "22"); err != nil {
		t.Fatalf("InstallRuntime node: %v", err)
	}
	if err := m.InstallRuntime(context.Background(), "python", "3.13"); err != nil {
		t.Fatalf("InstallRuntime python: %v", err)
	}
	if err := m.InstallRuntime(context.Background(), "python", "3.13;rm"); err == nil {
		t.Fatal("versi Python invalid harus ditolak")
	}
	if err := m.InstallRuntime(context.Background(), "node", "22.1.0.1"); err == nil {
		t.Fatal("versi Node invalid harus ditolak")
	}
	joined := strings.Join(runner.calls, "\n")
	for _, want := range []string{
		"env NVM_DIR=" + nvmDir + " bash -c",
		"python install 3.13",
		"chmod -R a+rX " + uvDir,
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("runner tidak memuat %q:\n%s", want, joined)
		}
	}
	if err := m.UpdateRuntimeTool(context.Background(), "uv"); err != nil {
		t.Fatalf("UpdateRuntimeTool uv: %v", err)
	}
	if err := m.UpdateRuntimeTool(context.Background(), "nvm"); err != nil {
		t.Fatalf("UpdateRuntimeTool nvm: %v", err)
	}
	joined = strings.Join(runner.calls, "\n")
	for _, want := range []string{"/usr/local/bin/uv self update", "raw.githubusercontent.com/nvm-sh/nvm/master/install.sh"} {
		if !strings.Contains(joined, want) {
			t.Errorf("update tool tidak memanggil %q:\n%s", want, joined)
		}
	}
}

func TestUninstallRuntimeNodeAndPython(t *testing.T) {
	root := t.TempDir()
	nvmDir := filepath.Join(root, "nvm")
	binDir := filepath.Join(nvmDir, "versions", "node", "v22.1.0", "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "node"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	runner := &fakeRunner{}
	m := NewManager(root, runner)
	m.nvmDir = nvmDir
	m.uvPythonDir = filepath.Join(root, "uv")
	if err := m.UninstallRuntime(context.Background(), "node", "22"); err != nil {
		t.Fatalf("UninstallRuntime node: %v", err)
	}
	if err := m.UninstallRuntime(context.Background(), "python", "3.13"); err != nil {
		t.Fatalf("UninstallRuntime python: %v", err)
	}
	joined := strings.Join(runner.calls, "\n")
	for _, want := range []string{"nvm uninstall", "22.1.0", "nvm.sh\" --no-use; nvm uninstall", "nvm alias default", "python uninstall 3.13"} {
		if !strings.Contains(joined, want) {
			t.Errorf("uninstall tidak memuat %q:\n%s", want, joined)
		}
	}
}

func TestRefreshNodeSymlinksSetsDefaultAlias(t *testing.T) {
	root := t.TempDir()
	nvmDir := filepath.Join(root, "nvm")
	for _, version := range []string{"v22.1.0", "v24.2.0"} {
		binDir := filepath.Join(nvmDir, "versions", "node", version, "bin")
		if err := os.MkdirAll(binDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(binDir, "node"), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	runner := &fakeRunner{}
	m := NewManager(root, runner)
	m.nvmDir = nvmDir
	if err := m.refreshNodeSymlinks(context.Background()); err != nil {
		t.Fatalf("refreshNodeSymlinks: %v", err)
	}
	joined := strings.Join(runner.calls, "\n")
	if !strings.Contains(joined, "nvm alias default \"$1\"") || !strings.Contains(joined, " _ 24.2.0") {
		t.Fatalf("alias default tidak memilih 24.2.0:\n%s", joined)
	}
	if err := os.RemoveAll(filepath.Join(nvmDir, "versions", "node", "v24.2.0")); err != nil {
		t.Fatal(err)
	}
	runner.calls = nil
	if err := m.refreshNodeSymlinks(context.Background()); err != nil {
		t.Fatalf("refreshNodeSymlinks fallback: %v", err)
	}
	joined = strings.Join(runner.calls, "\n")
	if !strings.Contains(joined, " _ 22.1.0") {
		t.Fatalf("alias default fallback tidak memilih 22.1.0:\n%s", joined)
	}
}

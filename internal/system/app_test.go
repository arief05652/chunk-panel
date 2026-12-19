package system

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestApplyAppWritesUnitScriptAndControls(t *testing.T) {
	runner := &fakeRunner{showOutput: "active\n", journalOutput: "server siap di port 30001\n"}
	root := t.TempDir()
	m := NewManager(root, runner)
	m.unitDir = t.TempDir()
	m.configDir = t.TempDir()
	m.runtimeBinDir = func(runtime, version string) (string, error) {
		return "/opt/nvm/versions/node/v" + version + ".1.0/bin", nil
	}
	ctx := context.Background()

	if err := m.ApplyApp(ctx, "alice", "toko", "apps/toko", "node server.js", 30001, "node", "22"); err != nil {
		t.Fatalf("ApplyApp: %v", err)
	}

	unitPath := filepath.Join(m.unitDir, AppUnitName("alice", "toko"))
	unitData, err := os.ReadFile(unitPath)
	if err != nil {
		t.Fatal(err)
	}
	unit := string(unitData)
	scriptPath := filepath.Join(m.configDir, "apps", "alice", "toko.sh")
	for _, want := range []string{
		"User=web_alice",
		"Group=web_alice",
		"Slice=hosting-alice.slice",
		"WorkingDirectory=" + filepath.Join(root, "alice", "apps", "toko"),
		"ExecStart=/bin/sh " + scriptPath,
		"Restart=on-failure",
		"NoNewPrivileges=true",
		"PrivateTmp=true",
		"ProtectSystem=full",
		"ProtectHome=false",
		"RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6 AF_NETLINK",
		"RestrictSUIDSGID=true",
		"RestrictNamespaces=true",
		"CapabilityBoundingSet=",
		"AmbientCapabilities=",
	} {
		if !strings.Contains(unit, want) {
			t.Errorf("unit app tidak memuat %q:\n%s", want, unit)
		}
	}

	scriptData, err := os.ReadFile(scriptPath)
	if err != nil {
		t.Fatal(err)
	}
	script := string(scriptData)
	for _, want := range []string{"export PATH='/opt/nvm/versions/node/v22.1.0/bin':$PATH", "export PORT=30001", "export HOST=127.0.0.1", "exec node server.js"} {
		if !strings.Contains(script, want) {
			t.Errorf("script app tidak memuat %q:\n%s", want, script)
		}
	}
	if info, err := os.Stat(scriptPath); err != nil || info.Mode()&0o111 == 0 || info.Mode().Perm() != 0o750 {
		t.Fatalf("script app harus executable mode 0750: %v %v", info, err)
	}
	if info, err := os.Stat(filepath.Join(m.configDir, "apps")); err != nil || info.Mode().Perm() != 0o755 {
		t.Fatalf("parent config app harus 0755: %v %v", info, err)
	}

	joined := strings.Join(runner.calls, "\n")
	for _, want := range []string{
		"systemctl daemon-reload",
		"systemctl enable --now hosting-app-alice-toko.service",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("runner tidak dipanggil %q:\n%s", want, joined)
		}
	}

	if err := m.StartApp(ctx, "alice", "toko"); err != nil {
		t.Fatalf("StartApp: %v", err)
	}
	if err := m.StopApp(ctx, "alice", "toko"); err != nil {
		t.Fatalf("StopApp: %v", err)
	}
	if err := m.RestartApp(ctx, "alice", "toko"); err != nil {
		t.Fatalf("RestartApp: %v", err)
	}
	status, err := m.AppStatus(ctx, "alice", "toko")
	if err != nil || status != "active" {
		t.Fatalf("AppStatus = %q, %v; mau active", status, err)
	}
	logs, err := m.AppLogs(ctx, "alice", "toko", 50)
	if err != nil || !strings.Contains(logs, "server siap") {
		t.Fatalf("AppLogs = %q, %v", logs, err)
	}

	joined = strings.Join(runner.calls, "\n")
	for _, want := range []string{
		"systemctl start hosting-app-alice-toko.service",
		"systemctl stop hosting-app-alice-toko.service",
		"systemctl restart hosting-app-alice-toko.service",
		"systemctl show hosting-app-alice-toko.service -p ActiveState --value --no-pager",
		"journalctl -u hosting-app-alice-toko.service -n 50 --no-pager",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("runner tidak dipanggil %q:\n%s", want, joined)
		}
	}

	if err := m.DisableApp(ctx, "alice", "toko"); err != nil {
		t.Fatalf("DisableApp: %v", err)
	}
	joined = strings.Join(runner.calls, "\n")
	for _, want := range []string{
		"systemctl disable --now hosting-app-alice-toko.service",
		"systemctl daemon-reload",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("DisableApp tidak memanggil %q:\n%s", want, joined)
		}
	}
	if _, err := os.Stat(unitPath); !os.IsNotExist(err) {
		t.Fatalf("unit app harus dihapus: %v", err)
	}
	if _, err := os.Stat(scriptPath); !os.IsNotExist(err) {
		t.Fatalf("script app harus dihapus: %v", err)
	}
}

func TestApplyAppValidation(t *testing.T) {
	m := NewManager(t.TempDir(), &fakeRunner{})
	m.unitDir = t.TempDir()
	m.configDir = t.TempDir()
	ctx := context.Background()
	cases := []struct {
		name    string
		label   string
		workdir string
		command string
		port    int
	}{
		{"label reserved", "panel", "apps/x", "node x.js", 30001},
		{"workdir traversal", "toko", "../rahasia", "node x.js", 30001},
		{"workdir absolute", "toko", "/etc", "node x.js", 30001},
		{"command kosong", "toko", "apps/toko", "  ", 30001},
		{"command newline", "toko", "apps/toko", "node x.js\nrm -rf /", 30001},
		{"port invalid", "toko", "apps/toko", "node x.js", 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if err := m.ApplyApp(ctx, "alice", tc.label, tc.workdir, tc.command, tc.port, "", ""); err == nil {
				t.Fatal("ApplyApp harus menolak input invalid")
			}
		})
	}
}

func TestApplyAppPythonRuntimePath(t *testing.T) {
	runner := &fakeRunner{}
	m := NewManager(t.TempDir(), runner)
	m.unitDir = t.TempDir()
	m.configDir = t.TempDir()
	m.runtimeBinDir = func(runtime, version string) (string, error) {
		if runtime != "python" || version != "3.12" {
			return "", os.ErrNotExist
		}
		return "/opt/uv/python/cpython-3.12.7/bin", nil
	}
	if err := m.ApplyApp(context.Background(), "alice", "pyapi", "apps/api", "python3 app.py", 30002, "python", "3.12"); err != nil {
		t.Fatalf("ApplyApp: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(m.configDir, "apps", "alice", "pyapi.sh"))
	if err != nil {
		t.Fatal(err)
	}
	script := string(data)
	for _, want := range []string{
		"export PATH='/opt/uv/python/cpython-3.12.7/bin':$PATH",
		"export UV_PYTHON_INSTALL_DIR=/opt/uv/python",
		"if [ -x .venv/bin/python ]; then",
		"export VIRTUAL_ENV=\"$PWD/.venv\"",
		"exec python3 app.py",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("script python tidak memuat %q:\n%s", want, script)
		}
	}
	joined := strings.Join(runner.calls, "\n")
	for _, want := range []string{
		"systemd-run --quiet --wait --pipe --collect",
		"--uid=web_alice --gid=web_alice",
		"--working-directory=" + filepath.Join(m.HomeDir("alice"), "apps", "api"),
		"--setenv=UV_PYTHON_INSTALL_DIR=/opt/uv/python",
		"venv --python /opt/uv/python/cpython-3.12.7/bin/python3",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("venv Python tidak dibuat lewat systemd-run/uv, kurang %q:\n%s", want, joined)
		}
	}
	if err := m.ApplyApp(context.Background(), "alice", "pyapi2", "apps/api", "python3 app.py", 30002, "ruby", "3.12"); err == nil {
		t.Fatal("runtime tidak dikenal harus ditolak")
	}
	if err := m.ApplyApp(context.Background(), "alice", "pyapi2", "apps/api", "python3 app.py", 30002, "python", "3.12;rm -rf /"); err == nil {
		t.Fatal("versi runtime dengan karakter shell harus ditolak")
	}
}

func TestInstallAppDependenciesPythonAndNode(t *testing.T) {
	root := t.TempDir()
	runner := &fakeRunner{}
	m := NewManager(root, runner)
	m.unitDir = t.TempDir()
	m.configDir = t.TempDir()
	m.runtimeBinDir = func(runtime, version string) (string, error) {
		if runtime == "python" {
			return "/opt/uv/python/cpython-" + version + "/bin", nil
		}
		return "/opt/nvm/versions/node/v" + version + ".1.0/bin", nil
	}
	pyDir := filepath.Join(root, "alice", "apps", "api")
	nodeDir := filepath.Join(root, "alice", "apps", "web")
	for _, dir := range []string{pyDir, nodeDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(pyDir, "requirements.txt"), []byte("requests==2.32.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nodeDir, "package.json"), []byte(`{"dependencies":{"express":"^4.19.0"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nodeDir, "package-lock.json"), []byte(`{}`), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := m.InstallAppDependencies(context.Background(), "alice", "apps/api", "python", "3.12"); err != nil {
		t.Fatalf("InstallAppDependencies python: %v", err)
	}
	if _, err := m.InstallAppDependencies(context.Background(), "alice", "apps/web", "node", "22"); err != nil {
		t.Fatalf("InstallAppDependencies node: %v", err)
	}
	if _, err := m.InstallAppDependencies(context.Background(), "alice", "apps/missing", "python", "3.12"); err == nil {
		t.Fatal("requirements.txt tidak ada harus gagal")
	}
	joined := strings.Join(runner.calls, "\n")
	for _, want := range []string{
		"systemd-run --quiet --wait --pipe --collect",
		"--uid=web_alice --gid=web_alice",
		"--working-directory=" + pyDir,
		"venv --python /opt/uv/python/cpython-3.12/bin/python3",
		"--no-cache pip install --python " + filepath.Join(pyDir, ".venv", "bin", "python") + " -r " + filepath.Join(pyDir, "requirements.txt"),
		"npm ci --no-audit --no-fund",
		"--setenv=npm_config_cache=",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("install dependency tidak memuat %q:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "runuser") {
		t.Fatalf("install dependency tidak boleh memakai runuser:\n%s", joined)
	}
}

func TestApplyAppPHPAndCustomRuntime(t *testing.T) {
	root := t.TempDir()
	runner := &fakeRunner{}
	m := NewManager(root, runner)
	m.unitDir = t.TempDir()
	m.configDir = t.TempDir()
	m.phpCLIBinaries = func() map[string]string { return map[string]string{"8.3": "/usr/bin/php8.3"} }
	ctx := context.Background()
	if err := m.ApplyApp(ctx, "alice", "phpapp", "apps/phpapp", "php app.php", 30003, "php", "8.3"); err != nil {
		t.Fatalf("ApplyApp php: %v", err)
	}
	phpScript, err := os.ReadFile(filepath.Join(m.configDir, "apps", "alice", "phpapp.sh"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"export PATH='" + filepath.Join(m.configDir, "php-bin", "8.3") + "':$PATH",
		"export PORT=30003",
		"exec php app.php",
	} {
		if !strings.Contains(string(phpScript), want) {
			t.Errorf("script php tidak memuat %q:\n%s", want, phpScript)
		}
	}
	if err := m.ApplyApp(ctx, "alice", "custom", "apps/custom", "./run.sh", 30004, "custom", ""); err != nil {
		t.Fatalf("ApplyApp custom: %v", err)
	}
	customScript, err := os.ReadFile(filepath.Join(m.configDir, "apps", "alice", "custom.sh"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(customScript), "export PATH=") || !strings.Contains(string(customScript), "exec ./run.sh") {
		t.Errorf("script custom salah:\n%s", customScript)
	}
	if err := m.ApplyApp(ctx, "alice", "custom2", "apps/custom", "./run.sh", 30005, "custom", "8.3"); err == nil {
		t.Fatal("runtime custom dengan versi harus ditolak")
	}
	if err := m.ApplyApp(ctx, "alice", "php2", "apps/phpapp", "php app.php", 30006, "php", "8.4"); err == nil {
		t.Fatal("PHP CLI tidak tersedia harus ditolak")
	}

	workdir := filepath.Join(root, "alice", "apps", "phpapp")
	if err := os.MkdirAll(workdir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workdir, "composer.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := m.InstallAppDependencies(ctx, "alice", "apps/phpapp", "php", "8.3"); err != nil {
		t.Fatalf("InstallAppDependencies php: %v", err)
	}
	joined := strings.Join(runner.calls, "\n")
	for _, want := range []string{
		"--uid=web_alice --gid=web_alice",
		"--working-directory=" + workdir,
		"composer install --no-interaction --prefer-dist --optimize-autoloader",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("install dependency php tidak memuat %q:\n%s", want, joined)
		}
	}
}

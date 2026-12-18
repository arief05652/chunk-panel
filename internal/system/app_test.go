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
	ctx := context.Background()

	if err := m.ApplyApp(ctx, "alice", "toko", "apps/toko", "node server.js", 30001); err != nil {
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
	for _, want := range []string{"export PORT=30001", "export HOST=127.0.0.1", "exec node server.js"} {
		if !strings.Contains(script, want) {
			t.Errorf("script app tidak memuat %q:\n%s", want, script)
		}
	}
	if info, err := os.Stat(scriptPath); err != nil || info.Mode()&0o111 == 0 {
		t.Fatalf("script app harus executable: %v %v", info, err)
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
			if err := m.ApplyApp(ctx, "alice", tc.label, tc.workdir, tc.command, tc.port); err == nil {
				t.Fatal("ApplyApp harus menolak input invalid")
			}
		})
	}
}

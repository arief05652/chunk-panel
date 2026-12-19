package maintenance

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeTestConfig(t *testing.T, path, dataDir, hostRoot string) {
	t.Helper()
	content := "HTTP_ADDR=127.0.0.1:18080\nSFTP_ADDR=0.0.0.0:12222\nDATA_DIR=" + dataDir + "\nHOSTING_ROOT=" + hostRoot + "\n"
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func baseTestEnv(t *testing.T) (*Env, string, string) {
	t.Helper()
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin", "chunk-panel")
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	configDir := filepath.Join(dir, "etc")
	configFile := filepath.Join(configDir, "config.env")
	dataDir := filepath.Join(dir, "data")
	hostRoot := filepath.Join(dir, "hosting")
	writeTestConfig(t, configFile, dataDir, hostRoot)
	e := NewEnv()
	e.Bin = bin
	e.ConfigDir = configDir
	e.ConfigFile = configFile
	e.UnitDir = filepath.Join(dir, "systemd")
	e.UnitFile = filepath.Join(e.UnitDir, "hosting-panel.service")
	e.LockFile = filepath.Join(dir, "update.lock")
	e.LegacyUpdateBin = filepath.Join(dir, "bin", "chunk-panel-update")
	e.LegacyUninstallBin = filepath.Join(dir, "bin", "chunk-panel-uninstall")
	e.DefaultDataDir = dataDir
	e.DefaultHostingRoot = hostRoot
	e.CloudflaredDir = filepath.Join(dir, "cloudflared")
	e.CloudflaredTokenFile = filepath.Join(e.CloudflaredDir, "tunnel.env")
	e.PHPMAConf = filepath.Join(dir, "phpmyadmin.conf.php")
	e.PHPMASignon = filepath.Join(dir, "chunk-signon.php")
	e.EUID = func() int { return 1 }
	return e, bin, dir
}

func TestUpdateCheckAndDryRun(t *testing.T) {
	e, bin, _ := baseTestEnv(t)
	e.Run = func(_ context.Context, name string, args ...string) (string, error) {
		if name == bin && len(args) > 0 && args[0] == "version" {
			return "chunk-panel v0.1.0", nil
		}
		return "", nil
	}
	var out, errOut bytes.Buffer
	if err := e.Update([]string{"--check", "--version", "v0.2.0"}, strings.NewReader(""), &out, &errOut); err != nil {
		t.Fatalf("check: %v", err)
	}
	if !strings.Contains(out.String(), "Update tersedia") || !strings.Contains(out.String(), "v0.2.0") {
		t.Fatalf("output check salah: %s", out.String())
	}

	out.Reset()
	if err := e.Update([]string{"--dry-run", "--version", "v0.2.0"}, strings.NewReader(""), &out, &errOut); err != nil {
		t.Fatalf("dry-run: %v", err)
	}
	if !strings.Contains(out.String(), "Dry-run: v0.1.0 -> v0.2.0") || !strings.Contains(out.String(), "checksums.txt") {
		t.Fatalf("output dry-run salah: %s", out.String())
	}
	data, _ := os.ReadFile(bin)
	if string(data) != "#!/bin/sh\n" {
		t.Fatal("dry-run tidak boleh mengganti binary")
	}
	if err := e.Update([]string{"--version", "bad"}, strings.NewReader(""), &out, &errOut); err == nil {
		t.Fatal("versi invalid harus ditolak")
	}
}

func TestUpdateLatestRedirect(t *testing.T) {
	e, bin, _ := baseTestEnv(t)
	e.Run = func(_ context.Context, name string, args ...string) (string, error) {
		if name == bin {
			return "chunk-panel v0.1.0", nil
		}
		return "", nil
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/owner/repo/releases/latest" {
			http.Redirect(w, r, "/owner/repo/releases/tag/v0.3.0", http.StatusFound)
			return
		}
		if r.URL.Path == "/owner/repo/releases/tag/v0.3.0" {
			_, _ = w.Write([]byte("release"))
			return
		}
		http.NotFound(w, r)
	}))
	defer srv.Close()
	e.GitHubBaseURL = srv.URL
	e.Repo = "owner/repo"
	var out, errOut bytes.Buffer
	if err := e.Update([]string{"--check"}, strings.NewReader(""), &out, &errOut); err != nil {
		t.Fatalf("latest: %v", err)
	}
	if !strings.Contains(out.String(), "v0.3.0") {
		t.Fatalf("versi terbaru tidak terbaca: %s", out.String())
	}
}

func TestUpdateFullFlow(t *testing.T) {
	e, bin, _ := baseTestEnv(t)
	e.EUID = func() int { return 0 }
	asset := []byte("#!/bin/sh\necho chunk-panel v0.2.0\n")
	sum := sha256.Sum256(asset)
	checksum := hex.EncodeToString(sum[:]) + "  chunk-panel-linux-amd64\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/owner/repo/releases/download/v0.2.0/chunk-panel-linux-amd64":
			_, _ = w.Write(asset)
		case "/owner/repo/releases/download/v0.2.0/checksums.txt":
			_, _ = w.Write([]byte(checksum))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	e.GitHubBaseURL = srv.URL
	e.Repo = "owner/repo"
	e.Arch = "amd64"
	e.HealthCheck = func(string) bool { return true }
	e.PortInUse = func(string) bool { return true }
	e.Sleep = func(_ time.Duration) {}

	legacy := e.LegacyUpdateBin
	if err := os.WriteFile(legacy, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	var calls []string
	e.Run = func(_ context.Context, name string, args ...string) (string, error) {
		call := name + " " + strings.Join(args, " ")
		calls = append(calls, call)
		if name == bin && len(args) > 0 && args[0] == "version" {
			return "chunk-panel v0.1.0", nil
		}
		if strings.HasSuffix(name, "chunk-panel-linux-amd64") && len(args) > 0 && args[0] == "version" {
			return "chunk-panel v0.2.0", nil
		}
		return "", nil
	}

	var out, errOut bytes.Buffer
	if err := e.Update([]string{"--version", "v0.2.0", "--yes"}, strings.NewReader(""), &out, &errOut); err != nil {
		t.Fatalf("update: %v\n%s", err, errOut.String())
	}
	got, err := os.ReadFile(bin)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(asset) {
		t.Fatalf("binary tidak diganti: %q", got)
	}
	unit, err := os.ReadFile(e.UnitFile)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"ExecStart=" + bin + " serve --config " + e.ConfigFile, "NoNewPrivileges=true", "UMask=0027"} {
		if !strings.Contains(string(unit), want) {
			t.Errorf("unit tidak memuat %q:\n%s", want, unit)
		}
	}
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatal("helper lama harus dihapus")
	}
	joined := strings.Join(calls, "\n")
	for _, want := range []string{"systemctl daemon-reload", "systemctl restart " + e.Service, "systemctl enable " + e.Service} {
		if !strings.Contains(joined, want) {
			t.Errorf("systemctl tidak dipanggil %q: %s", want, joined)
		}
	}
	if !strings.Contains(out.String(), "Update selesai") {
		t.Fatalf("output sukses salah: %s", out.String())
	}
}

func TestUninstallDryRunAndDefault(t *testing.T) {
	e, bin, dir := baseTestEnv(t)
	e.EUID = func() int { return 0 }
	e.Run = func(_ context.Context, _ string, _ ...string) (string, error) {
		return "", errors.New("tidak ada")
	}
	configDir := e.ConfigDir
	keyFile := filepath.Join(configDir, "db.key")
	unitFile := e.UnitFile
	legacy := e.LegacyUninstallBin
	for _, p := range []string{keyFile, unitFile, legacy, e.PHPMAConf, e.PHPMASignon} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(configDir, "php", "alice"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(configDir, "apps", "alice"), 0o755); err != nil {
		t.Fatal(err)
	}
	dataFile := filepath.Join(dir, "data", "panel.db")
	homeFile := filepath.Join(dir, "hosting", "alice", "index.html")
	for _, p := range []string{dataFile, homeFile} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	var out, errOut bytes.Buffer
	if err := e.Uninstall([]string{"--dry-run", "--config", e.ConfigFile}, strings.NewReader(""), &out, &errOut); err != nil {
		t.Fatalf("dry-run uninstall: %v", err)
	}
	if !strings.Contains(out.String(), "[dry-run]") {
		t.Fatalf("output dry-run salah: %s", out.String())
	}
	if _, err := os.Stat(bin); err != nil {
		t.Fatal("dry-run tidak boleh menghapus binary")
	}

	out.Reset()
	if err := e.Uninstall([]string{"--yes", "--config", e.ConfigFile}, strings.NewReader(""), &out, &errOut); err != nil {
		t.Fatalf("uninstall: %v", err)
	}
	for _, p := range []string{e.ConfigFile, bin, legacy, unitFile, e.PHPMAConf, e.PHPMASignon} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s harus dihapus", p)
		}
	}
	for _, p := range []string{keyFile, dataFile, homeFile} {
		if _, err := os.Stat(p); err != nil {
			t.Errorf("%s harus dipertahankan: %v", p, err)
		}
	}
	if !strings.Contains(out.String(), "Chunk Panel di-uninstall.") {
		t.Fatalf("output uninstall salah: %s", out.String())
	}
}

func TestUninstallPurgeAndSafety(t *testing.T) {
	e, bin, dir := baseTestEnv(t)
	e.EUID = func() int { return 0 }
	e.Run = func(_ context.Context, _ string, _ ...string) (string, error) {
		return "", errors.New("tidak ada")
	}
	dataFile := filepath.Join(dir, "data", "panel.db")
	homeFile := filepath.Join(dir, "hosting", "alice", "index.html")
	keyFile := filepath.Join(e.ConfigDir, "db.key")
	for _, p := range []string{dataFile, homeFile, keyFile} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var out, errOut bytes.Buffer
	if err := e.Uninstall([]string{"--purge", "--yes", "--config", e.ConfigFile}, strings.NewReader(""), &out, &errOut); err != nil {
		t.Fatalf("purge: %v", err)
	}
	for _, p := range []string{e.ConfigDir, e.DefaultDataDir, e.DefaultHostingRoot, bin} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("%s harus dihapus saat purge", p)
		}
	}
	if !strings.Contains(out.String(), "database MariaDB") {
		t.Fatalf("output purge harus menyebut database MariaDB dihapus: %s", out.String())
	}

	// Path berbahaya harus ditolak sebelum menghapus apa pun.
	e2, _, _ := baseTestEnv(t)
	e2.EUID = func() int { return 0 }
	e2.Run = func(_ context.Context, _ string, _ ...string) (string, error) { return "", errors.New("x") }
	writeTestConfig(t, e2.ConfigFile, "/tmp", e2.DefaultHostingRoot)
	if err := e2.Uninstall([]string{"--purge", "--yes", "--config", e2.ConfigFile}, strings.NewReader(""), &out, &errOut); err == nil {
		t.Fatal("purge DATA_DIR=/tmp harus ditolak")
	}
}

func TestUninstallDropsPanelDatabases(t *testing.T) {
	e, _, _ := baseTestEnv(t)
	e.EUID = func() int { return 0 }
	var calls []string
	e.Run = func(_ context.Context, name string, args ...string) (string, error) {
		call := name + " " + strings.Join(args, " ")
		calls = append(calls, call)
		if name == "mariadb" {
			if strings.Contains(call, "SHOW DATABASES") {
				return "cp_alice_toko\ncp_bob_blog\nmysql\nother_cp_db\n", nil
			}
			if strings.Contains(call, "mysql.user") {
				return "cp_alice\tlocalhost\ncp_bob\tlocalhost\nroot\tlocalhost\n", nil
			}
			return "", nil
		}
		return "", errors.New("tidak ada")
	}
	var out, errOut bytes.Buffer
	if err := e.Uninstall([]string{"--yes", "--config", e.ConfigFile}, strings.NewReader(""), &out, &errOut); err != nil {
		t.Fatalf("uninstall: %v", err)
	}
	joined := strings.Join(calls, "\n")
	for _, want := range []string{
		"DROP DATABASE IF EXISTS `cp_alice_toko`;",
		"DROP DATABASE IF EXISTS `cp_bob_blog`;",
		"DROP USER IF EXISTS 'cp_alice'@'localhost';",
		"DROP USER IF EXISTS 'cp_bob'@'localhost';",
		"FLUSH PRIVILEGES;",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("uninstall tidak menjalankan %q:\n%s", want, joined)
		}
	}
	for _, unwanted := range []string{"DROP DATABASE IF EXISTS `other_cp_db`", "DROP USER IF EXISTS 'root'"} {
		if strings.Contains(joined, unwanted) {
			t.Errorf("uninstall tidak boleh menjalankan %q:\n%s", unwanted, joined)
		}
	}
	if !strings.Contains(out.String(), "database MariaDB") {
		t.Fatalf("output uninstall harus menyebut database MariaDB dihapus: %s", out.String())
	}
}

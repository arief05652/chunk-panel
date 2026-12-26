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

func TestApplyPHPWritesConfigUnitAndSystemd(t *testing.T) {
	runner := &fakeRunner{}
	root := t.TempDir()
	m := NewManager(root, runner)
	m.unitDir = t.TempDir()
	m.configDir = t.TempDir()
	m.phpRunDir = filepath.Join(t.TempDir(), "run")
	m.phpBinaries = func() map[string]string { return map[string]string{"8.3": "/usr/sbin/php-fpm8.3"} }
	m.waitSocket = func(string, time.Duration) error { return nil }

	if err := m.ApplyPHP(context.Background(), "alice", 512, "8.3"); err != nil {
		t.Fatalf("ApplyPHP: %v", err)
	}

	unitData, err := os.ReadFile(filepath.Join(m.unitDir, PHPUnitName("alice", "8.3")))
	if err != nil {
		t.Fatal(err)
	}
	unit := string(unitData)
	if strings.Contains(unit, "RuntimeDirectory=hosting-php") {
		t.Errorf("unit PHP tidak boleh memakai RuntimeDirectory bersama:\n%s", unit)
	}
	if info, err := os.Stat(m.phpRunDir); err != nil || info.Mode().Perm() != 0o755 {
		t.Fatalf("mode direktori socket PHP = %v, %v; mau 0755", info, err)
	}
	for _, want := range []string{
		"User=web_alice",
		"Group=web_alice",
		"Slice=hosting-alice.slice",
		"ExecStart=/usr/sbin/php-fpm8.3 --nodaemonize --fpm-config " + filepath.ToSlash(m.configDir) + "/php/alice/8.3/php-fpm.conf -c " + filepath.ToSlash(m.configDir) + "/php/alice/8.3/php.ini",
		"ExecStartPre=+/usr/bin/install -d -m 0750 -o web_alice -g web_alice " + filepath.Join(m.phpRunDir, "alice"),
		"ExecReload=/bin/kill -USR2 $MAINPID",
		"Restart=on-failure",
		"NoNewPrivileges=true",
		"ProtectControlGroups=true",
		"RestrictSUIDSGID=true",
		"RestrictNamespaces=true",
		"CapabilityBoundingSet=",
		"AmbientCapabilities=",
		"UMask=0027",
	} {
		if !strings.Contains(unit, want) {
			t.Errorf("unit PHP tidak memuat %q:\n%s", want, unit)
		}
	}

	confData, err := os.ReadFile(filepath.Join(m.configDir, "php", "alice", "8.3", "php-fpm.conf"))
	if err != nil {
		t.Fatal(err)
	}
	conf := string(confData)
	for _, want := range []string{
		"user = web_alice",
		"group = web_alice",
		"listen = " + filepath.Join(m.phpRunDir, "alice", "8.3.sock"),
		"pm = ondemand",
		"chdir = " + filepath.Join(root, "alice"),
		"php_admin_value[open_basedir] = " + filepath.Join(root, "alice") + ":/tmp",
		"php_admin_value[upload_tmp_dir] = " + filepath.Join(root, "alice", ".php-tmp"),
	} {
		if !strings.Contains(conf, want) {
			t.Errorf("php-fpm.conf tidak memuat %q:\n%s", want, conf)
		}
	}

	iniData, err := os.ReadFile(filepath.Join(m.configDir, "php", "alice", "8.3", "php.ini"))
	if err != nil {
		t.Fatal(err)
	}
	ini := string(iniData)
	for _, want := range []string{"memory_limit = 512M", "display_errors = Off", "expose_php = Off"} {
		if !strings.Contains(ini, want) {
			t.Errorf("php.ini tidak memuat %q:\n%s", want, ini)
		}
	}

	if info, err := os.Stat(filepath.Join(m.configDir, "php", "alice", "8.3", "php-fpm.conf")); err != nil || info.Mode().Perm() != 0o640 {
		t.Fatalf("mode php-fpm.conf = %v, %v; mau 0640", info, err)
	}
	if info, err := os.Stat(filepath.Join(m.configDir, "php")); err != nil || info.Mode().Perm() != 0o755 {
		t.Fatalf("mode parent config PHP = %v, %v; mau 0755", info, err)
	}
	if info, err := os.Stat(filepath.Join(m.configDir, "php", "alice")); err != nil || info.Mode().Perm() != 0o750 {
		t.Fatalf("mode folder config PHP = %v, %v; mau 0750", info, err)
	}
	if info, err := os.Stat(filepath.Join(m.configDir, "php", "alice", "8.3")); err != nil || info.Mode().Perm() != 0o750 {
		t.Fatalf("mode folder versi config PHP = %v, %v; mau 0750", info, err)
	}

	joined := strings.Join(runner.calls, "\n")
	for _, want := range []string{
		"install -d -m 0700 -o web_alice -g web_alice " + filepath.Join(root, "alice", ".php-tmp"),
		"install -d -m 0750 -o web_alice -g web_alice " + filepath.Join(m.phpRunDir, "alice"),
		"chown root:root " + m.phpRunDir,
		"systemctl daemon-reload",
		"systemctl enable --now hosting-php-alice-8.3.service",
		"systemctl reload-or-restart hosting-php-alice-8.3.service",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("runner tidak dipanggil %q:\n%s", want, joined)
		}
	}

	if err := m.DisablePHP(context.Background(), "alice"); err != nil {
		t.Fatalf("DisablePHP: %v", err)
	}
	joined = strings.Join(runner.calls, "\n")
	if !strings.Contains(joined, "systemctl disable --now hosting-php-alice-8.3.service") {
		t.Fatalf("DisablePHP tidak memanggil systemctl disable --now: %v", runner.calls)
	}
	if _, err := os.Stat(filepath.Join(m.configDir, "php", "alice")); !os.IsNotExist(err) {
		t.Fatalf("config PHP user harus dihapus: %v", err)
	}
}

func TestRuntimeVersionSort(t *testing.T) {
	versions := sortedVersionsDesc([]string{"8.2", "8.5", "8.3", "8.4"})
	want := []string{"8.5", "8.4", "8.3", "8.2"}
	if strings.Join(versions, ",") != strings.Join(want, ",") {
		t.Fatalf("urutan versi = %v, mau %v", versions, want)
	}
}

func TestApplyPHPNoBinary(t *testing.T) {
	m := NewManager(t.TempDir(), &fakeRunner{})
	m.unitDir = t.TempDir()
	m.configDir = t.TempDir()
	m.phpRunDir = filepath.Join(t.TempDir(), "run")
	m.phpBinaries = func() map[string]string { return map[string]string{} }
	err := m.ApplyPHP(context.Background(), "alice", 256, "8.3")
	if err == nil || !strings.Contains(err.Error(), "php-fpm") {
		t.Fatalf("error = %v, mau menyebut php-fpm", err)
	}
}

func TestApplyPHPFailsWhenSocketMissing(t *testing.T) {
	runner := &fakeRunner{}
	m := NewManager(t.TempDir(), runner)
	m.unitDir = t.TempDir()
	m.configDir = t.TempDir()
	m.phpRunDir = filepath.Join(t.TempDir(), "run")
	m.phpBinaries = func() map[string]string { return map[string]string{"8.3": "/usr/sbin/php-fpm8.3"} }
	m.waitSocket = func(string, time.Duration) error { return errors.New("socket tidak muncul") }
	err := m.ApplyPHP(context.Background(), "alice", 256, "8.3")
	if err == nil || !strings.Contains(err.Error(), "socket") {
		t.Fatalf("error = %v, mau menyebut socket", err)
	}
}

func TestApplyPHPDefaultsHighestVersion(t *testing.T) {
	runner := &fakeRunner{}
	m := NewManager(t.TempDir(), runner)
	m.unitDir = t.TempDir()
	m.configDir = t.TempDir()
	m.phpRunDir = filepath.Join(t.TempDir(), "run")
	m.phpBinaries = func() map[string]string {
		return map[string]string{
			"8.2": "/usr/sbin/php-fpm8.2",
			"8.5": "/usr/sbin/php-fpm8.5",
		}
	}
	m.waitSocket = func(string, time.Duration) error { return nil }
	if err := m.ApplyPHP(context.Background(), "alice", 256, ""); err != nil {
		t.Fatalf("ApplyPHP: %v", err)
	}
	if _, err := os.Stat(filepath.Join(m.unitDir, PHPUnitName("alice", "8.5"))); err != nil {
		t.Fatalf("unit versi tertinggi tidak dibuat: %v", err)
	}
	if _, err := os.Stat(filepath.Join(m.configDir, "php", "alice", "8.5", "php-fpm.conf")); err != nil {
		t.Fatalf("config versi tertinggi tidak dibuat: %v", err)
	}
	if got := PHPSocketPath("alice", "8.5"); got != filepath.Join("/run/hosting-php", "alice", "8.5.sock") {
		t.Fatalf("socket versi = %q", got)
	}
	if got := PHPSocketPath("alice"); got != filepath.Join("/run/hosting-php", "alice", "default.sock") {
		t.Fatalf("socket legacy = %q", got)
	}
}

func TestApplyPHPRejectsUnknownVersion(t *testing.T) {
	m := NewManager(t.TempDir(), &fakeRunner{})
	m.unitDir = t.TempDir()
	m.configDir = t.TempDir()
	m.phpRunDir = t.TempDir()
	m.phpBinaries = func() map[string]string { return map[string]string{"8.3": "/usr/sbin/php-fpm8.3"} }
	if err := m.ApplyPHP(context.Background(), "alice", 256, "8.9"); err == nil || !strings.Contains(err.Error(), "8.9") {
		t.Fatalf("versi tidak tersedia harus ditolak: %v", err)
	}
}

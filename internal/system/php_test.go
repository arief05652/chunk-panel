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
	m.phpBinary = func() (string, error) { return "/usr/sbin/php-fpm8.3", nil }
	m.waitSocket = func(string, time.Duration) error { return nil }

	if err := m.ApplyPHP(context.Background(), "alice", 512); err != nil {
		t.Fatalf("ApplyPHP: %v", err)
	}

	unitData, err := os.ReadFile(filepath.Join(m.unitDir, phpUnitName))
	if err != nil {
		t.Fatal(err)
	}
	unit := string(unitData)
	for _, want := range []string{
		"User=web_%i",
		"Group=web_%i",
		"Slice=hosting-%i.slice",
		"ExecStart=/usr/sbin/php-fpm8.3 --nodaemonize --fpm-config " + filepath.ToSlash(m.configDir) + "/php/%i/php-fpm.conf -c " + filepath.ToSlash(m.configDir) + "/php/%i/php.ini",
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

	confData, err := os.ReadFile(filepath.Join(m.configDir, "php", "alice", "php-fpm.conf"))
	if err != nil {
		t.Fatal(err)
	}
	conf := string(confData)
	for _, want := range []string{
		"user = web_alice",
		"group = web_alice",
		"listen = " + filepath.Join(m.phpRunDir, "alice.sock"),
		"pm = ondemand",
		"chdir = " + filepath.Join(root, "alice"),
		"php_admin_value[open_basedir] = " + filepath.Join(root, "alice") + ":/tmp",
		"php_admin_value[upload_tmp_dir] = " + filepath.Join(root, "alice", ".php-tmp"),
	} {
		if !strings.Contains(conf, want) {
			t.Errorf("php-fpm.conf tidak memuat %q:\n%s", want, conf)
		}
	}

	iniData, err := os.ReadFile(filepath.Join(m.configDir, "php", "alice", "php.ini"))
	if err != nil {
		t.Fatal(err)
	}
	ini := string(iniData)
	for _, want := range []string{"memory_limit = 512M", "display_errors = Off", "expose_php = Off"} {
		if !strings.Contains(ini, want) {
			t.Errorf("php.ini tidak memuat %q:\n%s", want, ini)
		}
	}

	if info, err := os.Stat(filepath.Join(m.configDir, "php", "alice", "php-fpm.conf")); err != nil || info.Mode().Perm() != 0o640 {
		t.Fatalf("mode php-fpm.conf = %v, %v; mau 0640", info, err)
	}
	if info, err := os.Stat(filepath.Join(m.configDir, "php", "alice")); err != nil || info.Mode().Perm() != 0o750 {
		t.Fatalf("mode folder config PHP = %v, %v; mau 0750", info, err)
	}

	joined := strings.Join(runner.calls, "\n")
	for _, want := range []string{
		"install -d -m 0700 -o web_alice -g web_alice " + filepath.Join(root, "alice", ".php-tmp"),
		"systemctl daemon-reload",
		"systemctl enable --now hosting-php@alice.service",
		"systemctl reload-or-restart hosting-php@alice.service",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("runner tidak dipanggil %q:\n%s", want, joined)
		}
	}

	if err := m.DisablePHP(context.Background(), "alice"); err != nil {
		t.Fatalf("DisablePHP: %v", err)
	}
	if !strings.Contains(strings.Join(runner.calls, "\n"), "systemctl disable --now hosting-php@alice.service") {
		t.Fatalf("DisablePHP tidak memanggil systemctl disable --now: %v", runner.calls)
	}
}

func TestFindPHPFPMDetectsPath(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "php-fpm8.3")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	got, err := findPHPFPM()
	if err != nil || got != bin {
		t.Fatalf("findPHPFPM() = %q, %v; mau %q", got, err, bin)
	}
}

func TestApplyPHPNoBinary(t *testing.T) {
	m := NewManager(t.TempDir(), &fakeRunner{})
	m.unitDir = t.TempDir()
	m.configDir = t.TempDir()
	m.phpRunDir = filepath.Join(t.TempDir(), "run")
	m.phpBinary = func() (string, error) { return "", errors.New("php-fpm tidak ditemukan") }
	err := m.ApplyPHP(context.Background(), "alice", 256)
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
	m.phpBinary = func() (string, error) { return "/usr/sbin/php-fpm8.3", nil }
	m.waitSocket = func(string, time.Duration) error { return errors.New("socket tidak muncul") }
	err := m.ApplyPHP(context.Background(), "alice", 256)
	if err == nil || !strings.Contains(err.Error(), "socket") {
		t.Fatalf("error = %v, mau menyebut socket", err)
	}
}

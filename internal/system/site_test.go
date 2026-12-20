package system

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRunSiteCommandAndComposerInstall(t *testing.T) {
	root := t.TempDir()
	runner := &fakeRunner{}
	m := NewManager(root, runner)
	m.configDir = t.TempDir()
	m.unitDir = t.TempDir()
	m.phpCLIBinaries = func() map[string]string { return map[string]string{"8.3": "/usr/bin/php8.3"} }
	siteDir := filepath.Join(root, "alice", "sites", "blog")
	if err := os.MkdirAll(siteDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(siteDir, "composer.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := m.InstallSiteDependencies(ctx, "alice", "blog", "8.3"); err != nil {
		t.Fatalf("InstallSiteDependencies: %v", err)
	}
	if _, err := m.RunSiteCommand(ctx, "alice", "blog", "8.3", "php artisan migrate --force"); err != nil {
		t.Fatalf("RunSiteCommand: %v", err)
	}
	joined := strings.Join(runner.calls, "\n")
	for _, want := range []string{
		"systemd-run --quiet --wait --pipe --collect",
		"--uid=web_alice --gid=web_alice",
		"--working-directory=" + siteDir,
		"--setenv=COMPOSER_HOME=" + filepath.Join(root, "alice", ".composer"),
		"composer install --no-interaction --prefer-dist --optimize-autoloader",
		"php artisan migrate --force",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("runner tidak memuat %q:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "runuser") {
		t.Fatalf("tidak boleh memakai runuser:\n%s", joined)
	}
	if target, err := os.Readlink(filepath.Join(m.configDir, "php-bin", "8.3", "php")); err != nil || target != "/usr/bin/php8.3" {
		t.Fatalf("wrapper php salah: %q %v", target, err)
	}
	if err := os.Remove(filepath.Join(siteDir, "composer.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := m.InstallSiteDependencies(ctx, "alice", "blog", "8.3"); err == nil {
		t.Fatal("composer.json tidak ada harus gagal")
	}
}

func TestInstallSiteDependenciesRejectsVendorFile(t *testing.T) {
	root := t.TempDir()
	runner := &fakeRunner{}
	m := NewManager(root, runner)
	m.configDir = t.TempDir()
	m.phpCLIBinaries = func() map[string]string { return map[string]string{"8.3": "/usr/bin/php8.3"} }
	siteDir := filepath.Join(root, "alice", "sites", "blog")
	if err := os.MkdirAll(siteDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(siteDir, "composer.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	vendorPath := filepath.Join(siteDir, "vendor")
	if err := os.WriteFile(vendorPath, []byte("stray"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := m.InstallSiteDependencies(context.Background(), "alice", "blog", "8.3")
	if err == nil || !strings.Contains(err.Error(), "vendor ada tetapi bukan folder") {
		t.Fatalf("vendor file harus ditolak dengan pesan jelas, dapat: %v", err)
	}
	if len(runner.calls) != 0 {
		t.Fatalf("composer tidak boleh dijalankan saat vendor file ada: %v", runner.calls)
	}
	if err := os.Remove(vendorPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(vendorPath, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := m.InstallSiteDependencies(context.Background(), "alice", "blog", "8.3"); err != nil {
		t.Fatalf("vendor folder harus diterima: %v", err)
	}
}

func TestSitePHPControlsAndLogs(t *testing.T) {
	root := t.TempDir()
	runner := &fakeRunner{showOutput: "active\n", journalOutput: "journal php line"}
	m := NewManager(root, runner)
	logDir := filepath.Join(root, "alice", ".php-logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(logDir, "fpm.log"), []byte("fpm error line\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	status, err := m.SitePHPStatus(ctx, "alice", "8.3")
	if err != nil || status != "active" {
		t.Fatalf("SitePHPStatus = %q, %v", status, err)
	}
	if err := m.StopSitePHP(ctx, "alice", "8.3"); err != nil {
		t.Fatalf("StopSitePHP: %v", err)
	}
	if err := m.RestartSitePHP(ctx, "alice", "8.3"); err != nil {
		t.Fatalf("RestartSitePHP: %v", err)
	}
	logs, err := m.SitePHPLogs(ctx, "alice", "8.3", 100, time.Time{}, 0)
	if err != nil {
		t.Fatalf("SitePHPLogs: %v", err)
	}
	joined := strings.Join(runner.calls, "\n")
	for _, want := range []string{
		"systemctl show hosting-php-alice-8.3.service",
		"systemctl stop hosting-php-alice-8.3.service",
		"systemctl restart hosting-php-alice-8.3.service",
		"journalctl -u hosting-php-alice-8.3.service",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("runner tidak memuat %q:\n%s", want, joined)
		}
	}
	for _, want := range []string{"journal php line", "fpm error line"} {
		if !strings.Contains(logs, want) {
			t.Errorf("log PHP tidak memuat %q: %s", want, logs)
		}
	}
}

func TestPrepareSiteCommands(t *testing.T) {
	root := t.TempDir()
	runner := &fakeRunner{}
	m := NewManager(root, runner)
	m.configDir = t.TempDir()
	m.unitDir = t.TempDir()
	m.phpCLIBinaries = func() map[string]string { return map[string]string{"8.3": "/usr/bin/php8.3"} }
	if err := os.MkdirAll(filepath.Join(root, "alice", "sites", "blog"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := m.PrepareSite(context.Background(), "alice", "blog", "8.3", "laravel"); err != nil {
		t.Fatalf("PrepareSite laravel: %v", err)
	}
	if _, err := m.PrepareSite(context.Background(), "alice", "blog", "8.3", "static"); err == nil {
		t.Fatal("framework tanpa prepare harus gagal")
	}
	joined := strings.Join(runner.calls, "\n")
	for _, want := range []string{"storage/framework/cache", "bootstrap/cache", "chmod -R u+rwX storage bootstrap/cache"} {
		if !strings.Contains(joined, want) {
			t.Errorf("prepare laravel tidak memuat %q:\n%s", want, joined)
		}
	}
}

func TestApplySiteServicesQueueSchedulerAndCleanup(t *testing.T) {
	root := t.TempDir()
	runner := &fakeRunner{}
	m := NewManager(root, runner)
	m.configDir = t.TempDir()
	m.unitDir = t.TempDir()
	m.phpCLIBinaries = func() map[string]string { return map[string]string{"8.3": "/usr/bin/php8.3"} }
	siteDir := filepath.Join(root, "alice", "sites", "blog")
	if err := os.MkdirAll(siteDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(siteDir, "artisan"), []byte("#!/usr/bin/env php\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if err := m.ApplySiteServices(ctx, "alice", "blog", "8.3", true, true); err != nil {
		t.Fatalf("ApplySiteServices enable: %v", err)
	}
	queueUnit, err := os.ReadFile(filepath.Join(m.unitDir, SiteQueueUnitName("alice", "blog")))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"User=web_alice", "Group=web_alice", "Slice=hosting-alice.slice",
		"WorkingDirectory=" + siteDir, "ExecStart=/usr/bin/php8.3 " + filepath.Join(siteDir, "artisan") + " queue:work",
		"Restart=always", "NoNewPrivileges=true",
	} {
		if !strings.Contains(string(queueUnit), want) {
			t.Errorf("unit queue tidak memuat %q:\n%s", want, queueUnit)
		}
	}
	timerUnit, err := os.ReadFile(filepath.Join(m.unitDir, SiteSchedulerTimerName("alice", "blog")))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(timerUnit), "OnCalendar=") || !strings.Contains(string(timerUnit), SiteSchedulerUnitName("alice", "blog")) {
		t.Errorf("timer scheduler salah:\n%s", timerUnit)
	}
	joined := strings.Join(runner.calls, "\n")
	for _, want := range []string{
		"systemctl daemon-reload",
		"systemctl enable --now hosting-queue-alice-blog.service",
		"systemctl enable --now hosting-scheduler-alice-blog.timer",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("runner tidak memanggil %q:\n%s", want, joined)
		}
	}
	if _, err := m.SiteServiceLogs(ctx, "alice", "blog", "queue", 50, time.Time{}); err != nil {
		t.Fatalf("SiteServiceLogs: %v", err)
	}
	if err := m.ApplySiteServices(ctx, "alice", "blog", "8.3", false, false); err != nil {
		t.Fatalf("ApplySiteServices disable: %v", err)
	}
	for _, name := range []string{SiteQueueUnitName("alice", "blog"), SiteSchedulerUnitName("alice", "blog"), SiteSchedulerTimerName("alice", "blog")} {
		if _, err := os.Stat(filepath.Join(m.unitDir, name)); !os.IsNotExist(err) {
			t.Fatalf("unit %s harus dihapus", name)
		}
	}
	if err := m.RemoveSiteServices(ctx, "alice", "blog"); err != nil {
		t.Fatalf("RemoveSiteServices: %v", err)
	}
}

func TestApplySiteServicesRequiresArtisan(t *testing.T) {
	root := t.TempDir()
	m := NewManager(root, &fakeRunner{})
	m.configDir = t.TempDir()
	m.unitDir = t.TempDir()
	m.phpCLIBinaries = func() map[string]string { return map[string]string{"8.3": "/usr/bin/php8.3"} }
	if err := os.MkdirAll(filepath.Join(root, "alice", "sites", "blog"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := m.ApplySiteServices(context.Background(), "alice", "blog", "8.3", true, false); err == nil {
		t.Fatal("artisan tidak ada harus ditolak")
	}
}

package main

import (
	"archive/zip"
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/arief05652/chunk-panel/internal/auth"
	"github.com/arief05652/chunk-panel/internal/config"
	"github.com/arief05652/chunk-panel/internal/db"
	"github.com/arief05652/chunk-panel/internal/files"
	"github.com/arief05652/chunk-panel/internal/store"
	"github.com/arief05652/chunk-panel/internal/system"
	"github.com/arief05652/chunk-panel/internal/web"
)

type fixtureHosting struct {
	root string
}

func (f *fixtureHosting) ProvisionUser(context.Context, string) error             { return nil }
func (f *fixtureHosting) ApplySlice(context.Context, string, int, int, int) error { return nil }
func (f *fixtureHosting) ApplyDiskQuota(context.Context, string, int) error       { return nil }
func (f *fixtureHosting) DatabaseUsage(context.Context, string) (int64, error) {
	return 0, nil
}
func (f *fixtureHosting) Usage(context.Context, string) (system.Usage, error) {
	return system.Usage{}, nil
}
func (f *fixtureHosting) ApplyPHP(context.Context, string, int, string) error { return nil }
func (f *fixtureHosting) DisablePHP(context.Context, string) error            { return nil }
func (f *fixtureHosting) DisablePHPVersion(context.Context, string, string) error {
	return nil
}
func (f *fixtureHosting) ApplyApp(context.Context, string, string, string, string, int, string, string) error {
	return nil
}
func (f *fixtureHosting) RefreshApp(context.Context, string, string, string, string, int, string, string) error {
	return nil
}
func (f *fixtureHosting) InstallAppDependencies(context.Context, string, string, string, string) (string, error) {
	return "ok", nil
}
func (f *fixtureHosting) RuntimeVersions() system.RuntimeVersions {
	return system.RuntimeVersions{PHP: []string{"8.3"}, Node: []string{"22"}, Python: []string{"3.12"}}
}
func (f *fixtureHosting) RuntimeToolVersions(context.Context) (string, string) {
	return "e2e", "e2e"
}
func (f *fixtureHosting) InstallRuntime(context.Context, string, string) error   { return nil }
func (f *fixtureHosting) UninstallRuntime(context.Context, string, string) error { return nil }
func (f *fixtureHosting) UpdateRuntimeTool(context.Context, string) error        { return nil }
func (f *fixtureHosting) StartApp(context.Context, string, string) error         { return nil }
func (f *fixtureHosting) StopApp(context.Context, string, string) error          { return nil }
func (f *fixtureHosting) RestartApp(context.Context, string, string) error       { return nil }
func (f *fixtureHosting) DisableApp(context.Context, string, string) error       { return nil }
func (f *fixtureHosting) AppStatus(context.Context, string, string) (string, error) {
	return "active", nil
}
func (f *fixtureHosting) AppLogs(context.Context, string, string, int) (string, error) {
	return "", nil
}
func (f *fixtureHosting) EnsureDatabaseUser(context.Context, string, string) error { return nil }
func (f *fixtureHosting) SetDatabasePassword(context.Context, string, string) error {
	return nil
}
func (f *fixtureHosting) CreateDatabase(context.Context, string, string, string) error {
	return nil
}
func (f *fixtureHosting) DropDatabase(context.Context, string, string) error { return nil }
func (f *fixtureHosting) DropDatabaseUser(context.Context, string) error     { return nil }
func (f *fixtureHosting) RemoveUser(context.Context, string) error           { return nil }
func (f *fixtureHosting) FreezeUser(context.Context, string) error           { return nil }
func (f *fixtureHosting) UnfreezeUser(context.Context, string) error         { return nil }
func (f *fixtureHosting) DropAllUserDatabases(context.Context, string) error { return nil }

func (f *fixtureHosting) RunSiteCommand(context.Context, string, string, string, string) (string, error) {
	return "ok", nil
}

func (f *fixtureHosting) InstallSiteDependencies(_ context.Context, username, label, _ string) (string, error) {
	siteDir := filepath.Join(f.root, username, "sites", label)
	vendorPath := filepath.Join(siteDir, "vendor")
	if info, err := os.Lstat(vendorPath); err == nil && !info.IsDir() {
		return "", errors.New("vendor ada tetapi bukan folder. Hapus file vendor lewat File Manager atau SFTP, lalu ulangi Composer Install.")
	}
	if err := os.MkdirAll(vendorPath, 0o755); err != nil {
		return "", err
	}
	return "Composer install selesai.", nil
}

func (f *fixtureHosting) PrepareSite(context.Context, string, string, string, string) (string, error) {
	return "ok", nil
}

func (f *fixtureHosting) ApplySiteServices(context.Context, string, string, string, bool, bool) error {
	return nil
}

func (f *fixtureHosting) RemoveSiteServices(context.Context, string, string) error {
	return nil
}

func (f *fixtureHosting) SiteServiceLogs(context.Context, string, string, string, int, time.Time) (string, error) {
	return "", nil
}

func (f *fixtureHosting) SitePHPStatus(context.Context, string, string) (string, error) {
	return "active", nil
}

func (f *fixtureHosting) StopSitePHP(context.Context, string, string) error { return nil }

func (f *fixtureHosting) RestartSitePHP(context.Context, string, string) error { return nil }

func (f *fixtureHosting) SitePHPLogs(context.Context, string, string, int, time.Time, int64) (string, error) {
	return "php-fpm log siap", nil
}

func writeZip(path string, entries map[string]string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	for name, content := range entries {
		w, err := zw.Create(name)
		if err != nil {
			return err
		}
		if _, err := w.Write([]byte(content)); err != nil {
			return err
		}
	}
	return zw.Close()
}

func main() {
	addr := os.Getenv("E2E_ADDR")
	if addr == "" {
		addr = "127.0.0.1:18081"
	}
	dir, err := os.MkdirTemp("", "chunk-panel-e2e-")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)

	cfg := config.Default()
	cfg.HTTPAddr = addr
	cfg.SFTPAddr = "127.0.0.1:0"
	cfg.DataDir = filepath.Join(dir, "data")
	cfg.HostingRoot = filepath.Join(dir, "hosting")
	cfg.DBKeyPath = filepath.Join(dir, "keys", "db.key")
	cfg.SSOKeyPath = filepath.Join(dir, "keys", "sso.key")
	cfg.PHPMYAdminRoot = filepath.Join(dir, "phpmyadmin")
	cfg.PHPMYAdminSocket = filepath.Join(dir, "phpmyadmin.sock")
	if err := cfg.EnsureDirs(); err != nil {
		log.Fatal(err)
	}
	database, err := db.Open(cfg.DBPath())
	if err != nil {
		log.Fatal(err)
	}
	defer database.Close()

	st := store.New(database)
	ctx := context.Background()
	hash, err := auth.HashPassword("password123")
	if err != nil {
		log.Fatal(err)
	}
	user, err := st.CreateUser(ctx, "alice", hash, "user")
	if err != nil {
		log.Fatal(err)
	}
	siteDir := filepath.Join(cfg.HostingRoot, "alice", "sites", "blog")
	if err := os.MkdirAll(filepath.Join(siteDir, "public"), 0o755); err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(siteDir, "composer.json"), []byte(`{"name":"chunk/blog"}`), 0o644); err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(siteDir, "public", "index.php"), []byte("<?php echo 'ok';"), 0o644); err != nil {
		log.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(siteDir, "storage", "logs"), 0o755); err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(siteDir, "storage", "logs", "laravel.log"), []byte("[2026] laravel fixture log\n"), 0o644); err != nil {
		log.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(siteDir, "vendor"), []byte("stray file"), 0o644); err != nil {
		log.Fatal(err)
	}
	if err := writeZip(filepath.Join(siteDir, "laravel.zip"), map[string]string{
		"chunk-laravel/artisan":   "#!/usr/bin/env php\n",
		"chunk-laravel/README.md": "# Laravel\n",
	}); err != nil {
		log.Fatal(err)
	}
	if _, err := st.CreateSiteWithOptions(ctx, user.ID, "blog", "php", "sites/blog/public", "8.3", "laravel"); err != nil {
		log.Fatal(err)
	}

	fm := files.NewManager(cfg.HostingRoot, func(string) (int, int, error) {
		return os.Getuid(), os.Getgid(), nil
	})
	hosting := &fixtureHosting{root: cfg.HostingRoot}
	srv, err := web.NewWithFiles(cfg, st, hosting, fm)
	if err != nil {
		log.Fatal(err)
	}
	srv.SetVersion("e2e")
	log.Printf("Chunk Panel E2E fixture listen di http://%s", addr)
	log.Fatal(http.ListenAndServe(addr, srv.Handler()))
}

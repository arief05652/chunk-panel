package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/term"

	"github.com/arief05652/chunk-panel/internal/auth"
	"github.com/arief05652/chunk-panel/internal/config"
	"github.com/arief05652/chunk-panel/internal/db"
	"github.com/arief05652/chunk-panel/internal/files"
	"github.com/arief05652/chunk-panel/internal/maintenance"
	"github.com/arief05652/chunk-panel/internal/sftpserver"
	"github.com/arief05652/chunk-panel/internal/store"
	"github.com/arief05652/chunk-panel/internal/system"
	"github.com/arief05652/chunk-panel/internal/validate"
	"github.com/arief05652/chunk-panel/internal/web"
)

var version = "dev"

func main() {
	if os.Getenv(gin.EnvGinMode) == "" {
		gin.SetMode(gin.ReleaseMode)
	}
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	switch args[0] {
	case "version":
		fmt.Println("chunk-panel", version)
		return nil
	case "serve":
		return runServe(args[1:])
	case "admin":
		return runAdmin(args[1:])
	case "update":
		return maintenance.Update(args[1:], os.Stdin, os.Stdout, os.Stderr)
	case "uninstall":
		return maintenance.Uninstall(args[1:], os.Stdin, os.Stdout, os.Stderr)
	default:
		usage()
		return fmt.Errorf("unknown command %q", args[0])
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, `usage: chunk-panel <command> [flags]

commands:
  serve                          jalankan panel HTTP
  admin create                   buat admin pertama
  admin reset-password           reset password user
  admin logout                   paksa logout / cabut sesi user
  update                         update panel ke release terbaru
  uninstall                      uninstall panel (opsi --purge)
  version                        tampilkan versi

flag umum:
  --config <path>                file config (default: /etc/hosting-panel/config.env jika ada)`)
}

func runServe(args []string) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	configPath := fs.String("config", "", "path file config")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("argumen tidak dikenal: %v", fs.Args())
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	if err := cfg.EnsureDirs(); err != nil {
		return err
	}
	database, err := db.Open(cfg.DBPath())
	if err != nil {
		return err
	}
	defer database.Close()

	st := store.New(database)
	owner := files.OwnerFunc(files.SystemOwner)
	if os.Geteuid() != 0 {
		owner = func(string) (int, int, error) { return os.Getuid(), os.Getgid(), nil }
	}
	fm := files.NewManager(cfg.HostingRoot, owner)
	manager := system.NewManager(cfg.HostingRoot, nil)
	reapplyPHPSites(context.Background(), st, manager)
	srv, err := web.NewWithFiles(cfg, st, manager, fm)
	if err != nil {
		return err
	}
	srv.SetVersion(version)
	sftpSrv, err := sftpserver.New(cfg.DataDir, st, fm)
	if err != nil {
		return err
	}
	srv.SetSFTPDisconnect(sftpSrv.DisconnectUser)
	sftpLn, err := net.Listen("tcp", cfg.SFTPAddr)
	if err != nil {
		return fmt.Errorf("listen SFTP %s: %w", cfg.SFTPAddr, err)
	}

	httpServer := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	sftpCtx, sftpCancel := context.WithCancel(context.Background())
	defer sftpCancel()
	errCh := make(chan error, 2)
	go func() {
		log.Printf("Chunk Panel listen di http://%s", cfg.HTTPAddr)
		errCh <- httpServer.ListenAndServe()
	}()
	go func() {
		log.Printf("SFTP listen di %s", cfg.SFTPAddr)
		errCh <- sftpSrv.Serve(sftpCtx, sftpLn)
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	select {
	case err := <-errCh:
		sftpCancel()
		_ = sftpLn.Close()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = httpServer.Shutdown(shutdownCtx)
		if errors.Is(err, http.ErrServerClosed) || err == nil {
			return nil
		}
		return err
	case sig := <-sigCh:
		log.Printf("menerima %s, shutdown", sig)
		sftpCancel()
		_ = sftpLn.Close()
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return httpServer.Shutdown(ctx)
	}
}

// reapplyPHPSites menulis ulang config/unit PHP-FPM situs yang ada saat panel start,
// sehingga perubahan layout socket dan unit langsung berlaku setelah upgrade.
func reapplyPHPSites(ctx context.Context, st *store.Store, manager *system.Manager) {
	sites, err := st.ListAllSites(ctx)
	if err != nil {
		log.Printf("reapply PHP: %v", err)
		return
	}
	seen := map[string]bool{}
	for _, site := range sites {
		if site.Type != "php" || site.PHPVersion == "" || site.OwnerDisabled {
			continue
		}
		key := site.Username + "|" + site.PHPVersion
		if seen[key] {
			continue
		}
		seen[key] = true
		user, err := st.UserByUsername(ctx, site.Username)
		if err != nil {
			log.Printf("reapply PHP %s: %v", site.Username, err)
			continue
		}
		if err := manager.ApplyPHP(ctx, site.Username, user.RAMMB, site.PHPVersion); err != nil {
			log.Printf("reapply PHP %s %s: %v", site.Username, site.PHPVersion, err)
		}
	}
}

func runAdmin(args []string) error {
	if len(args) == 0 {
		usage()
		return errors.New("subcommand admin wajib: create, reset-password, atau logout")
	}
	switch args[0] {
	case "create":
		return runAdminCreate(args[1:])
	case "reset-password":
		return runAdminResetPassword(args[1:])
	case "logout":
		return runAdminLogout(args[1:])
	default:
		return fmt.Errorf("subcommand admin tidak dikenal: %q", args[0])
	}
}

func runAdminCreate(args []string) error {
	fs := flag.NewFlagSet("admin create", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	configPath := fs.String("config", "", "path file config")
	username := fs.String("username", "admin", "username admin")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("argumen tidak dikenal: %v", fs.Args())
	}
	if err := validate.Username(*username); err != nil {
		return err
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	if err := cfg.EnsureDirs(); err != nil {
		return err
	}
	database, err := db.Open(cfg.DBPath())
	if err != nil {
		return err
	}
	defer database.Close()

	password, err := readPassword("Password: ")
	if err != nil {
		return err
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	st := store.New(database)
	if _, err := st.CreateUser(ctx, *username, hash, "admin"); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return fmt.Errorf("user %q sudah ada", *username)
		}
		return err
	}
	if os.Geteuid() == 0 {
		if err := system.NewManager(cfg.HostingRoot, nil).ProvisionUser(ctx, *username); err != nil {
			_ = st.DeleteUser(ctx, *username)
			return fmt.Errorf("provision OS user admin: %w", err)
		}
	}
	fmt.Printf("admin %q dibuat\n", *username)
	return nil
}

func runAdminResetPassword(args []string) error {
	fs := flag.NewFlagSet("admin reset-password", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	configPath := fs.String("config", "", "path file config")
	username := fs.String("username", "", "username yang direset")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("argumen tidak dikenal: %v", fs.Args())
	}
	if *username == "" {
		return errors.New("--username wajib diisi")
	}
	if err := validate.Username(*username); err != nil {
		return err
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	if err := cfg.EnsureDirs(); err != nil {
		return err
	}
	database, err := db.Open(cfg.DBPath())
	if err != nil {
		return err
	}
	defer database.Close()

	password, err := readPassword("Password baru: ")
	if err != nil {
		return err
	}
	hash, err := auth.HashPassword(password)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	st := store.New(database)
	user, err := st.UserByUsername(ctx, *username)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("user %q tidak ditemukan", *username)
		}
		return err
	}
	if err := st.UpdatePassword(ctx, *username, hash); err != nil {
		return err
	}
	if err := st.DeleteSessionsForUser(ctx, user.ID); err != nil {
		return err
	}
	fmt.Printf("password %q direset dan semua sesi dicabut\n", *username)
	return nil
}

func runAdminLogout(args []string) error {
	fs := flag.NewFlagSet("admin logout", flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	configPath := fs.String("config", "", "path file config")
	username := fs.String("username", "", "username yang sesinya dicabut")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return fmt.Errorf("argumen tidak dikenal: %v", fs.Args())
	}
	if *username == "" {
		return errors.New("--username wajib diisi")
	}
	if err := validate.Username(*username); err != nil {
		return err
	}
	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}
	if err := cfg.EnsureDirs(); err != nil {
		return err
	}
	database, err := db.Open(cfg.DBPath())
	if err != nil {
		return err
	}
	defer database.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	st := store.New(database)
	user, err := st.UserByUsername(ctx, *username)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("user %q tidak ditemukan", *username)
		}
		return err
	}
	removed, err := st.DeleteSessionByUserID(ctx, user.ID)
	if err != nil {
		return err
	}
	if !removed {
		fmt.Printf("user %q tidak sedang login\n", *username)
		return nil
	}
	fmt.Printf("sesi user %q dicabut\n", *username)
	return nil
}

func readPassword(prompt string) (string, error) {
	if term.IsTerminal(int(os.Stdin.Fd())) {
		fmt.Fprint(os.Stderr, prompt)
		first, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return "", err
		}
		fmt.Fprint(os.Stderr, "Konfirmasi password: ")
		second, err := term.ReadPassword(int(os.Stdin.Fd()))
		fmt.Fprintln(os.Stderr)
		if err != nil {
			return "", err
		}
		if string(first) != string(second) {
			return "", errors.New("password tidak cocok")
		}
		if len(first) == 0 {
			return "", errors.New("password kosong")
		}
		return string(first), nil
	}

	reader := bufio.NewReader(os.Stdin)
	line, err := reader.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return "", err
	}
	password := strings.TrimRight(line, "\r\n")
	if password == "" {
		return "", errors.New("password kosong")
	}
	return password, nil
}

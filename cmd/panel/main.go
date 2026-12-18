package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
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

	srv, err := web.New(cfg, store.New(database), system.NewManager(cfg.HostingRoot, nil))
	if err != nil {
		return err
	}

	httpServer := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Printf("Chunk Panel listen di http://%s", cfg.HTTPAddr)
		errCh <- httpServer.ListenAndServe()
	}()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigCh)

	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case sig := <-sigCh:
		log.Printf("menerima %s, shutdown", sig)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return httpServer.Shutdown(ctx)
	}
}

func runAdmin(args []string) error {
	if len(args) == 0 {
		usage()
		return errors.New("subcommand admin wajib: create atau reset-password")
	}
	switch args[0] {
	case "create":
		return runAdminCreate(args[1:])
	case "reset-password":
		return runAdminResetPassword(args[1:])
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
	if _, err := store.New(database).CreateUser(ctx, *username, hash, "admin"); err != nil {
		if errors.Is(err, store.ErrConflict) {
			return fmt.Errorf("user %q sudah ada", *username)
		}
		return err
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
	if err := store.New(database).UpdatePassword(ctx, *username, hash); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return fmt.Errorf("user %q tidak ditemukan", *username)
		}
		return err
	}
	fmt.Printf("password %q direset\n", *username)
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

package config

import (
	"os"
	"path/filepath"
	"testing"
)

var envKeys = []string{"DOMAIN", "PANEL_HOST", "HTTP_ADDR", "SFTP_ADDR", "DATA_DIR", "HOSTING_ROOT", "WHATSAPP_NUMBER", "DEV_MODE", "PORT_RANGE", "RESERVED_SUBDOMAINS", "DB_KEY_PATH", "SSO_KEY_PATH", "PHPMYADMIN_ROOT", "PHPMYADMIN_SOCKET"}

func clearEnv(t *testing.T) {
	t.Helper()
	for _, key := range envKeys {
		t.Setenv(key, "")
	}
}

func TestDefaultValid(t *testing.T) {
	cfg := Default()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("default config tidak valid: %v", err)
	}
}

func TestLoadFileAndEnvOverride(t *testing.T) {
	clearEnv(t)
	dir := t.TempDir()
	dataDir := filepath.Join(dir, "data")
	hostRoot := filepath.Join(dir, "hosting")
	cfgPath := filepath.Join(dir, "config.env")
	content := "# komentar\n" +
		"DOMAIN=example.test\n" +
		"PANEL_HOST=panel.example.test\n" +
		"HTTP_ADDR=127.0.0.1:9090\n" +
		"SFTP_ADDR=0.0.0.0:2223\n" +
		"DATA_DIR=" + dataDir + "\n" +
		"HOSTING_ROOT=" + hostRoot + "\n" +
		"WHATSAPP_NUMBER=+62 812-3456-7890\n" +
		"PORT_RANGE=31000-32000\n"
	if err := os.WriteFile(cfgPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HTTP_ADDR", "127.0.0.1:9999")

	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load gagal: %v", err)
	}
	if cfg.Domain != "example.test" || cfg.PanelHost != "panel.example.test" {
		t.Fatalf("domain/panel host salah: %+v", cfg)
	}
	if cfg.HTTPAddr != "127.0.0.1:9999" {
		t.Fatalf("env override tidak dipakai: %q", cfg.HTTPAddr)
	}
	if cfg.SFTPAddr != "0.0.0.0:2223" || cfg.DataDir != dataDir || cfg.HostingRoot != hostRoot {
		t.Fatalf("nilai file salah: %+v", cfg)
	}
	if cfg.PortMin != 31000 || cfg.PortMax != 32000 {
		t.Fatalf("port range salah: %d-%d", cfg.PortMin, cfg.PortMax)
	}
	if cfg.WhatsAppNumber != "6281234567890" {
		t.Fatalf("nomor WA tidak dinormalisasi: %q", cfg.WhatsAppNumber)
	}
}

func TestReservedSubdomainsFromFileAndEnv(t *testing.T) {
	clearEnv(t)
	cfgPath := filepath.Join(t.TempDir(), "config.env")
	if err := os.WriteFile(cfgPath, []byte("RESERVED_SUBDOMAINS=Blog, Custom ,foo-bar\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load gagal: %v", err)
	}
	if !cfg.ReservedSubdomains["blog"] || !cfg.ReservedSubdomains["custom"] || !cfg.ReservedSubdomains["foo-bar"] {
		t.Fatalf("reserved dari file tidak terbaca: %+v", cfg.ReservedSubdomains)
	}
	t.Setenv("RESERVED_SUBDOMAINS", "envlabel, blog")
	cfg, err = Load(cfgPath)
	if err != nil {
		t.Fatalf("Load env gagal: %v", err)
	}
	if !cfg.ReservedSubdomains["envlabel"] || cfg.ReservedSubdomains["custom"] {
		t.Fatalf("env override reserved salah: %+v", cfg.ReservedSubdomains)
	}
}

func TestDevModeEnv(t *testing.T) {
	clearEnv(t)
	cfgPath := filepath.Join(t.TempDir(), "config.env")
	if err := os.WriteFile(cfgPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DEV_MODE", "true")
	cfg, err := Load(cfgPath)
	if err != nil {
		t.Fatalf("Load gagal: %v", err)
	}
	if !cfg.DevMode {
		t.Fatal("DEV_MODE=true tidak terbaca")
	}
	t.Setenv("DEV_MODE", "ngawur")
	if _, err := Load(cfgPath); err == nil {
		t.Fatal("DEV_MODE invalid harus error")
	}
}

func TestInvalidWhatsAppNumber(t *testing.T) {
	clearEnv(t)
	cfgPath := filepath.Join(t.TempDir(), "config.env")
	if err := os.WriteFile(cfgPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WHATSAPP_NUMBER", "abc")
	if _, err := Load(cfgPath); err == nil {
		t.Fatal("nomor WA invalid harus error")
	}
}

func TestLoadMissingExplicitFile(t *testing.T) {
	clearEnv(t)
	if _, err := Load(filepath.Join(t.TempDir(), "tidak-ada.env")); err == nil {
		t.Fatal("file config eksplisit yang hilang harus error")
	}
}

func TestInvalidPortRange(t *testing.T) {
	clearEnv(t)
	cfgPath := filepath.Join(t.TempDir(), "config.env")
	if err := os.WriteFile(cfgPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PORT_RANGE", "40000-30000")
	if _, err := Load(cfgPath); err == nil {
		t.Fatal("port range terbalik harus error")
	}
}

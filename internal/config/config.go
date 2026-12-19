package config

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const DefaultPath = "/etc/hosting-panel/config.env"

// Config berisi konfigurasi runtime Chunk Panel.
type Config struct {
	Domain             string
	PanelHost          string
	HTTPAddr           string
	SFTPAddr           string
	DataDir            string
	HostingRoot        string
	WhatsAppNumber     string
	DevMode            bool
	PortMin            int
	PortMax            int
	ReservedSubdomains map[string]bool
	DBKeyPath          string
	SSOKeyPath         string
	PHPMYAdminRoot     string
	PHPMYAdminSocket   string
}

func Default() Config {
	return Config{
		Domain:           "chunk.my.id",
		PanelHost:        "panel.chunk.my.id",
		HTTPAddr:         "127.0.0.1:8080",
		SFTPAddr:         "0.0.0.0:2222",
		DataDir:          "/var/lib/hosting-panel",
		HostingRoot:      "/home/hosting",
		WhatsAppNumber:   "6281234567890",
		PortMin:          30000,
		PortMax:          39999,
		DBKeyPath:        "/etc/hosting-panel/db.key",
		SSOKeyPath:       "/etc/hosting-panel/sso.key",
		PHPMYAdminRoot:   "/usr/share/phpmyadmin",
		PHPMYAdminSocket: "/run/hosting-phpmyadmin/phpmyadmin.sock",
	}
}

// Load membaca file config jika ada, lalu override dengan environment variable.
// Jika path kosong, file default /etc/hosting-panel/config.env dipakai bila ada.
func Load(path string) (Config, error) {
	cfg := Default()
	values := map[string]string{}

	if path == "" {
		if _, err := os.Stat(DefaultPath); err == nil {
			path = DefaultPath
		} else if !errors.Is(err, os.ErrNotExist) {
			return cfg, fmt.Errorf("cek config default: %w", err)
		}
	}

	if path != "" {
		fileValues, err := parseFile(path)
		if err != nil {
			return cfg, err
		}
		for k, v := range fileValues {
			values[k] = v
		}
	}

	for _, key := range []string{"DOMAIN", "PANEL_HOST", "HTTP_ADDR", "SFTP_ADDR", "DATA_DIR", "HOSTING_ROOT", "WHATSAPP_NUMBER", "DEV_MODE", "PORT_RANGE", "RESERVED_SUBDOMAINS", "DB_KEY_PATH", "SSO_KEY_PATH", "PHPMYADMIN_ROOT", "PHPMYADMIN_SOCKET"} {
		if v, ok := os.LookupEnv(key); ok && v != "" {
			values[key] = v
		}
	}

	if v, ok := values["DOMAIN"]; ok {
		cfg.Domain = strings.ToLower(strings.TrimSpace(v))
	}
	if v, ok := values["PANEL_HOST"]; ok {
		cfg.PanelHost = strings.ToLower(strings.TrimSpace(v))
	}
	if v, ok := values["HTTP_ADDR"]; ok {
		cfg.HTTPAddr = strings.TrimSpace(v)
	}
	if v, ok := values["SFTP_ADDR"]; ok {
		cfg.SFTPAddr = strings.TrimSpace(v)
	}
	if v, ok := values["DATA_DIR"]; ok {
		cfg.DataDir = strings.TrimSpace(v)
	}
	if v, ok := values["HOSTING_ROOT"]; ok {
		cfg.HostingRoot = strings.TrimSpace(v)
	}
	if v, ok := values["WHATSAPP_NUMBER"]; ok {
		cfg.WhatsAppNumber = normalizePhone(v)
	}
	if v, ok := values["DEV_MODE"]; ok {
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "1", "true", "yes", "on":
			cfg.DevMode = true
		case "", "0", "false", "no", "off":
			cfg.DevMode = false
		default:
			return cfg, errors.New("DEV_MODE harus true atau false")
		}
	}
	if v, ok := values["PORT_RANGE"]; ok {
		min, max, err := parsePortRange(v)
		if err != nil {
			return cfg, err
		}
		cfg.PortMin, cfg.PortMax = min, max
	}
	if v, ok := values["RESERVED_SUBDOMAINS"]; ok {
		cfg.ReservedSubdomains = parseReservedSubdomains(v)
	}
	if v, ok := values["DB_KEY_PATH"]; ok {
		cfg.DBKeyPath = strings.TrimSpace(v)
	}
	if v, ok := values["SSO_KEY_PATH"]; ok {
		cfg.SSOKeyPath = strings.TrimSpace(v)
	}
	if v, ok := values["PHPMYADMIN_ROOT"]; ok {
		cfg.PHPMYAdminRoot = strings.TrimSpace(v)
	}
	if v, ok := values["PHPMYADMIN_SOCKET"]; ok {
		cfg.PHPMYAdminSocket = strings.TrimSpace(v)
	}

	if cfg.DataDir != "" {
		abs, err := filepath.Abs(cfg.DataDir)
		if err != nil {
			return cfg, fmt.Errorf("DATA_DIR: %w", err)
		}
		cfg.DataDir = abs
	}
	if cfg.HostingRoot != "" {
		abs, err := filepath.Abs(cfg.HostingRoot)
		if err != nil {
			return cfg, fmt.Errorf("HOSTING_ROOT: %w", err)
		}
		cfg.HostingRoot = abs
	}

	if err := cfg.Validate(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func (c Config) Validate() error {
	if c.Domain == "" || strings.ContainsAny(c.Domain, " /:") {
		return errors.New("DOMAIN tidak valid")
	}
	if c.PanelHost == "" || strings.ContainsAny(c.PanelHost, " /:") {
		return errors.New("PANEL_HOST tidak valid")
	}
	if c.HTTPAddr == "" {
		return errors.New("HTTP_ADDR wajib diisi")
	}
	if c.SFTPAddr == "" {
		return errors.New("SFTP_ADDR wajib diisi")
	}
	if c.DataDir == "" {
		return errors.New("DATA_DIR wajib diisi")
	}
	if c.HostingRoot == "" {
		return errors.New("HOSTING_ROOT wajib diisi")
	}
	if len(c.WhatsAppNumber) < 8 || len(c.WhatsAppNumber) > 15 {
		return errors.New("WHATSAPP_NUMBER harus 8-15 digit")
	}
	for _, r := range c.WhatsAppNumber {
		if r < '0' || r > '9' {
			return errors.New("WHATSAPP_NUMBER hanya boleh berisi angka")
		}
	}
	if c.PortMin < 1024 || c.PortMax > 65535 || c.PortMin > c.PortMax {
		return fmt.Errorf("PORT_RANGE tidak valid: %d-%d", c.PortMin, c.PortMax)
	}
	if c.DBKeyPath == "" || c.SSOKeyPath == "" {
		return errors.New("DB_KEY_PATH dan SSO_KEY_PATH wajib diisi")
	}
	if c.PHPMYAdminRoot == "" || c.PHPMYAdminSocket == "" {
		return errors.New("PHPMYADMIN_ROOT dan PHPMYADMIN_SOCKET wajib diisi")
	}
	return nil
}

// EnsureDirs membuat direktori data dan root hosting user.
func (c Config) EnsureDirs() error {
	if err := os.MkdirAll(c.DataDir, 0o700); err != nil {
		return fmt.Errorf("buat DATA_DIR: %w", err)
	}
	if err := os.MkdirAll(c.HostingRoot, 0o755); err != nil {
		return fmt.Errorf("buat HOSTING_ROOT: %w", err)
	}
	return nil
}

func (c Config) DBPath() string {
	return filepath.Join(c.DataDir, "panel.db")
}

func parseFile(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("buka config %s: %w", path, err)
	}
	defer f.Close()

	values := map[string]string{}
	scanner := bufio.NewScanner(f)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			return nil, fmt.Errorf("%s:%d: format harus KEY=VALUE", path, lineNo)
		}
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)
		if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
			val = val[1 : len(val)-1]
		}
		if key == "" {
			return nil, fmt.Errorf("%s:%d: key kosong", path, lineNo)
		}
		values[key] = val
	}
	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("baca config %s: %w", path, err)
	}
	return values, nil
}

func parseReservedSubdomains(s string) map[string]bool {
	out := map[string]bool{}
	for _, part := range strings.Split(s, ",") {
		label := strings.ToLower(strings.TrimSpace(part))
		if label != "" {
			out[label] = true
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func normalizePhone(s string) string {
	var b strings.Builder
	for _, r := range s {
		if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func parsePortRange(s string) (int, int, error) {
	left, right, ok := strings.Cut(strings.TrimSpace(s), "-")
	if !ok {
		return 0, 0, fmt.Errorf("PORT_RANGE harus format min-max: %q", s)
	}
	min, err := strconv.Atoi(strings.TrimSpace(left))
	if err != nil {
		return 0, 0, fmt.Errorf("PORT_RANGE min tidak valid: %q", s)
	}
	max, err := strconv.Atoi(strings.TrimSpace(right))
	if err != nil {
		return 0, 0, fmt.Errorf("PORT_RANGE max tidak valid: %q", s)
	}
	return min, max, nil
}

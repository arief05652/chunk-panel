package maintenance

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

const (
	defaultBin                = "/usr/local/bin/chunk-panel"
	defaultConfigDir          = "/etc/hosting-panel"
	defaultConfigFile         = "/etc/hosting-panel/config.env"
	defaultService            = "hosting-panel.service"
	defaultUnitFile           = "/etc/systemd/system/hosting-panel.service"
	defaultLockFile           = "/run/lock/chunk-panel-update.lock"
	defaultLegacyUpdateBin    = "/usr/local/bin/chunk-panel-update"
	defaultLegacyUninstallBin = "/usr/local/bin/chunk-panel-uninstall"
	defaultDataDir            = "/var/lib/hosting-panel"
	defaultHostingRoot        = "/home/hosting"
	defaultRepo               = "arief05652/chunk-panel"
	defaultGitHubBaseURL      = "https://github.com"
)

// Env menampung path dan dependency host agar update/uninstall bisa dites.
type Env struct {
	Bin                  string
	ConfigDir            string
	ConfigFile           string
	Service              string
	UnitFile             string
	LockFile             string
	LegacyUpdateBin      string
	LegacyUninstallBin   string
	DefaultDataDir       string
	DefaultHostingRoot   string
	Repo                 string
	GitHubBaseURL        string
	Arch                 string
	UnitDir              string
	CloudflaredDir       string
	CloudflaredTokenFile string
	PHPMAConf            string
	PHPMASignon          string

	EUID        func() int
	Run         func(ctx context.Context, name string, args ...string) (string, error)
	HTTPClient  *http.Client
	Sleep       func(time.Duration)
	HealthCheck func(port string) bool
	PortInUse   func(port string) bool
}

func NewEnv() *Env {
	repo := strings.TrimSpace(os.Getenv("CHUNK_PANEL_REPO"))
	if repo == "" {
		repo = defaultRepo
	}
	return &Env{
		Bin:                  defaultBin,
		ConfigDir:            defaultConfigDir,
		ConfigFile:           defaultConfigFile,
		Service:              defaultService,
		UnitFile:             defaultUnitFile,
		LockFile:             defaultLockFile,
		LegacyUpdateBin:      defaultLegacyUpdateBin,
		LegacyUninstallBin:   defaultLegacyUninstallBin,
		DefaultDataDir:       defaultDataDir,
		DefaultHostingRoot:   defaultHostingRoot,
		Repo:                 repo,
		GitHubBaseURL:        defaultGitHubBaseURL,
		Arch:                 runtime.GOARCH,
		UnitDir:              "/etc/systemd/system",
		CloudflaredDir:       "/etc/cloudflared",
		CloudflaredTokenFile: "/etc/cloudflared/tunnel.env",
		PHPMAConf:            "/etc/phpmyadmin/conf.d/zz-chunk-panel.php",
		PHPMASignon:          "/usr/share/phpmyadmin/chunk-signon.php",
		EUID:                 os.Geteuid,
		Run:                  execRun,
		HTTPClient:           &http.Client{Timeout: 60 * time.Second},
		Sleep:                time.Sleep,
		HealthCheck:          defaultHealthCheck,
		PortInUse:            defaultPortInUse,
	}
}

func execRun(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		if text != "" {
			return text, fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, text)
		}
		return "", fmt.Errorf("%s %s: %w", name, strings.Join(args, " "), err)
	}
	return text, nil
}

func defaultHealthCheck(port string) bool {
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get("http://127.0.0.1:" + port + "/healthz")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	return resp.StatusCode == http.StatusOK
}

func defaultPortInUse(port string) bool {
	conn, err := net.DialTimeout("tcp", "127.0.0.1:"+port, 400*time.Millisecond)
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func readEnvFile(path string) (map[string]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	values := map[string]string{}
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		val = strings.TrimSpace(val)
		if len(val) >= 2 && ((val[0] == '"' && val[len(val)-1] == '"') || (val[0] == '\'' && val[len(val)-1] == '\'')) {
			val = val[1 : len(val)-1]
		}
		if key != "" {
			values[key] = val
		}
	}
	return values, scanner.Err()
}

func portFromAddr(addr, fallback string) (string, error) {
	if strings.TrimSpace(addr) == "" {
		addr = fallback
	}
	_, port, err := net.SplitHostPort(addr)
	if err != nil || port == "" {
		// Alamat tanpa host seperti ":8080" atau "0.0.0.0:2222" tetap didukung.
		if i := strings.LastIndex(addr, ":"); i >= 0 && i+1 < len(addr) {
			port = addr[i+1:]
		}
	}
	if port == "" {
		return "", fmt.Errorf("alamat tidak valid: %q", addr)
	}
	for _, r := range port {
		if r < '0' || r > '9' {
			return "", fmt.Errorf("port tidak valid: %q", port)
		}
	}
	return port, nil
}

func normalizeDir(p string) string {
	for len(p) > 1 && strings.HasSuffix(p, "/") {
		p = strings.TrimSuffix(p, "/")
	}
	return p
}

func isSafeDir(p string) bool {
	p = normalizeDir(p)
	if p == "" || !strings.HasPrefix(p, "/") || strings.Contains(p, "/../") || strings.HasSuffix(p, "/..") || strings.Contains(p, "/./") || strings.HasSuffix(p, "/.") {
		return false
	}
	switch p {
	case "/", "/home", "/etc", "/usr", "/usr/local", "/var", "/var/lib", "/bin", "/sbin", "/lib", "/lib64", "/opt", "/root", "/tmp", "/boot", "/dev", "/proc", "/sys":
		return false
	}
	return true
}

func isTerminalReader(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func removeIfExists(path string) error {
	err := os.Remove(path)
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func filepathAbs(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		return abs
	}
	return path
}

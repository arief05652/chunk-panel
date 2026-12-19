package maintenance

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

var versionRe = regexp.MustCompile(`^v[0-9][A-Za-z0-9._-]*$`)

type updateConfig struct {
	check, yes, force, dryRun bool
	version, config           string
	help                      bool
}

func Update(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	return NewEnv().Update(args, stdin, stdout, stderr)
}

func (e *Env) Update(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	opts, err := parseUpdateFlags(args, stderr)
	if err != nil {
		return err
	}
	if opts.help {
		printUpdateUsage(stdout)
		return nil
	}
	if opts.config != "" {
		e.ConfigFile = opts.config
		e.ConfigDir = filepath.Dir(opts.config)
	}
	if !opts.check && !opts.dryRun && e.EUID() != 0 {
		return errors.New("update harus dijalankan sebagai root (sudo)")
	}
	if opts.version == "" {
		opts.version = strings.TrimSpace(os.Getenv("CHUNK_PANEL_VERSION"))
	}
	if opts.version != "" && !versionRe.MatchString(opts.version) {
		return fmt.Errorf("tag versi tidak valid: %s", opts.version)
	}

	info, err := os.Stat(e.Bin)
	if err != nil || info.IsDir() || info.Mode()&0o111 == 0 {
		return fmt.Errorf("Chunk Panel belum terpasang (binary %s tidak ditemukan). Gunakan install.sh terlebih dahulu", e.Bin)
	}
	if !fileExists(e.ConfigFile) {
		return fmt.Errorf("Chunk Panel belum terpasang (config %s tidak ditemukan). Gunakan install.sh terlebih dahulu", e.ConfigFile)
	}
	cfg, err := readEnvFile(e.ConfigFile)
	if err != nil {
		return fmt.Errorf("baca config: %w", err)
	}
	httpPort, err := portFromAddr(cfg["HTTP_ADDR"], "127.0.0.1:8080")
	if err != nil {
		return fmt.Errorf("HTTP_ADDR tidak valid: %w", err)
	}
	sftpPort, err := portFromAddr(cfg["SFTP_ADDR"], "0.0.0.0:2222")
	if err != nil {
		return fmt.Errorf("SFTP_ADDR tidak valid: %w", err)
	}

	ctx := context.Background()
	current, err := e.currentVersion(ctx)
	if err != nil {
		return err
	}
	if opts.check {
		logf(stdout, "Versi terpasang: %s", current)
	} else {
		logf(stdout, "Cek release terbaru...")
	}
	target, err := e.resolveTargetVersion(ctx, opts.version)
	if err != nil {
		return err
	}
	if opts.check {
		logf(stdout, "Versi terbaru  : %s", target)
		if current == target {
			logf(stdout, "Panel sudah versi terbaru.")
		} else {
			logf(stdout, "Update tersedia. Jalankan: sudo chunk-panel update --yes")
		}
		return nil
	}
	if current == target && !opts.force {
		logf(stdout, "Panel sudah versi terbaru (%s); tidak ada yang diubah.", current)
		return nil
	}

	if opts.dryRun {
		logf(stdout, "Dry-run: %s -> %s", current, target)
		fmt.Fprintf(stdout, "  - download chunk-panel-linux-%s + checksums.txt dari release %s\n", e.Arch, target)
		fmt.Fprintf(stdout, "  - verifikasi SHA-256, lalu ganti %s secara atomik\n", e.Bin)
		fmt.Fprintf(stdout, "  - hapus helper lama %s dan %s bila ada\n", e.LegacyUpdateBin, e.LegacyUninstallBin)
		fmt.Fprintf(stdout, "  - tulis ulang %s dan restart %s\n", e.UnitFile, e.Service)
		fmt.Fprintf(stdout, "  - cek http://127.0.0.1:%s/healthz dan listener HTTP :%s / SFTP :%s\n", httpPort, httpPort, sftpPort)
		fmt.Fprintln(stdout, "  - config, database, data, home hosting, OS user, dan slice TIDAK diubah")
		return nil
	}
	if !opts.yes {
		if !confirm(stdin, stdout, fmt.Sprintf("Update Chunk Panel %s -> %s? Data, config, home hosting, dan OS user tetap disimpan. [y/N] ", current, target)) {
			return errors.New("dibatalkan")
		}
	}

	unlock, err := acquireLock(e.LockFile)
	if err != nil {
		return err
	}
	defer unlock()

	tmpDir, err := os.MkdirTemp("", "chunk-panel-update.*")
	if err != nil {
		return fmt.Errorf("buat direktori sementara: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	asset := "chunk-panel-linux-" + e.Arch
	baseURL := strings.TrimRight(e.GitHubBaseURL, "/") + "/" + e.Repo + "/releases/download/" + target
	assetPath := filepath.Join(tmpDir, asset)
	checksumsPath := filepath.Join(tmpDir, "checksums.txt")
	logf(stdout, "Mengunduh %s %s...", asset, target)
	if err := e.downloadFile(ctx, baseURL+"/"+asset, assetPath); err != nil {
		return fmt.Errorf("gagal mengunduh %s: %w", asset, err)
	}
	if err := e.downloadFile(ctx, baseURL+"/checksums.txt", checksumsPath); err != nil {
		return fmt.Errorf("gagal mengunduh checksums.txt: %w", err)
	}
	if err := verifyChecksum(checksumsPath, assetPath, asset); err != nil {
		return err
	}
	logf(stdout, "Checksum %s cocok.", asset)

	if err := os.Chmod(assetPath, 0o755); err != nil {
		return fmt.Errorf("chmod binary baru: %w", err)
	}
	versionOutput, err := e.Run(ctx, assetPath, "version")
	if err != nil {
		return fmt.Errorf("binary release tidak bisa dijalankan: %w", err)
	}
	if !strings.Contains(versionOutput, target) {
		return fmt.Errorf("versi binary tidak cocok: %s (mau %s)", strings.TrimSpace(versionOutput), target)
	}
	logf(stdout, "Binary release: %s", strings.TrimSpace(versionOutput))

	if _, err := e.Run(ctx, "systemctl", "is-active", "--quiet", e.Service); err == nil {
		logf(stdout, "Menghentikan %s...", e.Service)
		if _, err := e.Run(ctx, "systemctl", "stop", e.Service); err != nil {
			return fmt.Errorf("gagal menghentikan %s: %w", e.Service, err)
		}
	}

	if err := installFileAtomic(assetPath, e.Bin, 0o755); err != nil {
		return fmt.Errorf("pasang binary baru: %w", err)
	}
	logf(stdout, "Binary diganti: %s", e.Bin)
	e.removeLegacyHelpers(stdout)

	if err := e.writeUnit(); err != nil {
		return err
	}
	if _, err := e.Run(ctx, "systemctl", "daemon-reload"); err != nil {
		return fmt.Errorf("systemctl daemon-reload: %w", err)
	}
	if _, err := e.Run(ctx, "systemctl", "enable", e.Service); err != nil {
		return fmt.Errorf("systemctl enable %s: %w", e.Service, err)
	}
	if _, err := e.Run(ctx, "systemctl", "restart", e.Service); err != nil {
		_, _ = e.Run(ctx, "systemctl", "status", "--no-pager", e.Service)
		return fmt.Errorf("gagal restart %s: %w", e.Service, err)
	}
	if !e.waitHealth(httpPort) {
		_, _ = e.Run(ctx, "systemctl", "status", "--no-pager", e.Service)
		return fmt.Errorf("health check gagal: http://127.0.0.1:%s/healthz", httpPort)
	}
	if !e.waitPorts(httpPort, sftpPort) {
		_, _ = e.Run(ctx, "systemctl", "status", "--no-pager", e.Service)
		return fmt.Errorf("listener tidak lengkap (HTTP %s, SFTP %s)", httpPort, sftpPort)
	}

	fmt.Fprintln(stdout)
	logf(stdout, "Update selesai: %s -> %s", current, target)
	fmt.Fprintf(stdout, "  Service : %s (aktif)\n", e.Service)
	fmt.Fprintf(stdout, "  Panel   : http://127.0.0.1:%s\n", httpPort)
	fmt.Fprintf(stdout, "  SFTP    : port %s\n", sftpPort)
	fmt.Fprintln(stdout, "  Data, config, home hosting, dan OS user tetap disimpan.")
	return nil
}

func parseUpdateFlags(args []string, stderr io.Writer) (updateConfig, error) {
	var opts updateConfig
	fs := flag.NewFlagSet("chunk-panel update", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.BoolVar(&opts.check, "check", false, "cek versi tanpa mengubah sistem")
	fs.BoolVar(&opts.yes, "yes", false, "lewati konfirmasi")
	fs.BoolVar(&opts.yes, "y", false, "lewati konfirmasi")
	fs.BoolVar(&opts.force, "force", false, "update walau versi sama")
	fs.BoolVar(&opts.dryRun, "dry-run", false, "tampilkan rencana update")
	fs.BoolVar(&opts.help, "help", false, "tampilkan bantuan")
	fs.BoolVar(&opts.help, "h", false, "tampilkan bantuan")
	fs.StringVar(&opts.version, "version", "", "tag release target")
	fs.StringVar(&opts.config, "config", "", "path config panel")
	if err := fs.Parse(args); err != nil {
		return opts, err
	}
	if fs.NArg() != 0 {
		return opts, fmt.Errorf("argumen tidak dikenal: %s", strings.Join(fs.Args(), " "))
	}
	return opts, nil
}

func printUpdateUsage(w io.Writer) {
	fmt.Fprint(w, `Pemakaian: sudo chunk-panel update [opsi]

Opsi:
  --check              Cek versi terpasang vs release terbaru, tanpa mengubah sistem
  --yes, -y            Lewati konfirmasi interaktif
  --version <tag>      Update ke tag tertentu (default: release terbaru GitHub)
  --force              Jalankan update walau versi sudah sama
  --dry-run            Tampilkan rencana update tanpa mengubah sistem
  --config <path>      File config panel (default: /etc/hosting-panel/config.env)
  -h, --help           Tampilkan bantuan ini

Environment:
  CHUNK_PANEL_VERSION  Tag release target (menimpa --version)
  CHUNK_PANEL_REPO     Repo GitHub (default: arief05652/chunk-panel)

Yang diupdate:
  - /usr/local/bin/chunk-panel
  - /etc/systemd/system/hosting-panel.service
  - service hosting-panel di-restart
  - helper lama chunk-panel-update/chunk-panel-uninstall dihapus bila ada

Yang TIDAK diubah:
  - /etc/hosting-panel/config.env
  - database, data panel, home hosting, OS user web_*, slice user
`)
}

func (e *Env) currentVersion(ctx context.Context) (string, error) {
	out, err := e.Run(ctx, e.Bin, "version")
	if err != nil {
		return "", fmt.Errorf("tidak bisa membaca versi panel di %s: %w", e.Bin, err)
	}
	fields := strings.Fields(out)
	if len(fields) < 2 || fields[1] == "" {
		return "", fmt.Errorf("output versi tidak valid: %q", strings.TrimSpace(out))
	}
	return fields[1], nil
}

func (e *Env) resolveTargetVersion(ctx context.Context, override string) (string, error) {
	target := strings.TrimSpace(override)
	if target == "" {
		url := strings.TrimRight(e.GitHubBaseURL, "/") + "/" + e.Repo + "/releases/latest"
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return "", err
		}
		resp, err := e.HTTPClient.Do(req)
		if err != nil {
			return "", fmt.Errorf("gagal cek release terbaru dari GitHub: %w", err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return "", fmt.Errorf("gagal cek release terbaru dari GitHub: HTTP %d", resp.StatusCode)
		}
		if resp.Request == nil || resp.Request.URL == nil {
			return "", errors.New("URL release terbaru tidak diketahui")
		}
		path := strings.TrimRight(resp.Request.URL.Path, "/")
		idx := strings.LastIndex(path, "/")
		if idx < 0 || idx+1 >= len(path) {
			return "", errors.New("tag release terbaru tidak valid")
		}
		target = path[idx+1:]
	}
	if !versionRe.MatchString(target) {
		return "", fmt.Errorf("tag versi tidak valid: %s", target)
	}
	return target, nil
}

func (e *Env) downloadFile(ctx context.Context, url, dest string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := e.HTTPClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	f, err := os.OpenFile(dest, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, resp.Body); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func verifyChecksum(checksumsPath, assetPath, asset string) error {
	f, err := os.Open(checksumsPath)
	if err != nil {
		return err
	}
	defer f.Close()
	want := ""
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		fields := strings.Fields(scanner.Text())
		if len(fields) < 2 {
			continue
		}
		name := strings.TrimPrefix(fields[1], "*")
		if name == asset {
			want = strings.ToLower(fields[0])
			break
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	if want == "" {
		return fmt.Errorf("checksum untuk %s tidak ditemukan", asset)
	}
	af, err := os.Open(assetPath)
	if err != nil {
		return err
	}
	defer af.Close()
	h := sha256.New()
	if _, err := io.Copy(h, af); err != nil {
		return err
	}
	got := hex.EncodeToString(h.Sum(nil))
	if got != want {
		return fmt.Errorf("verifikasi checksum %s gagal", asset)
	}
	return nil
}

func installFileAtomic(src, dest string, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dest + ".new"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Chmod(mode); err != nil {
		out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dest); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func (e *Env) removeLegacyHelpers(stdout io.Writer) {
	for _, p := range []string{e.LegacyUpdateBin, e.LegacyUninstallBin} {
		if p == "" || p == e.Bin {
			continue
		}
		if !fileExists(p) {
			continue
		}
		if err := os.Remove(p); err == nil {
			logf(stdout, "Helper lama dihapus: %s", p)
		}
	}
}

func (e *Env) writeUnit() error {
	content := fmt.Sprintf(`[Unit]
Description=Chunk Panel
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=%s serve --config %s
Restart=on-failure
RestartSec=3
LimitNOFILE=65536
User=root
NoNewPrivileges=true
ProtectControlGroups=true
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectKernelLogs=true
RestrictRealtime=true
LockPersonality=true
UMask=0027

[Install]
WantedBy=multi-user.target
`, e.Bin, e.ConfigFile)
	if err := os.MkdirAll(filepath.Dir(e.UnitFile), 0o755); err != nil {
		return fmt.Errorf("buat direktori unit: %w", err)
	}
	tmp := e.UnitFile + ".new"
	if err := os.WriteFile(tmp, []byte(content), 0o644); err != nil {
		return fmt.Errorf("tulis unit sementara: %w", err)
	}
	if err := os.Chmod(tmp, 0o644); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, e.UnitFile); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("pasang unit %s: %w", e.UnitFile, err)
	}
	return nil
}

func (e *Env) waitHealth(port string) bool {
	for i := 0; i < 30; i++ {
		if e.HealthCheck(port) {
			return true
		}
		e.Sleep(time.Second)
	}
	return false
}

func (e *Env) waitPorts(httpPort, sftpPort string) bool {
	for i := 0; i < 10; i++ {
		if e.PortInUse(httpPort) && e.PortInUse(sftpPort) {
			return true
		}
		e.Sleep(500 * time.Millisecond)
	}
	return false
}

func acquireLock(path string) (func(), error) {
	if path == "" {
		return func() {}, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, fmt.Errorf("buat direktori lock: %w", err)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("buka lock update: %w", err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, errors.New("update lain sedang berjalan")
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, nil
}

func confirm(stdin io.Reader, stdout io.Writer, prompt string) bool {
	fmt.Fprint(stdout, prompt)
	reader := bufio.NewReader(stdin)
	line, err := reader.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false
	}
	answer := strings.TrimSpace(line)
	return answer == "y" || answer == "Y"
}

func logf(w io.Writer, format string, args ...any) {
	fmt.Fprintf(w, "[chunk-panel] "+format+"\n", args...)
}

func warnf(w io.Writer, format string, args ...any) {
	fmt.Fprintf(w, "[chunk-panel] PERINGATAN: "+format+"\n", args...)
}

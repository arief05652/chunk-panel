package maintenance

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	osUserRe      = regexp.MustCompile(`^web_[a-z][a-z0-9]{2,15}$`)
	panelDBRe     = regexp.MustCompile(`^cp_[a-z][a-z0-9]{2,15}_`)
	panelDBUserRe = regexp.MustCompile(`^cp_[a-z][a-z0-9]{2,15}$`)
)

type uninstallOptions struct {
	purge, yes, dryRun, help bool
	config                   string
}

type uninstaller struct {
	e         *Env
	stdout    io.Writer
	stderr    io.Writer
	dryRun    bool
	unitDir   string
	configDir string
	config    string
	dataDir   string
	hostRoot  string
}

func Uninstall(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	return NewEnv().Uninstall(args, stdin, stdout, stderr)
}

func (e *Env) Uninstall(args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	opts, err := parseUninstallFlags(args, stderr)
	if err != nil {
		return err
	}
	if opts.help {
		printUninstallUsage(stdout)
		return nil
	}
	if opts.config != "" {
		e.ConfigFile = opts.config
		e.ConfigDir = filepath.Dir(opts.config)
	}
	if e.EUID() != 0 && !opts.dryRun {
		return errors.New("uninstaller harus dijalankan sebagai root (sudo)")
	}
	cfg, err := readEnvFile(e.ConfigFile)
	if err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("baca config: %w", err)
	}
	dataDir := normalizeDir(cfg["DATA_DIR"])
	if dataDir == "" {
		dataDir = normalizeDir(e.DefaultDataDir)
	}
	hostRoot := normalizeDir(cfg["HOSTING_ROOT"])
	if hostRoot == "" {
		hostRoot = normalizeDir(e.DefaultHostingRoot)
	}
	if opts.purge {
		if !isSafeDir(dataDir) {
			return fmt.Errorf("DATA_DIR tidak aman untuk purge: %s", dataDir)
		}
		if !isSafeDir(hostRoot) {
			return fmt.Errorf("HOSTING_ROOT tidak aman untuk purge: %s", hostRoot)
		}
	}

	if opts.dryRun {
		logf(stdout, "Mode dry-run: tidak ada perubahan pada sistem.")
		if e.EUID() != 0 {
			warnf(stderr, "bukan root; hanya menampilkan rencana berdasarkan config yang bisa dibaca.")
		}
	}
	if !opts.yes && !opts.dryRun {
		if opts.purge {
			logf(stdout, "Mode --purge akan MENGHAPUS PERMANEN:")
			fmt.Fprintln(stdout, "  - service, unit, slice, service/config PHP-FPM, service/config phpMyAdmin, service/config app, binary, config panel")
			fmt.Fprintln(stdout, "  - semua database MariaDB panel (cp_*) dan akun cp_*@localhost")
			fmt.Fprintf(stdout, "  - database/data: %s\n", dataDir)
			fmt.Fprintf(stdout, "  - home hosting: %s\n", hostRoot)
			fmt.Fprintf(stdout, "  - OS user web_* yang home-nya berada di %s\n", hostRoot)
			if !confirmExact(stdin, stdout, "Ketik PURGE untuk lanjut: ", "PURGE") {
				return errors.New("dibatalkan")
			}
		} else {
			logf(stdout, "Akan menghapus service, unit, slice, service/config PHP-FPM, service/config phpMyAdmin, service/config app, database MariaDB panel (cp_* dan akun cp_*), binary, dan config Chunk Panel.")
			fmt.Fprintf(stdout, "  Data %s, home %s, OS user web_*, dan key db.key/sso.key akan DIPERTAHANKAN.\n", dataDir, hostRoot)
			if !confirm(stdin, stdout, "Lanjut uninstall? [y/N] ") {
				return errors.New("dibatalkan")
			}
		}
	}

	unitDir := e.UnitDir
	if unitDir == "" {
		unitDir = filepath.Dir(e.UnitFile)
	}
	u := &uninstaller{
		e:         e,
		stdout:    stdout,
		stderr:    stderr,
		dryRun:    opts.dryRun,
		unitDir:   unitDir,
		configDir: e.ConfigDir,
		config:    e.ConfigFile,
		dataDir:   dataDir,
		hostRoot:  hostRoot,
	}
	u.run(opts.purge)
	if opts.dryRun {
		logf(stdout, "Dry-run selesai. Tidak ada perubahan pada sistem.")
		return nil
	}
	u.printSummary(opts.purge)
	return nil
}

func parseUninstallFlags(args []string, stderr io.Writer) (uninstallOptions, error) {
	var opts uninstallOptions
	fs := flag.NewFlagSet("chunk-panel uninstall", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.BoolVar(&opts.purge, "purge", false, "hapus data panel, home hosting, dan OS user web_*")
	fs.BoolVar(&opts.yes, "yes", false, "lewati konfirmasi")
	fs.BoolVar(&opts.yes, "y", false, "lewati konfirmasi")
	fs.BoolVar(&opts.dryRun, "dry-run", false, "tampilkan rencana tanpa mengubah sistem")
	fs.BoolVar(&opts.help, "help", false, "tampilkan bantuan")
	fs.BoolVar(&opts.help, "h", false, "tampilkan bantuan")
	fs.StringVar(&opts.config, "config", "", "file config panel")
	if err := fs.Parse(args); err != nil {
		return opts, err
	}
	if fs.NArg() != 0 {
		return opts, fmt.Errorf("argumen tidak dikenal: %s", strings.Join(fs.Args(), " "))
	}
	return opts, nil
}

func printUninstallUsage(w io.Writer) {
	fmt.Fprint(w, `Pemakaian: sudo chunk-panel uninstall [opsi]

Default:
  Hentikan dan hapus hosting-panel.service, unit, slice hosting-*.slice,
  service PHP-FPM hosting-php@*.service, unit hosting-php@.service, config
  PHP, service/unit/config phpMyAdmin, service app hosting-app-*.service,
  unit/config app, cloudflared yang dikelola panel, binary chunk-panel,
  helper lama, config.env, dan SEMUA database MariaDB panel (cp_*)
  beserta akun cp_*@localhost. File hosting, OS user web_*, data panel,
  dan key db.key/sso.key TETAP disimpan.

Opsi:
  --purge       Hapus juga data panel, home hosting, dan OS user web_* yang dibuat panel
  --yes, -y     Lewati konfirmasi interaktif
  --dry-run     Tampilkan rencana aksi tanpa mengubah sistem
  --config <path> File config panel (default: /etc/hosting-panel/config.env)
  -h, --help    Tampilkan bantuan ini
`)
}

func confirmExact(stdin io.Reader, stdout io.Writer, prompt, want string) bool {
	fmt.Fprint(stdout, prompt)
	reader := bufio.NewReader(stdin)
	line, err := reader.ReadString('\n')
	if err != nil && !errors.Is(err, io.EOF) {
		return false
	}
	return strings.TrimSpace(line) == want
}

func (u *uninstaller) log(format string, args ...any) {
	logf(u.stdout, format, args...)
}

func (u *uninstaller) warn(format string, args ...any) {
	warnf(u.stderr, format, args...)
}

func (u *uninstaller) do(name string, args ...string) (string, error) {
	if u.dryRun {
		fmt.Fprintf(u.stdout, "  [dry-run] %s %s\n", name, strings.Join(args, " "))
		return "", nil
	}
	return u.e.Run(context.Background(), name, args...)
}

func (u *uninstaller) removeFile(path string) {
	if path == "" {
		return
	}
	if u.dryRun {
		fmt.Fprintf(u.stdout, "  [dry-run] rm -f %s\n", path)
		return
	}
	if err := removeIfExists(path); err != nil {
		u.warn("gagal hapus %s: %v", path, err)
	}
}

func (u *uninstaller) removeAll(path string) {
	if path == "" {
		return
	}
	if u.dryRun {
		fmt.Fprintf(u.stdout, "  [dry-run] rm -rf %s\n", path)
		return
	}
	if err := os.RemoveAll(path); err != nil {
		u.warn("gagal hapus %s: %v", path, err)
	}
}

func (u *uninstaller) rmdirIfEmpty(path string) {
	if path == "" {
		return
	}
	if u.dryRun {
		fmt.Fprintf(u.stdout, "  [dry-run] rmdir %s (jika kosong)\n", path)
		return
	}
	_ = os.Remove(path)
}

func (u *uninstaller) isActiveOrEnabled(service string) bool {
	if _, err := u.e.Run(context.Background(), "systemctl", "is-active", "--quiet", service); err == nil {
		return true
	}
	if _, err := u.e.Run(context.Background(), "systemctl", "is-enabled", "--quiet", service); err == nil {
		return true
	}
	return false
}

func (u *uninstaller) disableService(service string) {
	if !u.isActiveOrEnabled(service) {
		u.log("Service %s tidak aktif/terdaftar; dilewati.", service)
		return
	}
	u.log("Menghentikan %s...", service)
	if _, err := u.do("systemctl", "disable", "--now", service); err != nil {
		u.warn("gagal stop/disable %s: %v", service, err)
	}
}

func (u *uninstaller) listUnits(pattern string) []string {
	out, err := u.e.Run(context.Background(), "systemctl", "list-units", "--type=service", "--all", "--plain", "--no-legend", pattern)
	if err != nil || strings.TrimSpace(out) == "" {
		return nil
	}
	var units []string
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) > 0 {
			units = append(units, fields[0])
		}
	}
	return units
}

func (u *uninstaller) run(purge bool) {
	u.log("Menghentikan dan menonaktifkan %s...", u.e.Service)
	u.disableService(u.e.Service)

	stateFile := filepath.Join(u.configDir, "cloudflare.env")
	if fileExists(stateFile) {
		u.log("Menghentikan service cloudflared yang dikelola panel...")
		u.disableService("cloudflared.service")
		u.removeFile(filepath.Join(u.unitDir, "cloudflared.service"))
		u.removeFile(u.e.CloudflaredTokenFile)
		u.removeFile(stateFile)
		if dir := u.e.CloudflaredDir; dir != "" && fileExists(dir) {
			u.rmdirIfEmpty(dir)
		}
	}

	u.log("Menghentikan service PHP-FPM hosting-php@*.service...")
	phpUnits := u.listUnits("hosting-php@*.service")
	if len(phpUnits) == 0 {
		u.log("Tidak ada service PHP-FPM aktif/terdaftar.")
	} else {
		for _, unit := range phpUnits {
			u.log("stop/disable: %s", unit)
			if _, err := u.do("systemctl", "disable", "--now", unit); err != nil {
				u.warn("gagal stop/disable %s: %v", unit, err)
			}
		}
	}

	u.log("Menghentikan service phpMyAdmin hosting-phpmyadmin.service...")
	u.disableService("hosting-phpmyadmin.service")

	u.log("Menghentikan service aplikasi hosting-app-*.service...")
	appUnits := u.listUnits("hosting-app-*.service")
	if len(appUnits) == 0 {
		u.log("Tidak ada service aplikasi aktif/terdaftar.")
	} else {
		for _, unit := range appUnits {
			u.log("stop/disable: %s", unit)
			if _, err := u.do("systemctl", "disable", "--now", unit); err != nil {
				u.warn("gagal stop/disable %s: %v", unit, err)
			}
		}
	}

	u.dropPanelDatabases()

	u.log("Menghapus slice hosting-*.slice...")
	slices, _ := filepath.Glob(filepath.Join(u.unitDir, "hosting-*.slice"))
	if len(slices) == 0 {
		u.log("Tidak ada slice hosting-*.slice.")
	} else {
		for _, slice := range slices {
			u.log("hapus slice: %s", slice)
			u.removeFile(slice)
		}
	}

	appUnitFiles, _ := filepath.Glob(filepath.Join(u.unitDir, "hosting-app-*.service"))
	if len(appUnitFiles) == 0 {
		u.log("Tidak ada unit aplikasi hosting-app-*.service.")
	} else {
		for _, path := range appUnitFiles {
			u.log("hapus unit app: %s", path)
			u.removeFile(path)
		}
	}

	u.log("Menghapus unit, binary, dan config...")
	u.removeFile(u.e.UnitFile)
	u.removeAll(u.e.UnitFile + ".d")
	u.removeFile(filepath.Join(u.unitDir, "hosting-php@.service"))
	u.removeFile(filepath.Join(u.unitDir, "hosting-phpmyadmin.service"))
	u.removeFile(u.e.PHPMAConf)
	u.removeFile(u.e.PHPMASignon)

	if u.dryRun {
		fmt.Fprintln(u.stdout, "  [dry-run] systemctl daemon-reload")
		fmt.Fprintf(u.stdout, "  [dry-run] systemctl reset-failed %s\n", u.e.Service)
	} else if _, err := u.do("systemctl", "daemon-reload"); err != nil {
		u.warn("systemctl daemon-reload gagal: %v", err)
	} else {
		_, _ = u.do("systemctl", "reset-failed", u.e.Service)
	}

	u.removeFile(u.e.Bin)
	u.removeFile(u.e.LegacyUpdateBin)
	u.removeFile(u.e.LegacyUninstallBin)
	u.removeFile(u.config)
	u.removeAll(filepath.Join(u.configDir, "php"))
	u.removeAll(filepath.Join(u.configDir, "phpmyadmin"))
	u.removeAll(filepath.Join(u.configDir, "apps"))
	if purge {
		u.removeAll(u.configDir)
	} else {
		u.rmdirIfEmpty(u.configDir)
	}

	if purge {
		u.log("Mode purge: menghapus OS user web_* yang home-nya di %s...", u.hostRoot)
		u.removePanelUsers()
		u.log("Menghapus data dan home hosting...")
		u.removeAll(u.dataDir)
		u.removeAll(u.hostRoot)
		u.removeAll(u.configDir)
	}

	if !u.dryRun {
		if _, err := u.e.Run(context.Background(), "pgrep", "-f", "/usr/local/bin/chunk-panel serve"); err == nil {
			u.warn("Masih ada proses '/usr/local/bin/chunk-panel serve' yang berjalan di luar systemd. Hentikan manual bila perlu.")
		}
	}
}

func quoteMaintIdent(s string) string {
	return "`" + strings.ReplaceAll(s, "`", "``") + "`"
}

func quoteMaintString(s string) string {
	return "'" + strings.ReplaceAll(strings.ReplaceAll(s, "\\", "\\\\"), "'", "''") + "'"
}

func (u *uninstaller) dropPanelDatabases() {
	if u.dryRun {
		fmt.Fprintln(u.stdout, "  [dry-run] mariadb: hapus semua database cp_<user>_* dan akun cp_<user>@localhost")
		return
	}
	u.log("Menghapus database dan akun MariaDB milik panel...")
	ctx := context.Background()
	out, err := u.e.Run(ctx, "mariadb", "--batch", "--skip-column-names", "-e", "SHOW DATABASES;")
	if err != nil {
		u.warn("gagal membaca database MariaDB; database tidak dihapus: %v", err)
		return
	}
	var sql strings.Builder
	for _, line := range strings.Split(out, "\n") {
		name := strings.TrimSpace(line)
		if !panelDBRe.MatchString(name) {
			continue
		}
		fmt.Fprintf(&sql, "DROP DATABASE IF EXISTS %s;\n", quoteMaintIdent(name))
	}
	usersOut, usersErr := u.e.Run(ctx, "mariadb", "--batch", "--skip-column-names", "-e", "SELECT User, Host FROM mysql.user WHERE User LIKE 'cp\\_%';")
	if usersErr != nil {
		u.warn("gagal membaca akun database MariaDB: %v", usersErr)
	} else {
		for _, line := range strings.Split(usersOut, "\n") {
			fields := strings.Split(strings.TrimSpace(line), "\t")
			if len(fields) < 2 || !panelDBUserRe.MatchString(fields[0]) {
				continue
			}
			fmt.Fprintf(&sql, "DROP USER IF EXISTS %s@%s;\n", quoteMaintString(fields[0]), quoteMaintString(fields[1]))
		}
	}
	if sql.Len() == 0 {
		u.log("Tidak ada database/akun MariaDB panel yang perlu dihapus.")
		return
	}
	sql.WriteString("FLUSH PRIVILEGES;\n")
	if _, err := u.e.Run(ctx, "mariadb", "-e", sql.String()); err != nil {
		u.warn("gagal menghapus database/akun MariaDB: %v", err)
		return
	}
	u.log("Database dan akun MariaDB panel dihapus.")
}

func (u *uninstaller) removePanelUsers() {
	f, err := os.Open("/etc/passwd")
	if err != nil {
		return
	}
	defer f.Close()
	prefix := strings.TrimSuffix(u.hostRoot, "/") + "/"
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		parts := strings.Split(scanner.Text(), ":")
		if len(parts) < 6 {
			continue
		}
		name, home := parts[0], parts[5]
		if !osUserRe.MatchString(name) || !strings.HasPrefix(home, prefix) {
			continue
		}
		expected := prefix + strings.TrimPrefix(name, "web_")
		if normalizeDir(home) != expected {
			u.warn("lewati OS user %s: home %s tidak sesuai pola %s", name, home, expected)
			continue
		}
		u.log("hapus OS user %s (home %s)", name, home)
		if u.dryRun {
			fmt.Fprintf(u.stdout, "  [dry-run] userdel %s\n", name)
			fmt.Fprintf(u.stdout, "  [dry-run] groupdel %s (jika ada)\n", name)
			continue
		}
		if _, err := u.e.Run(context.Background(), "userdel", name); err != nil {
			u.warn("userdel %s gagal; home tetap akan dihapus di bawah %s", name, u.hostRoot)
		}
		if _, err := u.e.Run(context.Background(), "getent", "group", name); err == nil {
			if _, err := u.e.Run(context.Background(), "groupdel", name); err != nil {
				u.warn("groupdel %s gagal", name)
			}
		}
	}
}

func (u *uninstaller) printSummary(purge bool) {
	fmt.Fprintln(u.stdout)
	if purge {
		u.log("Chunk Panel di-uninstall dengan --purge.")
		fmt.Fprintln(u.stdout, "  Dihapus: service, unit, slice, service/config PHP-FPM, service/config phpMyAdmin, service/config app, cloudflared managed, binary, config, database MariaDB (cp_* dan akun cp_*), OS user web_*, data, dan home hosting.")
		return
	}
	u.log("Chunk Panel di-uninstall.")
	fmt.Fprintln(u.stdout, "  Dihapus   : service, unit, slice, service/config PHP-FPM, service/config phpMyAdmin, service/config app, cloudflared managed, binary, config, database MariaDB (cp_* dan akun cp_*).")
	fmt.Fprintf(u.stdout, "  Disimpan  : data %s\n", u.dataDir)
	fmt.Fprintf(u.stdout, "              home %s\n", u.hostRoot)
	fmt.Fprintln(u.stdout, "              OS user web_* (home dan file tetap ada)")
	fmt.Fprintln(u.stdout, "              key /etc/hosting-panel/db.key, sso.key")
	fmt.Fprintln(u.stdout, "  Hapus semua: sudo chunk-panel uninstall --purge --yes")
}

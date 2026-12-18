# Chunk Panel

Panel hosting berbasis Go single binary untuk server Linux. Chunk Panel dirancang untuk mengelola user hosting, SFTP per user, file manager web, hosting PHP, hosting aplikasi Node/Python, dan subdomain self-service di bawah domain `chunk.my.id`.

Stack web: **Gin** + `html/template` + **Tailwind CSS** + **Motion** (animasi landing page). CSS dan JavaScript di-build saat development/CI lalu di-embed ke binary Go, jadi runtime tetap satu binary tanpa Node.

Rencana lengkap ada di [PLAN.md](PLAN.md), status pengerjaan ada di [PROGRESS.md](PROGRESS.md).

## Status Saat Ini

**Fase 1 — Skeleton dan CLI selesai. Fase 2 — User dan limit selesai. Fase 3 — File manager dan SFTP selesai. Fase 4 — PHP hosting selesai. Fase 5 — App hosting selesai. Fase 6 — Router Host dan tunnel manual selesai. Installer minimal testing, update panel (script + UI admin), uninstall, dan release workflow sudah tersedia.**

Yang sudah jalan:

- Config loader dari file `.env` dan environment variable.
- SQLite embedded dengan migrasi otomatis.
- Password hashing bcrypt, session cookie, dan CSRF protection.
- Landing page publik di `/` dengan penjelasan service, fitur, cara mulai, FAQ, CTA WhatsApp, dan animasi Motion (scroll reveal, parallax, tilt, marquee, FAQ halus).
- Mode development `just dev` dengan live reload: perubahan Go, template, CSS, atau JS membangun ulang asset + binary, restart server, dan reload browser otomatis.
- Panel UI dengan sidebar + topbar responsif, kartu ringkasan, tabel, form, badge, dan progress bar konsisten untuk dashboard, file manager, akun, dan halaman admin.
- Halaman login di `/login`, dashboard panel di `/dashboard`, dan halaman akun di `/account`.
- Pembelian/akun dibuat manual oleh admin setelah user menghubungi WhatsApp. Tidak ada halaman register.
- Halaman admin untuk membuat user, mengubah limit RAM/CPU/disk, reset password, serta disable/enable user.
- Monitoring resource: admin melihat ringkasan total user/alokasi dan pemakaian RAM, CPU, disk, tasks per user di `/admin/users` serta detail user. User melihat monitoring sendiri di `/dashboard` dengan auto-refresh 5 detik lewat `GET /api/usage` (hanya data user login sendiri).
- CPU usage dihitung dari selisih sampel `CPUUsageNSec` systemd slice; sampel pertama tampil `—`. RAM/tasks dari `systemctl show`, disk dari `files.Manager.Usage`.
- Kuota disk per user dapat diatur admin saat membuat user dan di detail user, validasi `64–102400 MB`, default `1024 MB`.
- Provisioning OS user `web_<username>` dan home `/home/hosting/<username>` mode `0750`.
- Systemd slice per user `hosting-<username>.slice` dengan `MemoryMax`, `CPUQuota`, dan `TasksMax`.
- File manager web di `/files`: list, buat folder, upload, download, rename, hapus, edit teks maksimal 1 MB, extract zip dengan validasi zip-slip, cek kuota, dan lock per user.
- Layer file aman memakai `os.Root` dengan validasi path, penolakan symlink keluar home, dan `chown` ke OS user `web_<username>`.
- SFTP server embedded di `SFTP_ADDR` (default `0.0.0.0:2222`): password auth dari database panel, user disabled ditolak, hanya subsystem SFTP, jail ke home user, dan rate limit login per IP/username. `ls -l` menampilkan UID/GID OS user yang benar.
- Host key ed25519 dibuat sekali di `$DATA_DIR/ssh_host_ed25519_key` mode `0600`.
- Situs web di `/sites`: user bisa membuat dan menghapus situs static atau PHP dengan label subdomain `<label>.<DOMAIN>`. Label divalidasi (3–30 karakter, lowercase/angka/strip), menolak subdomain reserved, label yang sudah ada di DNS, dan label duplikat. Document root situs ada di `sites/<label>` dalam home user.
- Host router di Go: normalisasi Host (lowercase, port, trailing dot, IPv6) lalu `panel.<DOMAIN>` (default `panel.chunk.my.id`) melayani panel; `<label>.<DOMAIN>` melayani situs/app terdaftar; label tak terdaftar, reserved, user disabled, label bertingkat, atau host di luar domain mendapat 404. Site static dilayani langsung oleh Go dengan `os.Root` (tanpa traversal/symlink escape). Request HTTPS dari cloudflared dikenali lewat `X-Forwarded-Proto`.
- Config cloudflared manual di `deploy/cloudflared/config.yml.example`: ingress `panel.chunk.my.id` dan `*.chunk.my.id` ke `http://127.0.0.1:8080`, fallback `http_status:404`. Panduan DNS wildcard, record `portofolio`/`wirelab` yang tidak boleh disentuh, dan verifikasi HTTPS ada di [docs/cloudflare-tunnel.md](docs/cloudflare-tunnel.md).
- Hosting PHP: satu instance PHP-FPM per user lewat unit template `hosting-php@.service` (service `hosting-php@<user>.service`) yang masuk slice `hosting-<user>.slice`. Panel menulis `php-fpm.conf` + `php.ini` per user di `/etc/hosting-panel/php/<user>/`, socket FastCGI di `/run/hosting-php/<user>.sock`, lalu start/reload via systemd. Binary `php-fpm` distro dideteksi otomatis (`php-fpm`, `php-fpm8.x`, `/usr/sbin/php-fpm*`).
- FastCGI client Go internal: file `.php` diteruskan ke socket PHP-FPM user; file tidak ditemukan fallback ke `index.php` dengan `PATH_INFO`; error socket menghasilkan 502.
- Hosting app Node/Python di `/apps`: user mengisi label subdomain, working directory relatif terhadap home, dan start command. Panel memilih port bebas dari `PORT_RANGE` (default `30000–39999`), menyimpan app di tabel `apps`, dan menulis script env/run di `/etc/hosting-panel/apps/<user>/<label>.sh` yang meng-inject `PORT` dan `HOST=127.0.0.1`.
- Satu unit systemd per app: `hosting-app-<user>-<label>.service` dengan `User=web_<user>`, `Slice=hosting-<user>.slice`, `Restart=on-failure`, `NoNewPrivileges`, `PrivateTmp`, `ProtectSystem=full`, dan hardening lain. Kontrol start/stop/restart, status dari systemd, dan log journald lewat UI/route `/apps`.
- Reverse proxy Go per Host ke `127.0.0.1:<port>`, termasuk upgrade WebSocket; app mati atau port tidak listen menghasilkan 502. Hapus app menghentikan service dan menghapus unit/config, tetapi file working directory tetap disimpan.
- Validasi username, subdomain reserved, dan limit resource.
- CLI `serve`, `admin create`, `admin reset-password`, dan `version`.
- Endpoint `GET /healthz`.
- `install.sh` minimal untuk testing: preflight check, download binary release + verifikasi checksum, config `0600`, systemd unit, bootstrap admin, helper `chunk-panel-update`/`chunk-panel-uninstall`, `--check`, `--upgrade`, `--yes`, `--domain`, `--sftp-port`, cek `/healthz` dan listener HTTP/SFTP.
- `update.sh` (`chunk-panel-update`): update binary/helper/unit ke release terbaru, verifikasi checksum, restart service, cek health/listener; config, data, home, OS user, dan slice tidak diubah. Mode `--check`, `--yes`, `--version`, `--force`, `--dry-run`.
- Halaman admin `/admin/update`: cek versi terbaru GitHub, tombol update dari panel, status versi, dan log update terakhir. Hanya admin + CSRF.
- `uninstall.sh` (`chunk-panel-uninstall`): default hapus service/unit/slice/service PHP-FPM/unit PHP/config PHP/service app/unit app/config app/binary/helper/config, data & OS user tetap; `--purge` hapus data, home, dan OS user `web_*`; ada `--yes` dan `--dry-run`.
- GitHub Actions release: test + vet, build `linux-amd64` dan `linux-arm64`, asset `install.sh`/`update.sh`/`uninstall.sh`, `checksums.txt`, publish GitHub Release saat tag `v*`.

Catatan: membuat user dan menerapkan limit membutuhkan akses root di Linux karena memanggil `useradd`, `install`, dan `systemctl daemon-reload`. Di local run tanpa root, halaman admin tetap bisa dibuka tetapi aksi tersebut akan gagal dengan pesan error. `admin create` dijalankan sebagai root juga memprovision OS user admin; di local non-root, file manager memakai UID/GID user yang menjalankan panel. Admin yang dibuat sebelum Fase 3 perlu OS user `web_<username>` agar file manager dan SFTP bisa menulis file. Perubahan kuota disk berlaku untuk file manager dan sesi SFTP baru; sesi SFTP lama perlu reconnect.

Untuk hosting PHP, server membutuhkan paket `php-fpm` distro (misalnya `sudo apt-get install -y php-fpm php-cli php-mbstring php-xml php-curl php-zip php-gd php-mysql php-sqlite3`). Untuk app, server membutuhkan runtime `node` atau `python3` yang dipanggil start command (misalnya `node server.js` atau `python3 app.py`); dependency aplikasi diupload user sendiri lewat File Manager/SFTP. Installer minimal saat ini belum memasang paket PHP/Node/Python; itu bagian Fase 7. Site PHP yang dibuat lewat `/sites` akan gagal dengan pesan jelas bila `php-fpm` belum terpasang. Routing subdomain di production membutuhkan wildcard DNS + Cloudflare Tunnel ingress (Fase 6); sebelum itu, uji lokal bisa memakai `curl -H 'Host: blog.chunk.my.id' http://127.0.0.1:8080/` atau entri `/etc/hosts` + port panel.

Yang belum tersedia:

- Setup Cloudflare Tunnel/DNS otomatis via API token di installer (config manual sudah tersedia), instalasi package PHP/Node/Python, dan pengujian installer di VM fresh.
- Kuota disk level kernel (saat ini kuota level panel/SFTP).

## Fitur yang Direncanakan

- Admin membuat, menonaktifkan, dan reset password user.
- Setiap user mendapat OS user `web_<username>` dan home `/home/hosting/<username>`.
- SFTP embedded di port `2222`, login dengan kredensial panel, jail ke home user.
- Web file manager untuk direktori yang sama dengan SFTP.
- Hosting PHP dengan PHP-FPM per user dan FastCGI dari Go.
- Hosting app Node/Python lewat systemd service per app dan reverse proxy per Host.
- Limit RAM/CPU per user lewat systemd slice (cgroup v2).
- Subdomain `<label>.chunk.my.id` dengan wildcard Cloudflare Tunnel.
- Installer `curl` untuk Ubuntu/Debian yang didukung, termasuk setup tunnel via API token Cloudflare.

## Arsitektur

```text
Internet
  |-- HTTPS (Cloudflare Tunnel) --> Go panel :8080 (127.0.0.1)
  |                                  |-- panel.chunk.my.id
  |                                  |-- *.chunk.my.id -> static / PHP-FPM / app proxy
  |
  |-- TCP 2222 (langsung / relay) --> SFTP embedded
```

Komponen host yang direncanakan:

- `hosting-panel.service`: binary Go, HTTP di `127.0.0.1:8080`, SFTP di `0.0.0.0:2222`.
- `/home/hosting/<user>`: file, site, dan app user.
- `/var/lib/hosting-panel/panel.db`: SQLite.
- `/etc/hosting-panel/config.env`: konfigurasi panel.
- `/etc/systemd/system/hosting-*.slice`: limit resource per user.

## Kebutuhan

Untuk development:

- Go 1.27.3 atau toolchain yang kompatibel (lihat `go.mod`).
- Node.js LTS dan npm untuk build Tailwind CSS dan bundle JavaScript (Motion + esbuild).
- `just` untuk task runner (opsional; perintah manual tetap tersedia).
- Linux atau macOS.
- Tidak perlu CGO; SQLite memakai `modernc.org/sqlite`.

Untuk production nanti (Fase 2 ke atas):

- Ubuntu 22.04/24.04/26.04 LTS atau Debian 12/13.
- Arsitektur `amd64` atau `arm64`.
- systemd sebagai PID 1 dan cgroup v2 unified.
- Akses root.
- Domain aktif di Cloudflare (`chunk.my.id`).

## Menjalankan Lokal

Jalankan dari root project:

```bash
cd chunk-panel
just deps
just css
just js
```

Atau tanpa `just`:

```bash
cd chunk-panel
go mod download
npm ci
npm run build:css
npm run build:js
```

Default `DATA_DIR` adalah `/var/lib/hosting-panel` dan `HOSTING_ROOT` adalah `/home/hosting`. Untuk local development tanpa root, override ke folder lokal:

```bash
export DATA_DIR="$PWD/data"
export HOSTING_ROOT="$PWD/data/homes"
```

Untuk development dengan live reload:

```bash
just dev
```

`just dev` menjalankan Air (`go tool air`) dengan `DEV_MODE=1`. Air memantau perubahan `.go`, `.html`, `.css`, dan `.js`, lalu membangun ulang Tailwind CSS, bundle Motion, dan binary Go, kemudian restart server. Browser yang terbuka akan reload otomatis karena halaman dev memuat `/__dev/reload.js` yang mengecek `/__dev/version`. Mode ini hanya untuk lokal; `DEV_MODE` default `false` dan endpoint dev mati di production.

Buat admin pertama. Password minimal 8 karakter dan diminta secara interaktif tanpa echo:

```bash
just admin-create admin
# atau: go run ./cmd/panel admin create --username admin
```

Untuk non-interaktif, kirim password lewat stdin:

```bash
printf '%s\n' 'password123' | go run ./cmd/panel admin create --username admin
```

Jalankan panel:

```bash
just run
# atau: go run ./cmd/panel serve
```

Untuk lokal tanpa root, gunakan script `run-local.sh`. Script memakai `.local/data` dan `.local/hosting`, listen HTTP di `127.0.0.1:8080`, SFTP di `127.0.0.1:2222`, dan meneruskan argumen ke CLI panel:

```bash
./run-local.sh
./run-local.sh admin create --username admin
HTTP_ADDR=127.0.0.1:8081 SFTP_ADDR=127.0.0.1:2223 ./run-local.sh
```

Buka `http://127.0.0.1:8080/` untuk landing page, lalu klik **Masuk ke akun** atau buka `http://127.0.0.1:8080/login`. Login dengan admin yang dibuat. Cek health:

```bash
curl http://127.0.0.1:8080/healthz
# {"status":"ok"}
```

Setelah login, panel ada di `/dashboard`. User melihat monitoring RAM, CPU, disk, dan tasks sendiri yang diperbarui tiap 5 detik. Admin bisa membuka menu **Kelola User** untuk membuat user, mengubah limit RAM/CPU/disk, melihat pemakaian resource semua user, reset password, dan disable/enable user. Menu **File** membuka file manager di `/files`, dan menu **Akun** menampilkan limit user dan info SFTP.

SFTP memakai kredensial panel dan home user yang sama dengan file manager:

```bash
sftp -P 2222 admin@127.0.0.1
# atau di server: sftp -P 2222 <username>@sftp.chunk.my.id
```

Di local non-root, `SFTP_ADDR` default `0.0.0.0:2222` bisa diubah ke port >1024 lewat environment variable `SFTP_ADDR`.

Nomor WhatsApp landing page memakai placeholder `6281234567890`. Ganti lewat environment variable `WHATSAPP_NUMBER` atau file config sebelum dipublikasikan.

Reset password user:

```bash
just admin-reset-password admin
# atau: go run ./cmd/panel admin reset-password --username admin
```

Atau non-interaktif:

```bash
printf '%s\n' 'passwordbaru123' | go run ./cmd/panel admin reset-password --username admin
```

File data yang dibuat saat `serve`:

- `$DATA_DIR/panel.db` (SQLite, migrasi otomatis)
- `$DATA_DIR/ssh_host_ed25519_key` (host key SFTP, mode `0600`)
- `$HOSTING_ROOT` (direktori root hosting user)

## Konfigurasi

Urutan pembacaan config:

1. Nilai default.
2. File config dari `--config <path>`, atau `/etc/hosting-panel/config.env` jika ada.
3. Environment variable, menimpa nilai file.

Jika `--config` diberikan tapi file tidak ada, perintah gagal. Jika file default `/etc/hosting-panel/config.env` tidak ada, panel lanjut memakai default dan environment variable.

| Variable | Default | Keterangan |
| --- | --- | --- |
| `DOMAIN` | `chunk.my.id` | Domain utama untuk subdomain user. |
| `PANEL_HOST` | `panel.chunk.my.id` | Hostname panel. |
| `HTTP_ADDR` | `127.0.0.1:8080` | Alamat listen HTTP panel. |
| `SFTP_ADDR` | `0.0.0.0:2222` | Alamat listen SFTP embedded. |
| `DATA_DIR` | `/var/lib/hosting-panel` | Direktori database dan data panel. |
| `HOSTING_ROOT` | `/home/hosting` | Direktori home semua user hosting. |
| `WHATSAPP_NUMBER` | `6281234567890` | Nomor WhatsApp CTA landing/login. Placeholder, ganti sebelum publik. Format `628...`; `+`, spasi, dan strip dinormalisasi. |
| `DEV_MODE` | `false` | Aktifkan endpoint live reload development (`/__dev/version`, `/__dev/reload.js`). Jangan aktifkan di production. |
| `PORT_RANGE` | `30000-39999` | Range port untuk app user. |

Contoh file config:

```env
DOMAIN=chunk.my.id
PANEL_HOST=panel.chunk.my.id
HTTP_ADDR=127.0.0.1:8080
SFTP_ADDR=0.0.0.0:2222
DATA_DIR=/var/lib/hosting-panel
HOSTING_ROOT=/home/hosting
WHATSAPP_NUMBER=6281234567890
PORT_RANGE=30000-39999
```

Contoh menjalankan dengan file config lokal:

```bash
go run ./cmd/panel serve --config ./config.env
```

## CLI

```text
usage: chunk-panel <command> [flags]

commands:
  serve                          jalankan panel HTTP
  admin create                   buat admin pertama
  admin reset-password           reset password user
  version                        tampilkan versi
```

Contoh:

```bash
go run ./cmd/panel version
go run ./cmd/panel serve --config ./config.env
go run ./cmd/panel admin create --config ./config.env --username admin
go run ./cmd/panel admin reset-password --config ./config.env --username admin
```

Password selalu dibaca dari stdin. Di terminal interaktif password diminta dua kali tanpa echo. Di pipe atau script, satu baris pertama dari stdin dipakai sebagai password.

## Build

```bash
just build 0.1.0
./chunk-panel version
# chunk-panel 0.1.0
```

Atau tanpa `just`:

```bash
npm run build:css
npm run build:js
go build -ldflags "-X main.version=0.1.0" -o chunk-panel ./cmd/panel
./chunk-panel version
```

Hasil CSS Tailwind ada di `internal/web/static/style.css` dan hasil bundle Motion ada di `internal/web/static/app.js`. Keduanya di-embed ke binary. Build ulang CSS setelah mengubah template atau class Tailwind, dan build ulang JS setelah mengubah `internal/web/src/app.js`.

## Installer Minimal (Testing)

Installer ini untuk testing server Ubuntu/Debian dengan systemd dan cgroup v2. Belum ada setup Cloudflare Tunnel/DNS, package PHP/Node/Python, atau Cloudflare API.

Jalankan di server sebagai root:

```bash
curl -fsSL -o install.sh https://raw.githubusercontent.com/arief05652/chunk-panel/v0.2.0/install.sh
sudo bash install.sh --check
sudo bash install.sh
```

Atau langsung dengan opsi:

```bash
sudo bash install.sh --yes --domain chunk.my.id --sftp-port 2222
```

Non-interaktif dengan password admin dari stdin (hanya saat database belum ada):

```bash
printf 'password-admin-anda\n' | sudo bash install.sh --yes
```

Yang dilakukan installer:

1. Preflight check: root, distro Ubuntu/Debian, arsitektur `amd64`/`arm64`, systemd PID 1, cgroup v2, command dasar, dan port HTTP `8080` / SFTP.
2. Download `chunk-panel-linux-<arch>`, `update.sh`, `uninstall.sh`, dan `checksums.txt` dari GitHub Release tag `v0.2.0`, lalu verifikasi SHA-256.
3. Install binary atomik ke `/usr/local/bin/chunk-panel`, helper ke `/usr/local/bin/chunk-panel-update` dan `/usr/local/bin/chunk-panel-uninstall`.
4. Tulis `/etc/hosting-panel/config.env` mode `0600` dan systemd unit `/etc/systemd/system/hosting-panel.service`.
5. Bootstrap admin pertama lewat `chunk-panel admin create` (OS user `web_<username>` ikut dibuat).
6. Start service, cek `GET /healthz`, lalu pastikan listener HTTP `8080` dan SFTP `2222` aktif.
7. Cetak ringkasan akses panel, SSH tunnel, perintah update/uninstall, dan log.

Opsi:

| Opsi | Fungsi |
| --- | --- |
| `--check` | Preflight check saja, tanpa mengubah sistem. |
| `--upgrade` | Ganti binary/unit/config yang ada; data, database, dan home user tetap. |
| `--yes`, `-y` | Lewati konfirmasi interaktif. |
| `--domain <domain>` | Domain utama; `PANEL_HOST` menjadi `panel.<domain>`. |
| `--sftp-port <port>` | Port SFTP (default `2222`). |
| `-h`, `--help` | Tampilkan bantuan. |

Environment yang didukung: `CHUNK_PANEL_VERSION` (default `v0.2.0`), `ADMIN_USERNAME` (default `admin`), `WHATSAPP_NUMBER` (default placeholder `6281234567890`), `CHUNK_PANEL_REPO`.

Setelah terpasang, akses panel dari laptop lewat SSH tunnel:

```bash
ssh -L 8080:127.0.0.1:8080 user@IP_SERVER
# lalu buka http://127.0.0.1:8080/login
```

Perintah operasional:

```bash
sudo systemctl status hosting-panel
sudo journalctl -u hosting-panel -f
```

### Update Panel

Dari UI: login sebagai admin, buka menu **Update Panel** (`/admin/update`), klik **Cek Update**, lalu **Update ke vX.Y.Z**. Panel menjalankan `chunk-panel-update --yes` di background, service restart, dan halaman reload otomatis setelah versi baru aktif. Config, database, data, home hosting, OS user, dan slice tidak diubah.

Dari SSH:

```bash
sudo chunk-panel-update --check
sudo chunk-panel-update --yes
sudo chunk-panel-update --version v0.2.0 --yes
sudo chunk-panel-update --dry-run
```

Jika server masih memakai v0.1.0 (helper update belum terpasang), update sekali secara manual:

```bash
curl -fsSL -o /tmp/chunk-panel-update.sh https://raw.githubusercontent.com/arief05652/chunk-panel/main/update.sh
sudo bash /tmp/chunk-panel-update.sh --yes
```

Setelah itu `/usr/local/bin/chunk-panel-update` tersedia dan menu **Update Panel** di UI aktif.

### Uninstall Panel

```bash
curl -fsSL -o uninstall.sh https://raw.githubusercontent.com/arief05652/chunk-panel/main/uninstall.sh
sudo bash uninstall.sh --dry-run
sudo bash uninstall.sh
```

Default uninstall menghapus service, unit, slice `hosting-*.slice`, binary, helper update/uninstall, dan config. Database, home hosting, dan OS user `web_*` tetap disimpan.

Hapus semua data juga (permanen):

```bash
sudo bash uninstall.sh --purge
```

`--purge` menghapus data panel, home hosting, dan OS user `web_*` yang home-nya berada di bawah `HOSTING_ROOT`. Ada konfirmasi ketik `PURGE`; untuk non-interaktif tambahkan `--yes` (`sudo bash uninstall.sh --purge --yes`). Mode `--dry-run` bisa dijalankan tanpa root untuk melihat rencana.

Catatan: installer belum mengatur Cloudflare Tunnel, DNS `panel`/`sftp`, atau firewall. Port `8080` hanya listen di `127.0.0.1`; port SFTP `2222` listen di `0.0.0.0` dan perlu dibuka di firewall/security group. Jangan aktifkan `DEV_MODE=1` di production.

## Cloudflare Tunnel Manual (Fase 6)

Panduan lengkap ada di [docs/cloudflare-tunnel.md](docs/cloudflare-tunnel.md). Ringkasnya:

1. Buat tunnel manual dan salin credentials:

```bash
cloudflared tunnel login
cloudflared tunnel create chunk-panel
cloudflared tunnel list
TUNNEL_ID=xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx
sudo install -d -m 0755 /etc/cloudflared
sudo install -m 0600 ~/.cloudflared/${TUNNEL_ID}.json /etc/cloudflared/${TUNNEL_ID}.json
sudo install -m 0644 deploy/cloudflared/config.yml.example /etc/cloudflared/config.yml
sudo sed -i "s/<TUNNEL_ID>/${TUNNEL_ID}/g" /etc/cloudflared/config.yml
cloudflared --config /etc/cloudflared/config.yml ingress validate
```

2. Isi `deploy/cloudflared/config.yml.example`: `panel.chunk.my.id` dan `*.chunk.my.id` ke `http://127.0.0.1:8080`, fallback `http_status:404`.
3. Buat DNS CNAME `panel` dan `*` ke `<TUNNEL_ID>.cfargotunnel.com` (proxied). **Jangan sentuh record eksplisit `portofolio` dan `wirelab`**; record eksplisit menang atas wildcard.
4. Jalankan cloudflared sebagai service, lalu verifikasi dari luar:

```bash
curl -fsS https://panel.chunk.my.id/healthz
curl -fsS https://<label>.chunk.my.id/
curl -sS -o /dev/null -w '%{http_code}\n' https://tidakada.chunk.my.id/   # harus 404
curl -sS -o /dev/null -w '%{http_code}\n' https://portofolio.chunk.my.id/ # layanan lama, bukan panel
curl -sS -o /dev/null -w '%{http_code}\n' https://wirelab.chunk.my.id/    # layanan lama, bukan panel
```

Wildcard TLS Cloudflare hanya mencakup satu level `*.chunk.my.id`; label bertingkat seperti `a.b.chunk.my.id` ditolak 404.

## Test

```bash
just check
# atau:
npm run build:css
npm run build:js
go test ./...
go vet ./...
```

Test saat ini mencakup config loader, password hashing dan token, validasi username/subdomain/limit RAM/CPU/disk, healthz, login, CSRF, session, dashboard, logout, halaman akun, landing page beserta asset JS, lifecycle user admin (buat, limit RAM/CPU/disk, reset password, disable/enable, self-disable ditolak), rollback saat provisioning gagal, provisioning OS user dan slice systemd dengan fake runner, parser usage systemd + perhitungan delta CPU, endpoint `/api/usage` (auth, data user sendiri, error aman), monitoring admin, halaman/aksi update admin (versi, CSRF, role admin, script belum terpasang, starter sukses/gagal, status endpoint), file manager web (upload, edit, rename, hapus, extract zip, kuota, CSRF, traversal, isolasi user), layer file aman (`os.Root`, symlink escape, quota, lock), SFTP (host key, auth DB, disabled user, operasi file, jail, kuota, UID/GID listing, hanya subsystem SFTP, rate limit), manajemen situs (validasi label/reserved/DNS/duplikat, CSRF, rollback, IDOR), host router static/PHP/fallback/404/isolasi user, normalisasi Host (case/port/trailing dot/IPv6), `X-Forwarded-Proto` HTTPS + cookie Secure, FastCGI client + fake server, generator config/unit PHP-FPM (`Slice=hosting-%i.slice`, socket, php.ini, systemd start/reload) dengan fake runner, manajemen app (validasi, alokasi port dalam range, CSRF, rollback, IDOR, start/stop/restart/log, hapus tanpa menghapus workdir), proxy per Host termasuk WebSocket, app mati 502, serta uji proxy dengan runtime Node/Python asli jika tersedia.

## Task Runner (`just`)

`justfile` menyediakan perintah umum:

| Recipe | Fungsi |
| --- | --- |
| `just` | tampilkan daftar recipe |
| `just deps` | `go mod download` dan `npm ci` |
| `just css` | build Tailwind CSS sekali |
| `just css-watch` | build Tailwind CSS sambil watch |
| `just js` | bundle JavaScript landing page sekali |
| `just js-watch` | bundle JavaScript sambil watch |
| `just fmt` | `gofmt -w cmd internal` |
| `just test` | `go test ./...` |
| `just vet` | `go vet ./...` |
| `just check` | build CSS dan JS, test, dan vet |
| `just build [versi]` | build CSS, JS, dan binary `chunk-panel` |
| `just run` | build CSS dan JS lalu jalankan panel |
| `just dev` | jalankan Air dengan live reload browser (development) |
| `just admin-create [user]` | buat admin (password via prompt/stdin) |
| `just admin-reset-password [user]` | reset password user |
| `just clean` | hapus binary `chunk-panel` |

## Struktur Project

```text
chunk-panel/
  cmd/panel/main.go              entrypoint CLI dan HTTP server
  internal/auth/                 bcrypt, token acak, hash token, perbandingan constant-time
  internal/config/               loader config file dan env
  internal/db/                   koneksi SQLite, pragma, migrasi
  internal/db/migrations/        file SQL migrasi
  internal/fastcgi/              FastCGI client Unix socket ke PHP-FPM
  internal/files/                layer file aman (os.Root, path, chown, kuota, lock, zip)
  internal/store/                query user, session, site, dan app
  internal/system/               provisioning OS user, systemd slice, PHP-FPM dan app per user
  internal/sftpserver/           SSH/SFTP server embedded, host key, rate limit, handler
  internal/validate/             validasi username, subdomain, limit
  internal/web/                  handler Gin, host router, template, static asset
  internal/web/sites.go          manajemen situs, host router, static + PHP handler
  internal/web/apps.go           manajemen app, reverse proxy HTTP/WebSocket, 502
  internal/web/src/app.css       source Tailwind CSS + komponen panel
  internal/web/src/app.js        source animasi Motion landing page
  internal/web/src/panel.js      sidebar mobile, polling monitoring 5 detik, tunggu update
  internal/web/templates/        layout, landing, login, dashboard, akun, sites, apps, files, admin
  internal/web/update_handlers.go cek release GitHub + trigger updater dari UI admin
  deploy/cloudflared/config.yml.example  contoh config tunnel manual (ingress + fallback 404)
  docs/cloudflare-tunnel.md      panduan tunnel manual, DNS wildcard, reserved record, verifikasi HTTPS
  internal/web/static/style.css  hasil build Tailwind (di-embed)
  internal/web/static/app.js     hasil bundle Motion + esbuild (di-embed)
  package.json                   script build Tailwind dan JavaScript
  package-lock.json              lockfile npm
  .air.toml                      konfigurasi live reload development (Air)
  .github/workflows/release.yml  test, build amd64/arm64, scripts, checksums, release
  install.sh                     installer minimal untuk testing server
  update.sh                      updater panel (binary, helper, unit; data tetap)
  uninstall.sh                   uninstaller panel (default aman; --purge hapus data/user)
  justfile                       task runner
  PLAN.md                        rencana lengkap
  PROGRESS.md                    tracker progress per fase
  README.md                      dokumentasi ini
```

## Landing Page dan Alur Akun

- `GET /` menampilkan landing page publik: hero, fitur, cara mulai, FAQ, dan CTA WhatsApp.
- Header landing menampilkan **Masuk ke akun** ke `/login`, atau **Buka Panel** ke `/dashboard` jika sudah login.
- `GET /dashboard` wajib login. `GET /login` mengarah ke `/dashboard` jika session masih aktif.
- Halaman login menampilkan catatan untuk menghubungi admin via WhatsApp bila belum punya akun.
- Tidak ada halaman register. Akun dibuat manual oleh admin lewat menu **Kelola User**.
- Link WhatsApp memakai format `https://wa.me/<WHATSAPP_NUMBER>?text=...`.
- Nomor default `6281234567890` adalah placeholder. Ganti di env `WHATSAPP_NUMBER` atau file config.
- Animasi landing memakai Motion: hero entrance, parallax, tilt card, scroll reveal, marquee teknologi, FAQ halus, dan scroll progress bar.
- Jika `prefers-reduced-motion` aktif, semua animasi dilewati dan konten langsung tampil. Parallax dan tilt hanya aktif di desktop dengan pointer halus.

## Auth dan Keamanan Saat Ini

- Password disimpan sebagai hash bcrypt.
- Session token acak 32 byte; yang disimpan di database hanya hash SHA-256.
- Cookie session bersifat `HttpOnly` dan `SameSite=Lax`, serta `Secure` jika request HTTPS atau `X-Forwarded-Proto: https`.
- Umur session 7 hari. Session expired atau user disabled langsung ditolak.
- Form login dan logout dilindungi CSRF token.
- Response memakai header keamanan dasar: CSP, `X-Content-Type-Options`, `X-Frame-Options`, `Referrer-Policy`.
- File user diakses lewat `os.Root` di home masing-masing: path `..`, absolute path, dan symlink keluar home ditolak. File baru di-`chown` ke `web_<username>`.
- Upload web dibatasi 100 MB per file dan kuota disk user; edit teks dibatasi 1 MB dan menolak file biner.
- SFTP hanya menerima password auth dan subsystem `sftp`; shell/exec/port forwarding ditolak. Rate limit login 5 percobaan per 5 menit per IP dan username.

Catatan production: panel direncanakan berjalan sebagai root untuk mengelola OS user dan systemd. Jangan buka port panel langsung ke internet. Akses lewat Cloudflare Tunnel dan HTTPS. Port SFTP 2222 dibuka langsung dan perlu port forward/router firewall di server.

## Roadmap

| Fase | Status |
| --- | --- |
| 1. Skeleton dan CLI | Selesai |
| 2. User dan limit | Selesai |
| 3. File manager dan SFTP | Selesai |
| 4. PHP hosting | Selesai |
| 5. App hosting | Selesai |
| 6. Router Host dan tunnel manual | Selesai |
| 7. Installer dan release | Sebagian (installer minimal + release; Cloudflare Tunnel dan uji VM belum) |
| 8. Kuota, hardening, dokumentasi | Belum mulai |

Detail tugas ada di [PROGRESS.md](PROGRESS.md).

## Troubleshooting

**Gagal membuat direktori `/var/lib/hosting-panel` atau permission denied**

Untuk local run, set `DATA_DIR` dan `HOSTING_ROOT` ke folder yang bisa ditulis seperti di bagian Menjalankan Lokal.

**Gagal membuat user atau menerapkan limit dari halaman admin**

Aksi ini membutuhkan root dan Linux dengan `useradd` serta `systemctl`. Jalankan panel sebagai root di server, atau uji alur user di VM/server Ubuntu/Debian. Di local non-root, error akan ditampilkan di halaman admin.

**Site PHP menampilkan 502 Bad Gateway atau gagal dibuat**
Pastikan paket `php-fpm` terpasang dan binary `php-fpm`/`php-fpm8.x` ada di PATH atau `/usr/sbin`. Cek service `systemctl status hosting-php@<username>.service`, log di `/home/hosting/<username>/.php-logs/fpm.log`, dan socket `/run/hosting-php/<username>.sock`.

**Port 8080 sudah dipakai**

Set `HTTP_ADDR`, misalnya `HTTP_ADDR=127.0.0.1:8081`, lalu jalankan ulang.

**Lupa password**

Jalankan `go run ./cmd/panel admin reset-password --username <nama>`.

**Login selalu kembali ke halaman login**

Pastikan browser menerima cookie. Di local HTTP, cookie tidak memakai flag `Secure`; di belakang HTTPS atau reverse proxy yang mengirim `X-Forwarded-Proto: https`, cookie memakai flag `Secure`.

**File config tidak terbaca**

Pastikan path benar dengan `--config <path>`, atau gunakan environment variable. File default hanya dibaca jika `/etc/hosting-panel/config.env` ada.

**Tampilan CSS tidak berubah setelah edit template**

Jalankan `just css` atau `npm run build:css`, lalu restart panel. CSS di-embed saat `go build`/`go run`, jadi perubahan Tailwind perlu build ulang.

**`just` tidak ditemukan**

Install `just` dari package manager distro, atau jalankan perintah `npm`/`go` manual seperti di README.

**Tombol WhatsApp mengarah ke nomor placeholder**

Set `WHATSAPP_NUMBER` ke nomor asli, lalu restart panel. Contoh: `WHATSAPP_NUMBER=6281234567890 ./chunk-panel serve`.

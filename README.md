# Chunk Panel

Panel hosting berbasis Go single binary untuk Linux. Mengelola user hosting, SFTP, file manager web, hosting static/PHP, app Node/Python, database MariaDB, dan subdomain self-service di bawah `chunk.my.id`.

Stack: **Gin** + `html/template` + **Tailwind CSS** + **Motion**. Asset CSS/JS di-build saat development/CI lalu di-embed ke binary.

Rencana lengkap: [PLAN.md](PLAN.md). Status: [PROGRESS.md](PROGRESS.md). Release terbaru: `v0.11.0`.

## Tentang Panel Ini

Chunk Panel adalah panel hosting mandiri untuk server Linux yang dijalankan sebagai root dengan systemd PID 1 dan cgroup v2. Panel menyediakan antarmuka web untuk admin dan user hosting, serta layanan SFTP embedded.

### Fitur Utama

- **Akun dan sesi**: login admin/user, session + CSRF. Akun user bisa login di beberapa perangkat sekaligus; logout di satu perangkat tidak mematikan sesi lain. Khusus admin, login baru otomatis menggantikan sesi admin lama. Admin punya halaman **Sesi Aktif** (`/admin/sessions`) dengan info IP, perangkat, waktu login, dan tombol paksa logout semua sesi user. CLI darurat: `sudo chunk-panel admin logout --username <user>`.
- **Monitoring dan limit**: monitoring RAM/CPU/disk/tasks per user (auto-refresh 5 detik di dashboard, fallback cgroup v2). Admin bisa mengatur limit `TasksMax` per user (32–4096).
- **Manajemen admin**: admin hanya mengelola user, kuota, monitoring, domain & situs (`/admin/sites`), sesi aktif (`/admin/sessions`), runtime (`/admin/runtimes`), dan update panel; fitur hosting hanya untuk role user.
- **Freeze dan hapus user**: menonaktifkan user membekukan proses lewat `systemctl freeze hosting-<user>.slice`; web/SFTP/login ditolak, data tetap tersimpan. Mengaktifkan kembali menjalankan `systemctl thaw`. Menghapus user membersihkan total: semua database MariaDB `cp_<user>_*` + akun DB, unit app/PHP, slice, config, socket, home, OS user, sesi, dan record panel.
- **Isolasi sistem**: OS user `web_<username>`, home `/home/hosting/<username>`, systemd slice `hosting-<username>.slice`.
- **File manager**: `/files` responsive + dark mode dengan sidebar folder & file tree, editor CodeMirror 6 (syntax highlight, search, Ctrl/Cmd+S), buat file baru, upload drag & drop multi-file, rename, hapus, extract zip, dan SFTP embedded port `2222`.
- **Site static/PHP dan framework**: `/sites` dengan label `<label>.chunk.my.id`; pilih versi PHP-FPM per situs (default 8.2–8.5), cek ketersediaan subdomain real-time. Preset framework: **Static**, **PHP Native**, **Laravel** (docroot `sites/<label>/public`), **CodeIgniter 4** (`sites/<label>/public`), **CodeIgniter 3** (root), dan **PHP Custom** (subfolder docroot relatif seperti `public`, `webroot`, atau `public_html`; kosong = root). Folder dasar situs tetap `sites/<label>`; `sites.doc_root` menyimpan docroot aktual; hapus situs menghapus seluruh folder `sites/<label>`.
- **Router situs dan proteksi file**: router menyajikan file static yang ada; untuk path PHP yang tidak ada, fallback ke `<docroot>/index.php`; directory index mencoba `index.php` lalu `index.html`; `.htaccess` diabaikan. Akses langsung ditolak untuk dotfile kecuali `.well-known`, `.env*`, `.git*`, `composer.json`/`composer.lock`, `artisan`, `package.json`/`package-lock.json`, `vendor/`, dan `node_modules/`; untuk CodeIgniter 3 juga ditolak `application/` dan `system/`.
- **Detail dan aksi situs**: halaman `/sites/detail?id=<id>` menyediakan **Composer Install** (`composer.json` di root situs), siapkan folder writable (Laravel `storage`/`bootstrap/cache`, CI4 `writable`, CI3 `application` cache/logs), aksi Laravel artisan (`key:generate`, `migrate`, `storage:link`, `optimize`, `optimize:clear`), kolom perintah PHP/framework generik, toggle queue worker dan scheduler, serta log. Semua aksi berjalan sebagai `web_<user>` lewat `systemd-run` (tanpa `runuser`), timeout 10 menit, status/log job disimpan di memori.
- **Queue dan scheduler Laravel**: unit systemd per situs `hosting-queue-<user>-<label>.service` dan `hosting-scheduler-<user>-<label>.service` + `.timer`; dibersihkan saat situs atau user dihapus. Migrasi `006_site_framework.sql` menambah `framework`, `queue_enabled`, dan `scheduler_enabled` ke tabel `sites`.
- **Kuota subdomain**: admin mengatur **Maks Subdomain** per user di detail user (0–50, default 5). Kuota berlaku gabungan untuk situs dan aplikasi. Pemakaian tampil di `/sites`, `/apps`, `/account`, dan daftar user admin.
- **Ganti subdomain**: user bisa mengganti label subdomain situs di `/sites` dan aplikasi di `/apps`; admin juga bisa mengganti dari detail user (`/admin/users/<username>`). Folder situs/app dan unit systemd ikut dipindah; kuota subdomain tidak dihitung ulang.
- **Limit bandwidth (khusus admin)**: admin mengatur **Limit Bandwidth (MB)** per user di detail user (0 = tanpa batas). Panel menghitung total byte masuk + keluar trafik situs/aplikasi user (tanpa periode/reset). Jika total melewati limit, daftar dan detail user admin menampilkan penanda **Lewat limit**; trafik tidak diblokir dan angka bandwidth tidak ditampilkan ke user.
- **App Node/Python/PHP CLI/Custom**: `/apps` dengan port `30000–39999`, systemd unit per app, pilih runtime Node.js (versi via nvm), Python (versi via uv), PHP CLI (versi PHP), atau Custom/System (`custom`, tanpa versi; menjalankan executable/script/binary apa pun yang tersedia di server atau diupload), start/stop/restart/log, reverse proxy + WebSocket. Python memakai venv `.venv` per app; Node memakai `node_modules` per app. Tombol **Install Dependencies** memasang `requirements.txt` (Python), `package.json` (Node), atau `composer.json` (PHP) sebagai user app; runtime custom tidak punya tombol dependency. Perilaku Node/Python/static lama tetap sama.
- **Runtime**: admin dapat install/hapus versi Node.js atau Python dan update tool uv/nvm langsung dari web (`/admin/runtimes`) dengan job background. Versi PHP tetap 8.2–8.5 saja; tidak ada UI admin untuk memasang bahasa baru/Ruby/Java/Go; runtime custom memakai tool yang sudah terpasang atau binary yang diupload.
- **Database**: MariaDB di `/databases`: kuota per user dari admin, akun `cp_<username>`, database `cp_<username>_<label>`, dan phpMyAdmin login manual di `db.chunk.my.id` tanpa token auto-login. Pemakaian disk user menghitung file home + ukuran database `cp_<username>_*` (data + index), dan ikut masuk pengecekan kuota disk.
- **Router host**: `panel.chunk.my.id` ke panel; `<label>.chunk.my.id` ke site/app; `db.chunk.my.id` ke phpMyAdmin; host asing/reserved/tak terdaftar 404. Record eksplisit `portofolio` dan `wirelab` tidak diubah.
- **Dokumentasi pengguna**: halaman publik `/docs` berisi panduan lengkap panel user (situs, Laravel, aplikasi, database, file manager/SFTP, akun, troubleshooting) dengan screenshot UI; ditautkan dari landing dan sidebar user.
- **Installer otomatis**: preflight, PHP multi-versi (Ondrej PPA / deb.sury.org) dengan package `bcmath` dan `opcache` bila tersedia, Node via nvm system-wide, Python via uv, Composer ke `/usr/local/bin/composer` dengan verifikasi sha256, `unzip`, `git`, cloudflared, Cloudflare Tunnel/DNS via API token, updater CLI + UI admin `/admin/update`, uninstaller, dan release GitHub Actions. Binary PHP CLI per versi (`php8.x`) ditemukan dan di-wrapper di `/etc/hosting-panel/php-bin/<versi>/php` untuk perintah situs/app.

Belum tersedia: uji installer di VM fresh dan kuota disk level kernel. CodeIgniter 3 yang butuh PHP <8.2 tidak didukung secara default karena PHP dibatasi 8.2–8.5.

## Kebutuhan

**Production:**

- Ubuntu 22.04/24.04/26.04 LTS atau Debian 12/13, `amd64`/`arm64`.
- systemd PID 1, cgroup v2, akses root, domain aktif di Cloudflare.

**Development:**

- Go 1.27.3 atau kompatibel (lihat `go.mod`), Node.js LTS + npm, `just` opsional.
- Tidak perlu CGO (SQLite memakai `modernc.org/sqlite`).

---

## Cara Install (Production)

Semua perintah install/update/uninstall dijalankan di server sebagai `root`/`sudo`.

### Install v0.11.0

```bash
curl -fsSL -o install.sh https://raw.githubusercontent.com/arief05652/chunk-panel/v0.11.0/install.sh
sudo bash install.sh --check
sudo bash install.sh
```

Non-interaktif:

```bash
printf 'password-admin-anda\n' | sudo bash install.sh --yes
```

Install interaktif: cukup jalankan installer, lalu paste API Token atau Tunnel Token Cloudflare saat diminta (input tersembunyi, tidak masuk history/log). Tekan Enter kosong untuk lanjut tanpa tunnel:

```bash
sudo bash install.sh
```

Atau non-interaktif lewat env (disarankan supaya token tidak terlihat di `ps`):

```bash
sudo CF_API_TOKEN="$CF_API_TOKEN" bash install.sh --yes
```

Yang dilakukan installer:

- Prompt token Cloudflare tersembunyi saat interaktif jika token belum diberikan; Enter kosong = skip tunnel, format salah = diminta paste ulang.
- Preflight distro/versi, systemd, cgroup v2, arsitektur, port, IP publik vs CGNAT/NAT, dukungan quota filesystem, dan izin token Cloudflare.
- Install package secara idempotent: PHP-FPM multi-versi + ekstensi termasuk `bcmath` dan `opcache` bila tersedia (Ondrej PPA di Ubuntu, deb.sury.org di Debian), Node.js via nvm system-wide di `/opt/nvm`, Python via uv di `/opt/uv/python`, Composer ke `/usr/local/bin/composer` dengan verifikasi sha256, `unzip`, `git`, dan `cloudflared`. Jika repo PHP belum menyediakan versi tertentu untuk distro (mis. Ubuntu 26.04/resolute), installer melewati versi itu dan memakai PHP bawaan distro.
- Download binary + checksum, config `0600`, systemd unit, bootstrap admin, dan self-check health/listener.
- Jika panel di-update lewat UI admin, jalankan juga `sudo bash install.sh --upgrade --yes` agar package baru seperti Composer, `unzip`, `bcmath`, dan `opcache` ikut terpasang.
- Setup Cloudflare API: zone/account, tunnel, token, ingress `panel` + `*` + fallback 404, DNS CNAME proxied, reserved label dari DNS existing, dan A record `sftp` jika IP publik langsung (bukan CGNAT/NAT).
- Jika tunnel gagal, panel tetap jalan di localhost dan installer mencetak cara mengulang.

Opsi utama: `--check`, `--upgrade`, `--uninstall`, `--yes`, `--domain`, `--panel-host`, `--http-addr`, `--sftp-port`, `--version`, `--cf-api-token`, `--reconfigure-tunnel`, `--force-dns`, `--admin-user`, `--php/--no-php`, `--node/--no-node`, `--python/--no-python`, `--node-version`.

Env: `CHUNK_PANEL_VERSION` (default `v0.11.0`), `CF_API_TOKEN`, `ADMIN_USERNAME`, `WHATSAPP_NUMBER`, `NODE_MAJOR`, `PHP_VERSIONS`, `NODE_VERSIONS`, `PYTHON_VERSIONS`, `CHUNK_PANEL_REPO`.

### Izin Token Cloudflare

Izin API token Cloudflare: **Account: Cloudflare Tunnel: Edit**, **Zone: DNS: Edit**, **Zone: Zone: Read**. Token API harus **API Token** Cloudflare (format baru `cfut_`/`cfat_` atau format lama 40 karakter), bukan Global API Key. Installer juga menerima **Tunnel Token** Cloudflare (base64 JSON berisi `a`/`t`/`s`, biasanya dari dashboard **Install connector**): token itu hanya dipakai untuk menjalankan `cloudflared`, sedangkan ingress/DNS publik harus diatur manual di dashboard Cloudflare. Token hanya dipakai saat install, tidak ditulis ke config/log. State tunnel non-rahasia di `/etc/hosting-panel/cloudflare.env`; token tunnel di `/etc/cloudflared/tunnel.env` mode `0600`. Saat `--upgrade`, token tidak diminta lagi jika tunnel sudah tersimpan.

### Akses Panel dari Laptop

```bash
ssh -L 8080:127.0.0.1:8080 user@IP_SERVER
# buka http://127.0.0.1:8080/login
```

### Operasional

```bash
sudo systemctl status hosting-panel
sudo journalctl -u hosting-panel -f
```

### Runtime Manual (Opsional)

Installer sudah memasang package runtime. Untuk memasang manual (atau jika memakai `--no-*`):

```bash
sudo apt-get update
sudo apt-get install -y php8.2-fpm php8.3-fpm php8.4-fpm php8.5-fpm \
  php8.2-cli php8.2-mbstring php8.2-xml php8.2-curl php8.2-zip php8.2-gd php8.2-mysql php8.2-sqlite3 php8.2-intl php8.2-bcmath php8.2-opcache \
  php8.3-cli php8.3-mbstring php8.3-xml php8.3-curl php8.3-zip php8.3-gd php8.3-mysql php8.3-sqlite3 php8.3-intl php8.3-bcmath php8.3-opcache \
  php8.4-cli php8.4-mbstring php8.4-xml php8.4-curl php8.4-zip php8.4-gd php8.4-mysql php8.4-sqlite3 php8.4-intl php8.4-bcmath php8.4-opcache \
  php8.5-cli php8.5-mbstring php8.5-xml php8.5-curl php8.5-zip php8.5-gd php8.5-mysql php8.5-sqlite3 php8.5-intl php8.5-bcmath php8.5-opcache \
  python3 python3-venv python3-pip unzip git
# Composer (installer memverifikasi sha256):
cd /tmp
sudo curl -fsSL --connect-timeout 15 --max-time 120 -o composer.phar https://getcomposer.org/download/latest-stable/composer.phar
sudo curl -fsSL --connect-timeout 15 --max-time 30 -o composer.phar.sha256sum https://getcomposer.org/download/latest-stable/composer.phar.sha256sum
sha256sum -c composer.phar.sha256sum
sudo install -m 0755 composer.phar /usr/local/bin/composer
# Node via nvm system-wide:
sudo NVM_DIR=/opt/nvm bash -c 'curl -fsSL https://raw.githubusercontent.com/nvm-sh/nvm/v0.40.1/install.sh | bash'
sudo NVM_DIR=/opt/nvm bash -c '. /opt/nvm/nvm.sh && nvm install 20 && nvm install 22 && nvm install 24'
# Python via uv:
curl -LsSf https://astral.sh/uv/install.sh | sudo env UV_INSTALL_DIR=/usr/local/bin sh
sudo UV_PYTHON_INSTALL_DIR=/opt/uv/python uv python install 3.11 3.12 3.13
```

---

## Cara Update

Dari UI: menu **Update Panel** (`/admin/update`) -> **Cek Update** -> **Update**.

Dari SSH:

```bash
sudo chunk-panel update --check
sudo chunk-panel update --yes
sudo chunk-panel update --version v0.11.0 --yes
sudo chunk-panel update --dry-run
```

Update manual tanpa helper (server lama): jalankan installer mode upgrade sekali.

```bash
curl -fsSL -o install.sh https://raw.githubusercontent.com/arief05652/chunk-panel/main/install.sh
sudo bash install.sh --upgrade --yes
```

---

## Cara Uninstall

```bash
sudo chunk-panel uninstall --dry-run
sudo chunk-panel uninstall
# alias dari installer:
sudo bash install.sh --uninstall --dry-run
```

Default: hapus service/unit/slice/PHP/app service+config/binary/config, cloudflared yang dikelola panel (`cloudflared.service`, `/etc/cloudflared/tunnel.env`, `cloudflare.env`), serta semua database MariaDB panel `cp_*` dan akun `cp_*@localhost`. Data panel, home hosting, OS user `web_*`, dan key `db.key`/`sso.key` tetap disimpan. Tunnel/DNS remote di Cloudflare tidak dihapus otomatis.

Purge total data panel:

```bash
sudo chunk-panel uninstall --purge
```

`--purge` menghapus data panel, home hosting, dan OS user `web_*` (database MariaDB panel sudah dihapus juga di mode default). Konfirmasi ketik `PURGE`; non-interaktif: `--purge --yes`.

---

## Backup dan Restore

Panduan lengkap: [docs/backup-restore.md](docs/backup-restore.md). Backup mencakup config, database, home user, unit systemd, dan token tunnel; restore wajib memperbaiki ownership `web_<username>` dan mode file rahasia `0600`.

---

## Cloudflare Tunnel

### Otomatis via Installer

Cukup jalankan installer dengan `CF_API_TOKEN` (atau `--cf-api-token`). Installer membuat/memakai tunnel `hosting-panel-*`, mengatur ingress `panel.<domain>` + `*.<domain>` ke panel, upsert CNAME proxied, dan mereservasi label DNS existing. Jika record `panel`/`*` bentrok, installer berhenti; gunakan `--force-dns` hanya setelah backup DNS.

Jika yang Anda punya **Tunnel Token** (bukan API Token), installer tetap bisa dipakai: paste token itu di prompt yang sama. Installer menulis `/etc/cloudflared/tunnel.env`, memasang service `cloudflared`, tetapi **tidak** bisa mengubah ingress/DNS lewat API. Tambahkan Public Hostname di dashboard Cloudflare untuk `panel.<domain>` dan `*.<domain>` ke `http://127.0.0.1:8080`, atau arahkan CNAME `panel` dan `*` ke `<TUNNEL_ID>.cfargotunnel.com` (proxied). Untuk mengulang setup:

```bash
sudo bash install.sh --upgrade --reconfigure-tunnel --cf-api-token "$CF_API_TOKEN" --yes
```

Label DNS existing disimpan ke `RESERVED_SUBDOMAINS` di config; label itu tidak bisa dipakai site/app dan host-nya 404.

### Manual

Panduan lengkap: [docs/cloudflare-tunnel.md](docs/cloudflare-tunnel.md). Config contoh: [deploy/cloudflared/config.yml.example](deploy/cloudflared/config.yml.example).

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

Ingress: `panel.chunk.my.id` dan `*.chunk.my.id` -> `http://127.0.0.1:8080`, fallback `http_status:404`.

DNS Cloudflare: CNAME `panel` dan `*` ke `<TUNNEL_ID>.cfargotunnel.com` (proxied). **Jangan sentuh record eksplisit `portofolio` dan `wirelab`**; record eksplisit menang atas wildcard. Wildcard TLS hanya satu level; `a.b.chunk.my.id` ditolak 404.

---

## Menjalankan Lokal (Development)

```bash
just deps
just css
just js
```

Atau tanpa `just`:

```bash
go mod download
npm ci
npm run build:css
npm run build:js
```

Local non-root (memakai `.local/data` dan `.local/hosting`, HTTP `127.0.0.1:8080`, SFTP `127.0.0.1:2222`):

```bash
./run-local.sh admin create --username admin
./run-local.sh
```

Atau manual:

```bash
export DATA_DIR="$PWD/data"
export HOSTING_ROOT="$PWD/data/homes"
just admin-create admin
just run
```

Development live reload:

```bash
just dev
```

Buka `http://127.0.0.1:8080/` atau `/login`. Cek health:

```bash
curl http://127.0.0.1:8080/healthz
# {"status":"ok"}
```

Reset password:

```bash
just admin-reset-password admin
# non-interaktif:
printf '%s\n' 'passwordbaru123' | go run ./cmd/panel admin reset-password --username admin
```

Catatan lokal: membuat user dan menerapkan limit butuh root karena memanggil `useradd`/`systemctl`. Di local non-root, UI tetap bisa dibuka tetapi aksi tersebut gagal dengan pesan error.

### SFTP

SFTP server (port `2222`, bukan lewat Cloudflare Tunnel):

```bash
# Lokal:
sftp -P 2222 admin@127.0.0.1

# Dari LAN yang sama dengan server:
sftp -P 2222 <username>@192.168.1.100

# Dari internet (butuh port forward router TCP 2222 -> 192.168.1.100:2222):
sftp -P 2222 <username>@114.12.2.173
# atau jika DNS A sftp.chunk.my.id (DNS-only, bukan proxied) sudah mengarah ke IP publik:
sftp -P 2222 <username>@sftp.chunk.my.id
```

FileZilla/WinSCP: protokol **SFTP**, host server, port `2222`, username/password panel. Server ini di belakang NAT, jadi installer tidak membuat A record `sftp`; buat manual di Cloudflare (DNS-only) setelah port forward siap.

---

## Konfigurasi

Urutan: default -> file config (`--config <path>` atau `/etc/hosting-panel/config.env` jika ada) -> environment variable.

| Variable | Default | Keterangan |
| --- | --- | --- |
| `DOMAIN` | `chunk.my.id` | Domain utama subdomain user. |
| `PANEL_HOST` | `panel.chunk.my.id` | Hostname panel. |
| `HTTP_ADDR` | `127.0.0.1:8080` | Listen HTTP panel. |
| `SFTP_ADDR` | `0.0.0.0:2222` | Listen SFTP embedded. |
| `DATA_DIR` | `/var/lib/hosting-panel` | Database dan data panel. |
| `HOSTING_ROOT` | `/home/hosting` | Home semua user hosting. |
| `WHATSAPP_NUMBER` | `6281234567890` | Nomor CTA WhatsApp. Placeholder, ganti sebelum publik. |
| `DEV_MODE` | `false` | Live reload development. Jangan aktifkan di production. |
| `PORT_RANGE` | `30000-39999` | Range port app user. |
| `RESERVED_SUBDOMAINS` | kosong | Daftar label dipisah koma yang direservasi tambahan (diisi installer dari record DNS existing). |
| `DB_KEY_PATH` | `/etc/hosting-panel/db.key` | Key AES-GCM untuk enkripsi password MariaDB user. |
| `SSO_KEY_PATH` | `/etc/hosting-panel/sso.key` | Shared secret exchange token SSO phpMyAdmin. |
| `PHPMYADMIN_ROOT` | `/usr/share/phpmyadmin` | Root file phpMyAdmin. |
| `PHPMYADMIN_SOCKET` | `/run/hosting-phpmyadmin/phpmyadmin.sock` | Socket PHP-FPM khusus phpMyAdmin. |

Contoh:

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

---

## CLI

```text
usage: chunk-panel <command> [flags]

commands:
  serve                          jalankan panel HTTP
  admin create                   buat admin pertama
  admin reset-password           reset password user
  admin logout                   paksa logout / cabut sesi user
  update                         update panel ke release terbaru
  uninstall                      uninstall panel (opsi --purge)
  version                        tampilkan versi
```

Password dibaca dari stdin. Di terminal diminta dua kali tanpa echo; di pipe/script baris pertama dipakai.

---

## Testing

Lokal/CI:

```bash
just check
# atau manual:
npm run build:css
npm run build:js
go test ./...
go vet ./...
```

Test race + cek script + test logika installer:

```bash
go test -race ./internal/web ./internal/fastcgi ./internal/system ./internal/files ./internal/sftpserver
bash -n install.sh run-local.sh
bash tests/installer_test.sh
```

Test browser Playwright (fixture lokal, tanpa root):

```bash
npx playwright install chromium
npm run test:e2e
```

Mode live opsional (kredensial lewat environment variable):

```bash
E2E_BASE_URL=https://panel.chunk.my.id E2E_USERNAME=alice E2E_PASSWORD='...' E2E_SITE_ID=1 npm run test:e2e
```

Saat ini `go test ./...` mencakup 147 test di 13 paket dan `bash tests/installer_test.sh` mencakup 73 test. Preflight installer di server (tidak mengubah sistem):

```bash
sudo bash install.sh --check
sudo CF_API_TOKEN="$CF_API_TOKEN" bash install.sh --check
```

Server setelah install/update:

```bash
/usr/local/bin/chunk-panel version
sudo systemctl status hosting-panel --no-pager
curl -fsS http://127.0.0.1:8080/healthz
```

Tes host routing:

```bash
curl -fsS -H 'Host: panel.chunk.my.id' http://127.0.0.1:8080/healthz
curl -sS -o /dev/null -w '%{http_code}\n' -H 'Host: tidakada.chunk.my.id' http://127.0.0.1:8080/
curl -sS -o /dev/null -w '%{http_code}\n' -H 'Host: portofolio.chunk.my.id' http://127.0.0.1:8080/
curl -sS -o /dev/null -w '%{http_code}\n' -H 'Host: wirelab.chunk.my.id' http://127.0.0.1:8080/
# expected: healthz 200, sisanya 404
```

Tes app Node (ganti `alice` sesuai user):

```bash
sudo install -d -o web_alice -g web_alice /home/hosting/alice/apps/nodeapp
sudo tee /home/hosting/alice/apps/nodeapp/server.js >/dev/null <<'EOF'
const http = require("http");
http.createServer((req, res) => res.end("node-ok")).listen(Number(process.env.PORT), process.env.HOST);
EOF
sudo chown web_alice:web_alice /home/hosting/alice/apps/nodeapp/server.js
```

Buat app di `/apps`: label `nodeapp`, workdir `apps/nodeapp`, command `node server.js`. Lalu:

```bash
curl -i -H 'Host: nodeapp.chunk.my.id' http://127.0.0.1:8080/
systemctl status hosting-app-alice-nodeapp.service --no-pager
journalctl -u hosting-app-alice-nodeapp.service -n 50 --no-pager
```

Stop app -> curl harus `502`. Start/restart -> `200`.

Tes app Python:

```bash
sudo install -d -o web_alice -g web_alice /home/hosting/alice/apps/pyapp
sudo tee /home/hosting/alice/apps/pyapp/app.py >/dev/null <<'EOF'
import os
from http.server import BaseHTTPRequestHandler, HTTPServer

class Handler(BaseHTTPRequestHandler):
    def do_GET(self):
        self.send_response(200)
        self.end_headers()
        self.wfile.write(b"python-ok")
    def log_message(self, *args):
        pass

HTTPServer((os.environ["HOST"], int(os.environ["PORT"])), Handler).serve_forever()
EOF
sudo chown web_alice:web_alice /home/hosting/alice/apps/pyapp/app.py
```

Buat app label `pyapp`, workdir `apps/pyapp`, command `python3 app.py`, lalu curl Host `pyapp.chunk.my.id`.

Tes PHP: buat site PHP di `/sites`, isi `index.php`, lalu:

```bash
curl -i -H 'Host: situsphp.chunk.my.id' http://127.0.0.1:8080/
systemctl status hosting-php-alice-8.3.service --no-pager
```

Tes HTTPS via Cloudflare:

```bash
curl -fsS https://panel.chunk.my.id/healthz
curl -fsS https://nodeapp.chunk.my.id/
curl -sS -o /dev/null -w '%{http_code}\n' https://tidakada.chunk.my.id/
curl -sS -o /dev/null -w '%{http_code}\n' https://portofolio.chunk.my.id/
curl -sS -o /dev/null -w '%{http_code}\n' https://wirelab.chunk.my.id/
ss -ltnp | grep ':8080'   # harus 127.0.0.1:8080
```

Cek uninstaller:

```bash
sudo chunk-panel uninstall --dry-run
```

---

## Troubleshooting

**Gagal membuat direktori `/var/lib/hosting-panel` / permission denied**
Local run: set `DATA_DIR` dan `HOSTING_ROOT` ke folder yang bisa ditulis, atau pakai `./run-local.sh`.

**Gagal membuat user atau menerapkan limit**
Butuh root + `useradd` + `systemctl`. Jalankan sebagai root di server, atau uji di VM Ubuntu/Debian.

**Preflight installer gagal di cek systemd**
Pastikan systemd PID 1 (`cat /proc/1/comm` = `systemd`) dan `/run/systemd/system` ada. Installer `v0.11.0` sudah memakai cek direktori yang benar.

**Tidak mau ketik token di command line**
Jalankan `sudo bash install.sh` biasa, lalu paste token saat installer meminta. Input tidak ditampilkan dan tidak disimpan. Jangan taruh token di `.bashrc`.

**Preflight Cloudflare gagal (token salah / izin kurang / DNS bentrok)**
Pastikan yang dipakai adalah **API Token** Cloudflare (format baru `cfut_`/`cfat_` atau format lama 40 karakter, bukan Global API Key atau tunnel token), aktif, dan punya izin Account Cloudflare Tunnel Edit, Zone DNS Edit, Zone Zone Read. Cek tanpa mengubah sistem: `sudo CF_API_TOKEN="$CF_API_TOKEN" bash install.sh --check`. Jika record `panel`/`*` bentrok, backup record lalu jalankan dengan `--force-dns`; untuk mengulang setup: `--upgrade --reconfigure-tunnel`. Log error tidak pernah memuat token.

**IP publik terdeteksi CGNAT/NAT**
Installer tetap lanjut dan hanya melewati A record `sftp`. SFTP butuh port forward/relay manual di router atau server. Tunnel HTTP/HTTPS tetap jalan.

**Quota filesystem tidak didukung**
Installer memberi warning dan panel memakai fallback pemakaian disk level panel/SFTP. Jika filesystem mendukung quota kernel (ext4 `usrquota` atau xfs `prjquota`/`uquota`), panel menerapkan `setquota`/`xfs_quota` per user dan tetap mengecek kuota byte di panel/SFTP.

**cloudflared gagal start / tunnel belum aktif**
Cek `systemctl status cloudflared`, `journalctl -u cloudflared -n 100`, dan file `/etc/cloudflared/tunnel.env` (mode `0600`). Ulangi setup dengan `sudo bash install.sh --upgrade --reconfigure-tunnel --cf-api-token "$CF_API_TOKEN" --yes`.

**Site PHP 502 atau gagal dibuat**
Pastikan versi PHP yang dipilih terpasang. Cek `systemctl status hosting-php-<username>-<versi>.service` (site lama tanpa versi memakai `hosting-php@<username>.service`), log `/home/hosting/<username>/.php-logs/fpm.log`, dan socket `/run/hosting-php/<username>-<versi>.sock` (legacy: `/run/hosting-php/<username>.sock`). Jika error `Permission denied` pada `/etc/hosting-panel/php`, jalankan `sudo bash install.sh --upgrade --yes` agar migrasi permission ikut diterapkan.

**Aksi framework/Composer gagal**
Pastikan `composer.json` ada di root situs `sites/<label>`, versi PHP CLI terpasang (`/etc/hosting-panel/php-bin/<versi>/php`), dan aksi dijalankan dari `/sites/detail?id=<id>`. Aksi berjalan sebagai `web_<user>` lewat `systemd-run` dengan timeout 10 menit; cek status/log job di halaman detail. Ingat hapus situs menghapus seluruh folder `sites/<label>`.

**App PHP CLI atau Custom gagal**
Runtime PHP CLI membutuhkan package `php8.x-cli` terpasang. Runtime Custom tidak memakai versi dan tidak punya tombol Install Dependencies; pastikan command/executable tersedia di server atau binary sudah diupload ke home user. Untuk CodeIgniter 3 yang membutuhkan PHP <8.2, gunakan PHP Custom/manual karena panel hanya mendukung PHP 8.2–8.5.

**Versi PHP/Node/Python tidak muncul di form**
Pastikan runtime terpasang: `ls /usr/sbin/php-fpm*` untuk PHP, `ls /opt/nvm/versions/node` untuk Node, dan `ls /opt/uv/python` untuk Python. Ulangi installer mode upgrade dengan `sudo bash install.sh --upgrade --yes`.

**Admin ingin memantau domain semua user**
Buka menu **Domain & Situs** (`/admin/sites`). Ringkasan jumlah domain ada di dashboard admin dan daftar domain per user ada di detail user.

**Error `runuser: cannot set user id: Operation not permitted` saat buat app Python**
Update ke `v0.9.4` atau lebih baru. Versi itu menjalankan venv/install dependency lewat `systemd-run` sebagai user `web_<username>`, bukan `runuser`.

**Install dependency Python/Node gagal**
Pastikan `requirements.txt` (Python) atau `package.json` (Node) ada di working directory app. Klik **Install Dependencies** di `/apps`; status dan log ada di baris aplikasi. Install berjalan sebagai user `web_<username>`, bukan root.

**App 502 atau tidak mau jalan**
Cek `systemctl status hosting-app-<user>-<label>.service`, `journalctl -u hosting-app-<user>-<label>.service -n 100`, script `/etc/hosting-panel/apps/<user>/<label>.sh`, workdir, dan start command. Pastikan app listen di `HOST=127.0.0.1` dan `PORT` dari environment.

**Sesi aktif di beberapa perangkat**
Akun user boleh punya beberapa sesi aktif sekaligus. Untuk memaksa logout semua perangkat, admin membuka menu **Sesi Aktif** (`/admin/sessions`) lalu klik **Paksa Logout**, atau jalankan di server: `sudo chunk-panel admin logout --username <user>`. Login admin baru otomatis menggantikan sesi admin lama.

**User nonaktif / freeze**
User nonaktif tetap tercatat dan domainnya muncul di `/admin/sites` dengan status pemilik nonaktif. Proses dibekukan dengan `systemctl freeze hosting-<user>.slice`. Untuk mencairkan manual: `sudo systemctl thaw hosting-<user>.slice`.

**Install/update runtime dari web**
Buka **Runtime** (`/admin/runtimes`). Install Node.js/Python baru, hapus versi yang tidak dipakai, atau update uv/nvm. Proses berjalan background; log ada di `/var/lib/hosting-panel/runtime.log`. Jika tombol uninstall ditolak, versi masih dipakai aplikasi atau merupakan versi terakhir.

**Hapus user gagal sebagian**
Hapus user bersifat idempotent. Jika muncul pesan "Gagal menghapus tuntas", perbaiki error yang tertulis (mis. MariaDB mati) lalu ulangi hapus; data yang sudah terhapus aman dilewati.

**Port 8080 sudah dipakai**
Set `HTTP_ADDR=127.0.0.1:8081`, lalu restart.

**Lupa password**
`chunk-panel admin reset-password --username <nama>` (atau `go run ./cmd/panel ...` di lokal).

**Login selalu kembali ke halaman login**
Pastikan cookie diterima browser. Di HTTP lokal cookie tidak `Secure`; di HTTPS/Cloudflare cookie `Secure` karena `X-Forwarded-Proto: https`.

**Config tidak terbaca**
Cek `--config <path>` atau environment variable. File default hanya dibaca jika `/etc/hosting-panel/config.env` ada.

**CSS tidak berubah setelah edit template**
Jalankan `just css` / `npm run build:css`, lalu restart panel.

**`just` tidak ditemukan**
Install `just` dari package manager, atau jalankan perintah `npm`/`go` manual.

**Tombol WhatsApp masih placeholder**
Set `WHATSAPP_NUMBER` ke nomor asli, lalu restart panel.

**Cloudflare 502/530 atau subdomain 404**
Cek `systemctl status cloudflared`, `journalctl -u cloudflared -n 100`, ingress harus ke `http://127.0.0.1:8080`. Pastikan label terdaftar di `/sites` atau `/apps` dan user tidak disabled. Pastikan record `portofolio`/`wirelab` tetap eksplisit dan tidak tertimpa wildcard.

**SFTP tidak bisa diakses**
Pastikan service listen di port `2222` (`ss -ltnp | grep ':2222'`), firewall/security group membuka port tersebut, dan user tidak disabled. Login memakai kredensial panel.

**Menu Update Panel tidak aktif**
Binary `/usr/local/bin/chunk-panel` belum terpasang atau tidak executable. Jalankan installer mode upgrade (`install.sh --upgrade --yes`), lalu menu UI aktif.

---

## Roadmap

| Fase | Status |
| --- | --- |
| 1. Skeleton dan CLI | Selesai |
| 2. User dan limit | Selesai |
| 3. File manager dan SFTP | Selesai |
| 4. PHP hosting | Selesai |
| 5. App hosting | Selesai |
| 6. Router Host dan tunnel manual | Selesai |
| 7. Installer dan release | Sebagian (uji VM fresh belum) |
| 8. Kuota, hardening, dokumentasi | Selesai (hardening + backup/restore; kuota kernel butuh filesystem ber-quota) |

Catatan production: jangan aktifkan `DEV_MODE=1`. Port `8080` hanya listen di `127.0.0.1`; port SFTP `2222` perlu dibuka di firewall/security group.

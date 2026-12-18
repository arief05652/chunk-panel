# Chunk Panel

Panel hosting berbasis Go single binary untuk server Linux. Chunk Panel dirancang untuk mengelola user hosting, SFTP per user, file manager web, hosting PHP, hosting aplikasi Node/Python, dan subdomain self-service di bawah domain `chunk.my.id`.

Stack web: **Gin** + `html/template` + **Tailwind CSS** + **Motion** (animasi landing page). CSS dan JavaScript di-build saat development/CI lalu di-embed ke binary Go, jadi runtime tetap satu binary tanpa Node.

Rencana lengkap ada di [PLAN.md](PLAN.md), status pengerjaan ada di [PROGRESS.md](PROGRESS.md).

## Status Saat Ini

**Fase 1 — Skeleton dan CLI selesai. Fase 2 — User dan limit selesai. Fase 3 — File manager dan SFTP selesai.**

Yang sudah jalan:

- Config loader dari file `.env` dan environment variable.
- SQLite embedded dengan migrasi otomatis.
- Password hashing bcrypt, session cookie, dan CSRF protection.
- Landing page publik di `/` dengan penjelasan service, fitur, cara mulai, FAQ, CTA WhatsApp, dan animasi Motion (scroll reveal, parallax, tilt, marquee, FAQ halus).
- Mode development `just dev` dengan live reload: perubahan Go, template, CSS, atau JS membangun ulang asset + binary, restart server, dan reload browser otomatis.
- Halaman login di `/login`, dashboard panel di `/dashboard`, dan halaman akun di `/account`.
- Pembelian/akun dibuat manual oleh admin setelah user menghubungi WhatsApp. Tidak ada halaman register.
- Halaman admin untuk membuat user, mengubah limit RAM/CPU, reset password, serta disable/enable user.
- Provisioning OS user `web_<username>` dan home `/home/hosting/<username>` mode `0750`.
- Systemd slice per user `hosting-<username>.slice` dengan `MemoryMax`, `CPUQuota`, dan `TasksMax`.
- File manager web di `/files`: list, buat folder, upload, download, rename, hapus, edit teks maksimal 1 MB, extract zip dengan validasi zip-slip, cek kuota, dan lock per user.
- Layer file aman memakai `os.Root` dengan validasi path, penolakan symlink keluar home, dan `chown` ke OS user `web_<username>`.
- SFTP server embedded di `SFTP_ADDR` (default `0.0.0.0:2222`): password auth dari database panel, user disabled ditolak, hanya subsystem SFTP, jail ke home user, dan rate limit login per IP/username.
- Host key ed25519 dibuat sekali di `$DATA_DIR/ssh_host_ed25519_key` mode `0600`.
- Validasi username, subdomain reserved, dan limit resource.
- CLI `serve`, `admin create`, `admin reset-password`, dan `version`.
- Endpoint `GET /healthz`.

Catatan: membuat user dan menerapkan limit membutuhkan akses root di Linux karena memanggil `useradd`, `install`, dan `systemctl daemon-reload`. Di local run tanpa root, halaman admin tetap bisa dibuka tetapi aksi tersebut akan gagal dengan pesan error. `admin create` dijalankan sebagai root juga memprovision OS user admin; di local non-root, file manager memakai UID/GID user yang menjalankan panel. Admin yang dibuat sebelum Fase 3 perlu OS user `web_<username>` agar file manager dan SFTP bisa menulis file.

Yang belum tersedia:

- Hosting PHP, app Node/Python, dan reverse proxy.
- Cloudflare Tunnel otomatis dan installer `install.sh`.

Jangan pakai URL installer di rencana sebelum Fase 7 selesai. Installer belum ada.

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

Buka `http://127.0.0.1:8080/` untuk landing page, lalu klik **Masuk ke akun** atau buka `http://127.0.0.1:8080/login`. Login dengan admin yang dibuat. Cek health:

```bash
curl http://127.0.0.1:8080/healthz
# {"status":"ok"}
```

Setelah login, panel ada di `/dashboard`. Admin bisa membuka menu **Kelola User** untuk membuat user, mengubah limit RAM/CPU, reset password, dan disable/enable user. Menu **File** membuka file manager di `/files`, dan menu **Akun** menampilkan limit user dan info SFTP.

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
| `PORT_RANGE` | `30000-39999` | Range port untuk app user (Fase 5). |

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

## Test

```bash
just check
# atau:
npm run build:css
npm run build:js
go test ./...
go vet ./...
```

Test saat ini mencakup config loader, password hashing dan token, validasi username/subdomain/limit, healthz, login, CSRF, session, dashboard, logout, halaman akun, landing page beserta asset JS, lifecycle user admin (buat, limit, reset password, disable/enable, self-disable ditolak), rollback saat provisioning gagal, provisioning OS user dan slice systemd dengan fake runner, file manager web (upload, edit, rename, hapus, extract zip, kuota, CSRF, traversal, isolasi user), layer file aman (`os.Root`, symlink escape, quota, lock), serta SFTP (host key, auth DB, disabled user, operasi file, jail, kuota, hanya subsystem SFTP, rate limit).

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
  internal/files/                layer file aman (os.Root, path, chown, kuota, lock, zip)
  internal/store/                query user dan session
  internal/system/               provisioning OS user dan systemd slice
  internal/sftpserver/           SSH/SFTP server embedded, host key, rate limit, handler
  internal/validate/             validasi username, subdomain, limit
  internal/web/                  handler Gin, middleware, template, static asset
  internal/web/src/app.css       source Tailwind CSS
  internal/web/src/app.js        source animasi Motion landing page
  internal/web/templates/        layout, landing, login, dashboard, akun, files, admin
  internal/web/static/style.css  hasil build Tailwind (di-embed)
  internal/web/static/app.js     hasil bundle Motion + esbuild (di-embed)
  package.json                   script build Tailwind dan JavaScript
  package-lock.json              lockfile npm
  .air.toml                      konfigurasi live reload development (Air)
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
| 4. PHP hosting | Belum mulai |
| 5. App hosting | Belum mulai |
| 6. Router Host dan tunnel manual | Belum mulai |
| 7. Installer dan release | Belum mulai |
| 8. Kuota, hardening, dokumentasi | Belum mulai |

Detail tugas ada di [PROGRESS.md](PROGRESS.md).

## Troubleshooting

**Gagal membuat direktori `/var/lib/hosting-panel` atau permission denied**

Untuk local run, set `DATA_DIR` dan `HOSTING_ROOT` ke folder yang bisa ditulis seperti di bagian Menjalankan Lokal.

**Gagal membuat user atau menerapkan limit dari halaman admin**

Aksi ini membutuhkan root dan Linux dengan `useradd` serta `systemctl`. Jalankan panel sebagai root di server, atau uji alur user di VM/server Ubuntu/Debian. Di local non-root, error akan ditampilkan di halaman admin.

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

# Chunk Panel — Progress

Referensi rencana: [PLAN.md](PLAN.md)

Terakhir diperbarui: 2026-12-18

## Ringkasan

- Fase aktif: **Fase 4 — PHP hosting**
- Progress keseluruhan: **33/72 tugas (46%)**
- Status: Fase 1, 2, dan 3 selesai. Manajemen user, provisioning OS user, systemd slice, halaman akun, file manager web, SFTP embedded, test, dan README sudah siap. Stack web memakai Gin + Tailwind CSS + `html/template` + Motion, task runner `justfile`, landing page publik di `/` dengan animasi Motion, dashboard di `/dashboard`, dan CTA WhatsApp. Development lokal memakai `just dev` dengan Air + live reload browser. Validasi systemd/OS user asli dan SFTP di server menunggu server.

| Fase | Status | Progress |
| --- | --- | --- |
| 1. Skeleton dan CLI | Selesai | 12/12 |
| 2. User dan limit | Selesai | 10/10 |
| 3. File manager dan SFTP | Selesai | 11/11 |
| 4. PHP hosting | Belum mulai | 0/10 |
| 5. App hosting | Belum mulai | 0/6 |
| 6. Router Host dan tunnel manual | Belum mulai | 0/4 |
| 7. Installer dan release | Belum mulai | 0/12 |
| 8. Kuota, hardening, dokumentasi | Belum mulai | 0/7 |

Legenda: `[x]` selesai, `[ ]` belum selesai.

## Fase 1 — Skeleton dan CLI

Target: binary bisa jalan, config terbaca, SQLite dan auth aktif, admin bisa dibuat, `/healthz` merespons.

- [x] Init module Go `github.com/arief05652/chunk-panel` dan dependency inti (`modernc.org/sqlite`, `github.com/pkg/sftp`, `golang.org/x/crypto`)
- [x] Skeleton `cmd/panel` dengan subcommand `version`
- [x] Config loader dari env/file (`DOMAIN`, `PANEL_HOST`, `HTTP_ADDR`, `SFTP_ADDR`, `DATA_DIR`, `HOSTING_ROOT`, `PORT_RANGE`)
- [x] Setup SQLite dan migrasi awal (`users`, `sessions`, `sites`, `apps`, `settings`)
- [x] Password hashing dan auth admin
- [x] Session cookie dan CSRF protection
- [x] Layout UI dasar dengan `html/template` dan static asset embed
- [x] Halaman login dan logout
- [x] Subcommand `serve` dengan HTTP server
- [x] Subcommand `admin create` dan reset password
- [x] Endpoint `/healthz`
- [x] Unit test awal (config, auth, CSRF) dan build check

## Fase 2 — User dan limit

Target: admin bisa membuat dan mengelola user, OS user dan home dibuat, limit RAM/CPU berlaku lewat systemd slice.

- [x] Model dan query user: list, create, update limit, disable/enable
- [x] Validasi username ketat dan daftar reserved
- [x] Provision OS user `web_<username>` dan home `0750`
- [x] Disable/enable user dan blokir login
- [x] Reset password
- [x] Generate dan terapkan systemd slice per user (`MemoryMax`, `CPUQuota`, `TasksMax`)
- [x] Update limit dari panel (tulis ulang slice dan `systemctl daemon-reload`)
- [x] Halaman admin kelola user
- [x] Halaman akun user berisi info SFTP
- [x] Test: user disabled ditolak, slice limit ditulis dan diuji dengan fake runner

## Fase 3 — File manager dan SFTP

Target: user bisa upload dan mengelola file lewat web dan SFTP, terisolasi di home masing-masing.

- [x] Layer file aman dengan `os.Root`, validasi path, dan `chown` ke user
- [x] Operasi dasar: list, stat, mkdir, rename, delete, edit teks
- [x] Upload/download web dan batas ukuran
- [x] Cek kuota dan lock per user
- [x] UI file manager
- [x] Host key ed25519 dibuat di data dir
- [x] SSH server: password auth dari DB, tolak user disabled, hanya subsystem SFTP
- [x] Handler SFTP jailed ke home user
- [x] Rate limit login SFTP per IP dan username
- [x] Extract zip opsional dengan validasi zip-slip
- [x] Test: traversal, symlink escape, akses lintas user, klien `sftp`/FileZilla

## Fase 4 — PHP hosting

Target: user bisa membuat site static/PHP dengan subdomain sendiri dan PHP berjalan sebagai OS user masing-masing.

- [ ] Model site static/PHP
- [ ] Manajemen site: create/delete, validasi label, cek reserved dan DNS yang sudah ada
- [ ] Unit template `hosting-php@<user>.service`
- [ ] Generator config PHP-FPM per user (socket, pool, `php.ini`)
- [ ] Start/reload FPM via systemd dan deteksi binary `php-fpm` distro
- [ ] Host router: `panel.chunk.my.id` dan `<label>.chunk.my.id`, 404 untuk label tak terdaftar
- [ ] Static file server untuk site
- [ ] FastCGI client ke socket PHP-FPM
- [ ] Fallback ke `index.php`
- [ ] Test: PHP site tampil, isolasi user, limit resource

## Fase 5 — App hosting

Target: user bisa menjalankan app Node/Python lewat systemd dan diakses lewat subdomain.

- [ ] Model app dan alokasi port `30000–39999`
- [ ] Generator systemd unit app (`User`, `Slice`, hardening, env/run script)
- [ ] Kontrol start, stop, restart, status, dan log journald
- [ ] Reverse proxy per Host ke `127.0.0.1:<port>`, termasuk WebSocket
- [ ] UI manajemen app
- [ ] Test: app Node, app Python, WebSocket, app mati mengembalikan 502

## Fase 6 — Router Host dan tunnel manual

Target: routing Host berjalan dan bisa diuji dulu dengan config cloudflared manual sebelum installer otomatis.

- [ ] Middleware normalisasi Host dan registry site
- [ ] Config cloudflared manual: `panel.chunk.my.id`, `*.chunk.my.id`, fallback 404
- [ ] Panduan DNS wildcard dan record `portofolio`/`wirelab`
- [ ] Verifikasi HTTPS panel, subdomain user, dan 404 label tak terdaftar

## Fase 7 — Installer dan release

Target: `curl` installer di server Ubuntu/Debian yang didukung memasang semuanya otomatis, termasuk tunnel Cloudflare via API token.

- [ ] `install.sh` dengan strict mode, logging, trap, prompt `/dev/tty`
- [ ] Deteksi distro/versi, systemd, cgroup v2, dan arsitektur
- [ ] Preflight port, IP publik vs CGNAT, quota filesystem, dan izin token Cloudflare
- [ ] Install package PHP/Node/Python/cloudflared secara idempotent
- [ ] Download binary release, verifikasi checksum, install atomik
- [ ] Config env mode 0600, systemd unit panel, bootstrap admin via stdin
- [ ] Setup Cloudflare API: zone/account, tunnel, token, ingress, DNS wildcard, reserved DNS, A record SFTP opsional
- [ ] Mode `--check`, `--upgrade`, `--yes`, `--reconfigure-tunnel`, `--force-dns`
- [ ] Self-check service, `/healthz`, listener 8080/2222, dan ringkasan output
- [ ] GitHub Actions: test, build `amd64`/`arm64`, `checksums.txt`, upload release saat tag
- [ ] Test installer di VM fresh: Ubuntu 22.04, 24.04, 26.04, Debian 12, 13
- [ ] Test kegagalan: token salah, port terpakai, CGNAT, tanpa quota, rerun idempotent

## Fase 8 — Kuota, hardening, dokumentasi

Target: batas resource dan keamanan siap, dokumentasi deploy dan backup lengkap.

- [ ] Preflight filesystem quota `ext4`/`xfs`
- [ ] Terapkan user quota kernel untuk `web_<user>`
- [ ] Fallback tampilan pemakaian jika quota tidak didukung
- [ ] Audit path, escaping, CSRF, header, dan rate limit SFTP
- [ ] Hardening systemd unit dan validasi input
- [ ] README deploy, backup, dan restore DB + home + config
- [ ] Audit keamanan akhir dan test suite lengkap

## Catatan dan Blocker

- [ ] Ganti placeholder `WHATSAPP_NUMBER=6281234567890` dengan nomor asli sebelum publik
- [ ] Cek IP publik vs CGNAT di server target
- [ ] Cek dukungan quota filesystem di server target
- [ ] Pastikan record `portofolio` dan `wirelab` di Cloudflare tidak bentrok dengan wildcard
- [ ] Port forward 2222 di router tetap langkah manual

## Perlu Validasi di Server

- [ ] Buka `/` tanpa login: landing page tampil, header menampilkan **Masuk ke akun**, dan tombol WhatsApp mengarah ke nomor yang benar.
- [ ] Cek animasi landing di desktop dan mobile: hero entrance, parallax/tilt, reveal scroll, marquee, FAQ buka/tutup halus, scroll progress bar.
- [ ] Aktifkan `prefers-reduced-motion` di browser/OS: semua animasi berhenti dan konten tetap tampil.
- [ ] Login redirect ke `/dashboard`; logout kembali ke `/login`; `/dashboard` tanpa session redirect ke `/login`.
- [ ] Jalankan panel sebagai root di Ubuntu/Debian yang didukung.
- [ ] Buat user lewat `/admin/users`, lalu cek `id web_<username>` dan `getent passwd web_<username>`.
- [ ] Cek home `/home/hosting/<username>` milik `web_<username>` dengan mode `0750`.
- [ ] Cek `/etc/systemd/system/hosting-<username>.slice` dan `systemctl show hosting-<username>.slice -p MemoryMax -p CPUQuota`.
- [ ] Ubah limit dari panel, cek slice berubah setelah `daemon-reload`.
- [ ] Disable user: login ditolak dan session lama tidak berlaku. Enable kembali: login berhasil.
- [ ] Reset password: password lama gagal, password baru berhasil.
- [ ] Buka `/files` sebagai user: buat folder, upload file, download, edit teks, rename, hapus, dan extract zip.
- [ ] Cek file yang dibuat lewat web milik `web_<username>` (`ls -l /home/hosting/<username>`).
- [ ] Login SFTP dengan `sftp -P 2222 <username>@sftp.chunk.my.id` atau FileZilla; cek upload/download dan file muncul di `/files`.
- [ ] Cek user disabled ditolak login SFTP dan user tidak bisa keluar dari home (`cd /` tetap di home user).
- [ ] Cek `$DATA_DIR/ssh_host_ed25519_key` ada dengan mode `0600`.
- [ ] Cek port 2222 terbuka dari luar (firewall/security group/router port forward).

## Langkah Berikutnya

1. Model site static/PHP dan manajemen subdomain.
2. Unit template `hosting-php@<user>.service` dan generator config PHP-FPM per user.
3. Host router `panel.chunk.my.id` dan `<label>.chunk.my.id`, static file server, FastCGI client, fallback `index.php`.

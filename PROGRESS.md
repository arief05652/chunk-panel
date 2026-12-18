# Chunk Panel — Progress

Referensi rencana: [PLAN.md](PLAN.md)

Terakhir diperbarui: 2026-12-18

## Ringkasan

- Fase aktif: **Fase 7 — Installer dan release**
- Progress keseluruhan: **61/74 tugas (82%)**
- Status: Fase 1, 2, 3, 4, 5, dan 6 selesai. Panel UI sudah dirapikan dengan sidebar + topbar responsif, monitoring resource admin dan user (auto-refresh 5 detik), kuota disk dapat diatur admin, file manager web + SFTP embedded sudah tervalidasi di server. Hosting PHP sudah tersedia: manajemen situs static/PHP di `/sites`, host router `panel.chunk.my.id` dan `<label>.chunk.my.id`, static server Go, FastCGI client, fallback `index.php`, serta PHP-FPM per user lewat unit `hosting-php@.service` di slice user. Hosting app Node/Python sudah tersedia di `/apps`: alokasi port `30000–39999`, unit systemd per app di slice user, kontrol start/stop/restart/status/log journald, dan reverse proxy per Host termasuk WebSocket. Fase 6 menyediakan normalisasi Host, test `X-Forwarded-Proto` HTTPS, contoh config cloudflared manual di `deploy/cloudflared/config.yml.example`, dan panduan DNS/verifikasi di `docs/cloudflare-tunnel.md`. Installer minimal untuk testing (`install.sh`), updater (`update.sh` + halaman admin `/admin/update`), uninstaller (`uninstall.sh`), dan GitHub Actions release (`v0.2.0`, `linux-amd64`/`linux-arm64`, script + `checksums.txt`) sudah tersedia. Setup Cloudflare Tunnel otomatis via API token, install package PHP/Node/Python, dan uji installer di VM fresh belum.

| Fase | Status | Progress |
| --- | --- | --- |
| 1. Skeleton dan CLI | Selesai | 12/12 |
| 2. User dan limit | Selesai | 10/10 |
| 3. File manager dan SFTP | Selesai | 11/11 |
| 4. PHP hosting | Selesai | 10/10 |
| 5. App hosting | Selesai | 6/6 |
| 6. Router Host dan tunnel manual | Selesai | 4/4 |
| 7. Installer dan release | Sebagian | 8/14 |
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
- [x] Validasi server: home `750 web_<user>:web_<user>`, host key `600 root:root`, SFTP login/put/get/mkdir/rename/rm, extract zip, jail home
- [x] Tampilan `ls -l` SFTP menampilkan UID/GID OS user + test web tombol Extract `.zip`
- [x] Panel UI sidebar + topbar responsif, kartu/tabel/form/badge/progress konsisten
- [x] Monitoring admin: ringkasan user/alokasi + pemakaian RAM/CPU/disk/tasks per user
- [x] Monitoring user: kartu resource di dashboard + `GET /api/usage` + auto-refresh 5 detik
- [x] Kuota disk: field `disk_mb` saat buat user dan detail user, validasi `64–102400 MB`, default `1024 MB`

## Fase 4 — PHP hosting

Target: user bisa membuat site static/PHP dengan subdomain sendiri dan PHP berjalan sebagai OS user masing-masing.

- [x] Model site static/PHP
- [x] Manajemen site: create/delete, validasi label, cek reserved dan DNS yang sudah ada
- [x] Unit template `hosting-php@<user>.service`
- [x] Generator config PHP-FPM per user (socket, pool, `php.ini`)
- [x] Start/reload FPM via systemd dan deteksi binary `php-fpm` distro
- [x] Host router: `panel.chunk.my.id` dan `<label>.chunk.my.id`, 404 untuk label tak terdaftar
- [x] Static file server untuk site
- [x] FastCGI client ke socket PHP-FPM
- [x] Fallback ke `index.php`
- [x] Test: PHP site tampil, isolasi user, limit resource

## Fase 5 — App hosting

Target: user bisa menjalankan app Node/Python lewat systemd dan diakses lewat subdomain.

- [x] Model app dan alokasi port `30000–39999`
- [x] Generator systemd unit app (`User`, `Slice`, hardening, env/run script)
- [x] Kontrol start, stop, restart, status, dan log journald
- [x] Reverse proxy per Host ke `127.0.0.1:<port>`, termasuk WebSocket
- [x] UI manajemen app
- [x] Test: app Node, app Python, WebSocket, app mati mengembalikan 502

## Fase 6 — Router Host dan tunnel manual

Target: routing Host berjalan dan bisa diuji dulu dengan config cloudflared manual sebelum installer otomatis.

- [x] Middleware normalisasi Host dan registry site
- [x] Config cloudflared manual: `panel.chunk.my.id`, `*.chunk.my.id`, fallback 404
- [x] Panduan DNS wildcard dan record `portofolio`/`wirelab`
- [x] Verifikasi HTTPS panel, subdomain user, dan 404 label tak terdaftar

## Fase 7 — Installer dan release

Target: `curl` installer di server Ubuntu/Debian yang didukung memasang semuanya otomatis, termasuk tunnel Cloudflare via API token.

- [x] `install.sh` minimal testing dengan strict mode, logging, trap, prompt interaktif/stdin
- [x] Deteksi distro, systemd, cgroup v2, dan arsitektur
- [ ] Preflight IP publik vs CGNAT, quota filesystem, dan izin token Cloudflare (preflight port sudah ada di installer minimal)
- [ ] Install package PHP/Node/Python/cloudflared secara idempotent
- [x] Download binary release, verifikasi checksum, install atomik
- [x] Config env mode 0600, systemd unit panel, bootstrap admin via stdin
- [ ] Setup Cloudflare API: zone/account, tunnel, token, ingress, DNS wildcard, reserved DNS, A record SFTP opsional
- [ ] Mode `--check`, `--upgrade`, `--yes`, `--reconfigure-tunnel`, `--force-dns` (minimal `--check`, `--upgrade`, `--yes` sudah ada)
- [x] Self-check service, `/healthz`, listener 8080/2222, dan ringkasan output
- [x] GitHub Actions: test, build `amd64`/`arm64`, `checksums.txt`, upload release saat tag
- [ ] Test installer di VM fresh: Ubuntu 22.04, 24.04, 26.04, Debian 12, 13
- [ ] Test kegagalan: token salah, port terpakai, CGNAT, tanpa quota, rerun idempotent
- [x] Update panel: `update.sh` (`chunk-panel-update`) + halaman admin `/admin/update` + helper terpasang oleh installer
- [x] Uninstaller: `uninstall.sh` (`chunk-panel-uninstall`) default aman, `--purge`, `--yes`, `--dry-run`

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
- [x] Panel UI sidebar/topbar, halaman admin/user rapi, responsive di mobile.
- [x] Monitoring admin (ringkasan + pemakaian per user) dan user (auto-refresh 5 detik).
- [x] Admin bisa atur kuota disk saat buat user dan di detail user; file manager memakai kuota baru.
- [ ] Cek `ls -l` SFTP di server menampilkan UID/GID `web_<user>` setelah binary terbaru dipasang.
- [ ] Jalankan `install.sh` di server testing: `--check`, install fresh, login panel, cek service + port 8080/2222, `--upgrade`.
- [ ] Cek halaman panel di browser: sidebar mobile, monitoring user update tiap 5 detik, form disk admin.
- [ ] Cek menu **Update Panel** di UI admin: cek versi, tombol update, service restart, halaman reload ke versi baru.
- [ ] Cek `sudo chunk-panel-update --check` dan `sudo chunk-panel-update --yes`; pastikan config, DB, home, dan OS user tetap.
- [ ] Cek `sudo chunk-panel-uninstall --dry-run`, uninstall default, lalu install ulang; uji `--purge` di VM/server khusus testing.
- [ ] Pasang paket `php-fpm` di server testing, buat user + site PHP lewat `/sites`, cek file di `sites/<label>`, akses `curl -H 'Host: <label>.chunk.my.id' http://127.0.0.1:8080/`.
- [ ] Cek `systemctl status hosting-php@<user>.service`, socket `/run/hosting-php/<user>.sock`, config `/etc/hosting-panel/php/<user>/`, dan slice `hosting-<user>.slice` tetap membatasi PHP.
- [ ] Cek isolasi PHP: user lain tidak bisa membaca home user lain lewat site/traversal/symlink; user disabled mendapat 404.
- [ ] Cek fallback `index.php` untuk route yang tidak ada, static file dilayani Go, dan site PHP tanpa `php-fpm` menampilkan error/502 yang jelas.
- [ ] Cek `uninstall.sh --dry-run` ikut menampilkan stop service PHP-FPM, hapus unit `hosting-php@.service`, dan config `/etc/hosting-panel/php`.
- [ ] Pasang `node`/`python3` di server testing, buat app lewat `/apps`, cek `systemctl status hosting-app-<user>-<label>.service`, unit di `/etc/systemd/system/`, script di `/etc/hosting-panel/apps/<user>/<label>.sh`, dan `Slice=hosting-<user>.slice`.
- [ ] Cek app Node dan Python tampil lewat `curl -H 'Host: <label>.chunk.my.id' http://127.0.0.1:8080/`, env `PORT`/`HOST` terisi, log journald tampil, start/stop/restart bekerja, dan app mati menghasilkan 502.
- [ ] Cek WebSocket melewati reverse proxy app (misalnya endpoint WS Node/Python) dan isolasi user: app user lain tidak bisa diakses/dikontrol, user disabled mendapat 404.
- [ ] Cek `uninstall.sh --dry-run` ikut menampilkan stop service app `hosting-app-*.service`, hapus unit app, dan config `/etc/hosting-panel/apps`.
- [ ] Pasang config cloudflared manual di server: tunnel `panel.chunk.my.id` + `*.chunk.my.id` ke `http://127.0.0.1:8080`, fallback `http_status:404`; validasi dengan `cloudflared ingress validate` dan cek service cloudflared aktif.
- [ ] Buat DNS CNAME `panel` dan `*` ke `<TUNNEL_ID>.cfargotunnel.com` proxied; pastikan record eksplisit `portofolio` dan `wirelab` tidak berubah dan tetap melayani layanan lamanya.
- [ ] Verifikasi dari luar: `https://panel.chunk.my.id/healthz` 200, subdomain user 200, `https://tidakada.chunk.my.id/` 404, sertifikat wildcard valid, dan panel tidak bisa diakses langsung lewat IP:8080.
- [ ] Cek `ss -ltnp | grep ':8080'` menunjukkan `127.0.0.1:8080` dan pastikan firewall/security group tidak membuka 8080 ke publik.

## Langkah Berikutnya

1. Validasi hosting PHP, app hosting, dan installer minimal di server testing (termasuk paket php-fpm/Node/Python).
2. Fase 7 — Installer dan release: preflight IP publik/CGNAT/quota/token, package PHP/Node/Python/cloudflared, setup Cloudflare Tunnel via API token, DNS wildcard + reserved record, uji installer di VM fresh.
3. Fase 8 — Kuota, hardening, dokumentasi: user quota kernel, audit keamanan, backup/restore, hardening unit, dan test suite lengkap.

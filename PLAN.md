# Chunk Panel — Rencana Proyek

## Ringkasan

Chunk Panel adalah panel hosting berbasis Go single binary yang berjalan di server Linux. Panel menyediakan manajemen user, SFTP per user, web file manager, hosting PHP, hosting aplikasi Node/Python, dan subdomain self-service di bawah satu domain Cloudflare.

Instalasi dilakukan dengan satu script shell yang diunduh lewat `curl`. Script menyiapkan dependency, binary, config, systemd service, Cloudflare Tunnel, dan DNS.

## Keputusan yang Sudah Disepakati

- Nama project: **Chunk Panel**.
- Stack: Go single binary, SQLite, `html/template`, CSS/JS minimal.
- Target deploy: Ubuntu/Debian dengan systemd dan akses root.
- Manajemen user: admin membuat, menonaktifkan, dan reset password user.
- SFTP: server embedded di port 2222, login memakai kredensial panel, jail ke home user.
- Akses SFTP dari internet: port langsung 2222. Cloudflare Tunnel gratis hanya untuk HTTP/HTTPS.
- Web file manager: browser, direktori yang sama dengan SFTP.
- Hosting: static, PHP via PHP-FPM per user, app Node/Python via systemd service per app dan reverse proxy.
- Subdomain: user memilih label, hostname `<label>.chunk.my.id`, satu wildcard DNS Cloudflare.
- Resource limit: RAM/CPU per user via systemd slice (cgroup v2).
- Kuota disk: coba hard quota jika filesystem mendukung, fallback ke tampilan pemakaian.
- Installer: `install.sh` di GitHub publik, binary di GitHub Releases dengan checksum.
- Setup tunnel default: API token Cloudflare, otomatis membuat tunnel, ingress wildcard, dan DNS.
- Runtime yang diinstall installer: PHP-FPM + ekstensi umum, Node LTS, Python 3.

## Konfigurasi Final

- Repository: `https://github.com/arief05652/chunk-panel.git`
- Go module: `github.com/arief05652/chunk-panel`
- Installer URL: `https://raw.githubusercontent.com/arief05652/chunk-panel/main/install.sh`
- Default branch: `main`
- Domain: `chunk.my.id`
- Panel: `panel.chunk.my.id`
- Site user: `<label>.chunk.my.id`
- SFTP: `sftp.chunk.my.id`
- Subdomain reserved: `panel`, `www`, `sftp`, `ftp`, `api`, `mail`, `smtp`, `imap`, `pop`, `ns1`, `ns2`, `portofolio`, `wirelab`
- Subdomain yang sudah ada di DNS Cloudflare otomatis ditambahkan ke daftar reserved saat install.

## Matriks Dukungan

Didukung dan diuji:

- Ubuntu 22.04 LTS, 24.04 LTS, 26.04 LTS
- Debian 12 (Bookworm), Debian 13 (Trixie)
- Arsitektur `amd64` dan `arm64`
- systemd sebagai PID 1
- cgroup v2 unified
- apt dan glibc

Tidak didukung:

- Ubuntu 20.04 ke bawah dan Debian 11 ke bawah (EOL atau cgroup v1).
- Fedora, RHEL, Rocky, Arch, Alpine, openSUSE.
- Container tanpa systemd, WSL tanpa systemd, Alpine/musl.

Preflight installer wajib memeriksa `ID`, `VERSION_ID`, systemd, cgroup v2, `apt-get`, arsitektur, port bebas, izin token Cloudflare, dan ketersediaan paket PHP-FPM. Jika satu gagal, installer berhenti sebelum mengubah apa pun.

## Arsitektur

```text
Internet
  |-- HTTPS (Cloudflare Tunnel) --> Go panel :8080 (127.0.0.1)
  |                                  |-- panel.chunk.my.id
  |                                  |-- *.chunk.my.id -> static / PHP-FPM / app proxy
  |
  |-- TCP 2222 (langsung / relay) --> SFTP embedded
```

Komponen host:

- `hosting-panel.service`: Go binary, `User=root`, HTTP di `127.0.0.1:8080`, SFTP di `0.0.0.0:2222`.
- `/home/hosting/<user>`: file, site, dan app milik user.
- `/var/lib/hosting-panel/panel.db`: SQLite, session, host key SSH.
- `/etc/hosting-panel/`: config env dan config PHP-FPM per user.
- `/etc/systemd/system/hosting-*.slice` dan unit service app.
- `cloudflared`: ingress `panel.chunk.my.id` dan `*.chunk.my.id` ke `http://127.0.0.1:8080`.

Data utama:

- `users`: username, password hash, role, disabled, `ram_mb`, `cpu_percent`, `disk_mb`.
- `sites`: user, label subdomain, tipe (`static`, `php`, `app`), document root.
- `apps`: site, working directory, start command, port, status.
- `sessions`.
- `settings`.

Validasi subdomain: lowercase alfanumerik dan strip, panjang 3–30, unik, tanpa strip di awal/akhir, dan tidak memakai nama reserved (`panel`, `www`, `sftp`, `ftp`, `api`, `mail`, `smtp`, `imap`, `pop`, `ns1`, `ns2`, `portofolio`, `wirelab`). Label yang sudah punya record DNS di `chunk.my.id` juga ditolak.

## Detail Teknis

### User dan isolasi

- Setiap user panel mendapat OS user `web_<username>` tanpa shell:
  `useradd -r -m -d /home/hosting/<username> -s /usr/sbin/nologin web_<username>`.
- Home `0750`, milik `web_<username>:web_<username>`.
- Panel berjalan sebagai root. Setiap file yang dibuat panel wajib di-`chown` ke UID/GID user.
- Username divalidasi dengan regex ketat. Tidak ada input user yang dieksekusi sebagai root.

### SFTP

- Library `github.com/pkg/sftp` dan `golang.org/x/crypto/ssh`.
- Host key ed25519 dibuat sekali di data dir.
- Login memakai username/password panel. User disabled langsung ditolak.
- Hanya subsystem SFTP. Tanpa shell, tanpa exec, tanpa port forwarding.
- Handler file memakai `os.Root` (Go 1.24+) agar `..` dan symlink tidak keluar dari home.
- Rate limit login per IP dan username.

### Web file manager

- Fitur: list, upload, download, buat folder, rename, hapus, edit teks (batas 1 MB).
- Operasi lewat layer file yang sama dengan SFTP: path aman, ownership benar, cek kuota.
- Opsional: extract zip dengan validasi zip-slip.

### PHP

- Satu instance PHP-FPM per user, berjalan sebagai `web_<username>` lewat unit `hosting-php@<user>.service`.
- Socket di `/run/hosting-php/<user>.sock`. Config dibuat panel dan reload otomatis.
- Instance FPM masuk slice user agar terkena limit RAM/CPU.
- Go menjadi web server: file statis dilayani Go, file `.php` diteruskan ke FastCGI socket. Tidak perlu nginx.
- Fallback ke `index.php` jika file tidak ditemukan dan `index.php` ada.
- v1 memakai satu versi PHP terpasang di distro. Multi-versi menyusul.

### App Node/Python

- User mengisi label subdomain, working directory, dan start command.
- Panel memilih port dari range `30000–39999`, inject env `PORT` dan `HOST=127.0.0.1`.
- Satu systemd unit per app: `User=web_<user>`, `Slice=hosting-<user>.slice`, `Restart=on-failure`, `NoNewPrivileges`, `PrivateTmp`, `ProtectSystem=full`.
- Kontrol: start, stop, restart, status, log terakhir dari journald.
- Go reverse proxy per Host ke `127.0.0.1:<port>`, termasuk WebSocket.
- Tanpa install/build command di v1. Dependency diupload user sendiri.

### Limit resource

- File slice per user berisi `MemoryMax=<ram>M`, `CPUQuota=<cpu>%`, `TasksMax`.
- PHP-FPM dan semua app user masuk slice yang sama. Limit berlaku agregat per user.
- Perubahan limit dari panel: tulis ulang slice, `systemctl daemon-reload`, terapkan.
- Panel dan SFTP tidak di-limit per user karena hanya melakukan I/O file.

### Kuota disk

- Preflight memeriksa filesystem `/home/hosting` (`ext4` atau `xfs`) dan dukungan quota.
- Jika didukung: aktifkan user quota kernel untuk `web_<user>`. Ini membatasi tulisan PHP/app.
- Proses root (panel dan SFTP) melewati quota kernel. Panel wajib cek pemakaian dan membatasi byte upload sendiri dengan lock per user.
- Jika filesystem tidak mendukung: panel menampilkan pemakaian saja dan memberi peringatan.

### Cloudflare Tunnel dan subdomain

- cloudflared ingress:
  - `panel.chunk.my.id` ke `http://127.0.0.1:8080`
  - `*.chunk.my.id` ke `http://127.0.0.1:8080`
  - fallback `http_status:404`
- DNS: CNAME `panel` dan CNAME `*` ke `<tunnel-id>.cfargotunnel.com`, mode proxied.
- Record eksplisit `portofolio.chunk.my.id` dan `wirelab.chunk.my.id` tidak disentuh. Record eksplisit menang atas wildcard, jadi traffic keduanya tidak masuk ke Chunk Panel.
- Installer mengambil daftar record DNS `chunk.my.id` lewat API sebelum setup. Semua label yang sudah ada otomatis dijadikan reserved, kecuali `panel` dan `*`.
- Installer hanya membuat atau update record `panel`, `*`, dan opsional `sftp`. Jika record `*` atau `panel` sudah ada dan bentrok, installer berhenti kecuali `--force-dns`.
- Wildcard TLS Cloudflare mencakup `*.chunk.my.id` satu level.
- Go merutekan berdasarkan Host. Label yang belum terdaftar mendapat 404.
- SFTP memakai record A `sftp.chunk.my.id` mode DNS-only ke IP publik.

## Installer

### Pemakaian

```bash
curl -fsSL https://raw.githubusercontent.com/arief05652/chunk-panel/main/install.sh -o install.sh
sudo bash install.sh
```

Mode:

```bash
sudo bash install.sh --check
sudo bash install.sh --upgrade
sudo bash install.sh --domain chunk.my.id --cf-api-token "$TOKEN" --yes
```

Flag utama:

- `--domain` (default `chunk.my.id`), `--panel-host` (default `panel.chunk.my.id`)
- `--cf-api-token` atau env `CF_API_TOKEN`
- `--admin-user`, `--admin-password`
- `--php`, `--no-php`, `--node`, `--no-node`, `--python`, `--no-python`
- `--sftp-port` (default 2222), `--http-addr` (default `127.0.0.1:8080`)
- `--version` (default latest release), `--yes`
- `--reconfigure-tunnel`, `--force-dns`

### Alur script

1. Cek root, distro, versi, systemd, cgroup v2, dan arsitektur.
2. Preflight: port 8080/2222, IP publik vs CGNAT, filesystem quota, RAM, disk, service bentrok.
3. Install paket secara idempotent:
   - PHP default distro + PHP-FPM + ekstensi umum (`mbstring`, `xml`, `curl`, `zip`, `gd`, `mysql`, `sqlite3`).
   - Node LTS via nvm system-wide (`/opt/nvm`), multi-versi bisa dipilih per app.
   - `python3`, `python3-venv`, `pip`.
   - `cloudflared` dari repo resmi Cloudflare.
4. Download binary `hosting-panel-linux-<arch>` dari GitHub Releases, verifikasi SHA-256 dari `checksums.txt`, install atomik ke `/usr/local/bin`.
5. Buat `/etc/hosting-panel/config.env` mode 0600, direktori data, dan systemd unit `hosting-panel.service`.
6. Buat admin pertama lewat `hosting-panel admin create`. Password lewat stdin, bukan argumen proses. Password tidak disimpan di env.
7. Setup Cloudflare Tunnel dan DNS.
8. Start service. Self-check: `systemctl is-active`, `/healthz`, listener 8080 dan 2222, akses panel via domain.
9. Cetak ringkasan: URL panel, kredensial admin, perintah tes SFTP, langkah manual yang tersisa.

Sifat script:

- `set -euo pipefail`, log ke `/var/log/hosting-panel-install.log`, trap error dengan nomor baris.
- Prompt membaca `/dev/tty`, sehingga `curl | sudo bash` tetap bisa. Tetap sarankan download lalu review.
- Tidak pernah `rm -rf` DB, home, atau config. Rerun berarti upgrade.
- Jika tunnel gagal, panel tetap jalan di localhost dan script mencetak cara mengulang setup tunnel.

### Setup Cloudflare via API token

Izin token yang diminta:

- Account: Cloudflare Tunnel: Edit
- Zone: DNS: Edit
- Zone: Zone: Read

Langkah script:

1. Verifikasi token dan cari zone ID serta account ID.
2. Buat tunnel remotely-managed `hosting-panel-<acak>`.
3. Ambil tunnel token untuk cloudflared.
4. Set ingress lewat API: `panel.chunk.my.id`, `*.chunk.my.id`, fallback 404.
5. Upsert CNAME `panel` dan `*` ke `<tunnel-id>.cfargotunnel.com`, proxied. Record `portofolio` dan `wirelab` tidak diubah.
6. Buat A record `sftp.chunk.my.id` DNS-only jika IP publik terdeteksi dan bukan CGNAT.
7. Install cloudflared sebagai service memakai tunnel token.
8. Start panel dan cloudflared, lalu tes `/healthz` dan akses domain.

Keamanan token:

- API token hanya dipakai saat install. Tidak ditulis ke config, tidak masuk log, dan tidak muncul di `ps`.
- Token dikirim lewat file config curl sementara mode 0600.
- Tunnel token disimpan cloudflared di `/etc/cloudflared` atau unit systemd, mode root-only.
- Pada `--upgrade`, token tidak diminta lagi karena tunnel ID sudah tersimpan.
- Jika token kurang izin, script berhenti sebelum membuat tunnel atau DNS.
- Jika record `*` atau `panel` bentrok, script berhenti kecuali diberi `--force-dns`.

### Release GitHub

- GitHub Actions: test, build `amd64` dan `arm64`, buat `checksums.txt`, upload ke GitHub Release saat tag.
- `install.sh` di root repo dengan URL raw stabil.
- `--version` bisa pin tag release.

## Fase Implementasi

1. **Skeleton dan CLI**
   - Init module Go, config env, migrasi SQLite, auth admin, session, CSRF, template UI.
   - Subcommand binary: `serve`, `admin create`, `version`, healthz.

2. **User dan limit**
   - CRUD user, disable, reset password.
   - Provision OS user, home, dan slice limit.
   - Halaman admin user dan halaman akun berisi info SFTP.

3. **File manager dan SFTP**
   - Layer file aman dengan ownership dan kuota.
   - UI file manager.
   - SFTP server embedded dan uji klien `sftp`/FileZilla.

4. **PHP hosting**
   - Manajemen site static/PHP.
   - Unit dan config PHP-FPM per user.
   - Router Host dan FastCGI di Go.

5. **App hosting**
   - Model app, alokasi port, unit systemd, kontrol start/stop.
   - Reverse proxy HTTP dan WebSocket.

6. **Router Host dan tunnel manual**
   - Routing `panel.chunk.my.id` dan `*.chunk.my.id`.
   - Config cloudflared manual sebagai dasar sebelum otomasi.

7. **Installer dan release**
   - `install.sh` dengan preflight, package install, download binary, systemd, setup tunnel API.
   - GitHub Actions build dan release.

8. **Kuota, hardening, dokumentasi**
   - Quota kernel atau fallback pemakaian.
   - Rate limit SFTP, hardening unit, audit path dan escaping.
   - README deploy, backup DB + home + config.

## Verifikasi

- Unit test: validasi username dan label, path jail, logika kuota, escaping unit systemd.
- Integrasi di server: upload via SFTP, upload via web, site PHP tampil, app Node dan Python tampil, WebSocket jalan.
- Uji isolasi: user A gagal membaca file user B, percobaan `..` dan symlink keluar jail gagal, Host lintas site gagal.
- Uji limit: alokasi memori PHP/app kena `MemoryMax`, loop CPU kena `CPUQuota`.
- Uji quota: upload melebihi batas ditolak; proses user kena quota kernel.
- Uji akses: user disabled ditolak di web dan SFTP.
- Uji installer di VM fresh untuk setiap versi matriks: Ubuntu 22.04, 24.04, 26.04, Debian 12, 13.
- Uji installer: rerun idempotent, `--check`, `--upgrade`, token salah, port terpakai, CGNAT, tanpa quota.
- Cek password dan token tidak muncul di `ps`, log, atau config env.

## Risiko dan Batasan

- Panel root adalah target bernilai tinggi. Wajib password admin kuat, HTTPS lewat tunnel, port panel tidak dibuka langsung, validasi path dan input ketat.
- App adalah kode arbitrer milik user. Isolasi memakai OS user, hardening systemd, dan cgroup. Ini bukan sandbox container penuh.
- Cloudflare gratis membatasi upload web sekitar 100 MB dan timeout request 100 detik. Upload besar lewat SFTP.
- SFTP dari internet butuh IP publik dan port forward 2222 di router. Jika CGNAT, perlu VPS relay TCP.
- Hard quota disk butuh mount option filesystem dan biasanya reboot. Installer hanya mendeteksi dan memberi instruksi.
- Multi-versi PHP, install/build command, backup otomatis, dan dukungan distro non-apt tidak masuk v1.

## Catatan Terbuka

- Perlu cek IP publik vs CGNAT dan dukungan quota filesystem di server target.
- Port forward 2222 tetap langkah manual di router.
- Pastikan record `portofolio` dan `wirelab` di Cloudflare tidak memakai wildcard yang sama sebelum installer dijalankan.

# Backup dan Restore Chunk Panel

Backup mencakup data yang tidak bisa dibuat ulang oleh installer:

- `/etc/hosting-panel` — config panel, state Cloudflare, config PHP/app, phpMyAdmin, wrapper PHP CLI `/etc/hosting-panel/php-bin/<versi>/php`, key enkripsi `db.key`, dan secret SSO `sso.key` (mode `0600`).
- `/var/lib/hosting-panel` — `panel.db`, host key SSH SFTP.
- MariaDB — semua database user `cp_<username>_<label>` dan akun `cp_<username>`.
- `/home/hosting` — file, site, dan app semua user, termasuk cache/home Composer di `.composer` dan `.cache/composer`.
- `/etc/systemd/system/hosting-*` — slice user, unit PHP, unit app, dan unit queue/scheduler situs (`hosting-queue-*`, `hosting-scheduler-*`).
- `/etc/cloudflared/tunnel.env` — token tunnel Cloudflare (rahasia, mode `0600`).

Binary Composer di `/usr/local/bin/composer` tidak perlu di-backup; installer memasangnya ulang (dengan verifikasi sha384) saat install/upgrade.

Jangan menyalin `panel.db` saat panel sedang menulis. Hentikan service dulu atau pakai `sqlite3 .backup` jika tersedia.

## Backup

```bash
STAMP="$(date +%F-%H%M%S)"
sudo install -d -m 0700 /root/backups
sudo systemctl stop hosting-panel

# Backup konsisten saat panel berhenti.
sudo tar -C / -czf "/root/backups/chunk-panel-${STAMP}.tar.gz" \
  etc/hosting-panel \
  etc/cloudflared \
  var/lib/hosting-panel \
  home/hosting

# Unit systemd dinamis (slice, PHP, app, queue/scheduler situs).
sudo bash -c "tar -C / -czf /root/backups/chunk-panel-units-${STAMP}.tar.gz etc/systemd/system/hosting-*"

sudo systemctl start hosting-panel
sudo chmod 0600 "/root/backups/chunk-panel-${STAMP}.tar.gz" "/root/backups/chunk-panel-units-${STAMP}.tar.gz"
ls -lh /root/backups/
```

Backup database MariaDB semua user (jalankan sebagai root, memakai unix socket):

```bash
sudo mariadb-dump --all-databases --single-transaction --routines --triggers \
  > "/root/backups/mariadb-${STAMP}.sql"
sudo chmod 0600 "/root/backups/mariadb-${STAMP}.sql"
```

Backup satu database user:

```bash
sudo mariadb-dump --single-transaction "cp_<username>_<label>" \
  > "/root/backups/db-${STAMP}.sql"
```

`db.key` wajib ikut backup. Tanpa key itu, password akun MariaDB yang tersimpan di `panel.db` tidak bisa didekripsi; panel akan membuat password baru saat menu Database dibuka lagi, tetapi password lama di phpMyAdmin tidak berlaku.

Alternatif backup DB online tanpa stop service:

```bash
sudo sqlite3 /var/lib/hosting-panel/panel.db ".backup '/root/backups/panel-${STAMP}.db'"
```

`sqlite3` tidak wajib terpasang. Jika tidak ada, gunakan cara stop service di atas.

## Restore

Restore ke server yang sudah terpasang Chunk Panel dengan versi binary yang sama atau lebih baru. Hentikan panel dan cloudflared dulu.

```bash
STAMP="2026-12-18-120000" # ganti dengan nama backup Anda
sudo systemctl stop hosting-panel cloudflared

sudo tar -C / -xzf "/root/backups/chunk-panel-${STAMP}.tar.gz"
sudo tar -C / -xzf "/root/backups/chunk-panel-units-${STAMP}.tar.gz"
```

Perbaiki mode dan ownership:

```bash
sudo chmod 0600 /etc/hosting-panel/config.env
sudo chmod 0600 /etc/cloudflared/tunnel.env
sudo chmod 0600 /var/lib/hosting-panel/ssh_host_ed25519_key
sudo chown -R root:root /etc/hosting-panel /etc/cloudflared /var/lib/hosting-panel
sudo chmod 0700 /var/lib/hosting-panel

# Home user harus kembali milik web_<username>.
for d in /home/hosting/*; do
  [ -d "$d" ] || continue
  u="$(basename "$d")"
  if id "web_${u}" >/dev/null 2>&1; then
    sudo chown -R "web_${u}:web_${u}" "$d"
    sudo chmod 0750 "$d"
  fi
done
```

Jika OS user `web_<username>` belum ada, buat ulang lewat panel atau:

```bash
sudo useradd --system --create-home --home-dir "/home/hosting/<username>" \
  --shell /usr/sbin/nologin --user-group "web_<username>"
```

Restore database MariaDB (hati-hati: ini menimpa database dengan nama sama):

```bash
sudo systemctl stop hosting-panel
sudo mariadb < "/root/backups/mariadb-${STAMP}.sql"
```

Atau restore satu database:

```bash
sudo mariadb -e "CREATE DATABASE IF NOT EXISTS \`cp_<username>_<label>\` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci"
sudo mariadb "cp_<username>_<label>" < "/root/backups/db-${STAMP}.sql"
```

Pastikan key `db.key` dan `sso.key` sudah ter-restore dengan mode `0600` sebelum panel dijalankan.

Muat ulang systemd dan jalankan service:

```bash
sudo systemctl daemon-reload
sudo systemctl start mariadb hosting-phpmyadmin
sudo systemctl start hosting-panel
sudo systemctl start cloudflared
sudo systemctl status mariadb hosting-phpmyadmin hosting-panel cloudflared --no-pager
curl -fsS http://127.0.0.1:8080/healthz
```

Untuk memulihkan PHP/app per user, buka panel lalu simpan ulang limit/site/app, atau pastikan unit `hosting-php@<user>.service`, `hosting-app-*.service`, dan unit queue/scheduler situs ikut ter-restore. Wrapper `/etc/hosting-panel/php-bin/<versi>/php` ikut ter-restore dari `/etc/hosting-panel`, tetapi menunjuk ke binary PHP CLI di host; jika versi PHP belum terpasang, jalankan installer mode upgrade atau buka aksi situs untuk membuat ulang wrapper. Binary Composer di `/usr/local/bin/composer` dipasang ulang oleh installer (`sudo bash install.sh --upgrade --yes`). Setelah restore, cek login panel, file manager, SFTP, dan akses subdomain.

## Verifikasi

```bash
sudo systemctl is-active mariadb hosting-phpmyadmin hosting-panel cloudflared
sudo ls -l /var/lib/hosting-panel /home/hosting
sudo mariadb -e 'SHOW DATABASES' | grep '^cp_'
curl -fsS -o /dev/null -w '%{http_code}\n' https://panel.chunk.my.id/healthz
curl -fsS -o /dev/null -w '%{http_code}\n' https://db.chunk.my.id/
```

Catatan keamanan: arsip backup berisi token tunnel, database session/password hash, key enkripsi `db.key`, secret SSO, dan dump database user. Simpan di tempat terenkripsi dan batasi akses root. Uninstaller default tidak menghapus database MariaDB maupun key enkripsi.

# Backup dan Restore Chunk Panel

Backup mencakup data yang tidak bisa dibuat ulang oleh installer:

- `/etc/hosting-panel` — config panel, state Cloudflare, config PHP/app.
- `/var/lib/hosting-panel` — `panel.db`, host key SSH SFTP.
- `/home/hosting` — file, site, dan app semua user.
- `/etc/systemd/system/hosting-*` — slice user, unit PHP, dan unit app.
- `/etc/cloudflared/tunnel.env` — token tunnel Cloudflare (rahasia, mode `0600`).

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

# Unit systemd dinamis (slice, PHP, app).
sudo bash -c "tar -C / -czf /root/backups/chunk-panel-units-${STAMP}.tar.gz etc/systemd/system/hosting-*"

sudo systemctl start hosting-panel
sudo chmod 0600 "/root/backups/chunk-panel-${STAMP}.tar.gz" "/root/backups/chunk-panel-units-${STAMP}.tar.gz"
ls -lh /root/backups/
```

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

Muat ulang systemd dan jalankan service:

```bash
sudo systemctl daemon-reload
sudo systemctl start hosting-panel
sudo systemctl start cloudflared
sudo systemctl status hosting-panel cloudflared --no-pager
curl -fsS http://127.0.0.1:8080/healthz
```

Untuk memulihkan PHP/app per user, buka panel lalu simpan ulang limit/site/app, atau pastikan unit `hosting-php@<user>.service` dan `hosting-app-*.service` ikut ter-restore. Setelah restore, cek login panel, file manager, SFTP, dan akses subdomain.

## Verifikasi

```bash
sudo systemctl is-active hosting-panel cloudflared
sudo ls -l /var/lib/hosting-panel /home/hosting
curl -fsS -o /dev/null -w '%{http_code}\n' https://panel.chunk.my.id/healthz
```

Catatan keamanan: arsip backup berisi token tunnel dan database session/password hash. Simpan di tempat terenkripsi dan batasi akses root.

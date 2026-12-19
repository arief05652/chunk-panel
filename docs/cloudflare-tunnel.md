# Cloudflare Tunnel

## Otomatis via installer (Fase 7)

Cara utama: jalankan installer dengan API token Cloudflare:

```bash
sudo CF_API_TOKEN="$CF_API_TOKEN" bash install.sh --yes
```

Izin token: Account **Cloudflare Tunnel: Edit**, Zone **DNS: Edit**, Zone **Zone: Read**.

Installer memverifikasi token, mencari zone/account, memeriksa konflik DNS `panel`/`*`, membuat atau memakai tunnel `hosting-panel-*`, mengatur ingress `panel.<domain>` + `*.<domain>` ke `http://127.0.0.1:8080`, upsert CNAME proxied, dan membuat A record `sftp.<domain>` DNS-only hanya jika IP publik langsung (bukan CGNAT/NAT). Label DNS existing otomatis ditulis ke `RESERVED_SUBDOMAINS` di config panel.

- Record `panel`/`*` yang bentrok menghentikan setup; pakai `--force-dns` hanya setelah backup DNS.
- Ulangi setup: `sudo bash install.sh --upgrade --reconfigure-tunnel --cf-api-token "$CF_API_TOKEN" --yes`.
- Token tunnel disimpan di `/etc/cloudflared/tunnel.env` mode `0600`; state non-rahasia di `/etc/hosting-panel/cloudflare.env`.
- Jika tunnel gagal, panel tetap jalan di localhost dan bisa diulang tanpa install ulang.

## Manual (fallback)

Panduan ini menyiapkan tunnel manual jika tidak memakai API token. Panel tetap listen di `127.0.0.1:8080`; cloudflared meneruskan HTTPS dari Cloudflare ke panel.

## Prasyarat

- Panel sudah jalan di server: `sudo systemctl status hosting-panel` dan `curl http://127.0.0.1:8080/healthz` mengembalikan `{"status":"ok"}`.
- Domain `chunk.my.id` sudah aktif di Cloudflare dan nameserver mengarah ke Cloudflare.
- `cloudflared` sudah terpasang di server. Jika belum, pasang dari repo resmi Cloudflare.
- Port `8080` hanya listen di `127.0.0.1`, bukan `0.0.0.0`.

## 1. Buat tunnel dan credentials

Di server:

```bash
cloudflared tunnel login
cloudflared tunnel create chunk-panel
cloudflared tunnel list
```

Catat ID tunnel dari output, lalu set variabel:

```bash
TUNNEL_ID=xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx
```

File credentials biasanya dibuat di `~/.cloudflared/${TUNNEL_ID}.json`. Salin credentials ke lokasi yang bisa dibaca service cloudflared:

```bash
sudo install -d -m 0755 /etc/cloudflared
sudo install -m 0600 ~/.cloudflared/${TUNNEL_ID}.json /etc/cloudflared/${TUNNEL_ID}.json
```

## 2. Pasang config manual

Gunakan contoh `deploy/cloudflared/config.yml.example`:

```bash
sudo install -m 0644 deploy/cloudflared/config.yml.example /etc/cloudflared/config.yml
sudo sed -i "s/<TUNNEL_ID>/${TUNNEL_ID}/g" /etc/cloudflared/config.yml
```

Isi ingress:

- `panel.chunk.my.id` ke `http://127.0.0.1:8080`
- `*.chunk.my.id` ke `http://127.0.0.1:8080`
- fallback `http_status:404`

Validasi config:

```bash
cloudflared --config /etc/cloudflared/config.yml ingress validate
```

Jalankan manual dulu untuk testing:

```bash
sudo cloudflared --config /etc/cloudflared/config.yml tunnel run
```

Setelah yakin, pasang sebagai service:

```bash
sudo cloudflared --config /etc/cloudflared/config.yml service install
sudo systemctl enable --now cloudflared
sudo systemctl status cloudflared
```

Jika cloudflared versi lama tidak menerima `--config` pada `service install`, buat unit systemd sendiri yang menjalankan:

```text
/usr/bin/cloudflared --no-autoupdate --config /etc/cloudflared/config.yml tunnel run
```

## 3. DNS wildcard dan record reserved

Di Cloudflare DNS untuk zona `chunk.my.id`, buat/perbarui hanya record berikut:

| Nama | Tipe | Target | Proxy | Keterangan |
| --- | --- | --- | --- | --- |
| `panel` | CNAME | `<TUNNEL_ID>.cfargotunnel.com` | Proxied | Panel admin |
| `*` | CNAME | `<TUNNEL_ID>.cfargotunnel.com` | Proxied | Semua subdomain user |
| `sftp` (opsional) | A | IP publik server | DNS-only | SFTP langsung port 2222, bukan lewat tunnel |

Subdomain `db.chunk.my.id` (phpMyAdmin) ikut wildcard `*` ke `http://127.0.0.1:8080`; panel Go yang merutekan host `db` ke phpMyAdmin. Label `db` direservasi dan tidak bisa dipakai situs/aplikasi user. Tidak perlu record terpisah; jika ingin eksplisit, buat CNAME `db` ke `<TUNNEL_ID>.cfargotunnel.com` proxied.

Aturan penting:

- Jangan membuat atau mengubah record eksplisit `portofolio` dan `wirelab`. Keduanya harus tetap mengarah ke layanan yang sudah ada.
- Record eksplisit menang atas wildcard `*`. Jadi `portofolio.chunk.my.id` dan `wirelab.chunk.my.id` tidak masuk ke Chunk Panel selama record eksplisitnya ada.
- Wildcard TLS Cloudflare mencakup `*.chunk.my.id` satu level. Label bertingkat seperti `a.b.chunk.my.id` tidak didukung dan akan ditolak panel (404).
- Jangan arahkan `sftp` ke tunnel; SFTP memakai TCP port `2222` langsung atau relay TCP terpisah.

Cek record sebelum dan sesudah setup:

```bash
dig +short panel.chunk.my.id
dig +short blog.chunk.my.id
dig +short portofolio.chunk.my.id
dig +short wirelab.chunk.my.id
```

`panel` dan subdomain user harus mengarah ke Cloudflare/tunnel. `portofolio` dan `wirelab` harus tetap sama seperti sebelum setup.

## 4. Verifikasi HTTPS

Verifikasi dari laptop/server lain, bukan hanya localhost:

```bash
# Panel dan healthz
curl -fsS https://panel.chunk.my.id/healthz
curl -fsS -o /dev/null -w '%{http_code}\n' https://panel.chunk.my.id/login

# Subdomain user (ganti blog dengan label yang sudah dibuat di /sites atau /apps)
curl -fsS https://blog.chunk.my.id/

# Label tak terdaftar harus 404 dari panel
curl -sS -o /dev/null -w '%{http_code}\n' https://tidakada.chunk.my.id/

# Reserved/eksplisit tidak boleh dilayani panel
curl -sS -o /dev/null -w '%{http_code}\n' https://portofolio.chunk.my.id/
curl -sS -o /dev/null -w '%{http_code}\n' https://wirelab.chunk.my.id/
```

Hasil yang diharapkan:

- `/healthz` mengembalikan `{"status":"ok"}`.
- `/login` mengembalikan `200`.
- Subdomain user yang terdaftar mengembalikan `200` (atau status aplikasinya, misalnya `502` jika app mati).
- `tidakada.chunk.my.id` mengembalikan `404`.
- `portofolio.chunk.my.id` dan `wirelab.chunk.my.id` mengembalikan respons layanan lamanya, bukan halaman Chunk Panel.

Verifikasi routing tanpa Cloudflare (langsung ke panel):

```bash
curl -sS -H 'Host: blog.chunk.my.id' http://127.0.0.1:8080/
curl -sS -o /dev/null -w '%{http_code}\n' -H 'Host: tidakada.chunk.my.id' http://127.0.0.1:8080/
curl -sS -o /dev/null -w '%{http_code}\n' -H 'Host: portofolio.chunk.my.id' http://127.0.0.1:8080/
```

Cek panel tidak terbuka langsung dari internet:

```bash
ss -ltnp | grep ':8080'
# harus 127.0.0.1:8080, bukan 0.0.0.0:8080
```

## Troubleshooting

- **502/530 dari Cloudflare**: cek `sudo systemctl status cloudflared`, `sudo journalctl -u cloudflared -n 100`, dan pastikan ingress menunjuk `http://127.0.0.1:8080`.
- **Panel terbuka, subdomain user 404**: pastikan label sudah dibuat di `/sites` atau `/apps`, user tidak disabled, dan Host yang dikirim benar.
- **HTTPS redirect loop atau cookie tidak Secure**: pastikan cloudflared meneruskan `X-Forwarded-Proto: https` (default) dan panel membaca header tersebut.
- **`portofolio`/`wirelab` ikut masuk panel**: berarti record eksplisitnya hilang atau tertimpa wildcard. Pulihkan record eksplisit dari backup/DNS history Cloudflare.

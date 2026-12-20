#!/usr/bin/env bash
# Unit test ringan untuk fungsi install.sh tanpa root/systemd/network.
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
TMP="$(mktemp -d /tmp/chunk-panel-installer-test.XXXXXX)"
trap 'rm -rf "$TMP"' EXIT

# shellcheck source=../install.sh
source "$ROOT/install.sh"
TMP_DIR="$TMP"

passed=0
failed=0

ok() {
  passed=$((passed + 1))
  printf '  ok   %s\n' "$1"
}

fail() {
  failed=$((failed + 1))
  printf '  FAIL %s\n' "$1" >&2
}

assert_true() {
  local name="$1"
  shift
  if "$@"; then
    ok "$name"
  else
    fail "$name"
  fi
}

assert_false() {
  local name="$1"
  shift
  if "$@"; then
    fail "$name"
  else
    ok "$name"
  fi
}

echo "CGNAT dan IP"
assert_true "100.64.1.2 CGNAT" is_cgnat_ipv4 100.64.1.2
assert_true "100.127.255.254 CGNAT" is_cgnat_ipv4 100.127.255.254
assert_false "100.128.1.2 bukan CGNAT" is_cgnat_ipv4 100.128.1.2
assert_false "100.63.1.2 bukan CGNAT" is_cgnat_ipv4 100.63.1.2
assert_true "192.168.1.10 private" is_private_ipv4 192.168.1.10
assert_true "172.16.0.1 private" is_private_ipv4 172.16.0.1
assert_false "8.8.8.8 publik" is_private_ipv4 8.8.8.8

echo "Deteksi jaringan (mock curl/ip)"
mkdir -p "$TMP/bin-direct" "$TMP/bin-cgnat" "$TMP/bin-nat" "$TMP/bin-nonet"
cat >"$TMP/bin-direct/curl" <<'EOF'
#!/bin/sh
printf '203.0.113.10'
EOF
cat >"$TMP/bin-direct/ip" <<'EOF'
#!/bin/sh
printf '1.1.1.1 via 203.0.113.1 dev eth0 src 203.0.113.10 uid 0\n'
EOF
cat >"$TMP/bin-cgnat/curl" <<'EOF'
#!/bin/sh
printf '203.0.113.20'
EOF
cat >"$TMP/bin-cgnat/ip" <<'EOF'
#!/bin/sh
printf '1.1.1.1 via 100.64.0.1 dev wwan0 src 100.64.1.5 uid 0\n'
EOF
cat >"$TMP/bin-nat/curl" <<'EOF'
#!/bin/sh
printf '203.0.113.30'
EOF
cat >"$TMP/bin-nat/ip" <<'EOF'
#!/bin/sh
printf '1.1.1.1 via 192.168.1.1 dev eth0 src 192.168.1.5 uid 0\n'
EOF
cat >"$TMP/bin-nonet/curl" <<'EOF'
#!/bin/sh
exit 1
EOF
chmod +x "$TMP"/bin-*/*

( export PATH="$TMP/bin-direct:$PATH"; detect_network; [[ "$NETWORK_STATUS" == "direct" && "$PUBLIC_IP_DIRECT" -eq 1 && "$PUBLIC_IP_VALUE" == "203.0.113.10" ]] ) && ok "IP publik langsung" || fail "IP publik langsung"
( export PATH="$TMP/bin-cgnat:$PATH"; detect_network; [[ "$NETWORK_STATUS" == "cgnat" && "$PUBLIC_IP_DIRECT" -eq 0 ]] ) && ok "CGNAT terdeteksi" || fail "CGNAT terdeteksi"
( export PATH="$TMP/bin-nat:$PATH"; detect_network; [[ "$NETWORK_STATUS" == "nat" && "$PUBLIC_IP_DIRECT" -eq 0 ]] ) && ok "NAT terdeteksi" || fail "NAT terdeteksi"
( export PATH="$TMP/bin-nonet:$PATH"; detect_network; [[ "$NETWORK_STATUS" == "unknown" && "$PUBLIC_IP_DIRECT" -eq 0 ]] ) && ok "IP publik gagal = unknown" || fail "IP publik gagal = unknown"

echo "Deteksi quota filesystem (mock findmnt)"
mkdir -p "$TMP/quota"
for kind in enabled noquota xfs ext3; do
  mkdir -p "$TMP/bin-q-$kind"
  case "$kind" in
    enabled)
      printf '#!/bin/sh\ncase "$*" in *OPTIONS*) printf "usrquota,errors=remount-ro\\n";; *) printf "ext4\\n";; esac\n' >"$TMP/bin-q-$kind/findmnt"
      ;;
    noquota)
      printf '#!/bin/sh\ncase "$*" in *OPTIONS*) printf "errors=remount-ro\\n";; *) printf "ext4\\n";; esac\n' >"$TMP/bin-q-$kind/findmnt"
      ;;
    xfs)
      printf '#!/bin/sh\ncase "$*" in *OPTIONS*) printf "rrelatime,prjquota\\n";; *) printf "xfs\\n";; esac\n' >"$TMP/bin-q-$kind/findmnt"
      ;;
    ext3)
      printf '#!/bin/sh\ncase "$*" in *OPTIONS*) printf "rw\\n";; *) printf "ext3\\n";; esac\n' >"$TMP/bin-q-$kind/findmnt"
      ;;
  esac
  chmod +x "$TMP/bin-q-$kind/findmnt"
done
HOSTING_ROOT_VALUE="$TMP/quota"
( export PATH="$TMP/bin-q-enabled:$PATH"; detect_quota; [[ "$QUOTA_STATUS" == "enabled" && "$QUOTA_SUPPORTED" -eq 1 ]] ) && ok "quota ext4 aktif" || fail "quota ext4 aktif"
( export PATH="$TMP/bin-q-noquota:$PATH"; detect_quota; [[ "$QUOTA_STATUS" == "ext4-no-quota" && "$QUOTA_SUPPORTED" -eq 0 ]] ) && ok "ext4 tanpa quota fallback" || fail "ext4 tanpa quota fallback"
( export PATH="$TMP/bin-q-xfs:$PATH"; detect_quota; [[ "$QUOTA_STATUS" == "enabled" ]] ) && ok "quota xfs prjquota" || fail "quota xfs prjquota"
( export PATH="$TMP/bin-q-ext3:$PATH"; detect_quota; [[ "$QUOTA_STATUS" == "unsupported" ]] ) && ok "ext3 tidak didukung" || fail "ext3 tidak didukung"

echo "Port"
mkdir -p "$TMP/bin-ss"
cat >"$TMP/bin-ss/ss" <<'EOF'
#!/bin/sh
printf 'LISTEN 0 4096 127.0.0.1:8080 0.0.0.0:*\n'
EOF
chmod +x "$TMP/bin-ss/ss"
( export PATH="$TMP/bin-ss:$PATH"; port_in_use 8080 ) && ok "port 8080 terdeteksi terpakai" || fail "port 8080 terdeteksi terpakai"
( export PATH="$TMP/bin-ss:$PATH"; ! port_in_use 2222 ) && ok "port 2222 bebas" || fail "port 2222 bebas"

echo "Token Cloudflare"
assert_true "format token lama 40 karakter valid" validate_cf_token_format "0123456789abcdef0123456789abcdef01234567"
assert_true "format token cfut_ valid" validate_cf_token_format "cfut_0123456789abcdef0123456789abcdef01234567abcdef12"
assert_true "format token cfat_ valid" validate_cf_token_format "cfat_0123456789abcdef0123456789abcdef01234567abcdef12"
assert_false "Global API Key cfk_ invalid" validate_cf_token_format "cfk_0123456789abcdef0123456789abcdef01234567abcdef12"
assert_false "token kosong invalid" validate_cf_token_format ""
assert_false "token dengan kutip invalid" validate_cf_token_format 'abc"def'
assert_false "token dengan spasi invalid" validate_cf_token_format "abc def"
assert_false "token bukan 40 karakter invalid" validate_cf_token_format "abc_DEF-123"
assert_false "token dengan = invalid" validate_cf_token_format "0123456789abcdef0123456789abcdef0123456="
TUNNEL_TOKEN="$(python3 - <<'PY'
import base64, json
print(base64.b64encode(json.dumps({"a": "0" * 32, "t": "00000000-0000-0000-0000-000000000000", "s": "x" * 64}).encode()).decode())
PY
)"
assert_true "tunnel token base64 JSON valid" validate_cf_tunnel_token "$TUNNEL_TOKEN"
assert_false "API token bukan tunnel token" validate_cf_tunnel_token "0123456789abcdef0123456789abcdef01234567"
assert_false "base64 non-JSON invalid" validate_cf_tunnel_token "aGVsbG8="
assert_true "klasifikasi API token" test "$(cf_token_kind "0123456789abcdef0123456789abcdef01234567")" = "api"
assert_true "klasifikasi tunnel token" test "$(cf_token_kind "$TUNNEL_TOKEN")" = "tunnel"
assert_true "klasifikasi token invalid" test "$(cf_token_kind "aGVsbG8=")" = "invalid"
meta="$(cf_tunnel_token_meta "$TUNNEL_TOKEN")"
[[ "$meta" == "00000000000000000000000000000000"$'\n'"00000000-0000-0000-0000-000000000000" ]] && ok "metadata tunnel token terbaca" || fail "metadata tunnel token: $meta"
(
  CLOUDFLARED_DIR="$TMP/cfdir"
  CLOUDFLARED_TOKEN_FILE="$TMP/cfdir/tunnel.env"
  CLOUDFLARE_STATE_FILE="$TMP/cfdir/cloudflare.env"
  CONFIG_DIR="$TMP/cfdir"
  PANEL_HOST_VALUE="panel.example.test"
  DOMAIN_VALUE="example.test"
  HTTP_PORT_VALUE="8080"
  CF_API_TOKEN_VALUE="$TUNNEL_TOKEN"
  install_cloudflared_unit() { return 0; }
  setup_cloudflare_tunnel_token >/dev/null 2>&1
  [[ "$(stat -c %a "$CLOUDFLARED_TOKEN_FILE")" == "600" ]] || exit 1
  grep -qx "TUNNEL_TOKEN=$TUNNEL_TOKEN" "$CLOUDFLARED_TOKEN_FILE" || exit 1
  grep -qx "CF_TUNNEL_ID=00000000-0000-0000-0000-000000000000" "$CLOUDFLARE_STATE_FILE" || exit 1
) && ok "setup tunnel token menulis file 0600" || fail "setup tunnel token menulis file 0600"
CF_API_TOKEN_VALUE="0123456789abcdef0123456789abcdef01234567"
write_cf_token_file
assert_true "file token mode 0600" test "$(stat -c %a "$CF_TOKEN_FILE")" = "600"
assert_true "isi token benar" test "$(cat "$CF_TOKEN_FILE")" = "$CF_API_TOKEN_VALUE"

CF_API_TOKEN_VALUE=""
ASSUME_YES=1
MODE="install"
prompt_cf_token
[[ -z "$CF_API_TOKEN_VALUE" ]] && ok "noninteraktif tidak prompt token" || fail "noninteraktif tidak prompt token"
CF_API_TOKEN_VALUE="0123456789abcdef0123456789abcdef01234567"
ASSUME_YES=0
assert_false "token sudah ada tidak prompt" should_prompt_cf_token
CF_API_TOKEN_VALUE=""

echo "Reserved subdomain merge"
printf 'new\nportofolio\npanel\n*\nblog\nfoo.bar\n' >"$TMP/reserved.txt"
out="$(merge_reserved_labels "Blog, old" "$TMP/reserved.txt")"
[[ "$out" == "blog,new,old,portofolio" ]] && ok "merge reserved unik dan filter" || fail "merge reserved: $out"

echo "Konflik dan reserved DNS (Python helper)"
TMP_DIR="$TMP"
write_cf_helper
python3 - "$TMP_DIR/cf_setup.py" <<'PY'
import importlib.util
import sys

spec = importlib.util.spec_from_file_location("cf_setup", sys.argv[1])
mod = importlib.util.module_from_spec(spec)
spec.loader.exec_module(mod)

domain = "chunk.my.id"
records = [
    {"name": "portofolio.chunk.my.id", "type": "A", "content": "203.0.113.5"},
    {"name": "blog.chunk.my.id", "type": "CNAME", "content": "old.example"},
    {"name": "panel.chunk.my.id", "type": "CNAME", "content": "tunnel-1.cfargotunnel.com"},
    {"name": "*.chunk.my.id", "type": "CNAME", "content": "tunnel-1.cfargotunnel.com"},
    {"name": "chunk.my.id", "type": "A", "content": "203.0.113.5"},
]
labels = sorted({lbl for r in records for lbl in [mod.label_for(r, domain)] if lbl})
assert labels == ["blog", "portofolio"], labels

mod.check_conflicts(records, domain, "panel.chunk.my.id", "tunnel-1", False)
try:
    mod.check_conflicts(records, domain, "panel.chunk.my.id", "tunnel-2", False)
    raise SystemExit("conflict tunnel beda harus gagal")
except mod.CFError:
    pass
mod.check_conflicts(records, domain, "panel.chunk.my.id", "tunnel-2", True)

bad = [{"name": "panel.chunk.my.id", "type": "A", "content": "203.0.113.9"}]
try:
    mod.check_conflicts(bad, domain, "panel.chunk.my.id", "", False)
    raise SystemExit("record panel bentrok harus gagal")
except mod.CFError:
    pass
mod.check_conflicts(bad, domain, "panel.chunk.my.id", "", True)
PY
ok "label DNS reserved dan konflik"

echo "Apt idempotent (mock dpkg/apt-get)"
mkdir -p "$TMP/bin-apt" "$TMP/installed"
cat >"$TMP/bin-apt/dpkg" <<EOF
#!/bin/sh
pkg="\${2:-}"
[ -f "$TMP/installed/\$pkg" ]
EOF
cat >"$TMP/bin-apt/apt-get" <<EOF
#!/bin/sh
printf '%s\n' "\$*" >>"$TMP/apt.log"
for arg in "\$@"; do
  case "\$arg" in
    -*) ;;
    install|--no-install-recommends) ;;
    *) touch "$TMP/installed/\$arg" ;;
  esac
done
EOF
chmod +x "$TMP/bin-apt/dpkg" "$TMP/bin-apt/apt-get"
: >"$TMP/apt.log"
( export PATH="$TMP/bin-apt:$PATH"; apt_install_missing php-fpm php-cli ) && ok "apt install pertama" || fail "apt install pertama"
first_count="$(wc -l <"$TMP/apt.log")"
( export PATH="$TMP/bin-apt:$PATH"; apt_install_missing php-fpm php-cli ) && ok "apt install kedua" || fail "apt install kedua"
second_count="$(wc -l <"$TMP/apt.log")"
[[ "$first_count" -eq 1 && "$second_count" -eq 1 ]] && ok "rerun apt tidak install ulang" || fail "rerun apt masih install ($first_count -> $second_count)"

echo "Resolve settings dan reserved config"
cat >"$TMP/config.env" <<EOF
DOMAIN=example.test
PANEL_HOST=panel.example.test
HTTP_ADDR=127.0.0.1:18080
SFTP_ADDR=0.0.0.0:12222
DATA_DIR=$TMP/data
HOSTING_ROOT=$TMP/hosting
RESERVED_SUBDOMAINS=existing,blog
EOF
CONFIG_FILE="$TMP/config.env"
MODE="install"
DOMAIN_SET=0
PANEL_HOST_SET=0
HTTP_ADDR_SET=0
SFTP_PORT_SET=0
VERSION="v0.10.3"
NODE_MAJOR="22"
CF_API_TOKEN_VALUE=""
resolve_settings
[[ "$DOMAIN_VALUE" == "example.test" && "$PANEL_HOST_VALUE" == "panel.example.test" && "$HTTP_PORT_VALUE" == "18080" && "$SFTP_PORT_VALUE" == "12222" && "$RESERVED_SUBDOMAINS_VALUE" == "existing,blog" ]] && ok "config lama terbaca" || fail "config lama terbaca"
DOMAIN_SET=1
DOMAIN_FLAG="new.example"
PANEL_HOST_SET=1
PANEL_HOST_FLAG="admin.new.example"
HTTP_ADDR_SET=1
HTTP_ADDR_FLAG="127.0.0.1:18081"
SFTP_PORT_SET=1
SFTP_PORT_FLAG="12223"
resolve_settings
[[ "$DOMAIN_VALUE" == "new.example" && "$PANEL_HOST_VALUE" == "admin.new.example" && "$HTTP_PORT_VALUE" == "18081" && "$SFTP_PORT_VALUE" == "12223" ]] && ok "override flag terbaca" || fail "override flag terbaca"
( SFTP_PORT_SET=1; SFTP_PORT_FLAG="18081"; HTTP_ADDR_SET=1; HTTP_ADDR_FLAG="127.0.0.1:18081"; DOMAIN_SET=0; PANEL_HOST_SET=0; resolve_settings ) >/dev/null 2>&1 && fail "port HTTP=SFTP harus ditolak" || ok "port HTTP=SFTP ditolak"

echo "Secret database dan SSO"
TMP_DIR="$TMP"
ensure_secret_file "$TMP/keys/db.key" "database" >/dev/null
first_key="$(cat "$TMP/keys/db.key")"
[[ -n "$first_key" && "$(stat -c %a "$TMP/keys/db.key")" == "600" ]] && ok "secret dibuat mode 0600" || fail "secret dibuat mode 0600"
ensure_secret_file "$TMP/keys/db.key" "database" >/dev/null
[[ "$(cat "$TMP/keys/db.key")" == "$first_key" ]] && ok "secret lama dipertahankan" || fail "secret lama dipertahankan"

echo "Permission phpMyAdmin dan unit PHP lama"
mkdir -p "$TMP/secure/phpmyadmin"
printf 'key' >"$TMP/secure/db.key"
printf 'sso' >"$TMP/secure/sso.key"
printf 'ini' >"$TMP/secure/phpmyadmin/php.ini"
printf 'fpm' >"$TMP/secure/phpmyadmin/php-fpm.conf"
chmod 0600 "$TMP/secure/db.key" "$TMP/secure/sso.key"
chmod 0755 "$TMP/secure" "$TMP/secure/phpmyadmin"
chmod 0644 "$TMP/secure/phpmyadmin/php.ini" "$TMP/secure/phpmyadmin/php-fpm.conf"
secure_phpmyadmin_permissions "$TMP/secure" "$TMP/secure/sso.key" "$TMP/secure/phpmyadmin"
[[ "$(stat -c %a "$TMP/secure")" == "711" ]] && ok "folder config bisa ditraversi service" || fail "folder config bisa ditraversi service"
[[ "$(stat -c %a "$TMP/secure/sso.key")" == "640" ]] && ok "sso.key bisa dibaca www-data" || fail "sso.key bisa dibaca www-data"
[[ "$(stat -c %a "$TMP/secure/db.key")" == "600" ]] && ok "db.key tetap 0600" || fail "db.key tetap 0600"
[[ "$(stat -c %a "$TMP/secure/phpmyadmin")" == "750" ]] && ok "folder phpmyadmin 0750" || fail "folder phpmyadmin 0750"
[[ "$(stat -c %a "$TMP/secure/phpmyadmin/php-fpm.conf")" == "640" ]] && ok "config phpmyadmin 0640" || fail "config phpmyadmin 0640"
cat >"$TMP/legacy-php.service" <<'EOF'
[Service]
ExecStart=/usr/sbin/php-fpm8.5 --nodaemonize --fpm-config /etc/hosting-panel/%i/php-fpm.conf -c /etc/hosting-panel/%i/php.ini
EOF
if fix_legacy_php_unit "$TMP/legacy-php.service"; then ok "unit PHP lama diperbaiki"; else fail "unit PHP lama diperbaiki"; fi
if grep -q -- '--fpm-config /etc/hosting-panel/php/%i/php-fpm.conf -c /etc/hosting-panel/php/%i/php.ini' "$TMP/legacy-php.service"; then ok "path config PHP benar"; else fail "path config PHP benar"; fi
if fix_legacy_php_unit "$TMP/legacy-php.service"; then fail "unit PHP idempotent"; else ok "unit PHP idempotent"; fi

echo "Runtime version dan permission config PHP/app"
[[ "$(normalize_version_list '8.2, 8.3  8.4')" == "8.2 8.3 8.4" ]] && ok "normalize daftar versi" || fail "normalize daftar versi"
( PHP_VERSIONS="8.2 bad"; resolve_settings ) >/dev/null 2>&1 && fail "PHP_VERSIONS invalid ditolak" || ok "PHP_VERSIONS invalid ditolak"
( NODE_VERSIONS="20 x"; resolve_settings ) >/dev/null 2>&1 && fail "NODE_VERSIONS invalid ditolak" || ok "NODE_VERSIONS invalid ditolak"
mkdir -p "$TMP/runtime/php/alice/8.3" "$TMP/runtime/apps/alice"
printf 'ini' >"$TMP/runtime/php/alice/php.ini"
printf 'fpm' >"$TMP/runtime/php/alice/php-fpm.conf"
printf 'ini' >"$TMP/runtime/php/alice/8.3/php.ini"
printf 'fpm' >"$TMP/runtime/php/alice/8.3/php-fpm.conf"
printf '#!/bin/sh\n' >"$TMP/runtime/apps/alice/toko.sh"
chmod 0750 "$TMP/runtime/php" "$TMP/runtime/apps" "$TMP/runtime/php/alice" "$TMP/runtime/php/alice/8.3" "$TMP/runtime/apps/alice"
chmod 0644 "$TMP/runtime/php/alice/php.ini" "$TMP/runtime/php/alice/php-fpm.conf" "$TMP/runtime/php/alice/8.3/php.ini" "$TMP/runtime/php/alice/8.3/php-fpm.conf" "$TMP/runtime/apps/alice/toko.sh"
fix_runtime_permissions "$TMP/runtime"
[[ "$(stat -c %a "$TMP/runtime/php")" == "755" && "$(stat -c %a "$TMP/runtime/apps")" == "755" ]] && ok "parent php/apps 0755" || fail "parent php/apps 0755"
[[ "$(stat -c %a "$TMP/runtime/php/alice")" == "750" && "$(stat -c %a "$TMP/runtime/php/alice/8.3")" == "750" ]] && ok "folder user/versi PHP 0750" || fail "folder user/versi PHP 0750"
[[ "$(stat -c %a "$TMP/runtime/php/alice/php-fpm.conf")" == "640" && "$(stat -c %a "$TMP/runtime/php/alice/8.3/php.ini")" == "640" ]] && ok "config PHP 0640" || fail "config PHP 0640"
[[ "$(stat -c %a "$TMP/runtime/apps/alice/toko.sh")" == "750" ]] && ok "script app 0750" || fail "script app 0750"

echo "Filter package PHP tersedia"
(
  install_php_repo() { return 0; }
  apt_install_missing() { printf '%s\n' "$*" >"$TMP/php-pkg.log"; }
  apt-cache() { case "$*" in *php8.5-fpm*|*php8.5-bcmath*|*php8.5-opcache*) return 0 ;; *) return 1 ;; esac; }
  PHP_VERSIONS="8.2 8.5"
  install_php_packages >/dev/null
  grep -q 'php8.5-fpm' "$TMP/php-pkg.log" && ! grep -q 'php8.2-fpm' "$TMP/php-pkg.log"
) && ok "versi PHP tidak tersedia dilewati" || fail "versi PHP tidak tersedia dilewati"
if grep -q 'php8.5-bcmath' "$TMP/php-pkg.log" && grep -q 'php8.5-opcache' "$TMP/php-pkg.log"; then
  ok "ekstensi bcmath dan opcache ikut dipasang"
else
  fail "ekstensi bcmath dan opcache ikut dipasang"
fi
(
  install_php_repo() { return 0; }
  apt_install_missing() { printf '%s\n' "$*" >"$TMP/php-pkg-noopcache.log"; }
  apt-cache() { case "$*" in *php8.5-fpm*|*php8.5-bcmath*) return 0 ;; *) return 1 ;; esac; }
  PHP_VERSIONS="8.5"
  install_php_packages >/dev/null 2>&1
  grep -q 'php8.5-bcmath' "$TMP/php-pkg-noopcache.log" && ! grep -q 'php8.5-opcache' "$TMP/php-pkg-noopcache.log"
) && ok "opcache tidak tersedia tetap lanjut" || fail "opcache tidak tersedia tetap lanjut"
(
  install_php_repo() { return 0; }
  apt_install_missing() { printf '%s\n' "$*" >"$TMP/php-pkg-fallback.log"; }
  apt-cache() { case "$*" in *php-bcmath*) return 0 ;; *) return 1 ;; esac; }
  PHP_VERSIONS="8.2 8.5"
  install_php_packages >/dev/null
  grep -q 'php-fpm php-cli' "$TMP/php-pkg-fallback.log" && grep -q 'php-bcmath' "$TMP/php-pkg-fallback.log" && ! grep -q 'php-opcache' "$TMP/php-pkg-fallback.log"
) && ok "fallback package PHP distro" || fail "fallback package PHP distro"

echo "Cari binary php-fpm"
mkdir -p "$TMP/php-a" "$TMP/php-b"
printf '#!/bin/sh\n' >"$TMP/php-a/php-fpm8.4"
printf '#!/bin/sh\n' >"$TMP/php-a/php-fpm8.5"
printf '#!/bin/sh\n' >"$TMP/php-b/php-fpm8.6"
chmod 0755 "$TMP/php-a/php-fpm8.4" "$TMP/php-a/php-fpm8.5" "$TMP/php-b/php-fpm8.6"
if got="$(find_php_fpm_bin "$TMP/php-a" "$TMP/php-missing")" && [[ "$got" == "$TMP/php-a/php-fpm8.5" ]]; then
  ok "glob kosong tidak menggagalkan pencarian php-fpm"
else
  fail "glob kosong tidak menggagalkan pencarian php-fpm"
fi
if got="$(find_php_fpm_bin "$TMP/php-a" "$TMP/php-b")" && [[ "$got" == "$TMP/php-b/php-fpm8.6" ]]; then
  ok "pilih php-fpm versi tertinggi"
else
  fail "pilih php-fpm versi tertinggi"
fi

echo "Retry apt-get update"
mkdir -p "$TMP/apt-retry-bin"
cat >"$TMP/apt-retry-bin/apt-get" <<'EOF'
#!/bin/sh
count_file="$TMP_APT_COUNT"
n=0
[ -f "$count_file" ] && n="$(cat "$count_file")"
n=$((n + 1))
printf '%s' "$n" >"$count_file"
[ "$n" -ge 2 ]
EOF
chmod 0755 "$TMP/apt-retry-bin/apt-get"
if (
  export PATH="$TMP/apt-retry-bin:$PATH"
  export TMP_APT_COUNT="$TMP/apt-count"
  sleep() { :; }
  apt_update_retry >/dev/null 2>&1
  [[ "$(cat "$TMP/apt-count")" == "2" ]]
); then
  ok "apt-get update dicoba ulang saat gagal"
else
  fail "apt-get update dicoba ulang saat gagal"
fi

echo "Install Composer (mock curl/php)"
mkdir -p "$TMP/composer-mock" "$TMP/composer-tmp"
cat >"$TMP/composer-mock/curl" <<'EOF'
#!/bin/sh
out=""
url=""
while [ $# -gt 0 ]; do
  case "$1" in
    -o) out="$2"; shift 2 ;;
    http*) url="$1"; shift ;;
    *) shift ;;
  esac
done
case "$url" in
  *composer.phar.sha256sum) printf 'checksum-ok  composer.phar\n' >"$out" ;;
  *composer.phar) printf '<?php echo "phar";' >"$out" ;;
  *) exit 22 ;;
esac
EOF
cat >"$TMP/composer-mock/php" <<'EOF'
#!/bin/sh
if [ "$1" = "-r" ]; then
  printf 'checksum-ok'
  exit 0
fi
if [ "$1" = "--version" ]; then
  printf 'Composer version 2.8.0\n'
  exit 0
fi
if [ "$1" = "--version" ] || [ "$2" = "--version" ]; then
  printf 'Composer version 2.8.0\n'
  exit 0
fi
for arg in "$@"; do
  case "$arg" in
    --install-dir=*)
      dir="${arg#--install-dir=}"
      mkdir -p "$dir"
      printf '#!/bin/sh\nprintf "Composer version 2.8.0\\n"\n' >"$dir/composer"
      chmod 0755 "$dir/composer"
      ;;
  esac
done
EOF
chmod 0755 "$TMP/composer-mock/curl" "$TMP/composer-mock/php"
if (
  export PATH="$TMP/composer-mock:/usr/bin:/bin"
  TMP_DIR="$TMP/composer-tmp"
  COMPOSER_BIN_DIR="$TMP/composer-bin"
  apt_install_missing() { return 0; }
  install_composer >/dev/null
  [[ -x "$TMP/composer-bin/composer" ]]
); then
  ok "installer Composer memverifikasi checksum dan memasang binary"
else
  fail "installer Composer memverifikasi checksum dan memasang binary"
fi
mkdir -p "$TMP/composer-bad"
cat >"$TMP/composer-bad/php" <<'EOF'
#!/bin/sh
if [ "$1" = "-r" ]; then
  printf 'checksum-salah'
  exit 0
fi
exit 1
EOF
chmod 0755 "$TMP/composer-bad/php"
mkdir -p "$TMP/composer-fix"
printf '#!/bin/sh\nprintf "Composer version 2.8.0\\n"\n' >"$TMP/composer-fix/composer"
chmod 0644 "$TMP/composer-fix/composer"
if (
  COMPOSER_BIN_DIR="$TMP/composer-fix"
  install_composer >/dev/null
  [[ -x "$TMP/composer-fix/composer" ]]
); then
  ok "composer non-executable diperbaiki permission-nya"
else
  fail "composer non-executable diperbaiki permission-nya"
fi
if (
  export PATH="$TMP/composer-bad:$TMP/composer-mock:/usr/bin:/bin"
  TMP_DIR="$TMP/composer-tmp"
  COMPOSER_BIN_DIR="$TMP/composer-bad-bin"
  apt_install_missing() { return 0; }
  install_composer >/dev/null 2>&1
); then
  fail "checksum Composer salah harus ditolak"
else
  ok "checksum Composer salah harus ditolak"
fi

printf '\n%s test lulus, %s gagal\n' "$passed" "$failed"
((failed == 0))

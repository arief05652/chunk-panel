#!/usr/bin/env bash
# Chunk Panel installer: paket runtime, panel, dan Cloudflare Tunnel via API token.
set -Eeuo pipefail

REPO="${CHUNK_PANEL_REPO:-arief05652/chunk-panel}"
VERSION="${CHUNK_PANEL_VERSION:-v0.10.2}"
CONFIG_DIR="/etc/hosting-panel"
CONFIG_FILE="${CONFIG_DIR}/config.env"
CLOUDFLARE_STATE_FILE="${CONFIG_DIR}/cloudflare.env"
BIN="/usr/local/bin/chunk-panel"
LEGACY_UPDATE_BIN="/usr/local/bin/chunk-panel-update"
LEGACY_UNINSTALL_BIN="/usr/local/bin/chunk-panel-uninstall"
SERVICE="hosting-panel.service"
UNIT_FILE="/etc/systemd/system/${SERVICE}"
CLOUDFLARED_DIR="/etc/cloudflared"
CLOUDFLARED_TOKEN_FILE="${CLOUDFLARED_DIR}/tunnel.env"
CLOUDFLARED_SERVICE="cloudflared.service"
CLOUDFLARED_UNIT="/etc/systemd/system/${CLOUDFLARED_SERVICE}"
DB_KEY_FILE="${CONFIG_DIR}/db.key"
SSO_KEY_FILE="${CONFIG_DIR}/sso.key"
PHPMYADMIN_CONFIG_DIR="${CONFIG_DIR}/phpmyadmin"
PHPMYADMIN_SERVICE="hosting-phpmyadmin.service"
PHPMYADMIN_UNIT="/etc/systemd/system/${PHPMYADMIN_SERVICE}"
PHPMYADMIN_CONF="/etc/phpmyadmin/conf.d/zz-chunk-panel.php"
PHPMYADMIN_SIGNON="/usr/share/phpmyadmin/chunk-signon.php"
PHP_UNIT_FILE="/etc/systemd/system/hosting-php@.service"
LOG_FILE="/var/log/hosting-panel-install.log"
DEFAULT_DOMAIN="chunk.my.id"
DEFAULT_HTTP_ADDR="127.0.0.1:8080"
DEFAULT_SFTP_PORT="2222"
DEFAULT_DATA_DIR="/var/lib/hosting-panel"
DEFAULT_HOSTING_ROOT="/home/hosting"
DEFAULT_WHATSAPP="6281234567890"

MODE="install"
ASSUME_YES=0
FORCE_DNS=0
RECONFIGURE_TUNNEL=0
DOMAIN_FLAG=""
DOMAIN_SET=0
PANEL_HOST_FLAG=""
PANEL_HOST_SET=0
HTTP_ADDR_FLAG=""
HTTP_ADDR_SET=0
SFTP_PORT_FLAG=""
SFTP_PORT_SET=0
ADMIN_USERNAME="${ADMIN_USERNAME:-admin}"
CF_API_TOKEN_VALUE="${CF_API_TOKEN:-}"
INSTALL_PHP=1
INSTALL_NODE=1
INSTALL_PYTHON=1
NODE_MAJOR="${NODE_MAJOR:-24}"
PHP_VERSIONS="${PHP_VERSIONS:-8.2 8.3 8.4 8.5}"
NODE_VERSIONS="${NODE_VERSIONS:-20 22 24}"
PYTHON_VERSIONS="${PYTHON_VERSIONS:-3.11 3.12 3.13}"
NVM_DIR="/opt/nvm"
UV_PYTHON_DIR="/opt/uv/python"
ARCH=""
CHECKS_FAILED=0
LOG_ENABLED=0
TMP_DIR=""
CF_FULL_CHECKED=0
CF_TOKEN_FILE=""
CF_TOKEN_KIND=""
PUBLIC_IP_VALUE=""
LOCAL_IP_VALUE=""
PUBLIC_IP_DIRECT=0
NETWORK_STATUS="unknown"
QUOTA_FS=""
QUOTA_STATUS="unknown"
QUOTA_SUPPORTED=0

DOMAIN_VALUE=""
PANEL_HOST_VALUE=""
HTTP_ADDR_VALUE=""
HTTP_PORT_VALUE=""
SFTP_ADDR_VALUE=""
SFTP_PORT_VALUE=""
DATA_DIR_VALUE=""
HOSTING_ROOT_VALUE=""
WHATSAPP_VALUE=""
RESERVED_SUBDOMAINS_VALUE=""

usage() {
  cat <<'EOF'
Pemakaian: sudo bash install.sh [opsi]

Opsi:
  --check                    Jalankan preflight check saja, tanpa mengubah sistem
  --upgrade                  Ganti binary/unit/config yang ada, data tetap disimpan
  --uninstall [opsi]         Teruskan ke 'chunk-panel uninstall' (mis. --purge, --yes, --dry-run)
  --yes, -y                  Lewati konfirmasi interaktif
  --domain <domain>          Domain utama (default: chunk.my.id atau config lama)
  --panel-host <host>        Host panel (default: panel.<domain>)
  --http-addr <host:port>    Alamat HTTP panel (default: 127.0.0.1:8080)
  --sftp-port <port>         Port SFTP (default: 2222)
  --version <tag>            Tag release yang diunduh (default: v0.10.2)
  --cf-api-token <token>     API token atau tunnel token Cloudflare (atau env CF_API_TOKEN)
                             Jika kosong saat interaktif, installer meminta paste token
                             tersembunyi; Enter kosong = lewati tunnel
  --reconfigure-tunnel       Jalankan ulang setup Cloudflare Tunnel/DNS
  --force-dns                Timpa record DNS panel/* yang bentrok
  --admin-user <user>        Username admin saat bootstrap (default: admin)
  --php, --no-php            Pasang / lewati PHP-FPM + ekstensi
  --node, --no-node          Pasang / lewati Node.js LTS
  --python, --no-python      Pasang / lewati Python 3
  --node-version <major>     Major Node default/symlink (default: 24 atau env NODE_MAJOR)
  -h, --help                 Tampilkan bantuan ini

Environment:
  CHUNK_PANEL_VERSION        Tag release (default: v0.10.2)
  CHUNK_PANEL_REPO           Repo GitHub (default: arief05652/chunk-panel)
  ADMIN_USERNAME             Username admin (default: admin)
  WHATSAPP_NUMBER            Nomor WhatsApp landing page
  CF_API_TOKEN               API token atau tunnel token Cloudflare (lebih aman dari argumen CLI)
  NODE_MAJOR                 Major Node.js default/symlink (default: 24)
  PHP_VERSIONS               Daftar versi PHP dipisah spasi (default: "8.2 8.3 8.4 8.5")
  NODE_VERSIONS              Daftar major Node via nvm (default: "20 22 24")
  PYTHON_VERSIONS            Daftar versi Python via uv (default: "3.11 3.12 3.13")

Izin API token Cloudflare:
  Account: Cloudflare Tunnel: Edit
  Zone:    DNS: Edit
  Zone:    Zone: Read

Contoh:
  sudo bash install.sh
  sudo bash install.sh --check
  sudo bash install.sh --yes --domain chunk.my.id --sftp-port 2222
  sudo bash install.sh --yes --cf-api-token "$TOKEN"
  printf 'password-admin\n' | sudo bash install.sh --yes
  sudo bash install.sh --upgrade --yes
  sudo bash install.sh --upgrade --reconfigure-tunnel --cf-api-token "$TOKEN" --yes
  sudo bash install.sh --uninstall --dry-run
  sudo bash install.sh --uninstall --yes
  sudo bash install.sh --uninstall --purge --yes
EOF
}

parse_args() {
  while (($# > 0)); do
    case "$1" in
      --check) MODE="check" ;;
      --upgrade) MODE="upgrade" ;;
      --yes|-y) ASSUME_YES=1 ;;
      --force-dns) FORCE_DNS=1 ;;
      --reconfigure-tunnel) RECONFIGURE_TUNNEL=1 ;;
      --domain)
        (($# >= 2)) || die "--domain butuh nilai"
        DOMAIN_FLAG="$2"
        DOMAIN_SET=1
        shift
        ;;
      --domain=*)
        DOMAIN_FLAG="${1#*=}"
        DOMAIN_SET=1
        ;;
      --panel-host)
        (($# >= 2)) || die "--panel-host butuh nilai"
        PANEL_HOST_FLAG="$2"
        PANEL_HOST_SET=1
        shift
        ;;
      --panel-host=*)
        PANEL_HOST_FLAG="${1#*=}"
        PANEL_HOST_SET=1
        ;;
      --http-addr)
        (($# >= 2)) || die "--http-addr butuh nilai"
        HTTP_ADDR_FLAG="$2"
        HTTP_ADDR_SET=1
        shift
        ;;
      --http-addr=*)
        HTTP_ADDR_FLAG="${1#*=}"
        HTTP_ADDR_SET=1
        ;;
      --sftp-port)
        (($# >= 2)) || die "--sftp-port butuh nilai"
        SFTP_PORT_FLAG="$2"
        SFTP_PORT_SET=1
        shift
        ;;
      --sftp-port=*)
        SFTP_PORT_FLAG="${1#*=}"
        SFTP_PORT_SET=1
        ;;
      --version)
        (($# >= 2)) || die "--version butuh nilai"
        VERSION="$2"
        shift
        ;;
      --version=*)
        VERSION="${1#*=}"
        ;;
      --cf-api-token)
        (($# >= 2)) || die "--cf-api-token butuh nilai"
        CF_API_TOKEN_VALUE="$2"
        shift
        ;;
      --cf-api-token=*)
        CF_API_TOKEN_VALUE="${1#*=}"
        ;;
      --admin-user)
        (($# >= 2)) || die "--admin-user butuh nilai"
        ADMIN_USERNAME="$2"
        shift
        ;;
      --admin-user=*)
        ADMIN_USERNAME="${1#*=}"
        ;;
      --node-version)
        (($# >= 2)) || die "--node-version butuh nilai"
        NODE_MAJOR="$2"
        shift
        ;;
      --node-version=*)
        NODE_MAJOR="${1#*=}"
        ;;
      --php) INSTALL_PHP=1 ;;
      --no-php) INSTALL_PHP=0 ;;
      --node) INSTALL_NODE=1 ;;
      --no-node) INSTALL_NODE=0 ;;
      --python) INSTALL_PYTHON=1 ;;
      --no-python) INSTALL_PYTHON=0 ;;
      -h|--help)
        usage
        exit 0
        ;;
      *)
        die "argumen tidak dikenal: $1 (pakai --help)"
        ;;
    esac
    shift
  done
}

log_file() {
  [[ "$LOG_ENABLED" -eq 1 ]] || return 0
  printf '%s %s\n' "$(date '+%F %T')" "$*" >>"$LOG_FILE" 2>/dev/null || true
}

log() {
  printf '[chunk-panel] %s\n' "$*"
  log_file "[chunk-panel] $*"
}
check_ok() {
  printf '  [ OK ] %s\n' "$*"
  log_file "[ OK ] $*"
}
check_fail() {
  printf '  [FAIL] %s\n' "$*" >&2
  log_file "[FAIL] $*"
  CHECKS_FAILED=$((CHECKS_FAILED + 1))
}
check_warn() {
  printf '  [WARN] %s\n' "$*" >&2
  log_file "[WARN] $*"
}
die() {
  printf '[chunk-panel] ERROR: %s\n' "$*" >&2
  log_file "ERROR: $*"
  exit 1
}

cleanup() {
  if [[ -n "${TMP_DIR:-}" && -d "$TMP_DIR" ]]; then
    rm -rf -- "$TMP_DIR" || true
  fi
}

on_error() {
  local rc=$?
  local line="${1:-?}"
  printf '[chunk-panel] ERROR pada baris %s (exit %s)\n' "$line" "$rc" >&2
  log_file "ERROR pada baris $line (exit $rc)"
}

init_log() {
  if [[ "${EUID}" -eq 0 ]]; then
    touch "$LOG_FILE" 2>/dev/null || true
    chmod 0640 "$LOG_FILE" 2>/dev/null || true
    LOG_ENABLED=1
  fi
}

config_get() {
  local key="$1"
  [[ -f "$CONFIG_FILE" ]] || return 0
  grep -E "^${key}=" "$CONFIG_FILE" | tail -n 1 | cut -d= -f2- | sed -e 's/^"//' -e 's/"$//' -e "s/^'//" -e "s/'$//" || true
}

merge_reserved_labels() {
  local existing="${1:-}" new_file="${2:-}"
  {
    printf '%s\n' "$existing" | tr ',' '\n'
    if [[ -n "$new_file" && -f "$new_file" ]]; then
      cat "$new_file"
    fi
  } | tr '[:upper:]' '[:lower:]' | awk '
    {
      gsub(/^[ \t]+|[ \t]+$/, "", $0)
      if ($0 != "" && $0 != "*" && $0 != "panel" && $0 ~ /^[a-z0-9][a-z0-9-]*$/) print
    }
  ' | sort -u | awk 'BEGIN{first=1} {if (!first) printf ","; printf "%s", $0; first=0}'
}

config_set_reserved() {
  local labels="$1"
  local tmp="${TMP_DIR}/config.env.reserved"
  [[ -f "$CONFIG_FILE" ]] || return 0
  awk 'index($0, "RESERVED_SUBDOMAINS=") != 1 { print }' "$CONFIG_FILE" >"$tmp"
  printf 'RESERVED_SUBDOMAINS=%s\n' "$labels" >>"$tmp"
  install -m 0600 -o root -g root "$tmp" "$CONFIG_FILE"
}

normalize_version_list() {
  printf '%s' "${1//,/ }" | tr -s '[:space:]' ' ' | sed 's/^ //; s/ $//'
}

resolve_settings() {
  local existing_domain existing_panel existing_http existing_sftp existing_data existing_hosting existing_whatsapp existing_reserved
  existing_domain="$(config_get DOMAIN)"
  existing_panel="$(config_get PANEL_HOST)"
  existing_http="$(config_get HTTP_ADDR)"
  existing_sftp="$(config_get SFTP_ADDR)"
  existing_data="$(config_get DATA_DIR)"
  existing_hosting="$(config_get HOSTING_ROOT)"
  existing_whatsapp="$(config_get WHATSAPP_NUMBER)"
  existing_reserved="$(config_get RESERVED_SUBDOMAINS)"

  DOMAIN_VALUE="${existing_domain:-$DEFAULT_DOMAIN}"
  DOMAIN_VALUE="${DOMAIN_VALUE,,}"
  PANEL_HOST_VALUE="${existing_panel:-panel.${DOMAIN_VALUE}}"
  PANEL_HOST_VALUE="${PANEL_HOST_VALUE,,}"
  HTTP_ADDR_VALUE="${existing_http:-$DEFAULT_HTTP_ADDR}"
  DATA_DIR_VALUE="${existing_data:-$DEFAULT_DATA_DIR}"
  HOSTING_ROOT_VALUE="${existing_hosting:-$DEFAULT_HOSTING_ROOT}"
  WHATSAPP_VALUE="${existing_whatsapp:-${WHATSAPP_NUMBER:-$DEFAULT_WHATSAPP}}"
  SFTP_PORT_VALUE="${existing_sftp##*:}"
  SFTP_PORT_VALUE="${SFTP_PORT_VALUE:-$DEFAULT_SFTP_PORT}"
  RESERVED_SUBDOMAINS_VALUE="$existing_reserved"

  if ((DOMAIN_SET)); then
    DOMAIN_VALUE="${DOMAIN_FLAG,,}"
    PANEL_HOST_VALUE="panel.${DOMAIN_VALUE}"
  fi
  if ((PANEL_HOST_SET)); then
    PANEL_HOST_VALUE="${PANEL_HOST_FLAG,,}"
  fi
  if ((HTTP_ADDR_SET)); then
    HTTP_ADDR_VALUE="$HTTP_ADDR_FLAG"
  fi
  if ((SFTP_PORT_SET)); then
    SFTP_PORT_VALUE="$SFTP_PORT_FLAG"
  fi

  [[ "$DOMAIN_VALUE" =~ ^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$ ]] || die "domain tidak valid: $DOMAIN_VALUE"
  [[ "$PANEL_HOST_VALUE" =~ ^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$ ]] || die "panel host tidak valid: $PANEL_HOST_VALUE"
  [[ "$SFTP_PORT_VALUE" =~ ^[0-9]+$ ]] || die "port SFTP tidak valid: $SFTP_PORT_VALUE"
  ((10#$SFTP_PORT_VALUE >= 1 && 10#$SFTP_PORT_VALUE <= 65535)) || die "port SFTP harus 1-65535"
  SFTP_PORT_VALUE=$((10#$SFTP_PORT_VALUE))
  SFTP_ADDR_VALUE="0.0.0.0:${SFTP_PORT_VALUE}"

  if [[ ! "$HTTP_ADDR_VALUE" =~ ^([^:[:space:]]+|\[[0-9A-Fa-f:]+\]):([0-9]+)$ ]]; then
    die "HTTP_ADDR tidak valid: $HTTP_ADDR_VALUE"
  fi
  HTTP_PORT_VALUE="${BASH_REMATCH[2]}"
  ((10#$HTTP_PORT_VALUE >= 1 && 10#$HTTP_PORT_VALUE <= 65535)) || die "port HTTP harus 1-65535"
  HTTP_PORT_VALUE=$((10#$HTTP_PORT_VALUE))
  if [[ "$SFTP_PORT_VALUE" == "$HTTP_PORT_VALUE" ]]; then
    die "port SFTP tidak boleh sama dengan port HTTP ($HTTP_PORT_VALUE)"
  fi

  [[ "$VERSION" =~ ^v[0-9][A-Za-z0-9._-]*$ ]] || die "versi release tidak valid: $VERSION"
  [[ "$NODE_MAJOR" =~ ^[0-9]+$ ]] || die "NODE_MAJOR tidak valid: $NODE_MAJOR"
  PHP_VERSIONS="$(normalize_version_list "$PHP_VERSIONS")"
  NODE_VERSIONS="$(normalize_version_list "$NODE_VERSIONS")"
  PYTHON_VERSIONS="$(normalize_version_list "$PYTHON_VERSIONS")"
  [[ -n "$PHP_VERSIONS" ]] || die "PHP_VERSIONS tidak boleh kosong"
  [[ -n "$NODE_VERSIONS" ]] || die "NODE_VERSIONS tidak boleh kosong"
  [[ -n "$PYTHON_VERSIONS" ]] || die "PYTHON_VERSIONS tidak boleh kosong"
  local _v
  for _v in $PHP_VERSIONS; do
    [[ "$_v" =~ ^[0-9]+\.[0-9]+$ ]] || die "PHP_VERSIONS tidak valid: $_v"
  done
  for _v in $NODE_VERSIONS; do
    [[ "$_v" =~ ^[0-9]+$ ]] || die "NODE_VERSIONS tidak valid: $_v"
  done
  for _v in $PYTHON_VERSIONS; do
    [[ "$_v" =~ ^[0-9]+\.[0-9]+$ ]] || die "PYTHON_VERSIONS tidak valid: $_v"
  done
  if [[ -n "$CF_API_TOKEN_VALUE" ]]; then
    CF_API_TOKEN_VALUE="${CF_API_TOKEN_VALUE//[[:space:]]/}"
    CF_TOKEN_KIND="$(cf_token_kind "$CF_API_TOKEN_VALUE")"
    if [[ "$CF_TOKEN_KIND" == "invalid" ]]; then
      die "format token Cloudflare tidak valid (butuh API Token cfut_/cfat_/format lama 40 karakter atau token Cloudflare Tunnel)"
    fi
  else
    CF_TOKEN_KIND="none"
  fi
}

port_in_use() {
  local port="$1"
  command -v ss >/dev/null 2>&1 || return 1
  ss -ltnH 2>/dev/null | awk '{print $4}' | grep -Eq "[:.]${port}$"
}

check_arch() {
  local machine
  machine="$(uname -m)"
  case "$machine" in
    x86_64|amd64) ARCH="amd64" ;;
    aarch64|arm64) ARCH="arm64" ;;
    *)
      check_fail "arsitektur tidak didukung: $machine (butuh amd64/arm64)"
      return 0
      ;;
  esac
  check_ok "arsitektur: $machine (${ARCH})"
}

is_cgnat_ipv4() {
  [[ "$1" =~ ^100\.(6[4-9]|[7-9][0-9]|1[01][0-9]|12[0-7])\.[0-9]+\.[0-9]+$ ]]
}

is_private_ipv4() {
  [[ "$1" =~ ^10\.[0-9]+\.[0-9]+\.[0-9]+$ ]] ||
    [[ "$1" =~ ^192\.168\.[0-9]+\.[0-9]+$ ]] ||
    [[ "$1" =~ ^172\.(1[6-9]|2[0-9]|3[01])\.[0-9]+\.[0-9]+$ ]]
}

detect_network() {
  PUBLIC_IP_VALUE=""
  LOCAL_IP_VALUE=""
  PUBLIC_IP_DIRECT=0
  NETWORK_STATUS="unknown"
  if command -v curl >/dev/null 2>&1; then
    PUBLIC_IP_VALUE="$(curl -fsS --max-time 8 https://api.ipify.org 2>/dev/null || true)"
    if [[ ! "$PUBLIC_IP_VALUE" =~ ^[0-9a-fA-F:.]+$ ]]; then
      PUBLIC_IP_VALUE=""
    fi
  fi
  if command -v ip >/dev/null 2>&1; then
    LOCAL_IP_VALUE="$(ip -4 route get 1.1.1.1 2>/dev/null | awk '{for(i=1;i<=NF;i++) if($i=="src"){print $(i+1); exit}}' || true)"
  fi
  if [[ -z "$LOCAL_IP_VALUE" ]] && command -v hostname >/dev/null 2>&1; then
    LOCAL_IP_VALUE="$(hostname -I 2>/dev/null | awk '{print $1}' || true)"
  fi
  if [[ -z "$PUBLIC_IP_VALUE" ]]; then
    NETWORK_STATUS="unknown"
    return 0
  fi
  if [[ -z "$LOCAL_IP_VALUE" ]]; then
    NETWORK_STATUS="nat"
    return 0
  fi
  if is_cgnat_ipv4 "$LOCAL_IP_VALUE"; then
    NETWORK_STATUS="cgnat"
    return 0
  fi
  if is_private_ipv4 "$LOCAL_IP_VALUE"; then
    NETWORK_STATUS="nat"
    return 0
  fi
  if [[ "$PUBLIC_IP_VALUE" == "$LOCAL_IP_VALUE" ]]; then
    NETWORK_STATUS="direct"
    PUBLIC_IP_DIRECT=1
    return 0
  fi
  NETWORK_STATUS="nat"
}

detect_quota() {
  QUOTA_FS=""
  QUOTA_STATUS="unknown"
  QUOTA_SUPPORTED=0
  local path="$HOSTING_ROOT_VALUE" fs="" opts=""
  while [[ ! -e "$path" && "$path" != "/" ]]; do
    path="$(dirname "$path")"
  done
  if command -v findmnt >/dev/null 2>&1; then
    fs="$(findmnt -n -o FSTYPE -T "$path" 2>/dev/null | head -n1 || true)"
    opts="$(findmnt -n -o OPTIONS -T "$path" 2>/dev/null | head -n1 || true)"
  elif command -v stat >/dev/null 2>&1; then
    fs="$(stat -f -c %T "$path" 2>/dev/null || true)"
  fi
  QUOTA_FS="$fs"
  if [[ "$fs" != "ext4" && "$fs" != "xfs" ]]; then
    QUOTA_STATUS="unsupported"
    return 0
  fi
  if [[ ",$opts," == *",usrquota,"* || ",$opts," == *",quota,"* || ",$opts," == *",prjquota,"* ]]; then
    QUOTA_SUPPORTED=1
    QUOTA_STATUS="enabled"
    return 0
  fi
  if [[ "$fs" == "xfs" ]]; then
    QUOTA_STATUS="xfs-no-quota"
  else
    QUOTA_STATUS="ext4-no-quota"
  fi
}

validate_cf_token_format() {
  local token="$1"
  [[ -n "$token" ]] || return 1
  if [[ "$token" == cfk_* ]]; then
    return 1
  fi
  if [[ "$token" =~ ^cf(ut|at)_[A-Za-z0-9_-]{40,80}$ ]]; then
    return 0
  fi
  [[ "$token" =~ ^[A-Za-z0-9_-]{40}$ ]]
}

validate_cf_tunnel_token() {
  local token="$1"
  [[ -n "$token" ]] || return 1
  [[ "$token" =~ ^[A-Za-z0-9+/=_-]+$ ]] || return 1
  command -v python3 >/dev/null 2>&1 || return 1
  printf '%s' "$token" | python3 -c '
import base64, json, sys
tok = sys.stdin.read().strip()
if not tok:
    raise SystemExit(1)
if len(tok) % 4:
    tok += "=" * (-len(tok) % 4)
try:
    raw = base64.b64decode(tok.replace("-", "+").replace("_", "/"), validate=True)
    data = json.loads(raw.decode("utf-8"))
except Exception:
    raise SystemExit(1)
if not isinstance(data, dict):
    raise SystemExit(1)
for key in ("a", "t", "s"):
    if not isinstance(data.get(key), str) or not data.get(key):
        raise SystemExit(1)
' >/dev/null 2>&1
}

cf_token_kind() {
  local token="$1"
  if [[ -z "$token" ]]; then
    printf 'none'
  elif validate_cf_token_format "$token"; then
    printf 'api'
  elif validate_cf_tunnel_token "$token"; then
    printf 'tunnel'
  else
    printf 'invalid'
  fi
}

cf_tunnel_token_meta() {
  local token="$1"
  printf '%s' "$token" | python3 -c '
import base64, json, sys
tok = sys.stdin.read().strip()
if len(tok) % 4:
    tok += "=" * (-len(tok) % 4)
data = json.loads(base64.b64decode(tok.replace("-", "+").replace("_", "/"), validate=True).decode("utf-8"))
print(data["a"])
print(data["t"])
'
}

should_prompt_cf_token() {
  [[ -z "$CF_API_TOKEN_VALUE" ]] || return 1
  ((ASSUME_YES == 0)) || return 1
  if [[ "$MODE" == "upgrade" && "$RECONFIGURE_TUNNEL" -eq 0 && -f "$CLOUDFLARE_STATE_FILE" && -s "$CLOUDFLARED_TOKEN_FILE" ]]; then
    return 1
  fi
  (: </dev/tty) 2>/dev/null
}

prompt_cf_token() {
  should_prompt_cf_token || return 0
  local token=""
  while true; do
    read -r -s -p "API Token Cloudflare atau Tunnel Token (paste token, kosongkan untuk lewati tunnel): " token </dev/tty || true
    printf '\n'
    token="${token//[[:space:]]/}"
    if [[ -z "$token" ]]; then
      CF_API_TOKEN_VALUE=""
      CF_TOKEN_KIND="none"
      check_warn "token Cloudflare kosong; tunnel tidak disetup otomatis"
      return 0
    fi
    local kind
    kind="$(cf_token_kind "$token")"
    if [[ "$kind" == "api" || "$kind" == "tunnel" ]]; then
      CF_API_TOKEN_VALUE="$token"
      CF_TOKEN_KIND="$kind"
      if [[ "$kind" == "tunnel" ]]; then
        check_ok "token Cloudflare Tunnel diterima (DNS/ingress diatur manual di dashboard)"
      else
        check_ok "API Token Cloudflare diterima"
      fi
      return 0
    fi
    check_warn "format token tidak valid; butuh API Token Cloudflare (cfut_/cfat_/format lama 40 karakter) atau token Cloudflare Tunnel (base64 JSON a/t/s)"
  done
}

write_cf_token_file() {
  CF_TOKEN_FILE="${TMP_DIR}/cf-token"
  (umask 077; printf '%s' "$CF_API_TOKEN_VALUE" >"$CF_TOKEN_FILE")
  chmod 0600 "$CF_TOKEN_FILE"
}

basic_cf_token_check() {
  local cfg="${TMP_DIR}/cf-curl.conf" resp=""
  (umask 077; printf 'header = "Authorization: Bearer %s"\n' "$CF_API_TOKEN_VALUE" >"$cfg")
  resp="$(curl -fsS --max-time 20 -K "$cfg" https://api.cloudflare.com/client/v4/user/tokens/verify 2>/dev/null || true)"
  rm -f "$cfg"
  [[ "$resp" == *'"success":true'* ]]
}

write_cf_helper() {
  [[ -f "${TMP_DIR}/cf_setup.py" ]] && return 0
  cat >"${TMP_DIR}/cf_setup.py" <<'PY'
#!/usr/bin/env python3
import argparse
import json
import os
import re
import secrets
import sys
import tempfile
import urllib.error
import urllib.parse
import urllib.request

API = "https://api.cloudflare.com/client/v4"


class CFError(Exception):
    pass


def read_token(path):
    with open(path, "r", encoding="utf-8") as f:
        token = f.read().strip()
    if not token:
        raise CFError("token Cloudflare kosong")
    return token


def error_messages(payload):
    msgs = []
    for item in payload.get("errors") or []:
        if isinstance(item, dict):
            msg = str(item.get("message") or item.get("code") or "error")
            chain = item.get("error_chain") or []
            parts = []
            for sub in chain:
                if isinstance(sub, dict):
                    part = sub.get("message") or sub.get("code")
                    if part:
                        parts.append(str(part))
            if parts:
                msg = "%s (%s)" % (msg, "; ".join(parts))
            msgs.append(msg)
        else:
            msgs.append(str(item))
    return msgs


def api(token, method, path, body=None, query=None):
    url = API + path
    if query:
        url += "?" + urllib.parse.urlencode(query)
    headers = {
        "Authorization": "Bearer " + token,
        "Content-Type": "application/json",
    }
    data = None if body is None else json.dumps(body).encode("utf-8")
    req = urllib.request.Request(url, data=data, headers=headers, method=method)
    try:
        with urllib.request.urlopen(req, timeout=30) as resp:
            raw = resp.read().decode("utf-8")
    except urllib.error.HTTPError as exc:
        raw = exc.read().decode("utf-8", errors="replace")
        try:
            payload = json.loads(raw)
        except Exception:
            payload = {}
        msgs = error_messages(payload)
        detail = "; ".join(msgs) if msgs else ("HTTP %s" % exc.code)
        raise CFError(detail)
    except Exception as exc:
        raise CFError(str(exc))
    try:
        payload = json.loads(raw or "{}")
    except Exception:
        raise CFError("respons API bukan JSON")
    if not payload.get("success", False):
        msgs = error_messages(payload)
        raise CFError("; ".join(msgs) if msgs else "request gagal")
    return payload


def verify_and_locate(token, domain):
    res = api(token, "GET", "/user/tokens/verify").get("result") or {}
    if isinstance(res, dict) and res.get("status") and res.get("status") != "active":
        raise CFError("token Cloudflare tidak aktif")
    zones = api(token, "GET", "/zones", query={"name": domain}).get("result") or []
    zone = None
    for item in zones:
        if isinstance(item, dict) and str(item.get("name", "")).lower().rstrip(".") == domain.lower():
            zone = item
            break
    if zone is None and zones and isinstance(zones[0], dict):
        zone = zones[0]
    if zone is None:
        raise CFError("zone %s tidak ditemukan atau token tidak punya akses zone" % domain)
    zone_id = zone.get("id")
    account_id = (zone.get("account") or {}).get("id")
    if not zone_id or not account_id:
        raise CFError("zone ID atau account ID tidak ditemukan")
    api(token, "GET", "/accounts/%s/cfd_tunnel" % account_id, query={"per_page": 1})
    api(token, "GET", "/zones/%s/dns_records" % zone_id, query={"per_page": 1})
    return zone_id, account_id


def list_dns(token, zone_id):
    out = []
    page = 1
    while True:
        payload = api(token, "GET", "/zones/%s/dns_records" % zone_id, query={"per_page": 100, "page": page})
        result = payload.get("result") or []
        if isinstance(result, list):
            out.extend(result)
        info = payload.get("result_info") or {}
        total_pages = info.get("total_pages") or 1
        try:
            total_pages = int(total_pages)
        except Exception:
            total_pages = 1
        if page >= total_pages or page >= 100:
            break
        page += 1
    return out


def list_tunnels(token, account_id):
    out = []
    page = 1
    while True:
        payload = api(
            token,
            "GET",
            "/accounts/%s/cfd_tunnel" % account_id,
            query={"per_page": 100, "page": page, "is_deleted": "false"},
        )
        result = payload.get("result") or []
        if isinstance(result, list):
            out.extend(result)
        info = payload.get("result_info") or {}
        total_pages = info.get("total_pages") or 1
        try:
            total_pages = int(total_pages)
        except Exception:
            total_pages = 1
        if page >= total_pages or page >= 100:
            break
        page += 1
    return out


def norm_name(value):
    return str(value or "").lower().rstrip(".")


def label_for(record, domain):
    name = norm_name(record.get("name"))
    suffix = "." + domain.lower()
    if not name.endswith(suffix):
        return None
    label = name[:-len(suffix)]
    if not label or "." in label or label in ("panel", "*"):
        return None
    if not re.fullmatch(r"[a-z0-9][a-z0-9-]*", label):
        return None
    return label


def find_records(records, name):
    target = norm_name(name)
    return [r for r in records if norm_name(r.get("name")) == target]


def check_conflicts(records, domain, panel_host, tunnel_id, force_dns):
    names = [panel_host.lower(), "*." + domain.lower()]
    for name in names:
        matches = find_records(records, name)
        if not matches:
            continue
        if force_dns:
            continue
        expected = (tunnel_id + ".cfargotunnel.com").lower() if tunnel_id else None
        if len(matches) != 1:
            raise CFError("record DNS %s bentrok (ada %d record); pakai --force-dns untuk menimpa" % (name, len(matches)))
        rec = matches[0]
        if expected is None or rec.get("type") != "CNAME" or norm_name(rec.get("content")) != expected:
            raise CFError("record DNS %s sudah ada dan bentrok; pakai --force-dns untuk menimpa" % name)


def read_env_file(path):
    values = {}
    if not path or not os.path.isfile(path):
        return values
    try:
        with open(path, "r", encoding="utf-8") as f:
            for line in f:
                line = line.strip()
                if not line or line.startswith("#") or "=" not in line:
                    continue
                key, value = line.split("=", 1)
                values[key.strip()] = value.strip().strip('"').strip("'")
    except OSError:
        return {}
    return values


def write_private(path, content):
    directory = os.path.dirname(path) or "."
    os.makedirs(directory, mode=0o755, exist_ok=True)
    fd, tmp = tempfile.mkstemp(prefix=".chunk-panel-", dir=directory)
    try:
        os.fchmod(fd, 0o600)
        with os.fdopen(fd, "w", encoding="utf-8") as f:
            f.write(content)
        os.replace(tmp, path)
        os.chmod(path, 0o600)
    finally:
        if os.path.exists(tmp):
            os.unlink(tmp)


def write_lines(path, lines):
    if not path:
        return
    write_private(path, "\n".join(lines) + ("\n" if lines else ""))


def ensure_tunnel(token, account_id, state):
    existing_id = state.get("CF_TUNNEL_ID", "")
    tunnels = list_tunnels(token, account_id)
    tunnel = None
    if existing_id:
        for item in tunnels:
            if isinstance(item, dict) and item.get("id") == existing_id:
                tunnel = item
                break
    if tunnel is None:
        name = "hosting-panel-" + secrets.token_hex(3)
        created = api(
            token,
            "POST",
            "/accounts/%s/cfd_tunnel" % account_id,
            body={"name": name, "config_src": "cloudflare"},
        ).get("result") or {}
        if not isinstance(created, dict) or not created.get("id"):
            raise CFError("gagal membuat tunnel Cloudflare")
        tunnel = created
    tunnel_id = tunnel.get("id")
    tunnel_name = tunnel.get("name") or ("hosting-panel-" + tunnel_id[:8])
    token_payload = api(token, "GET", "/accounts/%s/cfd_tunnel/%s/token" % (account_id, tunnel_id)).get("result")
    if isinstance(token_payload, dict):
        tunnel_token = token_payload.get("token") or token_payload.get("value") or ""
    else:
        tunnel_token = token_payload or ""
    if not isinstance(tunnel_token, str) or not tunnel_token:
        raise CFError("token tunnel tidak ditemukan")
    if not re.fullmatch(r"[A-Za-z0-9+/=._-]+", tunnel_token):
        raise CFError("format token tunnel tidak valid")
    return tunnel_id, tunnel_name, tunnel_token


def upsert_record(token, zone_id, records, name, rtype, content, proxied, force_dns, allow_update):
    matches = find_records(records, name)
    body = {"type": rtype, "name": name, "content": content, "proxied": proxied, "ttl": 1}
    if matches:
        if len(matches) > 1 and not (force_dns or allow_update):
            raise CFError("record DNS %s ganda; pakai --force-dns" % name)
        first = matches[0]
        if not allow_update and not force_dns:
            same = first.get("type") == rtype and norm_name(first.get("content")) == norm_name(content)
            if not same:
                raise CFError("record DNS %s bentrok; pakai --force-dns" % name)
        api(token, "PUT", "/zones/%s/dns_records/%s" % (zone_id, first["id"]), body=body)
        for extra in matches[1:]:
            api(token, "DELETE", "/zones/%s/dns_records/%s" % (zone_id, extra["id"]))
    else:
        api(token, "POST", "/zones/%s/dns_records" % zone_id, body=body)


def cmd_preflight(args):
    token = read_token(args.token_file)
    zone_id, account_id = verify_and_locate(token, args.domain)
    state = read_env_file(args.state_file)
    records = list_dns(token, zone_id)
    check_conflicts(records, args.domain, args.panel_host, state.get("CF_TUNNEL_ID", ""), args.force_dns)
    labels = sorted({lbl for r in records for lbl in [label_for(r, args.domain)] if lbl})
    write_lines(args.reserved_out, labels)
    print("zone_id=%s account_id=%s reserved=%d" % (zone_id, account_id, len(labels)))


def cmd_setup(args):
    token = read_token(args.token_file)
    zone_id, account_id = verify_and_locate(token, args.domain)
    state = read_env_file(args.state_file)
    records = list_dns(token, zone_id)
    check_conflicts(records, args.domain, args.panel_host, state.get("CF_TUNNEL_ID", ""), args.force_dns)
    tunnel_id, tunnel_name, tunnel_token = ensure_tunnel(token, account_id, state)
    check_conflicts(records, args.domain, args.panel_host, tunnel_id, args.force_dns)
    labels = sorted({lbl for r in records for lbl in [label_for(r, args.domain)] if lbl})
    write_lines(args.reserved_out, labels)

    service_addr = args.http_addr
    if service_addr.startswith("0.0.0.0:"):
        service_addr = "127.0.0.1:" + service_addr.split(":", 1)[1]
    elif service_addr.startswith("[::]:"):
        service_addr = "127.0.0.1:" + service_addr.rsplit(":", 1)[1]
    service_url = "http://" + service_addr
    ingress = [
        {"hostname": args.panel_host, "service": service_url},
        {"hostname": "*." + args.domain, "service": service_url},
        {"service": "http_status:404"},
    ]
    api(
        token,
        "PUT",
        "/accounts/%s/cfd_tunnel/%s/configurations" % (account_id, tunnel_id),
        body={"config": {"ingress": ingress}},
    )

    target = tunnel_id + ".cfargotunnel.com"
    upsert_record(token, zone_id, records, args.panel_host, "CNAME", target, True, args.force_dns, False)
    upsert_record(token, zone_id, records, "*." + args.domain, "CNAME", target, True, args.force_dns, False)
    if args.sftp_ip:
        upsert_record(token, zone_id, records, "sftp." + args.domain, "A", args.sftp_ip, False, args.force_dns, True)

    state_content = (
        "CF_ACCOUNT_ID=%s\n" % account_id
        + "CF_ZONE_ID=%s\n" % zone_id
        + "CF_TUNNEL_ID=%s\n" % tunnel_id
        + "CF_TUNNEL_NAME=%s\n" % tunnel_name
    )
    write_private(args.state_file, state_content)
    write_private(args.token_out, "TUNNEL_TOKEN=%s\n" % tunnel_token)
    print("tunnel_id=%s tunnel_name=%s reserved=%d" % (tunnel_id, tunnel_name, len(labels)))


def main():
    parser = argparse.ArgumentParser()
    sub = parser.add_subparsers(dest="action", required=True)
    for name in ("preflight", "setup"):
        p = sub.add_parser(name)
        p.add_argument("--token-file", required=True)
        p.add_argument("--domain", required=True)
        p.add_argument("--panel-host", required=True)
        p.add_argument("--force-dns", action="store_true")
        p.add_argument("--state-file", default="")
        p.add_argument("--reserved-out", default="")
        if name == "setup":
            p.add_argument("--http-addr", required=True)
            p.add_argument("--token-out", required=True)
            p.add_argument("--sftp-ip", default="")
            p.add_argument("--reconfigure-tunnel", action="store_true")
    args = parser.parse_args()
    try:
        if args.action == "preflight":
            cmd_preflight(args)
        else:
            cmd_setup(args)
    except CFError as exc:
        print("cloudflare: %s" % exc, file=sys.stderr)
        sys.exit(1)
    except Exception as exc:
        print("cloudflare: %s" % exc, file=sys.stderr)
        sys.exit(1)


if __name__ == "__main__":
    main()
PY
  chmod 0700 "${TMP_DIR}/cf_setup.py"
}

cf_preflight() {
  write_cf_helper
  write_cf_token_file
  local -a args=(
    preflight
    --token-file "$CF_TOKEN_FILE"
    --domain "$DOMAIN_VALUE"
    --panel-host "$PANEL_HOST_VALUE"
    --state-file "$CLOUDFLARE_STATE_FILE"
    --reserved-out "${TMP_DIR}/reserved_labels.txt"
  )
  if ((FORCE_DNS)); then
    args+=(--force-dns)
  fi
  local out=""
  if out="$(python3 "${TMP_DIR}/cf_setup.py" "${args[@]}" 2>&1)"; then
    log "Cloudflare preflight OK: ${out}"
    CF_FULL_CHECKED=1
    return 0
  fi
  printf '%s\n' "$out" >&2
  return 1
}

cf_setup() {
  local sftp_ip="${1:-}"
  write_cf_helper
  write_cf_token_file
  local -a args=(
    setup
    --token-file "$CF_TOKEN_FILE"
    --domain "$DOMAIN_VALUE"
    --panel-host "$PANEL_HOST_VALUE"
    --http-addr "$HTTP_ADDR_VALUE"
    --state-file "$CLOUDFLARE_STATE_FILE"
    --reserved-out "${TMP_DIR}/reserved_labels.txt"
    --token-out "$CLOUDFLARED_TOKEN_FILE"
  )
  if [[ -n "$sftp_ip" ]]; then
    args+=(--sftp-ip "$sftp_ip")
  fi
  if ((FORCE_DNS)); then
    args+=(--force-dns)
  fi
  if ((RECONFIGURE_TUNNEL)); then
    args+=(--reconfigure-tunnel)
  fi
  local out=""
  if out="$(python3 "${TMP_DIR}/cf_setup.py" "${args[@]}" 2>&1)"; then
    log "Cloudflare Tunnel siap: ${out}"
    return 0
  fi
  printf '%s\n' "$out" >&2
  return 1
}

check_cloudflare_token() {
  if [[ -z "$CF_API_TOKEN_VALUE" ]]; then
    if ((RECONFIGURE_TUNNEL)); then
      check_fail "--reconfigure-tunnel butuh --cf-api-token atau CF_API_TOKEN"
    else
      check_warn "token Cloudflare tidak diberikan; tunnel manual tidak disetup otomatis"
    fi
    return 0
  fi
  local kind
  kind="$(cf_token_kind "$CF_API_TOKEN_VALUE")"
  if [[ "$kind" == "tunnel" ]]; then
    check_ok "token Cloudflare Tunnel valid (format base64 JSON a/t/s)"
    check_warn "DNS/ingress publik tidak diatur otomatis; atur public hostname di dashboard Cloudflare ke http://127.0.0.1:${HTTP_PORT_VALUE}"
    return 0
  fi
  if [[ "$kind" != "api" ]]; then
    check_fail "format token Cloudflare tidak valid (butuh API Token cfut_/cfat_/format lama 40 karakter atau token Cloudflare Tunnel)"
    return 0
  fi
  if command -v python3 >/dev/null 2>&1; then
    if cf_preflight; then
      check_ok "token Cloudflare valid, izin tunnel/DNS cukup, DNS panel/* tidak bentrok"
    else
      check_fail "preflight Cloudflare gagal (token/izin/DNS; lihat pesan di atas)"
    fi
  else
    if basic_cf_token_check; then
      check_ok "token Cloudflare valid (cek izin penuh setelah python3 terpasang)"
    else
      check_fail "token Cloudflare tidak valid atau tidak bisa diverifikasi"
    fi
  fi
}

run_checks() {
  CHECKS_FAILED=0
  log "Preflight check Chunk Panel ${VERSION}"

  if [[ "${EUID}" -eq 0 ]]; then
    check_ok "berjalan sebagai root"
  else
    check_fail "installer harus dijalankan sebagai root (sudo)"
  fi

  local os_id os_name os_version
  os_id="$(sed -n 's/^ID=//p' /etc/os-release 2>/dev/null | tr -d '"')"
  os_name="$(sed -n 's/^PRETTY_NAME=//p' /etc/os-release 2>/dev/null | tr -d '"')"
  os_version="$(sed -n 's/^VERSION_ID=//p' /etc/os-release 2>/dev/null | tr -d '"')"
  case "$os_id" in
    ubuntu)
      case "$os_version" in
        22.04|24.04|26.04) check_ok "distro: ${os_name:-$os_id}" ;;
        *) check_fail "Ubuntu ${os_version:-?} tidak didukung (butuh 22.04/24.04/26.04)" ;;
      esac
      ;;
    debian)
      case "$os_version" in
        12|13) check_ok "distro: ${os_name:-$os_id}" ;;
        *) check_fail "Debian ${os_version:-?} tidak didukung (butuh 12/13)" ;;
      esac
      ;;
    *) check_fail "distro tidak didukung: ${os_name:-${os_id:-unknown}} (butuh Ubuntu/Debian)" ;;
  esac

  check_arch

  if [[ -d /run/systemd/system && "$(cat /proc/1/comm 2>/dev/null || true)" == "systemd" ]]; then
    check_ok "systemd sebagai PID 1"
  else
    check_fail "systemd tidak aktif sebagai PID 1"
  fi

  if [[ -f /sys/fs/cgroup/cgroup.controllers ]]; then
    check_ok "cgroup v2 unified terdeteksi"
  else
    check_fail "cgroup v2 tidak terdeteksi (butuh /sys/fs/cgroup/cgroup.controllers)"
  fi

  local missing=() cmd
  for cmd in curl sha256sum systemctl useradd install ss awk grep sed apt-get dpkg; do
    command -v "$cmd" >/dev/null 2>&1 || missing+=("$cmd")
  done
  if ((${#missing[@]} > 0)); then
    check_fail "command hilang: ${missing[*]}"
  else
    check_ok "dependensi dasar tersedia"
  fi

  local port
  for port in "$HTTP_PORT_VALUE" "$SFTP_PORT_VALUE"; do
    if port_in_use "$port"; then
      if [[ "$MODE" == "upgrade" ]] || systemctl is-active --quiet "$SERVICE" 2>/dev/null; then
        check_warn "port ${port} sedang dipakai (service panel aktif atau mode upgrade)"
      else
        check_fail "port ${port} sudah dipakai proses lain"
      fi
    else
      check_ok "port ${port} tersedia"
    fi
  done

  detect_network
  case "$NETWORK_STATUS" in
    direct)
      check_ok "IP publik langsung terdeteksi: ${PUBLIC_IP_VALUE} (bukan CGNAT; A record SFTP bisa dibuat)"
      ;;
    cgnat)
      check_warn "IP lokal ${LOCAL_IP_VALUE} berada di rentang CGNAT 100.64.0.0/10; A record SFTP dilewati (port forward manual)"
      ;;
    nat)
      check_warn "server di belakang NAT (lokal ${LOCAL_IP_VALUE:-?}, publik ${PUBLIC_IP_VALUE}); A record SFTP dilewati (port forward manual)"
      ;;
    *)
      check_warn "IP publik tidak bisa dideteksi; A record SFTP dilewati"
      ;;
  esac

  detect_quota
  case "$QUOTA_STATUS" in
    enabled)
      check_ok "filesystem ${QUOTA_FS} mendukung quota kernel"
      ;;
    ext4-no-quota|xfs-no-quota)
      check_warn "filesystem ${QUOTA_FS} terdeteksi tapi opsi quota belum aktif; pakai fallback pemakaian panel"
      ;;
    unsupported)
      check_warn "filesystem ${QUOTA_FS:-unknown} bukan ext4/xfs; kuota kernel tidak didukung (fallback pemakaian panel)"
      ;;
    *)
      check_warn "dukungan quota filesystem tidak bisa dideteksi"
      ;;
  esac

  check_cloudflare_token

  log "Target: domain=${DOMAIN_VALUE} panel=${PANEL_HOST_VALUE} http=${HTTP_ADDR_VALUE} sftp=0.0.0.0:${SFTP_PORT_VALUE} versi=${VERSION}"
  return $((CHECKS_FAILED > 0 ? 1 : 0))
}

apt_update_retry() {
  local attempt
  for attempt in 1 2 3; do
    if apt-get update -o Acquire::Retries=2; then
      return 0
    fi
    if ((attempt < 3)); then
      log "apt-get update gagal (percobaan ${attempt}/3), ulangi dalam 5 detik..."
      sleep 5
    fi
  done
  return 1
}

apt_install_missing() {
  local pkg
  local missing=()
  for pkg in "$@"; do
    dpkg -s "$pkg" >/dev/null 2>&1 || missing+=("$pkg")
  done
  if ((${#missing[@]} == 0)); then
    return 0
  fi
  apt-get install -y --no-install-recommends "${missing[@]}"
}

node_major_version() {
  node -v 2>/dev/null | sed -E 's/^v([0-9]+).*/\1/'
}

install_php_repo() {
  local os_id="" codename=""
  # shellcheck disable=SC1091
  os_id="$(. /etc/os-release 2>/dev/null && printf '%s' "${ID:-}")"
  # shellcheck disable=SC1091
  codename="$(. /etc/os-release 2>/dev/null && printf '%s' "${VERSION_CODENAME:-}")"
  case "$os_id" in
    ubuntu)
      if ! command -v add-apt-repository >/dev/null 2>&1; then
        apt-get install -y --no-install-recommends software-properties-common ca-certificates curl || die "gagal memasang software-properties-common"
      fi
      if ! compgen -G "/etc/apt/sources.list.d/ondrej-*php*" >/dev/null; then
        log "Menambahkan PPA Ondrej PHP..."
        LC_ALL=C.UTF-8 add-apt-repository -y ppa:ondrej/php || die "gagal menambah PPA Ondrej PHP"
      fi
      ;;
    debian)
      [[ -n "$codename" ]] || die "VERSION_CODENAME Debian tidak terbaca"
      install -d -m 0755 /usr/share/keyrings
      if [[ ! -s /usr/share/keyrings/sury-php.gpg ]]; then
        log "Menambahkan repo deb.sury.org PHP..."
        curl -fsSL --retry 3 -o /usr/share/keyrings/sury-php.gpg https://packages.sury.org/php/apt.gpg || die "gagal mengunduh key Sury PHP"
        chmod 0644 /usr/share/keyrings/sury-php.gpg
      fi
      printf 'deb [signed-by=/usr/share/keyrings/sury-php.gpg] https://packages.sury.org/php/ %s main\n' "$codename" >/etc/apt/sources.list.d/sury-php.list
      chmod 0644 /etc/apt/sources.list.d/sury-php.list
      ;;
    *)
      die "repo PHP multi-versi hanya mendukung Ubuntu/Debian (terdeteksi: ${os_id:-unknown})"
      ;;
  esac
  apt_update_retry || die "apt-get update setelah menambah repo PHP gagal"
}

install_php_packages() {
  local packages=() version skipped=() installed_versions="" ext
  install_php_repo
  for version in $PHP_VERSIONS; do
    if ! apt-cache show "php${version}-fpm" >/dev/null 2>&1; then
      skipped+=("$version")
      continue
    fi
    installed_versions+=" ${version}"
    packages+=(
      "php${version}-fpm" "php${version}-cli" "php${version}-mbstring"
      "php${version}-xml" "php${version}-curl" "php${version}-zip"
      "php${version}-gd" "php${version}-mysql" "php${version}-sqlite3"
      "php${version}-intl"
    )
    for ext in bcmath opcache; do
      if apt-cache show "php${version}-${ext}" >/dev/null 2>&1; then
        packages+=("php${version}-${ext}")
      else
        check_warn "Package php${version}-${ext} tidak tersedia, dilewati"
      fi
    done
  done
  if ((${#skipped[@]} > 0)); then
    check_warn "Versi PHP tidak tersedia dari repo untuk distro ini, dilewati: ${skipped[*]}"
  fi
  if ((${#packages[@]} == 0)); then
    check_warn "Repo PHP tidak menyediakan versi yang diminta; memakai package PHP bawaan distro"
    packages=(php-fpm php-cli php-mbstring php-xml php-curl php-zip php-gd php-mysql php-sqlite3 php-intl)
    for ext in bcmath opcache; do
      if apt-cache show "php-${ext}" >/dev/null 2>&1; then
        packages+=("php-${ext}")
      else
        check_warn "Package php-${ext} tidak tersedia, dilewati"
      fi
    done
    installed_versions=" distro"
  fi
  log "Memastikan package PHP-FPM${installed_versions} + ekstensi terpasang..."
  if apt_install_missing "${packages[@]}"; then
    check_ok "PHP-FPM${installed_versions} + ekstensi terpasang"
  else
    die "gagal memasang package PHP"
  fi
}

install_composer() {
  local bin_dir="${COMPOSER_BIN_DIR:-/usr/local/bin}"
  if [[ -f "${bin_dir}/composer" && -x "${bin_dir}/composer" && -r "${bin_dir}/composer" ]]; then
    check_ok "Composer sudah terpasang: ${bin_dir}/composer"
    return 0
  fi
  if [[ -e "${bin_dir}/composer" && ! -d "${bin_dir}/composer" ]]; then
    chmod 0755 "${bin_dir}/composer" 2>/dev/null || true
    if [[ -f "${bin_dir}/composer" && -x "${bin_dir}/composer" && -r "${bin_dir}/composer" ]]; then
      check_ok "Composer sudah terpasang: ${bin_dir}/composer"
      return 0
    fi
  fi
  if [[ -z "${COMPOSER_BIN_DIR:-}" && -f /usr/bin/composer && -x /usr/bin/composer && -r /usr/bin/composer ]]; then
    check_ok "Composer sudah terpasang: /usr/bin/composer"
    return 0
  fi
  if ! apt_install_missing unzip git curl ca-certificates; then
    die "gagal memasang dependency Composer (unzip/git/curl/ca-certificates)"
  fi
  local php_bin="" version
  if command -v php >/dev/null 2>&1; then
    php_bin="$(command -v php)"
  else
    for version in $PHP_VERSIONS; do
      if command -v "php${version}" >/dev/null 2>&1; then
        php_bin="$(command -v "php${version}")"
        break
      fi
    done
  fi
  [[ -n "$php_bin" ]] || die "PHP CLI tidak ditemukan untuk memasang Composer"
  local phar="${TMP_DIR}/composer.phar" sum_file="${TMP_DIR}/composer.phar.sha256sum"
  local downloaded=1
  log "Mengunduh Composer..."
  if ! curl -fsSL --connect-timeout 15 --max-time 120 --retry 3 \
      https://getcomposer.org/download/latest-stable/composer.phar -o "$phar"; then
    downloaded=0
  elif ! curl -fsSL --connect-timeout 15 --max-time 30 --retry 3 \
      https://getcomposer.org/download/latest-stable/composer.phar.sha256sum -o "$sum_file"; then
    downloaded=0
  fi
  if ((downloaded)); then
    log "Memverifikasi checksum Composer..."
    local expected actual
    expected="$(awk 'NR==1 {print $1}' "$sum_file")"
    actual="$("$php_bin" -r 'echo hash_file("sha256", $argv[1]);' "$phar")" || actual=""
    if [[ -n "$expected" && "$expected" == "$actual" ]]; then
      install -d -m 0755 "$bin_dir"
      install -m 0755 "$phar" "${bin_dir}/composer"
      check_ok "Composer terpasang: $("$php_bin" "${bin_dir}/composer" --version 2>/dev/null | head -n1)"
      return 0
    fi
    check_warn "Checksum Composer tidak cocok, download dibatalkan"
  else
    check_warn "Gagal mengunduh Composer dari getcomposer.org"
  fi
  if [[ -z "${COMPOSER_BIN_DIR:-}" ]] && apt_install_missing composer; then
    local path
    for path in /usr/bin/composer /usr/local/bin/composer; do
      if [[ -f "$path" && -x "$path" && -r "$path" ]]; then
        check_ok "Composer terpasang via package distro: $path"
        return 0
      fi
    done
  fi
  die "gagal memasang Composer"
}

install_database_packages() {
  log "Memastikan MariaDB + phpMyAdmin terpasang..."
  if command -v debconf-set-selections >/dev/null 2>&1; then
    printf '%s\n' \
      'phpmyadmin phpmyadmin/dbconfig-install boolean false' \
      'phpmyadmin phpmyadmin/reconfigure-webserver multiselect ' \
      'phpmyadmin phpmyadmin/setup/dbconfig-install boolean false' | debconf-set-selections || true
  fi
  if apt_install_missing mariadb-server mariadb-client phpmyadmin php-fpm php-curl; then
    check_ok "MariaDB + phpMyAdmin terpasang"
  else
    die "gagal memasang MariaDB/phpMyAdmin"
  fi
  systemctl enable --now mariadb >/dev/null 2>&1 || true
  local i ready=0
  for i in $(seq 1 20); do
    if mariadb -e 'SELECT 1' >/dev/null 2>&1; then
      ready=1
      break
    fi
    sleep 0.5
  done
  if [[ "$ready" -eq 1 ]]; then
    check_ok "MariaDB aktif dan root socket bisa diakses"
  else
    check_warn "MariaDB root socket belum siap; cek: systemctl status mariadb"
  fi
}

install_node_packages() {
  local version node_bin_dir="" candidate
  if ! apt_install_missing git curl ca-certificates; then
    die "gagal memasang dependency nvm (git/curl/ca-certificates)"
  fi
  install -d -m 0755 "$NVM_DIR"
  if [[ ! -s "$NVM_DIR/nvm.sh" ]]; then
    log "Memasang nvm system-wide di ${NVM_DIR}..."
    curl -fsSL --retry 3 "https://raw.githubusercontent.com/nvm-sh/nvm/v0.40.1/install.sh" | env NVM_DIR="$NVM_DIR" bash || die "gagal memasang nvm"
  fi
  [[ -s "$NVM_DIR/nvm.sh" ]] || die "nvm.sh tidak ditemukan setelah instalasi"
  for version in $NODE_VERSIONS; do
    log "Memasang Node.js ${version}.x via nvm..."
    env NVM_DIR="$NVM_DIR" bash -c 'set -e; . "$NVM_DIR/nvm.sh"; nvm install "$1" >/dev/null' _ "$version" || die "gagal memasang Node.js ${version}.x via nvm"
  done
  chmod -R a+rX "$NVM_DIR" 2>/dev/null || true
  for candidate in $( { ls -d "$NVM_DIR"/versions/node/v"${NODE_MAJOR}".* 2>/dev/null || true; } | sort -V); do
    [[ -x "$candidate/bin/node" ]] && node_bin_dir="$candidate"
  done
  if [[ -z "$node_bin_dir" ]]; then
    for candidate in $( { ls -d "$NVM_DIR"/versions/node/v*/bin 2>/dev/null || true; } | sort -V); do
      [[ -x "$candidate/node" ]] && node_bin_dir="${candidate%/bin}"
    done
  fi
  [[ -n "$node_bin_dir" ]] || die "tidak ada Node.js terpasang di ${NVM_DIR}"
  install -d -m 0755 /usr/local/bin
  ln -sfn "$node_bin_dir/bin/node" /usr/local/bin/node
  ln -sfn "$node_bin_dir/bin/npm" /usr/local/bin/npm
  if [[ -x "$node_bin_dir/bin/npx" ]]; then
    ln -sfn "$node_bin_dir/bin/npx" /usr/local/bin/npx
  fi
  check_ok "Node.js via nvm siap: $(node -v) (default symlink ${node_bin_dir})"
}

install_python_packages() {
  log "Memastikan Python 3 + venv + pip terpasang..."
  if apt_install_missing python3 python3-venv python3-pip; then
    check_ok "Python 3, venv, dan pip terpasang"
  else
    die "gagal memasang package Python"
  fi
}

install_python_runtimes() {
  local version
  if ! apt_install_missing curl ca-certificates; then
    die "gagal memasang dependency uv (curl/ca-certificates)"
  fi
  if ! command -v uv >/dev/null 2>&1; then
    log "Memasang uv system-wide di /usr/local/bin/uv..."
    curl -LsSf --retry 3 https://astral.sh/uv/install.sh | env UV_INSTALL_DIR=/usr/local/bin sh || die "gagal memasang uv"
  fi
  command -v uv >/dev/null 2>&1 || die "binary uv tidak ditemukan setelah instalasi"
  install -d -m 0755 /opt/uv "$UV_PYTHON_DIR"
  for version in $PYTHON_VERSIONS; do
    log "Memasang Python ${version} via uv..."
    env UV_PYTHON_INSTALL_DIR="$UV_PYTHON_DIR" uv python install "$version" || die "gagal memasang Python ${version} via uv"
  done
  chmod -R a+rX /opt/uv 2>/dev/null || true
  check_ok "Python via uv siap: ${PYTHON_VERSIONS} (${UV_PYTHON_DIR})"
}

install_cloudflared_package() {
  if command -v cloudflared >/dev/null 2>&1; then
    check_ok "cloudflared sudah terpasang: $(command -v cloudflared)"
    return 0
  fi
  log "Memasang cloudflared dari repo resmi Cloudflare..."
  install -d -m 0755 /usr/share/keyrings
  local key="/usr/share/keyrings/cloudflare-public-v2.gpg"
  if [[ ! -s "$key" ]]; then
    curl -fsSL --retry 3 -o "${key}.tmp" https://pkg.cloudflare.com/cloudflare-public-v2.gpg || die "gagal mengunduh key Cloudflare"
    install -m 0644 -o root -g root "${key}.tmp" "$key"
    rm -f "${key}.tmp"
  fi
  printf 'deb [signed-by=%s] https://pkg.cloudflare.com/cloudflared any main\n' "$key" > /etc/apt/sources.list.d/cloudflared.list
  chmod 0644 /etc/apt/sources.list.d/cloudflared.list
  apt_update_retry || die "apt-get update setelah menambah repo cloudflared gagal"
  apt-get install -y --no-install-recommends cloudflared || die "gagal memasang cloudflared"
  command -v cloudflared >/dev/null 2>&1 || die "cloudflared tidak ditemukan setelah install"
  check_ok "cloudflared terpasang: $(command -v cloudflared)"
}

install_packages() {
  export DEBIAN_FRONTEND=noninteractive
  log "Update indeks package apt..."
  apt_update_retry || die "apt-get update gagal"
  if ((INSTALL_PHP)); then
    install_php_packages
    install_composer
  fi
  install_database_packages
  if ((INSTALL_NODE)); then
    install_node_packages
  fi
  if ((INSTALL_PYTHON)) || [[ -n "$CF_API_TOKEN_VALUE" ]]; then
    install_python_packages
  fi
  if ((INSTALL_PYTHON)); then
    install_python_runtimes
  fi
  if ((QUOTA_SUPPORTED)); then
    local quota_pkgs=(quota)
    if [[ "$QUOTA_FS" == "xfs" ]]; then
      quota_pkgs+=(xfsprogs)
    fi
    if apt_install_missing "${quota_pkgs[@]}"; then
      check_ok "paket quota terpasang (${quota_pkgs[*]})"
    else
      check_warn "gagal memasang paket quota; fallback pemakaian panel dipakai"
    fi
  fi
  install_cloudflared_package
}

install_config() {
  local tmp_config="${TMP_DIR}/config.env"
  if [[ ! -f "$CONFIG_FILE" ]] || ((DOMAIN_SET || PANEL_HOST_SET || HTTP_ADDR_SET || SFTP_PORT_SET)); then
    cat >"$tmp_config" <<EOF
DOMAIN=${DOMAIN_VALUE}
PANEL_HOST=${PANEL_HOST_VALUE}
HTTP_ADDR=${HTTP_ADDR_VALUE}
SFTP_ADDR=${SFTP_ADDR_VALUE}
DATA_DIR=${DATA_DIR_VALUE}
HOSTING_ROOT=${HOSTING_ROOT_VALUE}
WHATSAPP_NUMBER=${WHATSAPP_VALUE}
PORT_RANGE=30000-39999
RESERVED_SUBDOMAINS=${RESERVED_SUBDOMAINS_VALUE}
EOF
    install -m 0600 -o root -g root "$tmp_config" "$CONFIG_FILE"
    check_ok "config ditulis: ${CONFIG_FILE} (mode 0600)"
  else
    chown root:root "$CONFIG_FILE"
    chmod 0600 "$CONFIG_FILE"
    check_ok "config lama dipertahankan: ${CONFIG_FILE} (mode 0600)"
  fi
}

ensure_secret_file() {
  local path="$1" label="$2" tmp
  install -d -m 0700 "$(dirname "$path")"
  if [[ -s "$path" ]]; then
    chmod 0600 "$path"
    if [[ "${EUID}" -eq 0 ]]; then chown root:root "$path" 2>/dev/null || true; fi
    check_ok "secret ${label} dipertahankan: ${path} (mode 0600)"
    return 0
  fi
  tmp="$(mktemp "${TMP_DIR:-/tmp}/chunk-panel-secret.XXXXXX")"
  ( umask 077; head -c 32 /dev/urandom | base64 | tr -d '\n' >"$tmp" )
  install -m 0600 "$tmp" "$path"
  if [[ "${EUID}" -eq 0 ]]; then chown root:root "$path" 2>/dev/null || true; fi
  rm -f "$tmp"
  check_ok "secret ${label} dibuat: ${path} (mode 0600)"
}

install_database_secrets() {
  ensure_secret_file "$DB_KEY_FILE" "database"
  ensure_secret_file "$SSO_KEY_FILE" "SSO"
}

secure_phpmyadmin_permissions() {
  local config_dir="${1:-$CONFIG_DIR}"
  local sso_key="${2:-$SSO_KEY_FILE}"
  local pma_dir="${3:-$PHPMYADMIN_CONFIG_DIR}"
  local f
  chmod 0711 "$config_dir"
  if [[ "${EUID}" -eq 0 ]]; then chown root:root "$config_dir" 2>/dev/null || true; fi
  if [[ -f "$sso_key" ]]; then
    chmod 0640 "$sso_key"
    if [[ "${EUID}" -eq 0 ]]; then chown root:www-data "$sso_key" 2>/dev/null || true; fi
  fi
  if [[ -d "$pma_dir" ]]; then
    chmod 0750 "$pma_dir"
    if [[ "${EUID}" -eq 0 ]]; then chown root:www-data "$pma_dir" 2>/dev/null || true; fi
    for f in "$pma_dir/php.ini" "$pma_dir/php-fpm.conf"; do
      if [[ -f "$f" ]]; then
        chmod 0640 "$f"
        if [[ "${EUID}" -eq 0 ]]; then chown root:www-data "$f" 2>/dev/null || true; fi
      fi
    done
  fi
}

fix_legacy_php_unit() {
  local unit="${1:-$PHP_UNIT_FILE}"
  [[ -f "$unit" ]] || return 1
  grep -q '/etc/hosting-panel/%i/php' "$unit" || return 1
  sed -i 's|/etc/hosting-panel/%i/php|/etc/hosting-panel/php/%i/php|g' "$unit"
  return 0
}

fix_runtime_permissions() {
  local config_dir="${1:-$CONFIG_DIR}"
  local base userdir vdir user group f
  install -d -m 0755 "$config_dir/php" "$config_dir/apps" 2>/dev/null || true
  chmod 0755 "$config_dir/php" "$config_dir/apps" 2>/dev/null || true
  for base in php apps; do
    [[ -d "$config_dir/$base" ]] || continue
    for userdir in "$config_dir/$base"/*; do
      [[ -d "$userdir" ]] || continue
      user="$(basename "$userdir")"
      group="web_${user}"
      if getent group "$group" >/dev/null 2>&1; then
        chown "root:${group}" "$userdir" 2>/dev/null || true
      fi
      chmod 0750 "$userdir" 2>/dev/null || true
      if [[ "$base" == "php" ]]; then
        for f in "$userdir/php.ini" "$userdir/php-fpm.conf"; do
          [[ -f "$f" ]] || continue
          if getent group "$group" >/dev/null 2>&1; then chown "root:${group}" "$f" 2>/dev/null || true; fi
          chmod 0640 "$f" 2>/dev/null || true
        done
        for vdir in "$userdir"/*; do
          [[ -d "$vdir" ]] || continue
          if getent group "$group" >/dev/null 2>&1; then chown "root:${group}" "$vdir" 2>/dev/null || true; fi
          chmod 0750 "$vdir" 2>/dev/null || true
          for f in "$vdir/php.ini" "$vdir/php-fpm.conf"; do
            [[ -f "$f" ]] || continue
            if getent group "$group" >/dev/null 2>&1; then chown "root:${group}" "$f" 2>/dev/null || true; fi
            chmod 0640 "$f" 2>/dev/null || true
          done
        done
      else
        for f in "$userdir"/*.sh; do
          [[ -f "$f" ]] || continue
          if getent group "$group" >/dev/null 2>&1; then chown "root:${group}" "$f" 2>/dev/null || true; fi
          chmod 0750 "$f" 2>/dev/null || true
        done
      fi
    done
  done
}

restart_php_services() {
  [[ -d /run/systemd/system ]] || return 0
  systemctl daemon-reload >/dev/null 2>&1 || true
  local svc
  while read -r svc _; do
    [[ -n "$svc" ]] || continue
    systemctl reset-failed "$svc" >/dev/null 2>&1 || true
    systemctl restart "$svc" >/dev/null 2>&1 || true
  done < <(systemctl list-units --type=service --all --no-legend 'hosting-php@*.service' 'hosting-php-*.service' 'hosting-app-*.service' 2>/dev/null || true)
}

find_php_fpm_bin() {
  local p dir
  local -a dirs=(/usr/sbin /usr/local/sbin)
  if (($# > 0)); then
    dirs=("$@")
  fi
  local -a candidates=()
  for dir in "${dirs[@]}"; do
    [[ -d "$dir" ]] || continue
    while IFS= read -r p; do
      [[ -n "$p" ]] && candidates+=("$p")
    done < <(compgen -G "$dir/php-fpm*" || true)
  done
  for p in $(printf '%s\n' "${candidates[@]}" | sort -Vr); do
    if [[ -x "$p" && ! -d "$p" ]]; then
      printf '%s' "$p"
      return 0
    fi
  done
  p="$(command -v php-fpm 2>/dev/null || true)"
  if [[ -n "$p" && -x "$p" ]]; then
    printf '%s' "$p"
    return 0
  fi
  return 1
}

configure_phpmyadmin() {
  local php_bin panel_internal panel_public
  php_bin="$(find_php_fpm_bin || true)"
  if [[ -z "$php_bin" ]]; then
    die "binary php-fpm tidak ditemukan; phpMyAdmin tidak bisa disiapkan"
  fi
  if [[ ! -d /usr/share/phpmyadmin ]]; then
    die "phpMyAdmin tidak ditemukan di /usr/share/phpmyadmin"
  fi
  panel_internal="http://127.0.0.1:${HTTP_PORT_VALUE}"
  panel_public="https://${PANEL_HOST_VALUE}"
  install -d -m 0755 /etc/phpmyadmin/conf.d
  install -d -m 0750 -o root -g www-data "$PHPMYADMIN_CONFIG_DIR"
  install -d -m 0750 -o www-data -g www-data /var/lib/phpmyadmin /var/lib/phpmyadmin/tmp /var/log/hosting-phpmyadmin

  cat >"${TMP_DIR}/phpmyadmin.conf.php" <<EOF
<?php
\$cfg['Servers'][1]['auth_type'] = 'signon';
\$cfg['Servers'][1]['SignonSession'] = 'ChunkPanelPMA';
\$cfg['Servers'][1]['SignonURL'] = '${panel_public}/databases';
\$cfg['Servers'][1]['LogoutURL'] = '${panel_public}/databases';
\$cfg['Servers'][1]['host'] = '127.0.0.1';
\$cfg['Servers'][1]['AllowUserDropDatabase'] = false;
\$cfg['Servers'][1]['AllowNoPassword'] = false;
EOF
  install -m 0644 -o root -g root "${TMP_DIR}/phpmyadmin.conf.php" "$PHPMYADMIN_CONF"

  cat >"${TMP_DIR}/chunk-signon.php" <<'PHP'
<?php
declare(strict_types=1);
$panelInternal = '__PANEL_INTERNAL__';
$panelPublic = '__PANEL_PUBLIC__';
$secretFile = '/etc/hosting-panel/sso.key';
$secret = is_readable($secretFile) ? trim((string) file_get_contents($secretFile)) : '';
$token = isset($_GET['token']) ? (string) $_GET['token'] : '';
$fail = static function (string $reason) use ($panelPublic): void {
    header('Location: ' . $panelPublic . '/databases?error=' . rawurlencode($reason));
    exit;
};
if ($secret === '' || $token === '') {
    $fail('sso');
}
$ch = curl_init($panelInternal . '/internal/sso/exchange');
curl_setopt_array($ch, [
    CURLOPT_POST => true,
    CURLOPT_RETURNTRANSFER => true,
    CURLOPT_CONNECTTIMEOUT => 2,
    CURLOPT_TIMEOUT => 5,
    CURLOPT_POSTFIELDS => http_build_query(['token' => $token]),
    CURLOPT_HTTPHEADER => ['X-Panel-SSO: ' . $secret, 'Accept: application/json'],
]);
$body = curl_exec($ch);
$code = (int) curl_getinfo($ch, CURLINFO_RESPONSE_CODE);
curl_close($ch);
if ($code !== 200) {
    $fail('sso');
}
$data = json_decode((string) $body, true);
if (!is_array($data) || empty($data['username']) || !isset($data['password'])) {
    $fail('sso');
}
if (session_status() !== PHP_SESSION_ACTIVE) {
    session_name('ChunkPanelPMA');
    session_start();
}
$_SESSION = [];
$_SESSION['PMA_single_signon_user'] = (string) $data['username'];
$_SESSION['PMA_single_signon_password'] = (string) $data['password'];
$_SESSION['PMA_single_signon_HMAC_secret'] = hash('sha1', uniqid((string) mt_rand(), true));
session_write_close();
header('Location: /index.php?server=1');
exit;
PHP
  sed -e "s|__PANEL_INTERNAL__|${panel_internal}|g" -e "s|__PANEL_PUBLIC__|${panel_public}|g" \
    "${TMP_DIR}/chunk-signon.php" >"${TMP_DIR}/chunk-signon.out.php"
  install -m 0644 -o root -g root "${TMP_DIR}/chunk-signon.out.php" "$PHPMYADMIN_SIGNON"

  cat >"${PHPMYADMIN_CONFIG_DIR}/php.ini" <<'EOF'
[PHP]
memory_limit = 256M
upload_max_filesize = 128M
post_max_size = 128M
max_execution_time = 120
max_input_time = 120
display_errors = Off
log_errors = On
expose_php = Off
EOF

  cat >"${PHPMYADMIN_CONFIG_DIR}/php-fpm.conf" <<EOF
[global]
pid = /run/hosting-phpmyadmin/phpmyadmin.pid
error_log = /var/log/hosting-phpmyadmin/fpm.log
daemonize = no

[phpmyadmin]
user = www-data
group = www-data
listen = /run/hosting-phpmyadmin/phpmyadmin.sock
listen.owner = www-data
listen.group = www-data
listen.mode = 0660
pm = ondemand
pm.max_children = 5
pm.process_idle_timeout = 10s
pm.max_requests = 500
chdir = /usr/share/phpmyadmin
catch_workers_output = yes
decorate_workers_output = no
php_admin_value[error_log] = /var/log/hosting-phpmyadmin/fpm.log
php_admin_flag[log_errors] = on
php_admin_value[open_basedir] = /usr/share/phpmyadmin:/etc/phpmyadmin:/var/lib/phpmyadmin:/var/lib/php/sessions:/tmp:/usr/share/php:/etc/hosting-panel
php_admin_value[session.save_path] = /var/lib/phpmyadmin/tmp
php_admin_value[upload_tmp_dir] = /var/lib/phpmyadmin/tmp
EOF
  secure_phpmyadmin_permissions
  chown -R www-data:www-data /var/lib/phpmyadmin/tmp /var/log/hosting-phpmyadmin 2>/dev/null || true

  cat >"${TMP_DIR}/${PHPMYADMIN_SERVICE}" <<EOF
[Unit]
Description=Chunk Panel phpMyAdmin PHP-FPM
After=network.target mariadb.service
Wants=mariadb.service

[Service]
Type=simple
User=www-data
Group=www-data
RuntimeDirectory=hosting-phpmyadmin
RuntimeDirectoryMode=0750
RuntimeDirectoryPreserve=yes
ExecStart=${php_bin} --nodaemonize --fpm-config ${PHPMYADMIN_CONFIG_DIR}/php-fpm.conf -c ${PHPMYADMIN_CONFIG_DIR}/php.ini
ExecReload=/bin/kill -USR2 \$MAINPID
Restart=on-failure
RestartSec=2
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=full
ProtectHome=true
ProtectControlGroups=true
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectKernelLogs=true
RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6 AF_NETLINK
RestrictRealtime=true
RestrictSUIDSGID=true
RestrictNamespaces=true
LockPersonality=true
CapabilityBoundingSet=
AmbientCapabilities=
UMask=0027

[Install]
WantedBy=multi-user.target
EOF
  install -m 0644 -o root -g root "${TMP_DIR}/${PHPMYADMIN_SERVICE}" "$PHPMYADMIN_UNIT"
  systemctl daemon-reload
  systemctl enable "$PHPMYADMIN_SERVICE" >/dev/null
  if ! systemctl restart "$PHPMYADMIN_SERVICE"; then
    systemctl status --no-pager "$PHPMYADMIN_SERVICE" || true
    die "gagal menjalankan ${PHPMYADMIN_SERVICE}; cek: journalctl -u ${PHPMYADMIN_SERVICE} -n 50 --no-pager"
  fi
  check_ok "phpMyAdmin PHP-FPM berjalan (${PHPMYADMIN_SERVICE})"
}

remove_legacy_helpers() {
  local path
  for path in "$LEGACY_UPDATE_BIN" "$LEGACY_UNINSTALL_BIN"; do
    if [[ -e "$path" ]]; then
      rm -f -- "$path"
      check_ok "helper lama dihapus: ${path}"
    fi
  done
}

install_unit() {
  local tmp_unit="${TMP_DIR}/${SERVICE}"
  cat >"$tmp_unit" <<EOF
[Unit]
Description=Chunk Panel
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
ExecStart=${BIN} serve --config ${CONFIG_FILE}
Restart=on-failure
RestartSec=3
LimitNOFILE=65536
User=root
NoNewPrivileges=true
ProtectControlGroups=true
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectKernelLogs=true
RestrictRealtime=true
LockPersonality=true
UMask=0027

[Install]
WantedBy=multi-user.target
EOF
  install -m 0644 -o root -g root "$tmp_unit" "$UNIT_FILE"
  systemctl daemon-reload
  check_ok "systemd unit terpasang: ${UNIT_FILE}"
}

install_cloudflared_unit() {
  local bin
  bin="$(command -v cloudflared || true)"
  if [[ -z "$bin" ]]; then
    check_warn "binary cloudflared tidak ditemukan; service tunnel dilewati"
    return 1
  fi
  if [[ ! -s "$CLOUDFLARED_TOKEN_FILE" ]]; then
    check_warn "token tunnel tidak ditemukan: ${CLOUDFLARED_TOKEN_FILE}"
    return 1
  fi
  install -d -m 0755 "$CLOUDFLARED_DIR"
  chmod 0600 "$CLOUDFLARED_TOKEN_FILE"
  chown root:root "$CLOUDFLARED_TOKEN_FILE" 2>/dev/null || true
  local tmp_unit="${TMP_DIR}/${CLOUDFLARED_SERVICE}"
  cat >"$tmp_unit" <<EOF
[Unit]
Description=Cloudflare Tunnel for Chunk Panel
After=network-online.target
Wants=network-online.target

[Service]
Type=simple
EnvironmentFile=${CLOUDFLARED_TOKEN_FILE}
ExecStart=${bin} --no-autoupdate tunnel run
Restart=on-failure
RestartSec=5
User=root
NoNewPrivileges=true
PrivateTmp=true
ProtectSystem=full
ProtectControlGroups=true
ProtectKernelTunables=true
ProtectKernelModules=true
ProtectKernelLogs=true
RestrictRealtime=true
RestrictSUIDSGID=true
LockPersonality=true
UMask=0027

[Install]
WantedBy=multi-user.target
EOF
  install -m 0644 -o root -g root "$tmp_unit" "$CLOUDFLARED_UNIT"
  systemctl daemon-reload
  systemctl enable "$CLOUDFLARED_SERVICE" >/dev/null
  if ! systemctl restart "$CLOUDFLARED_SERVICE"; then
    check_warn "cloudflared gagal start; cek: journalctl -u ${CLOUDFLARED_SERVICE} -n 50 --no-pager"
    return 1
  fi
  if systemctl is-active --quiet "$CLOUDFLARED_SERVICE"; then
    check_ok "service ${CLOUDFLARED_SERVICE} berjalan"
    return 0
  fi
  check_warn "service ${CLOUDFLARED_SERVICE} tidak aktif; cek journalctl -u ${CLOUDFLARED_SERVICE} -n 50 --no-pager"
  return 1
}

setup_cloudflare_tunnel_token() {
  local meta account_id tunnel_id
  if ! validate_cf_tunnel_token "$CF_API_TOKEN_VALUE"; then
    check_warn "format token Cloudflare Tunnel tidak valid"
    return 1
  fi
  if ! meta="$(cf_tunnel_token_meta "$CF_API_TOKEN_VALUE")"; then
    check_warn "gagal membaca token Cloudflare Tunnel"
    return 1
  fi
  account_id="${meta%%$'\n'*}"
  tunnel_id="${meta#*$'\n'}"
  install -d -m 0755 "$CLOUDFLARED_DIR" "$CONFIG_DIR"
  (umask 077; printf 'TUNNEL_TOKEN=%s\n' "$CF_API_TOKEN_VALUE" >"${CLOUDFLARED_TOKEN_FILE}.tmp")
  chmod 0600 "${CLOUDFLARED_TOKEN_FILE}.tmp"
  mv -f "${CLOUDFLARED_TOKEN_FILE}.tmp" "$CLOUDFLARED_TOKEN_FILE"
  (umask 077; printf 'CF_ACCOUNT_ID=%s\nCF_TUNNEL_ID=%s\nCF_TUNNEL_NAME=tunnel-token\n' "$account_id" "$tunnel_id" >"${CLOUDFLARE_STATE_FILE}.tmp")
  chmod 0600 "${CLOUDFLARE_STATE_FILE}.tmp"
  mv -f "${CLOUDFLARE_STATE_FILE}.tmp" "$CLOUDFLARE_STATE_FILE"
  check_ok "token Cloudflare Tunnel disimpan: ${CLOUDFLARED_TOKEN_FILE} (mode 0600)"
  check_warn "DNS/ingress publik tidak diubah; atur public hostname ${PANEL_HOST_VALUE} dan *.${DOMAIN_VALUE} di dashboard Cloudflare ke http://127.0.0.1:${HTTP_PORT_VALUE}"
  install_cloudflared_unit
}

setup_cloudflare_tunnel() {
  if [[ -z "$CF_API_TOKEN_VALUE" ]]; then
    if [[ -f "$CLOUDFLARE_STATE_FILE" && -s "$CLOUDFLARED_TOKEN_FILE" ]]; then
      log "Cloudflare Tunnel tersimpan; memastikan service cloudflared aktif..."
      install_cloudflared_unit
      return $?
    fi
    check_warn "Cloudflare Tunnel tidak disetup otomatis (token tidak diberikan)."
    return 0
  fi

  if [[ "$(cf_token_kind "$CF_API_TOKEN_VALUE")" == "tunnel" ]]; then
    setup_cloudflare_tunnel_token
    return $?
  fi

  if ((CF_FULL_CHECKED == 0)); then
    if ! cf_preflight; then
      check_warn "preflight Cloudflare gagal; tunnel tidak diubah"
      return 1
    fi
  fi

  local sftp_ip=""
  if [[ "$PUBLIC_IP_DIRECT" -eq 1 && -n "$PUBLIC_IP_VALUE" ]]; then
    sftp_ip="$PUBLIC_IP_VALUE"
  fi
  if ! cf_setup "$sftp_ip"; then
    check_warn "setup Cloudflare gagal; panel tetap berjalan di localhost"
    return 1
  fi

  local reserved
  reserved="$(merge_reserved_labels "${RESERVED_SUBDOMAINS_VALUE:-}" "${TMP_DIR}/reserved_labels.txt")"
  if [[ -n "$reserved" ]]; then
    config_set_reserved "$reserved"
    RESERVED_SUBDOMAINS_VALUE="$reserved"
    check_ok "reserved subdomain dari DNS disimpan ke config"
  fi
  install_cloudflared_unit
}

bootstrap_admin() {
  if [[ -f "${DATA_DIR_VALUE}/panel.db" ]]; then
    log "Database sudah ada; bootstrap admin dilewati."
    return 0
  fi
  log "Buat admin pertama"
  local password="" password2="" input=""
  local interactive=0
  if [[ -t 0 ]]; then
    interactive=1
  elif ((ASSUME_YES == 0)) && (: </dev/tty) 2>/dev/null; then
    interactive=1
  fi

  if ((interactive)); then
    if [[ -t 0 ]]; then
      read -r -p "Username admin [${ADMIN_USERNAME}]: " input || true
    else
      read -r -p "Username admin [${ADMIN_USERNAME}]: " input </dev/tty || true
    fi
    ADMIN_USERNAME="${input:-$ADMIN_USERNAME}"
    while true; do
      if [[ -t 0 ]]; then
        read -r -s -p "Password admin (min 8 karakter): " password || true
        printf '\n'
        read -r -s -p "Ulangi password admin: " password2 || true
        printf '\n'
      else
        read -r -s -p "Password admin (min 8 karakter): " password </dev/tty || true
        printf '\n'
        read -r -s -p "Ulangi password admin: " password2 </dev/tty || true
        printf '\n'
      fi
      if [[ "$password" != "$password2" ]]; then
        check_warn "password tidak cocok, coba lagi"
        continue
      fi
      if ((${#password} < 8)); then
        check_warn "password minimal 8 karakter, coba lagi"
        continue
      fi
      break
    done
  else
    IFS= read -r password || true
    if [[ -z "$password" ]]; then
      die "password admin kosong. Non-interaktif: printf 'password\\n' | sudo bash install.sh --yes"
    fi
  fi
  printf '%s\n' "$password" | "$BIN" admin create --config "$CONFIG_FILE" --username "$ADMIN_USERNAME"
  unset password password2
  check_ok "admin ${ADMIN_USERNAME} dibuat"
}

wait_health() {
  local i
  for i in $(seq 1 30); do
    if curl -fsS --max-time 2 "http://127.0.0.1:${HTTP_PORT_VALUE}/healthz" >/dev/null 2>&1; then
      return 0
    fi
    sleep 1
  done
  return 1
}

confirm_continue() {
  local answer=""
  if [[ -t 0 ]]; then
    printf '\n'
    log "Akan ${MODE} Chunk Panel ${VERSION} untuk ${DOMAIN_VALUE} (SFTP port ${SFTP_PORT_VALUE})."
    read -r -p "Lanjut? [y/N] " answer || true
  elif (: </dev/tty) 2>/dev/null; then
    printf '\n'
    log "Akan ${MODE} Chunk Panel ${VERSION} untuk ${DOMAIN_VALUE} (SFTP port ${SFTP_PORT_VALUE})."
    read -r -p "Lanjut? [y/N] " answer </dev/tty || true
  else
    die "stdin bukan terminal; tambahkan --yes untuk mode non-interaktif"
  fi
  [[ "$answer" =~ ^[Yy]$ ]] || die "dibatalkan"
}

print_summary() {
  local tunnel_status="belum disetup (lihat docs/cloudflare-tunnel.md)"
  local panel_url="http://127.0.0.1:${HTTP_PORT_VALUE}"
  local php_status="lewati" node_status="lewati" python_status="lewati"
  ((INSTALL_PHP)) && php_status="aktif"
  ((INSTALL_NODE)) && node_status="aktif"
  ((INSTALL_PYTHON)) && python_status="aktif"
  if [[ -f "$CLOUDFLARE_STATE_FILE" && -s "$CLOUDFLARED_TOKEN_FILE" ]]; then
    tunnel_status="aktif (${CLOUDFLARED_SERVICE})"
    if grep -q '^CF_TUNNEL_NAME=tunnel-token$' "$CLOUDFLARE_STATE_FILE" 2>/dev/null; then
      tunnel_status="token tunnel terpasang (${CLOUDFLARED_SERVICE}); DNS/public hostname diatur manual di Cloudflare"
    fi
    panel_url="https://${PANEL_HOST_VALUE}"
  fi
  printf '\n'
  log "Chunk Panel ${VERSION} siap dipakai."
  cat <<EOF
  Panel lokal : http://127.0.0.1:${HTTP_PORT_VALUE}
  Panel URL   : ${panel_url}
  Domain      : ${DOMAIN_VALUE}
  Panel host  : ${PANEL_HOST_VALUE}
  SFTP        : 0.0.0.0:${SFTP_PORT_VALUE}
  PHP         : ${PHP_VERSIONS} (${php_status})
  Node        : ${NODE_VERSIONS} via nvm (${node_status})
  Python      : ${PYTHON_VERSIONS} via uv (${python_status})
  Database    : MariaDB lokal (akun cp_<username>)
  phpMyAdmin  : https://db.${DOMAIN_VALUE} (auto-login dari menu Database)
  Cloudflare  : ${tunnel_status}
  Reserved    : ${RESERVED_SUBDOMAINS_VALUE:-"(bawaan)"}
  Jaringan    : ${NETWORK_STATUS} (IP publik: ${PUBLIC_IP_VALUE:-tidak terdeteksi})
  Quota fs    : ${QUOTA_STATUS} (${QUOTA_FS:-unknown})
  Config      : ${CONFIG_FILE}
  Service     : systemctl status ${SERVICE}
  Log         : journalctl -u ${SERVICE} -f
  Update      : sudo chunk-panel update
  Uninstall   : sudo chunk-panel uninstall

  Akses dari laptop lewat SSH tunnel:
    ssh -L ${HTTP_PORT_VALUE}:127.0.0.1:${HTTP_PORT_VALUE} user@IP_SERVER
  lalu buka http://127.0.0.1:${HTTP_PORT_VALUE}/login

  Tes SFTP (butuh port ${SFTP_PORT_VALUE} dibuka di firewall/port forward):
    sftp -P ${SFTP_PORT_VALUE} <username>@${DOMAIN_VALUE}

  Jika tunnel belum aktif, ulangi setup tanpa install ulang:
    sudo bash install.sh --upgrade --reconfigure-tunnel --cf-api-token "\$CF_API_TOKEN" --yes
EOF
}

main() {
  TMP_DIR="$(mktemp -d /tmp/chunk-panel-install.XXXXXX)"
  chmod 0700 "$TMP_DIR"
  trap 'cleanup' EXIT
  trap 'on_error $LINENO' ERR

  resolve_settings
  prompt_cf_token

  if [[ "$MODE" == "check" ]]; then
    if run_checks; then
      log "Semua preflight check lulus."
      exit 0
    fi
    die "preflight check gagal"
  fi

  if [[ "$MODE" == "upgrade" ]]; then
    if [[ ! -f "$CONFIG_FILE" && ! -x "$BIN" ]]; then
      die "--upgrade butuh instalasi Chunk Panel yang sudah ada"
    fi
  fi

  init_log
  run_checks || die "preflight check gagal"

  if ((ASSUME_YES == 0)); then
    confirm_continue
  fi

  install_packages

  if [[ -n "$CF_API_TOKEN_VALUE" ]] && ((CF_FULL_CHECKED == 0)) && [[ "$(cf_token_kind "$CF_API_TOKEN_VALUE")" == "api" ]]; then
    command -v python3 >/dev/null 2>&1 || die "python3 tidak tersedia untuk preflight Cloudflare"
    if ! cf_preflight; then
      die "preflight Cloudflare gagal (token/izin/DNS); tidak ada tunnel/DNS yang diubah"
    fi
    check_ok "preflight Cloudflare lulus (izin token, zone, DNS)"
  fi

  local asset="chunk-panel-linux-${ARCH}"
  local base_url="https://github.com/${REPO}/releases/download/${VERSION}"
  log "Mengunduh ${asset} ${VERSION}..."
  curl -fsSL --retry 3 -o "${TMP_DIR}/${asset}" "${base_url}/${asset}" || die "gagal mengunduh ${asset}"
  curl -fsSL --retry 3 -o "${TMP_DIR}/checksums.txt" "${base_url}/checksums.txt" || die "gagal mengunduh checksums.txt"

  if ! grep -Eq "[[:space:]]\*?${asset}$" "${TMP_DIR}/checksums.txt"; then
    die "checksum untuk ${asset} tidak ditemukan"
  fi
  grep -E "[[:space:]]\*?${asset}$" "${TMP_DIR}/checksums.txt" >"${TMP_DIR}/${asset}.sha256"
  (cd "${TMP_DIR}" && sha256sum -c "${asset}.sha256") || die "verifikasi checksum gagal"
  check_ok "checksum ${asset} cocok"

  chmod +x "${TMP_DIR}/${asset}"
  local version_output
  version_output="$("${TMP_DIR}/${asset}" version)" || die "binary release tidak bisa dijalankan"
  if [[ "$version_output" != *"${VERSION}"* ]]; then
    die "versi binary tidak cocok: ${version_output} (mau ${VERSION})"
  fi
  check_ok "binary release: ${version_output}"

  if [[ "$MODE" == "upgrade" ]] && systemctl is-active --quiet "$SERVICE"; then
    log "Menghentikan ${SERVICE} untuk upgrade..."
    systemctl stop "$SERVICE"
  fi

  install -d -m 0755 "$CONFIG_DIR"
  install -d -m 0755 "$(dirname "$BIN")"
  install_config
  install_database_secrets
  configure_phpmyadmin
  if fix_legacy_php_unit; then
    check_ok "path config PHP-FPM lama diperbaiki"
  fi
  fix_runtime_permissions
  check_ok "permission config PHP/app diperbaiki"
  restart_php_services
  install -m 0755 -o root -g root "${TMP_DIR}/${asset}" "${BIN}.new"
  mv -f "${BIN}.new" "$BIN"
  check_ok "binary terpasang: ${BIN}"
  remove_legacy_helpers
  install_unit

  bootstrap_admin

  systemctl enable "$SERVICE" >/dev/null
  if ! systemctl restart "$SERVICE"; then
    systemctl status --no-pager "$SERVICE" || true
    die "gagal menjalankan ${SERVICE}; cek: journalctl -u ${SERVICE} -n 50 --no-pager"
  fi
  check_ok "service ${SERVICE} berjalan"

  if ! wait_health; then
    systemctl status --no-pager "$SERVICE" || true
    die "health check gagal: http://127.0.0.1:${HTTP_PORT_VALUE}/healthz; cek: journalctl -u ${SERVICE} -n 50 --no-pager"
  fi
  check_ok "health check HTTP OK (port ${HTTP_PORT_VALUE})"

  local i http_up=0 sftp_up=0
  for i in $(seq 1 10); do
    port_in_use "$HTTP_PORT_VALUE" && http_up=1
    port_in_use "$SFTP_PORT_VALUE" && sftp_up=1
    [[ "$http_up" -eq 1 && "$sftp_up" -eq 1 ]] && break
    sleep 0.5
  done
  if [[ "$http_up" -ne 1 ]]; then
    systemctl status --no-pager "$SERVICE" || true
    die "port HTTP ${HTTP_PORT_VALUE} tidak listen"
  fi
  if [[ "$sftp_up" -ne 1 ]]; then
    systemctl status --no-pager "$SERVICE" || true
    die "port SFTP ${SFTP_PORT_VALUE} tidak listen"
  fi
  check_ok "listener HTTP :${HTTP_PORT_VALUE} dan SFTP :${SFTP_PORT_VALUE} aktif"

  if [[ -n "$CF_API_TOKEN_VALUE" ]] || ((RECONFIGURE_TUNNEL)) ||
    [[ -f "$CLOUDFLARE_STATE_FILE" && -s "$CLOUDFLARED_TOKEN_FILE" ]]; then
    if ! setup_cloudflare_tunnel; then
      check_warn "Panel tetap berjalan di localhost. Ulangi setup tunnel dengan --reconfigure-tunnel."
    fi
  fi

  print_summary
}

if [[ "${BASH_SOURCE[0]}" == "$0" ]]; then
  if [[ "${1:-}" == "--uninstall" ]]; then
    shift
    if [[ ! -x "$BIN" ]]; then
      die "Chunk Panel belum terpasang (binary ${BIN} tidak ditemukan)."
    fi
    exec "$BIN" uninstall "$@"
  fi
  parse_args "$@"
  main "$@"
fi

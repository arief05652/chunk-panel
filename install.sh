#!/usr/bin/env bash
# Chunk Panel minimal installer untuk testing (tanpa setup Cloudflare Tunnel).
set -Eeuo pipefail

REPO="${CHUNK_PANEL_REPO:-arief05652/chunk-panel}"
VERSION="${CHUNK_PANEL_VERSION:-v0.3.0}"
CONFIG_DIR="/etc/hosting-panel"
CONFIG_FILE="${CONFIG_DIR}/config.env"
BIN="/usr/local/bin/chunk-panel"
UPDATE_BIN="/usr/local/bin/chunk-panel-update"
UNINSTALL_BIN="/usr/local/bin/chunk-panel-uninstall"
SERVICE="hosting-panel.service"
UNIT_FILE="/etc/systemd/system/${SERVICE}"
DEFAULT_DOMAIN="chunk.my.id"
DEFAULT_HTTP_ADDR="127.0.0.1:8080"
DEFAULT_SFTP_PORT="2222"
DEFAULT_DATA_DIR="/var/lib/hosting-panel"
DEFAULT_HOSTING_ROOT="/home/hosting"
DEFAULT_WHATSAPP="6281234567890"

MODE="install"
ASSUME_YES=0
DOMAIN_FLAG=""
DOMAIN_SET=0
SFTP_PORT_FLAG=""
SFTP_PORT_SET=0
ADMIN_USERNAME="${ADMIN_USERNAME:-admin}"
ARCH=""
CHECKS_FAILED=0

DOMAIN_VALUE=""
PANEL_HOST_VALUE=""
HTTP_ADDR_VALUE=""
HTTP_PORT_VALUE=""
SFTP_ADDR_VALUE=""
SFTP_PORT_VALUE=""
DATA_DIR_VALUE=""
HOSTING_ROOT_VALUE=""
WHATSAPP_VALUE=""

usage() {
  cat <<'EOF'
Pemakaian: sudo bash install.sh [opsi]

Opsi:
  --check             Jalankan preflight check saja, tanpa mengubah sistem
  --upgrade           Ganti binary/unit/config yang ada, data tetap disimpan
  --yes, -y           Lewati konfirmasi interaktif
  --domain <domain>   Domain utama (default: chunk.my.id atau nilai config lama)
  --sftp-port <port>  Port SFTP (default: 2222 atau nilai config lama)
  -h, --help          Tampilkan bantuan ini

Environment:
  CHUNK_PANEL_VERSION  Tag release yang diunduh (default: v0.3.0)
  ADMIN_USERNAME       Username admin saat bootstrap (default: admin)
  WHATSAPP_NUMBER      Nomor WhatsApp landing page (default: 6281234567890)

Contoh:
  sudo bash install.sh
  sudo bash install.sh --check
  sudo bash install.sh --yes --domain chunk.my.id --sftp-port 2222
  printf 'password-admin\n' | sudo bash install.sh --yes
  sudo bash install.sh --upgrade --yes
EOF
}

log() { printf '[chunk-panel] %s\n' "$*"; }
check_ok() { printf '  [ OK ] %s\n' "$*"; }
check_fail() { printf '  [FAIL] %s\n' "$*" >&2; CHECKS_FAILED=$((CHECKS_FAILED + 1)); }
check_warn() { printf '  [WARN] %s\n' "$*" >&2; }
die() { printf '[chunk-panel] ERROR: %s\n' "$*" >&2; exit 1; }

while (($# > 0)); do
  case "$1" in
    --check)
      MODE="check"
      ;;
    --upgrade)
      MODE="upgrade"
      ;;
    --yes|-y)
      ASSUME_YES=1
      ;;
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

config_get() {
  local key="$1"
  [[ -f "$CONFIG_FILE" ]] || return 0
  grep -E "^${key}=" "$CONFIG_FILE" | tail -n 1 | cut -d= -f2- | sed -e 's/^"//' -e 's/"$//' -e "s/^'//" -e "s/'$//" || true
}

resolve_settings() {
  local existing_domain existing_panel existing_http existing_sftp existing_data existing_hosting existing_whatsapp
  existing_domain="$(config_get DOMAIN)"
  existing_panel="$(config_get PANEL_HOST)"
  existing_http="$(config_get HTTP_ADDR)"
  existing_sftp="$(config_get SFTP_ADDR)"
  existing_data="$(config_get DATA_DIR)"
  existing_hosting="$(config_get HOSTING_ROOT)"
  existing_whatsapp="$(config_get WHATSAPP_NUMBER)"

  DOMAIN_VALUE="${existing_domain:-$DEFAULT_DOMAIN}"
  PANEL_HOST_VALUE="${existing_panel:-panel.${DOMAIN_VALUE}}"
  HTTP_ADDR_VALUE="${existing_http:-$DEFAULT_HTTP_ADDR}"
  DATA_DIR_VALUE="${existing_data:-$DEFAULT_DATA_DIR}"
  HOSTING_ROOT_VALUE="${existing_hosting:-$DEFAULT_HOSTING_ROOT}"
  WHATSAPP_VALUE="${existing_whatsapp:-${WHATSAPP_NUMBER:-$DEFAULT_WHATSAPP}}"
  SFTP_PORT_VALUE="${existing_sftp##*:}"
  SFTP_PORT_VALUE="${SFTP_PORT_VALUE:-$DEFAULT_SFTP_PORT}"

  if ((DOMAIN_SET)); then
    DOMAIN_VALUE="${DOMAIN_FLAG,,}"
    PANEL_HOST_VALUE="panel.${DOMAIN_VALUE}"
  fi
  if ((SFTP_PORT_SET)); then
    SFTP_PORT_VALUE="$SFTP_PORT_FLAG"
  fi

  [[ "$DOMAIN_VALUE" =~ ^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$ ]] || die "domain tidak valid: $DOMAIN_VALUE"
  [[ "$SFTP_PORT_VALUE" =~ ^[0-9]+$ ]] || die "port SFTP tidak valid: $SFTP_PORT_VALUE"
  ((10#$SFTP_PORT_VALUE >= 1 && 10#$SFTP_PORT_VALUE <= 65535)) || die "port SFTP harus 1-65535"
  SFTP_PORT_VALUE=$((10#$SFTP_PORT_VALUE))
  SFTP_ADDR_VALUE="0.0.0.0:${SFTP_PORT_VALUE}"
  HTTP_PORT_VALUE="${HTTP_ADDR_VALUE##*:}"
  [[ "$HTTP_PORT_VALUE" =~ ^[0-9]+$ ]] || die "HTTP_ADDR di config tidak valid: $HTTP_ADDR_VALUE"
  if [[ "$SFTP_PORT_VALUE" == "$HTTP_PORT_VALUE" ]]; then
    die "port SFTP tidak boleh sama dengan port HTTP ($HTTP_PORT_VALUE)"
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

run_checks() {
  CHECKS_FAILED=0
  log "Preflight check Chunk Panel ${VERSION}"

  if [[ "${EUID}" -eq 0 ]]; then
    check_ok "berjalan sebagai root"
  else
    check_fail "installer harus dijalankan sebagai root (sudo)"
  fi

  local os_id os_name
  os_id="$(sed -n 's/^ID=//p' /etc/os-release 2>/dev/null | tr -d '"')"
  os_name="$(sed -n 's/^PRETTY_NAME=//p' /etc/os-release 2>/dev/null | tr -d '"')"
  case "$os_id" in
    ubuntu|debian) check_ok "distro: ${os_name:-$os_id}" ;;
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
  for cmd in curl sha256sum systemctl useradd install ss awk grep sed; do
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

  log "Target: domain=${DOMAIN_VALUE} panel=${PANEL_HOST_VALUE} http=${HTTP_ADDR_VALUE} sftp=0.0.0.0:${SFTP_PORT_VALUE} versi=${VERSION}"
  return $((CHECKS_FAILED > 0 ? 1 : 0))
}

install_config() {
  local tmp_config="${TMP_DIR}/config.env"
  if [[ ! -f "$CONFIG_FILE" ]] || ((DOMAIN_SET || SFTP_PORT_SET)); then
    cat >"$tmp_config" <<EOF
DOMAIN=${DOMAIN_VALUE}
PANEL_HOST=${PANEL_HOST_VALUE}
HTTP_ADDR=${HTTP_ADDR_VALUE}
SFTP_ADDR=${SFTP_ADDR_VALUE}
DATA_DIR=${DATA_DIR_VALUE}
HOSTING_ROOT=${HOSTING_ROOT_VALUE}
WHATSAPP_NUMBER=${WHATSAPP_VALUE}
PORT_RANGE=30000-39999
EOF
    install -m 0600 -o root -g root "$tmp_config" "$CONFIG_FILE"
    check_ok "config ditulis: ${CONFIG_FILE} (mode 0600)"
  else
    chown root:root "$CONFIG_FILE"
    chmod 0600 "$CONFIG_FILE"
    check_ok "config lama dipertahankan: ${CONFIG_FILE} (mode 0600)"
  fi
}

download_helper() {
  local name="$1" dest="$2" base_url="$3"
  curl -fsSL --retry 3 -o "${TMP_DIR}/${name}" "${base_url}/${name}" || die "gagal mengunduh ${name}"
  if ! grep -Eq "[[:space:]]\*?${name}$" "${TMP_DIR}/checksums.txt"; then
    die "checksum untuk ${name} tidak ditemukan"
  fi
  grep -E "[[:space:]]\*?${name}$" "${TMP_DIR}/checksums.txt" >"${TMP_DIR}/${name}.sha256"
  (cd "${TMP_DIR}" && sha256sum -c "${name}.sha256") || die "verifikasi checksum ${name} gagal"
  install -m 0755 -o root -g root "${TMP_DIR}/${name}" "${dest}.new"
  mv -f "${dest}.new" "$dest"
  check_ok "helper terpasang: ${dest}"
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

[Install]
WantedBy=multi-user.target
EOF
  install -m 0644 -o root -g root "$tmp_unit" "$UNIT_FILE"
  systemctl daemon-reload
  check_ok "systemd unit terpasang: ${UNIT_FILE}"
}

bootstrap_admin() {
  if [[ -f "${DATA_DIR_VALUE}/panel.db" ]]; then
    log "Database sudah ada; bootstrap admin dilewati."
    return 0
  fi
  log "Buat admin pertama"
  local password="" password2="" input=""
  if [[ -t 0 ]]; then
    read -r -p "Username admin [${ADMIN_USERNAME}]: " input || true
    ADMIN_USERNAME="${input:-$ADMIN_USERNAME}"
    while true; do
      read -r -s -p "Password admin (min 8 karakter): " password || true
      printf '\n'
      read -r -s -p "Ulangi password admin: " password2 || true
      printf '\n'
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

main() {
  resolve_settings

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

  run_checks || die "preflight check gagal"

  if ((ASSUME_YES == 0)); then
    if [[ -t 0 ]]; then
      printf '\n'
      log "Akan ${MODE} Chunk Panel ${VERSION} untuk ${DOMAIN_VALUE} (SFTP port ${SFTP_PORT_VALUE})."
      read -r -p "Lanjut? [y/N] " answer || true
      [[ "$answer" =~ ^[Yy]$ ]] || die "dibatalkan"
    else
      die "stdin bukan terminal; tambahkan --yes untuk mode non-interaktif"
    fi
  fi

  TMP_DIR="$(mktemp -d /tmp/chunk-panel-install.XXXXXX)"
  trap 'rm -rf "${TMP_DIR:-}"' EXIT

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
  install -m 0755 -o root -g root "${TMP_DIR}/${asset}" "${BIN}.new"
  mv -f "${BIN}.new" "$BIN"
  check_ok "binary terpasang: ${BIN}"
  download_helper update.sh "$UPDATE_BIN" "$base_url"
  download_helper uninstall.sh "$UNINSTALL_BIN" "$base_url"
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

  printf '\n'
  log "Chunk Panel ${VERSION} siap dipakai."
  cat <<EOF
  Panel lokal : http://127.0.0.1:${HTTP_PORT_VALUE}
  Domain      : ${DOMAIN_VALUE}
  Panel host  : ${PANEL_HOST_VALUE}
  SFTP        : 0.0.0.0:${SFTP_PORT_VALUE}
  Config      : ${CONFIG_FILE}
  Service     : systemctl status ${SERVICE}
  Log         : journalctl -u ${SERVICE} -f
  Update      : sudo chunk-panel-update
  Uninstall   : sudo chunk-panel-uninstall

  Akses dari laptop lewat SSH tunnel:
    ssh -L ${HTTP_PORT_VALUE}:127.0.0.1:${HTTP_PORT_VALUE} user@IP_SERVER
  lalu buka http://127.0.0.1:${HTTP_PORT_VALUE}/login

  Catatan: installer ini belum mengatur Cloudflare Tunnel/DNS.
EOF
}

main "$@"

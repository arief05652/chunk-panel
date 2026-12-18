#!/usr/bin/env bash
# Updater Chunk Panel: ganti binary/unit/helper ke release terbaru, data & config tetap.
set -Eeuo pipefail

REPO="${CHUNK_PANEL_REPO:-arief05652/chunk-panel}"
CONFIG_DIR="/etc/hosting-panel"
CONFIG_FILE="${CONFIG_DIR}/config.env"
BIN="/usr/local/bin/chunk-panel"
UPDATE_BIN="/usr/local/bin/chunk-panel-update"
UNINSTALL_BIN="/usr/local/bin/chunk-panel-uninstall"
SERVICE="hosting-panel.service"
UNIT_FILE="/etc/systemd/system/${SERVICE}"
LOCK_FILE="/run/lock/chunk-panel-update.lock"
DEFAULT_HTTP_ADDR="127.0.0.1:8080"
DEFAULT_SFTP_ADDR="0.0.0.0:2222"

MODE="update"
ASSUME_YES=0
FORCE=0
DRY_RUN=0
VERSION_OVERRIDE="${CHUNK_PANEL_VERSION:-}"

TARGET_VERSION=""
CURRENT_VERSION=""
ARCH=""
HTTP_ADDR_VALUE=""
HTTP_PORT_VALUE=""
SFTP_ADDR_VALUE=""
SFTP_PORT_VALUE=""
TMP_DIR=""

usage() {
  cat <<'EOF'
Pemakaian: sudo chunk-panel-update [opsi]

Opsi:
  --check              Cek versi terpasang vs release terbaru, tanpa mengubah sistem
  --yes, -y            Lewati konfirmasi interaktif
  --version <tag>      Update ke tag tertentu (default: release terbaru GitHub)
  --force              Jalankan update walau versi sudah sama
  --dry-run            Tampilkan rencana update tanpa mengubah sistem
  -h, --help           Tampilkan bantuan ini

Environment:
  CHUNK_PANEL_VERSION  Tag release target (menimpa --version)
  CHUNK_PANEL_REPO     Repo GitHub (default: arief05652/chunk-panel)

Yang diupdate:
  - /usr/local/bin/chunk-panel
  - /usr/local/bin/chunk-panel-update
  - /usr/local/bin/chunk-panel-uninstall
  - /etc/systemd/system/hosting-panel.service
  - service hosting-panel di-restart

Yang TIDAK diubah:
  - /etc/hosting-panel/config.env
  - database, data panel, home hosting, OS user web_*, slice user

Contoh:
  sudo chunk-panel-update
  sudo chunk-panel-update --check
  sudo chunk-panel-update --yes
  sudo chunk-panel-update --version v0.4.1 --yes
EOF
}

log() { printf '[chunk-panel-update] %s\n' "$*"; }
warn() { printf '[chunk-panel-update] PERINGATAN: %s\n' "$*" >&2; }
die() { printf '[chunk-panel-update] ERROR: %s\n' "$*" >&2; exit 1; }

while (($# > 0)); do
  case "$1" in
    --check)
      MODE="check"
      ;;
    --yes|-y)
      ASSUME_YES=1
      ;;
    --force)
      FORCE=1
      ;;
    --dry-run)
      DRY_RUN=1
      ;;
    --version)
      (($# >= 2)) || die "--version butuh nilai"
      VERSION_OVERRIDE="$2"
      shift
      ;;
    --version=*)
      VERSION_OVERRIDE="${1#*=}"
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

if [[ "${EUID}" -ne 0 && "$MODE" != "check" && "$DRY_RUN" -ne 1 ]]; then
  die "update harus dijalankan sebagai root (sudo)"
fi

config_get() {
  local key="$1"
  [[ -r "$CONFIG_FILE" ]] || return 0
  grep -E "^${key}=" "$CONFIG_FILE" | tail -n 1 | cut -d= -f2- | sed -e 's/^"//' -e 's/"$//' -e "s/^'//" -e "s/'$//" || true
}

current_version() {
  if [[ -x "$BIN" ]]; then
    "$BIN" version 2>/dev/null | awk '{print $2}' || true
  fi
}

resolve_latest() {
  if [[ -n "$VERSION_OVERRIDE" ]]; then
    TARGET_VERSION="$VERSION_OVERRIDE"
  else
    local url tag
    url="$(curl -fsSL --retry 3 -o /dev/null -w '%{url_effective}' "https://github.com/${REPO}/releases/latest")" || die "gagal cek release terbaru dari GitHub"
    tag="${url##*/}"
    [[ "$tag" =~ ^v[0-9][A-Za-z0-9._-]*$ ]] || die "tag release terbaru tidak valid: ${tag:-kosong}"
    TARGET_VERSION="$tag"
  fi
  [[ "$TARGET_VERSION" =~ ^v[0-9][A-Za-z0-9._-]*$ ]] || die "tag versi tidak valid: $TARGET_VERSION"
}

detect_arch() {
  local machine
  machine="$(uname -m)"
  case "$machine" in
    x86_64|amd64) ARCH="amd64" ;;
    aarch64|arm64) ARCH="arm64" ;;
    *) die "arsitektur tidak didukung: $machine (butuh amd64/arm64)" ;;
  esac
}

resolve_ports() {
  local http_addr sftp_addr
  http_addr="$(config_get HTTP_ADDR)"
  sftp_addr="$(config_get SFTP_ADDR)"
  HTTP_ADDR_VALUE="${http_addr:-$DEFAULT_HTTP_ADDR}"
  SFTP_ADDR_VALUE="${sftp_addr:-$DEFAULT_SFTP_ADDR}"
  HTTP_PORT_VALUE="${HTTP_ADDR_VALUE##*:}"
  SFTP_PORT_VALUE="${SFTP_ADDR_VALUE##*:}"
  [[ "$HTTP_PORT_VALUE" =~ ^[0-9]+$ ]] || die "HTTP_ADDR tidak valid: $HTTP_ADDR_VALUE"
  [[ "$SFTP_PORT_VALUE" =~ ^[0-9]+$ ]] || die "SFTP_ADDR tidak valid: $SFTP_ADDR_VALUE"
}

port_in_use() {
  local port="$1"
  command -v ss >/dev/null 2>&1 || return 1
  ss -ltnH 2>/dev/null | awk '{print $4}' | grep -Eq "[:.]${port}$"
}

write_unit() {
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
}

download_helpers() {
  local base_url="$1" name dest
  for name in update.sh uninstall.sh; do
    dest="${TMP_DIR}/${name}"
    if curl -fsSL --retry 3 -o "$dest" "${base_url}/${name}"; then
      if grep -Eq "[[:space:]]\*?${name}$" "${TMP_DIR}/checksums.txt"; then
        grep -E "[[:space:]]\*?${name}$" "${TMP_DIR}/checksums.txt" >"${TMP_DIR}/${name}.sha256"
        (cd "${TMP_DIR}" && sha256sum -c "${name}.sha256") || die "verifikasi checksum ${name} gagal"
      else
        warn "checksum ${name} tidak ada di checksums.txt; verifikasi ${name} dilewati"
      fi
    else
      warn "asset ${name} tidak tersedia di release ${TARGET_VERSION}; helper lama dipertahankan"
      rm -f "$dest"
    fi
  done
}

install_helper() {
  local name="$1" dest="$2"
  [[ -f "${TMP_DIR}/${name}" ]] || return 0
  install -m 0755 -o root -g root "${TMP_DIR}/${name}" "${dest}.new"
  mv -f "${dest}.new" "$dest"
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
  if [[ ! -x "$BIN" || ! -f "$CONFIG_FILE" ]]; then
    die "Chunk Panel belum terpasang (binary atau config tidak ditemukan). Gunakan install.sh terlebih dahulu."
  fi
  resolve_ports
  detect_arch

  CURRENT_VERSION="$(current_version)"
  [[ -n "$CURRENT_VERSION" ]] || die "tidak bisa membaca versi panel di $BIN"

  log "Cek release terbaru..."
  resolve_latest

  if [[ "$MODE" == "check" ]]; then
    log "Versi terpasang: ${CURRENT_VERSION}"
    log "Versi terbaru  : ${TARGET_VERSION}"
    if [[ "$CURRENT_VERSION" == "$TARGET_VERSION" ]]; then
      log "Panel sudah versi terbaru."
    else
      log "Update tersedia. Jalankan: sudo chunk-panel-update --yes"
    fi
    exit 0
  fi

  if [[ "$CURRENT_VERSION" == "$TARGET_VERSION" && "$FORCE" -ne 1 ]]; then
    log "Panel sudah versi terbaru (${CURRENT_VERSION}); tidak ada yang diubah."
    exit 0
  fi

  if ((DRY_RUN)); then
    log "Dry-run: ${CURRENT_VERSION} -> ${TARGET_VERSION}"
    printf '  - download chunk-panel-linux-%s + checksums.txt dari release %s\n' "$ARCH" "$TARGET_VERSION"
    printf '  - verifikasi SHA-256, lalu ganti %s secara atomik\n' "$BIN"
    printf '  - update helper %s dan %s bila tersedia\n' "$UPDATE_BIN" "$UNINSTALL_BIN"
    printf '  - tulis ulang %s dan restart %s\n' "$UNIT_FILE" "$SERVICE"
    printf '  - cek http://127.0.0.1:%s/healthz dan listener HTTP :%s / SFTP :%s\n' "$HTTP_PORT_VALUE" "$HTTP_PORT_VALUE" "$SFTP_PORT_VALUE"
    printf '  - config, database, data, home hosting, OS user, dan slice TIDAK diubah\n'
    if [[ "${EUID}" -ne 0 ]]; then
      warn "dry-run tanpa root: rencana ditampilkan tanpa perubahan."
    fi
    exit 0
  fi

  if ((ASSUME_YES == 0)); then
    if [[ -t 0 ]]; then
      printf '\n'
      log "Update Chunk Panel ${CURRENT_VERSION} -> ${TARGET_VERSION}"
      printf '  Data, config, home hosting, dan OS user tetap disimpan.\n'
      read -r -p "Lanjut update? [y/N] " answer || true
      [[ "$answer" =~ ^[Yy]$ ]] || die "dibatalkan"
    else
      die "stdin bukan terminal; tambahkan --yes untuk mode non-interaktif"
    fi
  fi

  command -v flock >/dev/null 2>&1 || die "command flock tidak tersedia"
  mkdir -p /run/lock
  exec 9>"$LOCK_FILE"
  flock -n 9 || die "update lain sedang berjalan"

  TMP_DIR="$(mktemp -d /tmp/chunk-panel-update.XXXXXX)"
  trap 'rm -rf "${TMP_DIR:-}"' EXIT

  local asset="chunk-panel-linux-${ARCH}"
  local base_url="https://github.com/${REPO}/releases/download/${TARGET_VERSION}"
  log "Mengunduh ${asset} ${TARGET_VERSION}..."
  curl -fsSL --retry 3 -o "${TMP_DIR}/${asset}" "${base_url}/${asset}" || die "gagal mengunduh ${asset}"
  curl -fsSL --retry 3 -o "${TMP_DIR}/checksums.txt" "${base_url}/checksums.txt" || die "gagal mengunduh checksums.txt"
  if ! grep -Eq "[[:space:]]\*?${asset}$" "${TMP_DIR}/checksums.txt"; then
    die "checksum untuk ${asset} tidak ditemukan"
  fi
  grep -E "[[:space:]]\*?${asset}$" "${TMP_DIR}/checksums.txt" >"${TMP_DIR}/${asset}.sha256"
  (cd "${TMP_DIR}" && sha256sum -c "${asset}.sha256") || die "verifikasi checksum gagal"
  log "Checksum ${asset} cocok."

  chmod +x "${TMP_DIR}/${asset}"
  local version_output
  version_output="$("${TMP_DIR}/${asset}" version)" || die "binary release tidak bisa dijalankan"
  if [[ "$version_output" != *"${TARGET_VERSION}"* ]]; then
    die "versi binary tidak cocok: ${version_output} (mau ${TARGET_VERSION})"
  fi
  log "Binary release: ${version_output}"

  download_helpers "$base_url"

  if command -v systemctl >/dev/null 2>&1 && systemctl is-active --quiet "$SERVICE" 2>/dev/null; then
    log "Menghentikan ${SERVICE}..."
    systemctl stop "$SERVICE"
  fi

  install -m 0755 -o root -g root "${TMP_DIR}/${asset}" "${BIN}.new"
  mv -f "${BIN}.new" "$BIN"
  log "Binary diganti: ${BIN}"

  install_helper update.sh "$UPDATE_BIN"
  install_helper uninstall.sh "$UNINSTALL_BIN"
  write_unit
  if command -v systemctl >/dev/null 2>&1; then
    systemctl daemon-reload
    systemctl enable "$SERVICE" >/dev/null
    if ! systemctl restart "$SERVICE"; then
      systemctl status --no-pager "$SERVICE" || true
      die "gagal restart ${SERVICE}; cek: journalctl -u ${SERVICE} -n 50 --no-pager"
    fi
  else
    die "systemctl tidak tersedia; service tidak bisa dijalankan"
  fi

  if ! wait_health; then
    systemctl status --no-pager "$SERVICE" || true
    die "health check gagal: http://127.0.0.1:${HTTP_PORT_VALUE}/healthz; cek: journalctl -u ${SERVICE} -n 50 --no-pager"
  fi

  local i http_up=0 sftp_up=0
  for i in $(seq 1 10); do
    port_in_use "$HTTP_PORT_VALUE" && http_up=1
    port_in_use "$SFTP_PORT_VALUE" && sftp_up=1
    [[ "$http_up" -eq 1 && "$sftp_up" -eq 1 ]] && break
    sleep 0.5
  done
  if [[ "$http_up" -ne 1 || "$sftp_up" -ne 1 ]]; then
    systemctl status --no-pager "$SERVICE" || true
    die "listener tidak lengkap (HTTP ${HTTP_PORT_VALUE}: ${http_up}, SFTP ${SFTP_PORT_VALUE}: ${sftp_up})"
  fi

  printf '\n'
  log "Update selesai: ${CURRENT_VERSION} -> ${TARGET_VERSION}"
  printf '  Service : %s (aktif)\n' "$SERVICE"
  printf '  Panel   : http://127.0.0.1:%s\n' "$HTTP_PORT_VALUE"
  printf '  SFTP    : port %s\n' "$SFTP_PORT_VALUE"
  printf '  Data, config, home hosting, dan OS user tetap disimpan.\n'
}

main "$@"

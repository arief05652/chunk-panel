#!/usr/bin/env bash
# Uninstaller Chunk Panel. Default: hapus service/unit/slice/binary/config, data & OS user tetap.
set -Eeuo pipefail

CONFIG_DIR="/etc/hosting-panel"
CONFIG_FILE="${CONFIG_DIR}/config.env"
CLOUDFLARE_STATE_FILE="${CONFIG_DIR}/cloudflare.env"
CLOUDFLARED_SERVICE="cloudflared.service"
CLOUDFLARED_UNIT="/etc/systemd/system/${CLOUDFLARED_SERVICE}"
CLOUDFLARED_TOKEN_FILE="/etc/cloudflared/tunnel.env"
BIN="/usr/local/bin/chunk-panel"
UPDATE_BIN="/usr/local/bin/chunk-panel-update"
UNINSTALL_BIN="/usr/local/bin/chunk-panel-uninstall"
SERVICE="hosting-panel.service"
UNIT_FILE="/etc/systemd/system/${SERVICE}"
PHP_UNIT_FILE="/etc/systemd/system/hosting-php@.service"
PHP_CONFIG_DIR="${CONFIG_DIR}/php"
APP_CONFIG_DIR="${CONFIG_DIR}/apps"
UNIT_DIR="/etc/systemd/system"
DEFAULT_DATA_DIR="/var/lib/hosting-panel"
DEFAULT_HOSTING_ROOT="/home/hosting"

ASSUME_YES=0
PURGE=0
DRY_RUN=0

DATA_DIR_VALUE=""
HOSTING_ROOT_VALUE=""

usage() {
  cat <<'EOF'
Pemakaian: sudo bash uninstall.sh [opsi]

Default:
  Hentikan dan hapus hosting-panel.service, unit, slice hosting-*.slice,
  service PHP-FPM hosting-php@*.service, unit hosting-php@.service, config
  PHP /etc/hosting-panel/php, service app hosting-app-*.service, unit app,
  config app /etc/hosting-panel/apps, binary /usr/local/bin/chunk-panel,
  helper update/uninstall, dan /etc/hosting-panel/config.env. Database,
  file hosting, dan OS user web_* TETAP disimpan.

Opsi:
  --purge       Hapus juga data panel, home hosting, dan OS user web_* yang dibuat panel
  --yes, -y     Lewati konfirmasi interaktif
  --dry-run     Tampilkan rencana aksi tanpa mengubah sistem
  -h, --help    Tampilkan bantuan ini

Contoh:
  sudo bash uninstall.sh
  sudo bash uninstall.sh --yes
  sudo bash uninstall.sh --purge
  sudo bash uninstall.sh --purge --yes
  bash uninstall.sh --dry-run
EOF
}

log() { printf '[chunk-panel] %s\n' "$*"; }
warn() { printf '[chunk-panel] PERINGATAN: %s\n' "$*" >&2; }
die() { printf '[chunk-panel] ERROR: %s\n' "$*" >&2; exit 1; }

while (($# > 0)); do
  case "$1" in
    --purge)
      PURGE=1
      ;;
    --yes|-y)
      ASSUME_YES=1
      ;;
    --dry-run)
      DRY_RUN=1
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

if [[ "${EUID}" -ne 0 && "$DRY_RUN" -ne 1 ]]; then
  die "uninstaller harus dijalankan sebagai root (sudo)"
fi

config_get() {
  local key="$1"
  [[ -r "$CONFIG_FILE" ]] || return 0
  grep -E "^${key}=" "$CONFIG_FILE" | tail -n 1 | cut -d= -f2- | sed -e 's/^"//' -e 's/"$//' -e "s/^'//" -e "s/'$//" || true
}

normalize_dir() {
  local p="$1"
  while [[ "$p" == */ && "$p" != "/" ]]; do
    p="${p%/}"
  done
  printf '%s' "$p"
}

is_safe_dir() {
  local p
  p="$(normalize_dir "$1")"
  [[ -n "$p" && "$p" == /* ]] || return 1
  [[ "/${p}/" != *"/../"* && "/${p}/" != *"/./"* ]] || return 1
  case "$p" in
    /|/home|/etc|/usr|/usr/local|/var|/var/lib|/bin|/sbin|/lib|/lib64|/opt|/root|/tmp|/boot|/dev|/proc|/sys)
      return 1
      ;;
  esac
  return 0
}

do_cmd() {
  if ((DRY_RUN)); then
    printf '  [dry-run] %s\n' "$*"
  else
    "$@"
  fi
}

load_settings() {
  local data_dir hosting_root
  data_dir="$(config_get DATA_DIR)"
  hosting_root="$(config_get HOSTING_ROOT)"
  DATA_DIR_VALUE="$(normalize_dir "${data_dir:-$DEFAULT_DATA_DIR}")"
  HOSTING_ROOT_VALUE="$(normalize_dir "${hosting_root:-$DEFAULT_HOSTING_ROOT}")"
}

panel_os_users() {
  local prefix="${HOSTING_ROOT_VALUE%/}/"
  [[ -r /etc/passwd ]] || return 0
  awk -F: -v prefix="$prefix" 'index($6, prefix) == 1 { print $1 ":" $6 }' /etc/passwd
}

remove_panel_users() {
  local name home expected
  while IFS=: read -r name home; do
    [[ "$name" =~ ^web_[a-z][a-z0-9]{2,15}$ ]] || continue
    expected="${HOSTING_ROOT_VALUE%/}/${name#web_}"
    if [[ "$(normalize_dir "$home")" != "$expected" ]]; then
      warn "lewati OS user ${name}: home ${home} tidak sesuai pola ${expected}"
      continue
    fi
    log "hapus OS user ${name} (home ${home})"
    if ((DRY_RUN)); then
      printf '  [dry-run] userdel %s\n' "$name"
      printf '  [dry-run] groupdel %s (jika ada)\n' "$name"
      continue
    fi
    if userdel "$name" 2>/dev/null; then
      :
    else
      warn "userdel ${name} gagal; home tetap akan dihapus di bawah ${HOSTING_ROOT_VALUE}"
    fi
    if getent group "$name" >/dev/null 2>&1; then
      groupdel "$name" 2>/dev/null || warn "groupdel ${name} gagal"
    fi
  done < <(panel_os_users)
}

main() {
  load_settings

  if ((PURGE)); then
    is_safe_dir "$DATA_DIR_VALUE" || die "DATA_DIR tidak aman untuk purge: ${DATA_DIR_VALUE}"
    is_safe_dir "$HOSTING_ROOT_VALUE" || die "HOSTING_ROOT tidak aman untuk purge: ${HOSTING_ROOT_VALUE}"
  fi

  if ((DRY_RUN)); then
    log "Mode dry-run: tidak ada perubahan pada sistem."
    if [[ "${EUID}" -ne 0 ]]; then
      warn "bukan root; hanya menampilkan rencana berdasarkan config yang bisa dibaca."
    fi
  fi

  if ((ASSUME_YES == 0)); then
    if [[ -t 0 && "$DRY_RUN" -ne 1 ]]; then
      printf '\n'
      if ((PURGE)); then
        log "Mode --purge akan MENGHAPUS PERMANEN:"
        printf '  - service, unit, slice, service/config PHP-FPM, service/config app, binary, config panel\n'
        printf '  - database/data: %s\n' "$DATA_DIR_VALUE"
        printf '  - home hosting: %s\n' "$HOSTING_ROOT_VALUE"
        printf '  - OS user web_* yang home-nya berada di %s\n' "$HOSTING_ROOT_VALUE"
        read -r -p "Ketik PURGE untuk lanjut: " answer || true
        [[ "$answer" == "PURGE" ]] || die "dibatalkan"
      else
        log "Akan menghapus service, unit, slice, service/config PHP-FPM, service/config app, binary, dan config Chunk Panel."
        printf '  Data %s, home %s, dan OS user web_* akan DIPERTAHANKAN.\n' "$DATA_DIR_VALUE" "$HOSTING_ROOT_VALUE"
        read -r -p "Lanjut uninstall? [y/N] " answer || true
        [[ "$answer" =~ ^[Yy]$ ]] || die "dibatalkan"
      fi
    elif [[ "$DRY_RUN" -ne 1 ]]; then
      die "stdin bukan terminal; tambahkan --yes untuk mode non-interaktif"
    fi
  fi

  log "Menghentikan dan menonaktifkan ${SERVICE}..."
  if command -v systemctl >/dev/null 2>&1; then
    if systemctl is-active --quiet "$SERVICE" 2>/dev/null || systemctl is-enabled --quiet "$SERVICE" 2>/dev/null; then
      if ((DRY_RUN)); then
        printf '  [dry-run] systemctl disable --now %s\n' "$SERVICE"
      else
        systemctl disable --now "$SERVICE" 2>/dev/null || warn "gagal stop/disable ${SERVICE}; lanjut hapus unit"
      fi
    else
      log "Service ${SERVICE} tidak aktif/terdaftar; dilewati."
    fi
  else
    warn "systemctl tidak ditemukan; service tidak bisa dihentikan lewat systemd."
  fi

  if [[ -f "$CLOUDFLARE_STATE_FILE" ]]; then
    log "Menghentikan service cloudflared yang dikelola panel..."
    if command -v systemctl >/dev/null 2>&1; then
      if systemctl is-active --quiet "$CLOUDFLARED_SERVICE" 2>/dev/null || systemctl is-enabled --quiet "$CLOUDFLARED_SERVICE" 2>/dev/null; then
        if ((DRY_RUN)); then
          printf '  [dry-run] systemctl disable --now %s\n' "$CLOUDFLARED_SERVICE"
        else
          systemctl disable --now "$CLOUDFLARED_SERVICE" 2>/dev/null || warn "gagal stop/disable ${CLOUDFLARED_SERVICE}"
        fi
      fi
    fi
    if [[ -e "$CLOUDFLARED_UNIT" || "$DRY_RUN" -eq 1 ]]; then
      do_cmd rm -f -- "$CLOUDFLARED_UNIT"
    fi
    if [[ -e "$CLOUDFLARED_TOKEN_FILE" || "$DRY_RUN" -eq 1 ]]; then
      do_cmd rm -f -- "$CLOUDFLARED_TOKEN_FILE"
    fi
    if [[ -e "$CLOUDFLARE_STATE_FILE" || "$DRY_RUN" -eq 1 ]]; then
      do_cmd rm -f -- "$CLOUDFLARE_STATE_FILE"
    fi
    if [[ -d "/etc/cloudflared" ]]; then
      if ((DRY_RUN)); then
        printf '  [dry-run] rmdir /etc/cloudflared (jika kosong)\n'
      else
        rmdir /etc/cloudflared 2>/dev/null || true
      fi
    fi
  fi

  log "Menghentikan service PHP-FPM hosting-php@*.service..."
  if command -v systemctl >/dev/null 2>&1; then
    local php_units php_unit
    php_units="$(systemctl list-units --type=service --all --plain --no-legend 'hosting-php@*.service' 2>/dev/null | awk '{print $1}' || true)"
    if [[ -z "$php_units" ]]; then
      log "Tidak ada service PHP-FPM aktif/terdaftar."
    else
      while IFS= read -r php_unit; do
        [[ -n "$php_unit" ]] || continue
        log "stop/disable: ${php_unit}"
        if ((DRY_RUN)); then
          printf '  [dry-run] systemctl disable --now %s\n' "$php_unit"
        else
          systemctl disable --now "$php_unit" 2>/dev/null || warn "gagal stop/disable ${php_unit}"
        fi
      done <<<"$php_units"
    fi
  else
    warn "systemctl tidak ditemukan; service PHP-FPM tidak bisa dihentikan lewat systemd."
  fi

  log "Menghentikan service aplikasi hosting-app-*.service..."
  if command -v systemctl >/dev/null 2>&1; then
    local app_units app_unit
    app_units="$(systemctl list-units --type=service --all --plain --no-legend 'hosting-app-*.service' 2>/dev/null | awk '{print $1}' || true)"
    if [[ -z "$app_units" ]]; then
      log "Tidak ada service aplikasi aktif/terdaftar."
    else
      while IFS= read -r app_unit; do
        [[ -n "$app_unit" ]] || continue
        log "stop/disable: ${app_unit}"
        if ((DRY_RUN)); then
          printf '  [dry-run] systemctl disable --now %s\n' "$app_unit"
        else
          systemctl disable --now "$app_unit" 2>/dev/null || warn "gagal stop/disable ${app_unit}"
        fi
      done <<<"$app_units"
    fi
  else
    warn "systemctl tidak ditemukan; service aplikasi tidak bisa dihentikan lewat systemd."
  fi

  log "Menghapus slice hosting-*.slice..."
  shopt -s nullglob
  local slices=("${UNIT_DIR}"/hosting-*.slice)
  if ((${#slices[@]} == 0)); then
    log "Tidak ada slice hosting-*.slice."
  else
    local slice
    for slice in "${slices[@]}"; do
      log "hapus slice: ${slice}"
      do_cmd rm -f -- "$slice"
    done
  fi

  local app_unit_files=("${UNIT_DIR}"/hosting-app-*.service)
  if ((${#app_unit_files[@]} == 0)); then
    log "Tidak ada unit aplikasi hosting-app-*.service."
  else
    local app_unit_file
    for app_unit_file in "${app_unit_files[@]}"; do
      log "hapus unit app: ${app_unit_file}"
      do_cmd rm -f -- "$app_unit_file"
    done
  fi

  log "Menghapus unit, binary, dan config..."
  if [[ -e "$UNIT_FILE" || "$DRY_RUN" -eq 1 ]]; then
    do_cmd rm -f -- "$UNIT_FILE"
  fi
  if [[ -d "${UNIT_FILE}.d" ]]; then
    do_cmd rm -rf -- "${UNIT_FILE}.d"
  fi
  if [[ -e "$PHP_UNIT_FILE" || "$DRY_RUN" -eq 1 ]]; then
    do_cmd rm -f -- "$PHP_UNIT_FILE"
  fi
  if command -v systemctl >/dev/null 2>&1; then
    if ((DRY_RUN)); then
      printf '  [dry-run] systemctl daemon-reload\n'
      printf '  [dry-run] systemctl reset-failed %s\n' "$SERVICE"
    else
      systemctl daemon-reload 2>/dev/null || warn "systemctl daemon-reload gagal"
      systemctl reset-failed "$SERVICE" 2>/dev/null || true
    fi
  fi

  if [[ -e "$BIN" || "$DRY_RUN" -eq 1 ]]; then
    do_cmd rm -f -- "$BIN"
  fi
  if [[ -e "$UPDATE_BIN" || "$DRY_RUN" -eq 1 ]]; then
    do_cmd rm -f -- "$UPDATE_BIN"
  fi
  if [[ -e "$UNINSTALL_BIN" || "$DRY_RUN" -eq 1 ]]; then
    do_cmd rm -f -- "$UNINSTALL_BIN"
  fi
  if [[ -e "$CONFIG_FILE" || "$DRY_RUN" -eq 1 ]]; then
    do_cmd rm -f -- "$CONFIG_FILE"
  fi
  if [[ -d "$PHP_CONFIG_DIR" || "$DRY_RUN" -eq 1 ]]; then
    do_cmd rm -rf -- "$PHP_CONFIG_DIR"
  fi
  if [[ -d "$APP_CONFIG_DIR" || "$DRY_RUN" -eq 1 ]]; then
    do_cmd rm -rf -- "$APP_CONFIG_DIR"
  fi
  if [[ -d "$CONFIG_DIR" && "$PURGE" -eq 1 ]]; then
    do_cmd rm -rf -- "$CONFIG_DIR"
  elif [[ -d "$CONFIG_DIR" && "$DRY_RUN" -eq 0 ]]; then
    rmdir "$CONFIG_DIR" 2>/dev/null || true
  elif [[ "$DRY_RUN" -eq 1 ]]; then
    printf '  [dry-run] rmdir %s (jika kosong)\n' "$CONFIG_DIR"
  fi

  if ((PURGE)); then
    log "Mode purge: menghapus OS user web_* yang home-nya di ${HOSTING_ROOT_VALUE}..."
    remove_panel_users

    log "Menghapus data dan home hosting..."
    if [[ -e "$DATA_DIR_VALUE" || "$DRY_RUN" -eq 1 ]]; then
      do_cmd rm -rf -- "$DATA_DIR_VALUE"
    fi
    if [[ -e "$HOSTING_ROOT_VALUE" || "$DRY_RUN" -eq 1 ]]; then
      do_cmd rm -rf -- "$HOSTING_ROOT_VALUE"
    fi
    if [[ -d "$CONFIG_DIR" ]]; then
      do_cmd rm -rf -- "$CONFIG_DIR"
    fi
  fi

  if ((DRY_RUN)); then
    log "Dry-run selesai. Tidak ada perubahan pada sistem."
    exit 0
  fi

  if pgrep -f "/usr/local/bin/chunk-panel serve" >/dev/null 2>&1; then
    warn "Masih ada proses '/usr/local/bin/chunk-panel serve' yang berjalan di luar systemd. Hentikan manual bila perlu."
  fi

  printf '\n'
  if ((PURGE)); then
    log "Chunk Panel di-uninstall dengan --purge."
    printf '  Dihapus: service, unit, slice, service/config PHP-FPM, service/config app, cloudflared managed, binary, config, OS user web_*, data, dan home hosting.\n'
  else
    log "Chunk Panel di-uninstall."
    printf '  Dihapus   : service, unit, slice, service/config PHP-FPM, service/config app, cloudflared managed, binary, config.\n'
    printf '  Disimpan  : data %s\n' "$DATA_DIR_VALUE"
    printf '              home %s\n' "$HOSTING_ROOT_VALUE"
    printf '              OS user web_* (home dan file tetap ada)\n'
    printf '  Hapus semua: sudo bash uninstall.sh --purge --yes\n'
  fi
}

main "$@"

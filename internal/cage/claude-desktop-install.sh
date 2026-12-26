#!/usr/bin/env bash
set -euo pipefail
# The guest's own stage clock.
#
# The guest measures itself: it has its own clock, and the host cannot
# measure a script that runs inside the guest. Every stage is printed as one
# fixed line the host parses:
#
#   CAGE_STAGE <name> delta_ms=<n> total_ms=<n>
#
# delta_ms is the time the stage itself took, total_ms the time since the
# guest's zero point. The two domains (host and guest) are never added
# together: their epochs differ.
#
# The same lines are appended to a file, so the host can read the stages of a
# step whose output it did not stream. The file is truncated when the
# guest's zero point is set, so it always describes the most recent run of
# that step.
#
# The helpers never fail the script that uses them. A guest without a usable
# clock reports nothing instead of reporting a wrong number.
cage_stage_clock=''
cage_stage_now_ms() {
  case "${cage_stage_clock:-}" in
    realtime)
      local value="${EPOCHREALTIME:-}"
      [ -n "${value}" ] || return 1
      value="${value/,/.}"
      local whole="${value%%.*}" frac="${value#*.}"
      case "${whole}" in ''|*[!0-9]*) return 1 ;; esac
      case "${frac}" in *[!0-9]*) frac="${frac%%[!0-9]*}" ;; esac
      frac="${frac}000"
      frac="${frac:0:3}"
      printf '%s' "$(( 10#${whole} * 1000 + 10#${frac} ))"
      ;;
    uptime)
      local up rest
      read -r up rest < /proc/uptime || return 1
      local whole="${up%%.*}" frac="${up#*.}"
      case "${whole}" in ''|*[!0-9]*) return 1 ;; esac
      case "${frac}" in *[!0-9]*) frac="${frac%%[!0-9]*}" ;; esac
      frac="${frac}0"
      frac="${frac:0:3}"
      printf '%s' "$(( 10#${whole} * 1000 + 10#${frac} ))"
      ;;
    date)
      # The fallback: the wall clock, read with nanoseconds where the
      # platform's date supports it.
      local value
      value=$(date +%s%N 2>/dev/null) || return 1
      case "${value}" in
        *N*|''|*[!0-9]*) return 1 ;;
      esac
      printf '%s' "$(( 10#${value} / 1000000 ))"
      ;;
    *) return 1 ;;
  esac
}
cage_stage_begin() {
  cage_stage_file="${HOME:-/tmp}/.cache/guest-stage-${1:-run}.log"
  if [ -n "${EPOCHREALTIME:-}" ]; then
    cage_stage_clock='realtime'
  elif [ -r /proc/uptime ]; then
    cage_stage_clock='uptime'
  elif date +%s%N 2>/dev/null | grep -qv N; then
    cage_stage_clock='date'
  else
    # No usable clock: no stage is reported, and none is invented.
    cage_stage_clock=''
    return 0
  fi
  cage_stage_origin_ms=$(cage_stage_now_ms) || cage_stage_clock=''
  cage_stage_last_ms="${cage_stage_origin_ms}"
  mkdir -p "$(dirname "${cage_stage_file}")" 2>/dev/null || true
  : > "${cage_stage_file}" 2>/dev/null || cage_stage_file=''
  return 0
}
cage_stage() {
  [ -n "${cage_stage_clock:-}" ] || return 0
  local name="${1:-}" now delta total line
  case "${name}" in
    ''|*[!a-z0-9_]*) return 0 ;;
  esac
  now=$(cage_stage_now_ms) || return 0
  delta=$(( now - cage_stage_last_ms ))
  total=$(( now - cage_stage_origin_ms ))
  cage_stage_last_ms="${now}"
  line="CAGE_STAGE ${name} delta_ms=${delta} total_ms=${total}"
  printf '%s\n' "${line}"
  if [ -n "${cage_stage_file:-}" ]; then
    printf '%s\n' "${line}" >> "${cage_stage_file}" 2>/dev/null || true
  fi
  return 0
}
cage_stage_begin desktop_install
mkdir -p "$HOME/.config/workbench"
exec 9>"$HOME/.config/workbench/desktop-install.lock"
flock -n 9 || { echo 'Claude Desktop installation is already running.' >&2; exit 1; }
if systemctl is-active --quiet desktop-session.service || account_desktop_running; then
  echo '请先保存工作并关闭 Claude Desktop，再更新或修复安装。' >&2
  exit 1
fi
case "$(dpkg --print-architecture)" in arm64|amd64) ;; *) echo 'Unsupported desktop architecture.' >&2; exit 1;; esac
printf '正在准备安装依赖…\n'
cage_stage desktop_dependencies
cage_desktop_apt update
# Satisfy the vendor's kde-cli-tools | ... | libglib2.0-bin dependency before
# resolving Claude, so apt does not pull in a KDE/Qt desktop toolchain.
cage_desktop_apt install -y --no-install-recommends ca-certificates curl gnupg dbus-x11 xauth x11-utils x11-xserver-utils tigervnc-standalone-server tigervnc-tools openbox gnome-keyring gcr bubblewrap socat openssh-client libglib2.0-bin ibus ibus-gtk3 gir1.2-ibus-1.0 gir1.2-gtk-3.0 python3-gi python3-pil python3-xlib xsettingsd
temporary=$(mktemp -d)
trap 'rm -rf "$temporary"' EXIT
printf '正在验证 Anthropic 安装源…\n'
cage_stage desktop_source
cage_curl_download "$temporary/key.asc" --proto '=https' --proto-redir '=https' -fSL --connect-timeout 15 https://downloads.claude.ai/claude-desktop/key.asc -o "$temporary/key.asc"
fingerprint=$(gpg --batch --show-keys --with-colons "$temporary/key.asc" | awk -F: '$1 == "fpr" {print $10; exit}')
test "$fingerprint" = 31DDDE24DDFAB679F42D7BD2BAA929FF1A7ECACE || { echo 'Anthropic signing key did not match; installation stopped.' >&2; exit 1; }
sudo install -m 0644 "$temporary/key.asc" /usr/share/keyrings/claude-desktop-archive-keyring.asc
printf '%s\n' 'deb [arch=amd64,arm64 signed-by=/usr/share/keyrings/claude-desktop-archive-keyring.asc] https://downloads.claude.ai/claude-desktop/apt/stable stable main' | sudo tee /etc/apt/sources.list.d/claude-desktop.list >/dev/null
if declare -F cage_refresh_apt_sources >/dev/null; then cage_refresh_apt_sources claude-desktop.list; fi
cage_desktop_apt update
printf '正在下载并安装 Claude Desktop…\n'
cage_stage desktop_download
# Cowork's nested VM packages are intentionally optional; Chat and Code share
# the official, unmodified desktop binary. Apt verifies repository signatures.
cage_desktop_apt install -y --no-install-recommends claude-desktop
test "$(dpkg-query -W -f='${Status}' claude-desktop)" = 'install ok installed'
cage_stage desktop_installed
printf 'Claude Desktop 已安装。\n'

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
cage_stage_begin setup
cage_apt_get update
cage_stage apt_packages
cage_apt_get install -y --no-install-recommends locales tzdata iproute2 iptables tigervnc-standalone-server openbox xdg-utils x11-xserver-utils tigervnc-tools novnc websockify fonts-noto-cjk fonts-noto-color-emoji python3-xlib xsettingsd
cage_stage browser_account
if ! id cage-browser >/dev/null 2>&1; then
  sudo useradd --create-home --shell /bin/bash cage-browser
fi
python3 - <<'CAGE_BROWSER_ACCOUNT'
import os, pwd
account = pwd.getpwnam('cage-browser')
if account.pw_uid < 1000 or account.pw_uid == os.getuid() or account.pw_dir != '/home/cage-browser':
    raise SystemExit('The browser requires its own ordinary account and home directory.')
CAGE_BROWSER_ACCOUNT
cage_stage guest_services
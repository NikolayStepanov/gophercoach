#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=env.sh
. "$SCRIPT_DIR/env.sh"

usage() {
  cat <<'EOF'
Usage: bash scripts/dev-down.sh [--dir <path>] [--clean]

Stops processes started by scripts/dev-up.sh.
  --dir <path>  Stand directory (default: $GOPHERCOACH_DEV_DIR)
  --clean       Also remove the stand directory (only inside the system temp dir)
EOF
}

DEV_DIR="${GOPHERCOACH_DEV_DIR:-}"
CLEAN=0

while [ $# -gt 0 ]; do
  case "$1" in
    --dir)
      DEV_DIR="${2:-}"
      shift 2
      ;;
    --clean)
      CLEAN=1
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      echo "Unknown argument: $1" >&2
      usage >&2
      exit 2
      ;;
  esac
done

if [ -z "$DEV_DIR" ] || [ ! -d "$DEV_DIR" ]; then
  echo "No stand directory specified or directory does not exist: '$DEV_DIR'" >&2
  exit 1
fi
DEV_DIR="$(cd "$DEV_DIR" && pwd)"

stop_pid_file() {
  local pid_file="$1"
  [ -f "$pid_file" ] || return 0
  local pid
  pid="$(cat "$pid_file" 2>/dev/null || true)"
  rm -f "$pid_file"
  if [ -z "$pid" ] || ! kill -0 "$pid" 2>/dev/null; then
    return 0
  fi
  kill "$pid" 2>/dev/null || true
  for _ in $(seq 1 30); do
    kill -0 "$pid" 2>/dev/null || return 0
    sleep 0.1
  done
  kill -9 "$pid" 2>/dev/null || true
  if kill -0 "$pid" 2>/dev/null && command -v taskkill.exe >/dev/null 2>&1 && command -v ps >/dev/null 2>&1; then
    local win_pid
    win_pid="$(ps -W | awk -v p="$pid" '$1 == p {print $4; exit}')"
    if [ -n "$win_pid" ]; then
      taskkill.exe //PID "$win_pid" //T //F >/dev/null 2>&1 || true
    fi
  fi
}

stop_winpid_file() {
  local pid_file="$1"
  [ -f "$pid_file" ] || return 0
  local pid
  pid="$(cat "$pid_file" 2>/dev/null || true)"
  rm -f "$pid_file"
  [ -n "$pid" ] || return 0
  if command -v taskkill.exe >/dev/null 2>&1; then
    taskkill.exe //PID "$pid" //T //F >/dev/null 2>&1 || true
  else
    kill "$pid" 2>/dev/null || true
  fi
}

stop_pid_file "$DEV_DIR/server.pid"
stop_winpid_file "$DEV_DIR/bot-child.pid"
stop_pid_file "$DEV_DIR/bot-stdin.pid"
rm -f "$DEV_DIR/bot.stdin" "$DEV_DIR/bot-cmd.port"

if [ "$CLEAN" -eq 1 ]; then
  tmp_root="$(cd "${TMPDIR:-/tmp}" && pwd)"
  case "$DEV_DIR" in
    "$tmp_root"/gophercoach-dev.*)
      rm -rf "$DEV_DIR"
      echo "Removed stand directory $DEV_DIR"
      ;;
    *)
      echo "Refusing to remove non-temporary directory $DEV_DIR" >&2
      exit 1
      ;;
  esac
else
  echo "Stand stopped (data kept in $DEV_DIR)"
fi

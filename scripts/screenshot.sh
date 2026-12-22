#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=env.sh
. "$SCRIPT_DIR/env.sh"

usage() {
  cat <<'EOF'
Usage: bash scripts/screenshot.sh [--dir <path>] [--out <dir>] [--seed]

Captures authenticated screenshots of the student workspace and teacher panel
using headless Chrome (no external Python packages required).

Options:
  --dir <path>  Stand directory (default: $GOPHERCOACH_DEV_DIR, or a temporary stand)
  --out <dir>   Output directory for PNG files (default: <stand>/screenshots)
  --seed        Submit sample attempts first if the student has no attempts yet
  --keep        Keep a newly created temporary stand after capturing
EOF
}

DEV_DIR="${GOPHERCOACH_DEV_DIR:-}"
OUT_DIR=""
SEED=0
KEEP=0

while [ $# -gt 0 ]; do
  case "$1" in
    --dir)
      DEV_DIR="${2:-}"
      shift 2
      ;;
    --out)
      OUT_DIR="${2:-}"
      shift 2
      ;;
    --seed)
      SEED=1
      shift
      ;;
    --keep)
      KEEP=1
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

CHROME="$(find_chrome)" || { echo "Chrome/Chromium not found (set CHROME_BIN)" >&2; exit 1; }
PYTHON="$(find_python)" || { echo "python3 is required for screenshot.sh" >&2; exit 1; }

OWN_STAND=0
if [ -n "$DEV_DIR" ] && [ -f "$DEV_DIR/state.env" ] && [ -f "$DEV_DIR/server.pid" ] && kill -0 "$(cat "$DEV_DIR/server.pid")" 2>/dev/null; then
  DEV_DIR="$(cd "$DEV_DIR" && pwd)"
else
  OWN_STAND=1
  DEV_DIR="$(mktemp -d "${TMPDIR:-/tmp}/gophercoach-dev.XXXXXX")"
  SEED=1
  bash "$SCRIPT_DIR/dev-up.sh" --dir "$DEV_DIR" --port 0 --bot-port 0 >/dev/null
fi

cleanup() {
  if [ "$OWN_STAND" -eq 1 ] && [ "$KEEP" -eq 0 ]; then
    bash "$SCRIPT_DIR/dev-down.sh" --dir "$DEV_DIR" --clean >/dev/null 2>&1 || true
  fi
}
trap cleanup EXIT

# shellcheck disable=SC1091
. "$DEV_DIR/state.env"
OUT_DIR="${OUT_DIR:-$DEV_DIR/screenshots}"
mkdir -p "$OUT_DIR"
OUT_DIR="$(cd "$OUT_DIR" && pwd)"

if [ "$SEED" -eq 1 ]; then
  bash "$SCRIPT_DIR/smoke.sh" --dir "$DEV_DIR" >/dev/null
fi

SPEC="$(mktemp "${TMPDIR:-/tmp}/gophercoach-shots.XXXXXX.json")"
trap 'rm -f "$SPEC"; cleanup' EXIT

"$PYTHON" - "$SPEC" "$CHROME" "$SESSION_SECRET" "$SERVER_URL" "$STUDENT_CODE" "$OUT_DIR" <<'PY'
import json
import os
import sys

spec_path, chrome, secret, base_url, student_code, out_dir = sys.argv[1:7]
spec = {
    "chrome": chrome,
    "secret": secret,
    "shots": [
        {
            "name": "login",
            "url": f"{base_url}/login",
            "out": os.path.join(out_dir, "login.png"),
        },
        {
            "name": "help",
            "url": f"{base_url}/help",
            "out": os.path.join(out_dir, "help.png"),
        },
        {
            "name": "student-chat",
            "url": f"{base_url}/",
            "auth": {"role": "student", "code": student_code},
            "js": "localStorage.removeItem('gophercoach.layout.v1'); location.reload();",
            "after_js_ms": 900,
            "out": os.path.join(out_dir, "student-chat.png"),
        },
        {
            "name": "student-solution-chat",
            "url": f"{base_url}/",
            "auth": {"role": "student", "code": student_code},
            "js": "document.querySelector('.tab-btn[data-tab=\"solution\"]').click();",
            "out": os.path.join(out_dir, "student-solution-chat.png"),
        },
        {
            "name": "student-task-solution-chat",
            "url": f"{base_url}/",
            "auth": {"role": "student", "code": student_code},
            "js": "document.querySelector('.tab-btn[data-tab=\"task\"]').click();",
            "out": os.path.join(out_dir, "student-task-solution-chat.png"),
        },
        {
            "name": "teacher-list",
            "url": f"{base_url}/teacher",
            "auth": {"role": "teacher"},
            "out": os.path.join(out_dir, "teacher-list.png"),
        },
        {
            "name": "teacher-student",
            "url": f"{base_url}/teacher?student={student_code}",
            "auth": {"role": "teacher"},
            "out": os.path.join(out_dir, "teacher-student.png"),
        },
    ],
}
with open(spec_path, "w", encoding="utf-8") as fh:
    json.dump(spec, fh, ensure_ascii=False, indent=2)
PY

"$PYTHON" "$(to_native_path "$SCRIPT_DIR/cdp_screenshot.py")" "$(to_native_path "$SPEC")"

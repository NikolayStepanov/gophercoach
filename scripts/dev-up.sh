#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
# shellcheck source=env.sh
. "$SCRIPT_DIR/env.sh"

usage() {
  cat <<'EOF'
Usage: bash scripts/dev-up.sh [--dir <path>] [--port <port>] [--bot-port <port>] [--reuse]

Starts an isolated local GopherCoach stack (server + MAX dev-bot + mock LLM) with
temporary SQLite databases and results directory. Does not touch ./data, ./results or Docker.

Options:
  --dir <path>       Stand directory (default: a new temporary directory)
  --port <port>      HTTP port for the web server (default: 18080; 0 = free port)
  --bot-port <port>  Internal MAX-bot port (default: 18081; 0 = free port)
  --reuse            Reuse an already running stand in --dir if healthy
EOF
}

DEV_DIR=""
SERVER_PORT="${SERVER_PORT:-18080}"
BOT_PORT="${MAXBOT_PORT:-18081}"
REUSE=0

while [ $# -gt 0 ]; do
  case "$1" in
    --dir)
      DEV_DIR="${2:-}"
      shift 2
      ;;
    --port)
      SERVER_PORT="${2:-}"
      shift 2
      ;;
    --bot-port)
      BOT_PORT="${2:-}"
      shift 2
      ;;
    --reuse)
      REUSE=1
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

is_running() {
  local pid_file="$1"
  [ -f "$pid_file" ] || return 1
  local pid
  pid="$(cat "$pid_file")"
  [ -n "$pid" ] && kill -0 "$pid" 2>/dev/null
}

if [ -n "$DEV_DIR" ]; then
  mkdir -p "$DEV_DIR"
  DEV_DIR="$(cd "$DEV_DIR" && pwd)"
  if [ -f "$DEV_DIR/state.env" ] && is_running "$DEV_DIR/server.pid"; then
    if [ "$REUSE" -eq 1 ]; then
      # shellcheck disable=SC1091
      . "$DEV_DIR/state.env"
      echo "Stand is already running: $SERVER_URL (student: $STUDENT_CODE, dir: $DEV_DIR)"
      exit 0
    fi
    echo "Stand is already running in $DEV_DIR. Stop it first with: bash scripts/dev-down.sh --dir \"$DEV_DIR\"" >&2
    exit 1
  fi
else
  DEV_DIR="$(mktemp -d "${TMPDIR:-/tmp}/gophercoach-dev.XXXXXX")"
fi

if is_running "$DEV_DIR/maxbot.pid"; then
  echo "MAX-bot from a previous run is still alive in $DEV_DIR. Run dev-down.sh first." >&2
  exit 1
fi

PYTHON_BIN_RESOLVED="$(find_python)" || { echo "python3 is required for dev-up.sh" >&2; exit 1; }
DEV_DIR_NATIVE="$(to_native_path "$DEV_DIR")"
ROOT_DIR_NATIVE="$(to_native_path "$ROOT_DIR")"
SCRIPT_DIR_NATIVE="$(to_native_path "$SCRIPT_DIR")"

free_port() {
  "$PYTHON_BIN_RESOLVED" -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1]); s.close()'
}
if [ "$SERVER_PORT" = "0" ]; then
  SERVER_PORT="$(free_port)"
fi
if [ "$BOT_PORT" = "0" ]; then
  BOT_PORT="$(free_port)"
fi
SERVER_URL="http://127.0.0.1:$SERVER_PORT"
BOT_URL="http://127.0.0.1:$BOT_PORT"
SESSION_SECRET="${DEV_SESSION_SECRET:-dev-session-secret}"
TEACHER_TOKEN="${DEV_TEACHER_TOKEN:-dev-teacher-token}"
INTERNAL_API_TOKEN="${DEV_INTERNAL_TOKEN:-dev-internal-token}"
TEACHER_MAX_IDS="${DEV_TEACHER_MAX_IDS:-9999}"

echo "==> Building server and maxbot into $DEV_DIR/bin"
mkdir -p "$DEV_DIR/bin" "$DEV_DIR/data" "$DEV_DIR/results"
(cd "$ROOT_DIR" && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o "$DEV_DIR/bin/server" ./cmd/server)
(cd "$ROOT_DIR" && CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o "$DEV_DIR/bin/maxbot" ./cmd/maxbot)

cleanup_on_error() {
  echo "Failed to start stand. Recent logs:" >&2
  for log in "$DEV_DIR/server.log" "$DEV_DIR/maxbot.log"; do
    if [ -f "$log" ]; then
      tail -n 20 "$log" >&2 || true
    fi
  done
  bash "$SCRIPT_DIR/dev-down.sh" --dir "$DEV_DIR" >&2 || true
}
trap cleanup_on_error ERR

echo "==> Starting MAX dev-bot on $BOT_URL"
rm -f "$DEV_DIR/bot.stdin" "$DEV_DIR/maxbot.log" "$DEV_DIR/bot-cmd.port" "$DEV_DIR/bot-child.pid"
(
  cd "$ROOT_DIR"
  INTERNAL_API_TOKEN="$INTERNAL_API_TOKEN" \
  MAXBOT_MODE=dev \
  MAX_BOT_TOKEN="" \
  MAXBOT_DB_PATH="$DEV_DIR_NATIVE/data/maxbot.db" \
  MAXBOT_INTERNAL_ADDR="127.0.0.1:$BOT_PORT" \
  SERVER_INTERNAL_URL="$SERVER_URL" \
  TEACHER_MAX_IDS="$TEACHER_MAX_IDS" \
  "$PYTHON_BIN_RESOLVED" "$SCRIPT_DIR_NATIVE/dev_bot.py" \
    --port-file "$DEV_DIR_NATIVE/bot-cmd.port" \
    --child-pid-file "$DEV_DIR_NATIVE/bot-child.pid" \
    --log "$DEV_DIR_NATIVE/maxbot.log" \
    -- "$DEV_DIR_NATIVE/bin/maxbot" < /dev/null > /dev/null 2>&1 &
  echo $! > "$DEV_DIR/bot-stdin.pid"
)

for _ in $(seq 1 50); do
  [ -s "$DEV_DIR/bot-cmd.port" ] && break
  sleep 0.1
done
BOT_CMD_PORT="$(cat "$DEV_DIR/bot-cmd.port")"
printf '/start\n/user 1002 Пётр Второй\n/start\n/user 9999 Преподаватель\n' > "/dev/tcp/127.0.0.1/$BOT_CMD_PORT"

STUDENT_CODE=""
STUDENT2_CODE=""
for _ in $(seq 1 50); do
  mapfile -t codes < <(grep -oE 'SL-[A-Z0-9]{6}' "$DEV_DIR/maxbot.log" 2>/dev/null | awk '!seen[$0]++' || true)
  if [ "${#codes[@]}" -ge 2 ]; then
    STUDENT_CODE="${codes[0]}"
    STUDENT2_CODE="${codes[1]}"
    break
  fi
  sleep 0.1
done
if [ -z "$STUDENT_CODE" ] || [ -z "$STUDENT2_CODE" ]; then
  echo "MAX-bot did not issue student codes in time" >&2
  false
fi

echo "==> Starting web server on $SERVER_URL (students: $STUDENT_CODE, $STUDENT2_CODE)"
(
  cd "$ROOT_DIR"
  SESSION_SECRET="$SESSION_SECRET" \
  TEACHER_TOKEN="$TEACHER_TOKEN" \
  INTERNAL_API_TOKEN="$INTERNAL_API_TOKEN" \
  SERVER_ADDR="127.0.0.1:$SERVER_PORT" \
  DB_PATH="$DEV_DIR_NATIVE/data/gophercoach.db" \
  MAXBOT_DB_PATH="$DEV_DIR_NATIVE/data/maxbot.db" \
  RESULTS_DIR="$DEV_DIR_NATIVE/results" \
  MAXBOT_INTERNAL_URL="$BOT_URL" \
  MAXBOT_MODE=dev \
  RUNNER_MODE=local \
  LLM_PROVIDER=mock \
  STUDENT_LINT_PATH="$ROOT_DIR_NATIVE/configs/student_golangci.yml" \
  TEACHER_MAX_IDS="$TEACHER_MAX_IDS" \
  "$DEV_DIR/bin/server" < /dev/null > "$DEV_DIR/server.log" 2>&1 &
  echo $! > "$DEV_DIR/server.pid"
)

for _ in $(seq 1 100); do
  if curl -fsS "$SERVER_URL/healthz" >/dev/null 2>&1; then
    break
  fi
  sleep 0.1
done
curl -fsS "$SERVER_URL/healthz" >/dev/null
curl -fsS -H "X-Internal-Token: $INTERNAL_API_TOKEN" "$BOT_URL/internal/codes/$STUDENT_CODE" >/dev/null

trap - ERR

{
  printf "DEV_DIR='%s'\n" "$DEV_DIR"
  printf "SERVER_URL='%s'\n" "$SERVER_URL"
  printf "SERVER_PORT='%s'\n" "$SERVER_PORT"
  printf "BOT_URL='%s'\n" "$BOT_URL"
  printf "BOT_PORT='%s'\n" "$BOT_PORT"
  printf "BOT_CMD_PORT='%s'\n" "$BOT_CMD_PORT"
  printf "STUDENT_CODE='%s'\n" "$STUDENT_CODE"
  printf "STUDENT2_CODE='%s'\n" "$STUDENT2_CODE"
  printf "SESSION_SECRET='%s'\n" "$SESSION_SECRET"
  printf "TEACHER_TOKEN='%s'\n" "$TEACHER_TOKEN"
  printf "INTERNAL_API_TOKEN='%s'\n" "$INTERNAL_API_TOKEN"
  printf "TEACHER_MAX_IDS='%s'\n" "$TEACHER_MAX_IDS"
  printf "RESULTS_DIR='%s'\n" "$DEV_DIR/results"
  printf "DB_PATH='%s'\n" "$DEV_DIR/data/gophercoach.db"
  printf "MAXBOT_DB_PATH='%s'\n" "$DEV_DIR/data/maxbot.db"
} > "$DEV_DIR/state.env"

cat <<EOF
Stand is ready (isolated data in $DEV_DIR):
  Student login:   $SERVER_URL/login  ($STUDENT_CODE or $STUDENT2_CODE)
  Student page:    $SERVER_URL/
  Teacher panel:   $SERVER_URL/teacher  (token: $TEACHER_TOKEN)
  Bot teacher ID:  $TEACHER_MAX_IDS (dev command: /user $TEACHER_MAX_IDS Преподаватель)
  Reports dir:     $DEV_DIR/results
  Logs:            $DEV_DIR/server.log, $DEV_DIR/maxbot.log

Commands:
  bash scripts/smoke.sh --dir "$DEV_DIR"
  bash scripts/screenshot.sh --dir "$DEV_DIR"
  bash scripts/dev-down.sh --dir "$DEV_DIR" --clean
EOF

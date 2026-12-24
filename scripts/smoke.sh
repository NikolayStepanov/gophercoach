#!/usr/bin/env bash
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT_DIR="$(cd "$SCRIPT_DIR/.." && pwd)"
# shellcheck source=env.sh
. "$SCRIPT_DIR/env.sh"

usage() {
  cat <<'EOF'
Usage: bash scripts/smoke.sh [--dir <path>] [--keep]

Runs an end-to-end HTTP + report + bot smoke test.
If --dir points to a healthy stand started by dev-up.sh, tests it in place.
Otherwise starts a temporary stand, runs the checks, and cleans it up on exit.

Options:
  --dir <path>  Existing stand directory (default: $GOPHERCOACH_DEV_DIR)
  --keep        Keep a newly created temporary stand after the run
EOF
}

DEV_DIR="${GOPHERCOACH_DEV_DIR:-}"
KEEP=0

while [ $# -gt 0 ]; do
  case "$1" in
    --dir)
      DEV_DIR="${2:-}"
      shift 2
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

OWN_STAND=0
if [ -n "$DEV_DIR" ] && [ -f "$DEV_DIR/state.env" ] && [ -f "$DEV_DIR/server.pid" ] && kill -0 "$(cat "$DEV_DIR/server.pid")" 2>/dev/null; then
  DEV_DIR="$(cd "$DEV_DIR" && pwd)"
else
  OWN_STAND=1
  DEV_DIR="$(mktemp -d "${TMPDIR:-/tmp}/gophercoach-dev.XXXXXX")"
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
PYTHON="$(find_python)"
WORK="$(mktemp -d "${TMPDIR:-/tmp}/gophercoach-smoke.XXXXXX")"
trap 'rm -rf "$WORK"; cleanup' EXIT

STUDENT_JAR="$WORK/student.cookies"
STUDENT2_JAR="$WORK/student2.cookies"
TEACHER_JAR="$WORK/teacher.cookies"

step() {
  printf '  ok: %s\n' "$1"
}

json_check() {
  "$PYTHON" -c "$1" "$2"
}

# submit_and_wait <jar> <task_id> <json_payload> — печатает финальную попытку после поллинга /state.
submit_and_wait() {
  local jar="$1" task="$2" payload="$3"
  local resp attempt_id state attempt status
  resp="$(curl -fsS -b "$jar" -H 'Content-Type: application/json' -d "$payload" "$SERVER_URL/api/v1/tasks/$task/submit")"
  attempt_id="$("$PYTHON" -c 'import json,sys; print(json.loads(sys.argv[1])["attempt_id"])' "$resp")"
  for _ in $(seq 1 90); do
    state="$(curl -fsS -b "$jar" "$SERVER_URL/api/v1/tasks/$task/state")"
    attempt="$("$PYTHON" -c '
import json,sys
for a in json.loads(sys.argv[1]).get("attempts", []):
    if a["id"] == int(sys.argv[2]):
        print(json.dumps(a))
        break
' "$state" "$attempt_id")"
    if [ -n "$attempt" ]; then
      status="$("$PYTHON" -c 'import json,sys; print(json.loads(sys.argv[1])["status"])' "$attempt")"
      if [ "$status" != "checking" ]; then
        printf '%s' "$attempt"
        return 0
      fi
    fi
    sleep 1
  done
  echo "timeout waiting for attempt $attempt_id" >&2
  return 1
}

# has_agent_reply <jar> <task_id> <attempt_id> — проверяет, что агент ответил на попытку.
has_agent_reply() {
  local state
  state="$(curl -fsS -b "$1" "$SERVER_URL/api/v1/tasks/$2/state")"
  STATE="$state" ATTEMPT="$3" "$PYTHON" -c '
import json,os
d = json.loads(os.environ["STATE"])
assert any(m["role"] == "assistant" and m.get("attempt_id") == int(os.environ["ATTEMPT"]) for m in d["messages"]), "no assistant reply for attempt"
'
}

echo "==> Smoke testing $SERVER_URL (dir: $DEV_DIR)"

health="$(curl -fsS "$SERVER_URL/healthz")"
json_check 'import json,sys; assert json.loads(sys.argv[1])["status"] == "ok"' "$health"
step "GET /healthz"

code="$(curl -s -o /dev/null -w '%{http_code}' "$SERVER_URL/")"
[ "$code" = "303" ]
step "Unauthenticated / redirects to /login ($code)"

code="$(curl -s -o /dev/null -w '%{http_code}' "$SERVER_URL/api/v1/internal/students/$STUDENT_CODE/summary")"
[ "$code" = "401" ]
step "Internal summary rejects missing token ($code)"

code="$(curl -s -o /dev/null -w '%{http_code}' -c "$STUDENT_JAR" -d "student_code=$STUDENT_CODE" "$SERVER_URL/login")"
[ "$code" = "303" ]
code="$(curl -s -o /dev/null -w '%{http_code}' -c "$STUDENT2_JAR" -d "student_code=$STUDENT2_CODE" "$SERVER_URL/login")"
[ "$code" = "303" ]
step "Student logins ($STUDENT_CODE, $STUDENT2_CODE)"

curl -fsS -b "$STUDENT_JAR" "$SERVER_URL/" > "$WORK/workspace.html"
"$PYTHON" - "$WORK/workspace.html" <<'PY'
import sys
html = open(sys.argv[1], encoding="utf-8").read()
for tab in ('data-tab="task"', 'data-tab="history"', 'data-tab="solution"', 'data-tab="chat"'):
    assert tab in html, f"missing {tab}"
assert 'data-tab="theory"' not in html, "theory tab should be removed"
assert 'class="math-' in html or "katex" in html, "task LaTeX was not rendered"
for section in ('Лабораторные', 'Обучение', 'Контест'):
    assert section in html, f"missing section {section}"
PY
step "Lab page renders workspace tabs, KaTeX formulas and three sections"

state="$(curl -fsS -b "$STUDENT_JAR" "$SERVER_URL/api/v1/tasks/gradient_descent/state")"
json_check 'import json,sys; d=json.loads(sys.argv[1]); assert "attempts" in d and "messages" in d and "state" in d' "$state"
step "GET /api/v1/tasks/gradient_descent/state"

chat_resp="$(curl -fsS -b "$STUDENT_JAR" -H 'Content-Type: application/json' \
  -d '{"message":"Объясни формулу градиентного спуска и роль learning rate"}' \
  "$SERVER_URL/api/v1/tasks/gradient_descent/chat")"
json_check 'import json,sys; d=json.loads(sys.argv[1]); h=d.get("reply_html",""); assert "<p>" in h or "math-" in h or "katex" in h; assert "<script" not in h.lower()' "$chat_resp"
step "POST /chat returns safe rendered reply_html"

wrong_code="$("$PYTHON" -c 'import json,sys; print(json.dumps({"code": open(sys.argv[1], encoding="utf-8").read()}))' "$ROOT_DIR/testdata/gradient_descent/wrong_sign.go")"
sub_wrong="$(submit_and_wait "$STUDENT_JAR" gradient_descent "$wrong_code")"
json_check 'import json,sys; a=json.loads(sys.argv[1]); assert a["status"] == "failed", a; assert a["details"]["failed_test_sources"], a' "$sub_wrong"
has_agent_reply "$STUDENT_JAR" gradient_descent "$("$PYTHON" -c 'import json,sys; print(json.loads(sys.argv[1])["id"])' "$sub_wrong")"
step "Submit wrong_sign.go -> WA with failed test sources and agent feedback"

correct_code="$("$PYTHON" -c 'import json,sys; print(json.dumps({"code": open(sys.argv[1], encoding="utf-8").read()}))' "$ROOT_DIR/testdata/gradient_descent/correct.go")"
sub_ok="$(submit_and_wait "$STUDENT_JAR" gradient_descent "$correct_code")"
json_check 'import json,sys; a=json.loads(sys.argv[1]); assert a["status"] == "passed", a' "$sub_ok"
attempt_id="$("$PYTHON" -c 'import json,sys; print(json.loads(sys.argv[1])["id"])' "$sub_ok")"
has_agent_reply "$STUDENT_JAR" gradient_descent "$attempt_id"
state="$(curl -fsS -b "$STUDENT_JAR" "$SERVER_URL/api/v1/tasks/gradient_descent/state")"
json_check 'import json,sys; d=json.loads(sys.argv[1]); assert d["state"]["pending_comprehension"] is True, d["state"]' "$state"
step "Submit correct.go -> OK and first comprehension question pending"

answer_comprehension() {
  local message="$1" want_pending="$2" label="$3"
  local response
  response="$(curl -fsS -b "$STUDENT_JAR" -H 'Content-Type: application/json' \
    -d "$(printf '{"message":%s}' "$("$PYTHON" -c 'import json,sys; print(json.dumps(sys.argv[1]))' "$message")")" \
    "$SERVER_URL/api/v1/tasks/gradient_descent/chat")"
  python -c 'import json,sys; d=json.loads(sys.argv[1]); assert d["agent_role"] == "comprehension"; assert d["state"]["pending_comprehension"] == (sys.argv[2] == "true"), d' "$response" "$want_pending"
  step "$label"
}
answer_comprehension "Градиент вычитают, потому что он показывает направление роста ошибки." true "Comprehension answer 1 -> feedback and second question"
answer_comprehension "Не знаю." true "Comprehension answer 2 -> direct explanation and third question"
answer_comprehension "Усреднение по примерам делает шаг независимым от размера датасета." false "Comprehension answer 3 -> completed 3/3"

summary="$(curl -fsS -H "X-Internal-Token: $INTERNAL_API_TOKEN" "$SERVER_URL/api/v1/internal/students/$STUDENT_CODE/summary")"
json_check 'import json,sys; d=json.loads(sys.argv[1]); assert d["status"] == "passed" and d["attempts"] == 2, d' "$summary"
step "Internal summary reports passed after 2 attempts"

training_code="$("$PYTHON" -c 'import json,sys; print(json.dumps({"code": """package main

func Reverse(nums []int) []int {
	out := make([]int, len(nums))
	for i, v := range nums {
		out[len(nums)-1-i] = v
	}
	return out
}

func main() {}
"""}))')"
train_ok="$(submit_and_wait "$STUDENT_JAR" reverse_slice "$training_code")"
json_check 'import json,sys; a=json.loads(sys.argv[1]); assert a["status"] == "passed", a' "$train_ok"
step "Training task reverse_slice -> passed"

stdio_ok="$(submit_and_wait "$STUDENT_JAR" two_sum \
  "$("$PYTHON" -c 'import json,sys; print(json.dumps({"code": open(sys.argv[1], encoding="utf-8").read()}))' "$ROOT_DIR/testdata/tasks/two_sum/reference.go")")"
json_check 'import json,sys; a=json.loads(sys.argv[1]); assert a["status"] == "passed" and a["passed_tests"] == 3, a' "$stdio_ok"
step "Stdio task two_sum (correct) -> passed"

stdio_wrong="$(submit_and_wait "$STUDENT_JAR" two_sum \
  '{"code":"package main\n\nimport \"fmt\"\n\nfunc main() { fmt.Println(\"NO\") }\n"}')"
json_check 'import json,sys; a=json.loads(sys.argv[1]); assert a["status"] == "failed" and a["passed_tests"] < a["total_tests"], a; assert a["details"]["failed_cases"], a' "$stdio_wrong"
step "Stdio task two_sum (wrong) -> WA with failed cases"

code="$(curl -s -o /dev/null -w '%{http_code}' -d 'token=wrong-token' "$SERVER_URL/teacher/login")"
[ "$code" = "403" ]
code="$(curl -s -o /dev/null -w '%{http_code}' -c "$TEACHER_JAR" -d "token=$TEACHER_TOKEN" "$SERVER_URL/teacher/login")"
[ "$code" = "303" ]
step "Teacher login rejects bad token and accepts TEACHER_TOKEN"

curl -fsS -b "$TEACHER_JAR" "$SERVER_URL/teacher" > "$WORK/teacher.html"
"$PYTHON" - "$WORK/teacher.html" "$STUDENT_CODE" "$STUDENT2_CODE" <<'PY'
import sys
html = open(sys.argv[1], encoding="utf-8").read()
assert "teacher-layout" in html
assert sys.argv[2] in html and sys.argv[3] in html
PY
step "Teacher dashboard lists both students"

curl -fsS -b "$TEACHER_JAR" "$SERVER_URL/teacher?student=$STUDENT_CODE" > "$WORK/teacher_student.html"
"$PYTHON" - "$WORK/teacher_student.html" "$STUDENT_CODE" <<'PY'
import sys
html = open(sys.argv[1], encoding="utf-8").read()
assert sys.argv[2] in html
assert "Зачтено" in html
assert "WA · Неверный ответ" in html, "attempt verdict badge missing"
PY
step "Teacher student card shows attempts"

code="$(curl -s -o /dev/null -w '%{http_code}' -b "$TEACHER_JAR" \
  -d "student_code=$STUDENT_CODE" -d "task_id=gradient_descent" -d "grade=5" -d "comment=Smoke test" \
  "$SERVER_URL/teacher/grade")"
[ "$code" = "303" ]
report_file="$RESULTS_DIR/$STUDENT_CODE/gradient_descent/report.md"
[ -f "$report_file" ]
grep -q "Зачтено" "$report_file"
grep -q "Smoke test" "$report_file"
grep -qF "**Прогресс:** 3 из 3" "$report_file"
grep -qF "**Вопрос 3:**" "$report_file"
step "Grade saved and report.md generated with full comprehension history"

if [ -n "${BOT_CMD_PORT:-}" ] && [ -f "$DEV_DIR/maxbot.log" ]; then
  printf '/report %s\n' "$STUDENT_CODE" > "/dev/tcp/127.0.0.1/$BOT_CMD_PORT"
  found=0
  for _ in $(seq 1 30); do
    if grep -q "Оценка преподавателя: 5" "$DEV_DIR/maxbot.log"; then
      found=1
      break
    fi
    sleep 0.1
  done
  [ "$found" -eq 1 ]
  step "MAX bot /report returns summary with grade 5"
fi

echo "Smoke test passed."

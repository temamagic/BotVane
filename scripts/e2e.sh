#!/usr/bin/env bash
# Run only the synthetic fixture, on a fresh stand with an OS-assigned port.
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
pids=()
cleanup() {
  local exit_code=$?
  for pid in "${pids[@]:-}"; do
    if [[ -n "$pid" ]]; then kill "$pid" 2>/dev/null || true; fi
  done
  wait || true
  if [[ -n "${BOTVANE_EXPORT_DIR:-}" ]]; then
    mkdir -p "$BOTVANE_EXPORT_DIR"
    local artifact
    for artifact in plan.txt failure.txt comparison.json suite.json; do
      if [[ -f "$tmp/$artifact" ]]; then cp "$tmp/$artifact" "$BOTVANE_EXPORT_DIR/"; fi
    done
    if ((exit_code != 0)); then
      for artifact in tgfake.log bot.log gui.log failure.json unsent.json stale.json candidate.json; do
        if [[ -f "$tmp/$artifact" ]]; then cp "$tmp/$artifact" "$BOTVANE_EXPORT_DIR/"; fi
      done
    fi
  fi
  rm -rf "$tmp"
}
export BOTVANE_REPORTS_DIR="${BOTVANE_REPORTS_DIR-"$tmp/reports"}"
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
go build -o "$tmp/botvane" ./cmd/botvane
go build -o "$tmp/demo-bot" ./cmd/demo-bot

"${TGFAKE_BIN:-tgfake}" --addr 127.0.0.1:0 --poll-max 250ms >"$tmp/tgfake.log" 2>&1 &
stand_pid=$!
pids+=("$stand_pid")
for ((i=0; i<100; i++)); do
  TGFAKE_URL=$(sed -nE '1s/.* at (http:\/\/127\.0\.0\.1:[0-9]+)$/\1/p' "$tmp/tgfake.log")
  if [[ -n "$TGFAKE_URL" ]]; then break; fi
  if ! kill -0 "$stand_pid" 2>/dev/null; then break; fi
  sleep 0.1
done
if [[ -z "$TGFAKE_URL" ]]; then cat "$tmp/tgfake.log" >&2; exit 1; fi
export TGFAKE_URL
"$tmp/demo-bot" >"$tmp/bot.log" 2>&1 &
bot_pid=$!
pids+=("$bot_pid")
ready=false
for ((i=0; i<100; i++)); do
  if curl -fsS --max-time 2 "$TGFAKE_URL/sim/outbox/count?method=getUpdates" | jq -e '.count > 0' >/dev/null; then
    ready=true
    break
  fi
  if ! kill -0 "$bot_pid" 2>/dev/null; then cat "$tmp/bot.log" >&2; exit 1; fi
  sleep 0.1
done
if [[ "$ready" != true ]]; then
  echo 'demo-bot did not start polling tgfake' >&2
  cat "$tmp/bot.log" >&2
  exit 1
fi
"$tmp/botvane" validate scenarios/menu.yaml
"$tmp/botvane" run scenarios/menu.yaml
report=${BOTVANE_REPORT:-"$tmp/report.json"}
if ! "$tmp/botvane" run -format json scenarios/menu.yaml >"$report"; then cat "$report" >&2; exit 1; fi
jq -e '.status == "passed" and (.steps | length > 0)' "$report" >/dev/null

cat >"$tmp/mismatch.yaml" <<'YAML'
schema_version: 2
name: Intentional mismatch
steps:
  - {id: start, type: send_message, text: /start}
  - {id: typing, type: wait_call, method: sendChatAction}
  - id: reject
    type: assert
    assertion: {kind: params_match, expected: {action: upload_photo}, soft: true}
  - id: confirm_actual
    type: assert
    assertion: {kind: params_match, expected: {action: typing}}
YAML
code=0
"$tmp/botvane" run -format json "$tmp/mismatch.yaml" >"$tmp/failure.json" || code=$?
if [[ "$code" != 1 ]]; then cat "$tmp/failure.json" >&2; exit 1; fi
jq -e '.status == "failed" and any(.steps[]; .id == "reject" and .status == "failed" and (.error | length > 0)) and .steps[-1].status == "passed"' "$tmp/failure.json" >/dev/null

# The fixture deliberately ignores this text. The many older typing calls cannot satisfy the wait.
cat >"$tmp/stale.yaml" <<'YAML'
schema_version: 2
name: Ignore old typing
timeout_seconds: 1
steps:
  - {id: ignored, type: send_message, text: ignored}
  - {id: no_typing, type: wait_call, method: sendChatAction}
YAML
code=0
"$tmp/botvane" run -format json "$tmp/stale.yaml" >"$tmp/stale.json" || code=$?
if [[ "$code" != 1 ]]; then cat "$tmp/stale.json" >&2; exit 1; fi
jq -e '.status == "failed" and any(.steps[]; .id == "no_typing" and .status == "failed")' "$tmp/stale.json" >/dev/null
# A lost HTTP response remains an observed request, not an observed JSON null.
curl -fsS --max-time 5 -H 'Content-Type: application/json' --data \
  '{"method":"sendMessage","chat_id":4244,"disconnect":true,"times":1}' "$TGFAKE_URL/sim/fault" >/dev/null
cat >"$tmp/unsent.yaml" <<'YAML'
schema_version: 2
name: Unsent response
chat_id: 4244
steps:
  - {id: send, type: send_message, text: /echo delivery}
  - {id: observed, type: wait_call, method: sendMessage}
  - id: request
    type: assert
    assertion: {kind: params_match, expected: {chat_id: "4244"}}
  - id: delivery
    type: assert
    assertion: {kind: response_equals, expected: null}
YAML
code=0
"$tmp/botvane" run -format json "$tmp/unsent.yaml" >"$tmp/unsent.json" || code=$?
if [[ "$code" != 1 ]]; then cat "$tmp/unsent.json" >&2; exit 1; fi
jq -e '.steps[1].call.response_sent == false and .steps[2].status == "passed" and
       .steps[3].status == "failed" and .steps[3].observation_missing == true' "$tmp/unsent.json" >/dev/null

# Preserve reproducible baseline and candidate artifacts for a workflow comparison.
go build -tags headless -o "$tmp/headless" ./cmd/botvane
tool="$tmp/headless"
echo_case=scenarios/parameter-echo.yaml
"$tool" schema | jq -e '."$schema" | contains("2020-12")' >/dev/null
"$tool" validate -format json -var 'order=CI #42' "$echo_case" | jq -e '.status == "valid"' >/dev/null
"$tool" describe -var 'order=CI #42' "$echo_case" >"$tmp/plan.txt"
grep -Fq 'CI #42' "$tmp/plan.txt"
"$tool" run -format json -var 'order=CI #42' "$echo_case" >"$tmp/baseline.json"
baseline=$(jq -er '.artifact' "$tmp/baseline.json")
code=0
"$tool" run -format json -var 'order=CI #42' -var 'prefix=Ошибка: ' "$echo_case" >"$tmp/candidate.json" || code=$?
if [[ "$code" != 1 ]]; then cat "$tmp/candidate.json" >&2; exit 1; fi
candidate=$(jq -er '.artifact' "$tmp/candidate.json")
jq -e '.status == "failed" and any(.steps[]; .id == "check-label" and .expected == "Ошибка: CI #42" and .actual == "Эхо: CI #42")' "$candidate" >/dev/null
"$tool" report "$candidate" >"$tmp/failure.txt"
grep -Fq 'Эхо: CI #42' "$tmp/failure.txt"
code=0
"$tool" compare -format json "$baseline" "$candidate" >"$tmp/comparison.json" || code=$?
if [[ "$code" != 1 ]]; then cat "$tmp/comparison.json" >&2; exit 1; fi
jq -e '.regression == true' "$tmp/comparison.json" >/dev/null
if [[ "${BOTVANE_UI_SMOKE:-0}" == 1 ]]; then
  mkdir "$tmp/scenarios"
  cp scenarios/*.yaml "$tmp/scenarios/"
  "$tmp/botvane" gui -listen 127.0.0.1:0 -dir "$tmp/scenarios" -reports-dir "$tmp/ui-reports" >"$tmp/gui.log" 2>&1 &
  gui_pid=$!
  pids+=("$gui_pid")
  gui_url=
  for ((i=0; i<100; i++)); do
    gui_url=$(sed -nE '1s/^BotVane GUI  (http:\/\/127\.0\.0\.1:[0-9]+)$/\1/p' "$tmp/gui.log")
    if [[ -n "$gui_url" ]]; then break; fi
    if ! kill -0 "$gui_pid" 2>/dev/null; then break; fi
    sleep 0.1
  done
  if [[ -z "$gui_url" ]]; then cat "$tmp/gui.log" >&2; exit 1; fi
  if [[ -n "${BOTVANE_SCREENSHOTS:-}" ]]; then
    node scripts/ui/screenshots.cjs "$gui_url" "$BOTVANE_SCREENSHOTS"
  fi
  node scripts/ui/smoke.cjs "$gui_url"
fi
"$tool" suite -strict-api -format json -var 'order=CI #42' scenarios >"$tmp/suite.json"
jq -e '.status == "passed" and (.scenarios | length >= 5)' "$tmp/suite.json" >/dev/null
echo 'E2E passed (menu, repeat isolation, resolved inputs, archived reports, offline comparison and headless suite)'

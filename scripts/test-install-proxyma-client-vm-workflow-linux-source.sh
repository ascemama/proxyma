#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)"
TEST_ROOT="$(mktemp -d "${TMPDIR:-/tmp}/proxyma-client-vm-workflow-install-test.XXXXXX")"
trap 'rm -rf "$TEST_ROOT"' EXIT

fail() {
  echo "FAIL: $*" >&2
  exit 1
}

PROJECT_DIR="$TEST_ROOT/runtime-project"
BIN_DIR="$TEST_ROOT/bin"
STATE_DIR="$TEST_ROOT/state"
CONFIG_DIR="$TEST_ROOT/config"
mkdir -p "$PROJECT_DIR/harness/agent-configuration" "$CONFIG_DIR"

cat >"$PROJECT_DIR/harness/proxyma-client.json" <<EOF
{
  "schema_version": "2",
  "proxyma_base_url": "http://127.0.0.1:1",
  "agent_config": "$CONFIG_DIR/agent.json",
  "state_dir": "$TEST_ROOT/client-state",
  "http_timeout_seconds": 1,
  "lock_timeout_seconds": 1,
  "active_poll_interval_seconds": 1
}
EOF
cat >"$CONFIG_DIR/agent.json" <<'EOF'
{
  "agent_id": "6f617111-68f9-44c6-9aa5-cfee74d2aa10",
  "agent_jwt_signing_key": "test-signing-key"
}
EOF

REPORT="$ROOT/harness/workflows/vulnerability-management/tests/fixtures/nessus-detailed-sample.csv"
OUTPUT="$(
  PROXYMA_CLIENT_VM_WORKFLOW_STATE_DIR="$STATE_DIR" \
  PROXYMA_CLIENT_VM_WORKFLOW_DB="$STATE_DIR/workflow.sqlite" \
  PROXYMA_CLIENT_VM_WORKFLOW_INCOMING_DIR="$STATE_DIR/incoming" \
  PROXYMA_CLIENT_VM_WORKFLOW_REPORTS_DIR="$STATE_DIR/reports" \
  PROXYMA_CLIENT_VM_WORKFLOW_BACKUPS_DIR="$STATE_DIR/backups" \
  PROXYMA_CLIENT_VM_WORKFLOW_PROXYMA_CONFIG="$PROJECT_DIR/harness/proxyma-client.json" \
  PROXYMA_CLIENT_VM_WORKFLOW_PROFILE="$ROOT/harness/workflows/vulnerability-management/profiles/nessus-detailed.json" \
  PROXYMA_CLIENT_VM_WORKFLOW_BIN="$BIN_DIR/proxyma-client-vm-workflow" \
  PROXYMA_CLIENT_VM_WORKFLOW_SKILL_DIR="$TEST_ROOT/hermes/skills" \
  PROXYMA_VERSION=test-version \
  PROXYMA_COMMIT=test-commit \
  GOCACHE="$TEST_ROOT/go-cache" \
  GOPATH="$TEST_ROOT/go-path" \
  GOMODCACHE="${GOMODCACHE:-/tmp/proxyma-go-mod-cache}" \
  GOTOOLCHAIN=auto \
  GOSUMDB=sum.golang.org \
    bash "$ROOT/scripts/install-proxyma-client-vm-workflow-linux-source.sh" \
      --project-dir "$PROJECT_DIR" \
      --report "$REPORT"
)"

[[ -x "$BIN_DIR/proxyma-client" ]] || fail "proxyma-client was not installed"
[[ -x "$BIN_DIR/proxyma-client-vm-workflow" ]] || fail "workflow binary was not installed"
[[ -x "$TEST_ROOT/hermes/skills/proxyma-harness/SKILL.md" ]] && fail "skill file unexpectedly executable"
[[ -f "$TEST_ROOT/hermes/skills/proxyma-harness/SKILL.md" ]] || fail "generic Hermes skill was not installed"
[[ -f "$STATE_DIR/incoming/$(basename "$REPORT")" ]] || fail "report was not copied into incoming"
[[ -f "$STATE_DIR/workflow.sqlite" ]] || fail "workflow database was not created"
grep -F "$BIN_DIR/proxyma-client-vm-workflow" "$PROJECT_DIR/harness/workflows/vulnerability-management/prompt.md" >/dev/null || fail "prompt omitted custom workflow binary"
grep -F "$STATE_DIR/workflow.sqlite" "$PROJECT_DIR/harness/workflows/vulnerability-management/prompt.md" >/dev/null || fail "prompt omitted custom database"
grep -F "$PROJECT_DIR/harness/proxyma-client.json" "$PROJECT_DIR/harness/workflows/vulnerability-management/prompt.md" >/dev/null || fail "prompt omitted Proxyma config"
grep -F "PROXYMA_CLIENT_VM_WORKFLOW_DB=$(printf '%q' "$STATE_DIR/workflow.sqlite")" "$PROJECT_DIR/harness/workflows/vulnerability-management/cron" >/dev/null || fail "cron omitted custom database"
grep -F "PROXYMA_CLIENT_VM_WORKFLOW_REPORT=$(printf '%q' "$STATE_DIR/incoming/$(basename "$REPORT")")" "$PROJECT_DIR/harness/workflows/vulnerability-management/cron" >/dev/null || fail "cron omitted imported report path"
grep -F 'Installation and import completed' <<<"$OUTPUT" >/dev/null || fail "installer did not report completion"
grep -F 'run-hermes-worker.sh' <<<"$OUTPUT" >/dev/null || fail "installer omitted launcher command"
"$BIN_DIR/proxyma-client-vm-workflow" --db "$STATE_DIR/workflow.sqlite" status | grep -F '"counts":' >/dev/null || fail "imported workflow status was not readable"

before_backup_count="$(find "$STATE_DIR/backups" -maxdepth 1 -type f -name 'proxyma-client-vm-workflow-reset-*.sqlite' | wc -l)"
OUTPUT2="$(
  PROXYMA_CLIENT_VM_WORKFLOW_STATE_DIR="$STATE_DIR" \
  PROXYMA_CLIENT_VM_WORKFLOW_DB="$STATE_DIR/workflow.sqlite" \
  PROXYMA_CLIENT_VM_WORKFLOW_INCOMING_DIR="$STATE_DIR/incoming" \
  PROXYMA_CLIENT_VM_WORKFLOW_REPORTS_DIR="$STATE_DIR/reports" \
  PROXYMA_CLIENT_VM_WORKFLOW_BACKUPS_DIR="$STATE_DIR/backups" \
  PROXYMA_CLIENT_VM_WORKFLOW_PROXYMA_CONFIG="$PROJECT_DIR/harness/proxyma-client.json" \
  PROXYMA_CLIENT_VM_WORKFLOW_PROFILE="$ROOT/harness/workflows/vulnerability-management/profiles/nessus-detailed.json" \
  PROXYMA_CLIENT_VM_WORKFLOW_BIN="$BIN_DIR/proxyma-client-vm-workflow" \
  PROXYMA_CLIENT_VM_WORKFLOW_SKILL_DIR="$TEST_ROOT/hermes/skills" \
  PROXYMA_VERSION=test-version \
  PROXYMA_COMMIT=test-commit \
  GOCACHE="$TEST_ROOT/go-cache" \
  GOPATH="$TEST_ROOT/go-path" \
  GOMODCACHE="${GOMODCACHE:-/tmp/proxyma-go-mod-cache}" \
  GOTOOLCHAIN=auto \
  GOSUMDB=sum.golang.org \
    bash "$ROOT/scripts/install-proxyma-client-vm-workflow-linux-source.sh" \
      --project-dir "$PROJECT_DIR" \
      --report "$REPORT"
)"
after_backup_count="$(find "$STATE_DIR/backups" -maxdepth 1 -type f -name 'proxyma-client-vm-workflow-reset-*.sqlite' | wc -l)"
[[ "$after_backup_count" -gt "$before_backup_count" ]] || fail "existing workflow database was not quarantined"
grep -F 'Installation and import completed' <<<"$OUTPUT2" >/dev/null || fail "reinstall did not complete"

if bash "$ROOT/scripts/install-proxyma-client-vm-workflow-linux-source.sh" --project-dir "$ROOT" --report "$REPORT" >/dev/null 2>&1; then
  fail "installer accepted a runtime project overlapping the source checkout"
fi

echo "Linux source installer integration test passed."

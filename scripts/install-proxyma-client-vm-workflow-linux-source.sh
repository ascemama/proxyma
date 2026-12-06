#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd -P)"
PROJECT_DIR_VALUE="${PROJECT_DIR:-}"
REPORT_VALUE="${PROXYMA_CLIENT_VM_WORKFLOW_REPORT:-}"
BIN_PATH="${PROXYMA_CLIENT_VM_WORKFLOW_BIN:-${HOME:?HOME is required}/.local/bin/proxyma-client-vm-workflow}"
BIN_DIR_VALUE=""
HARNESS_TYPE="${PROXYMA_CLIENT_VM_WORKFLOW_HARNESS_TYPE:-generic}"
SKILL_DIR_VALUE="${PROXYMA_CLIENT_VM_WORKFLOW_SKILL_DIR:-${HOME:?HOME is required}/.hermes/skills}"

usage() {
  cat <<'EOF'
Usage: bash scripts/install-proxyma-client-vm-workflow-linux-source.sh \
  --project-dir DIR --report NESSUS.csv [options]

Build and install proxyma-client, proxyma-client-vm-workflow, and the harness
from this source checkout, then initialize a fresh vulnerability-management
database and import the supplied report.

Required arguments (the matching environment variables are also accepted):
  --project-dir DIR       Runtime project directory for the installed harness.
  --report PATH           Nessus CSV/XLSX report to copy and import.

Optional arguments:
  --bin-dir DIR           Install both binaries in DIR.
  --harness-type TYPE     generic (default), codex, or claude.
  --skill-dir DIR         Generic skill parent (default: $HOME/.hermes/skills).
  -h, --help              Show this help text.

The script is Linux-only and builds from the current source checkout. Existing
workflow databases are quarantined under PROXYMA_CLIENT_VM_WORKFLOW_BACKUPS_DIR.
It does not start Hermes.
EOF
}

fail() {
  printf 'proxyma-client-vm-workflow source installer: %s\n' "$*" >&2
  exit 2
}

absolute_existing_directory() {
  local value="$1"
  [[ -n "$value" ]] || fail "directory path is required"
  [[ -d "$value" && ! -L "$value" ]] || fail "directory must exist and not be a symbolic link: $value"
  cd "$value" && pwd -P
}

absolute_regular_file() {
  local value="$1"
  [[ -n "$value" ]] || fail "file path is required"
  [[ -f "$value" && ! -L "$value" && -r "$value" ]] || fail "file must be a readable regular file and not a symbolic link: $value"
  local directory name
  directory="$(cd "$(dirname "$value")" && pwd -P)"
  name="$(basename "$value")"
  printf '%s/%s\n' "$directory" "$name"
}

ensure_directory() {
  local value="$1"
  if [[ -e "$value" && ! -d "$value" || -L "$value" ]]; then
    fail "directory must not be a file or symbolic link: $value"
  fi
  mkdir -p "$value" || fail "directory is not writable or could not be created: $value"
  [[ -d "$value" && ! -L "$value" && -w "$value" ]] || fail "directory is not writable or is a symbolic link: $value"
}

path_is_inside() {
  local candidate="$1"
  local parent="$2"
  [[ "$candidate" == "$parent" || "$candidate" == "$parent/"* ]]
}

shell_quote() {
  printf '%q' "$1"
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --project-dir)
      [[ $# -ge 2 && -n "$2" ]] || fail "--project-dir requires a value"
      PROJECT_DIR_VALUE="$2"
      shift 2
      ;;
    --project-dir=*) PROJECT_DIR_VALUE="${1#*=}"; shift ;;
    --report)
      [[ $# -ge 2 && -n "$2" ]] || fail "--report requires a path"
      REPORT_VALUE="$2"
      shift 2
      ;;
    --report=*) REPORT_VALUE="${1#*=}"; shift ;;
    --bin-dir)
      [[ $# -ge 2 && -n "$2" ]] || fail "--bin-dir requires a path"
      BIN_DIR_VALUE="$2"
      shift 2
      ;;
    --bin-dir=*) BIN_DIR_VALUE="${1#*=}"; shift ;;
    --harness-type)
      [[ $# -ge 2 && -n "$2" ]] || fail "--harness-type requires generic, codex, or claude"
      HARNESS_TYPE="$2"
      shift 2
      ;;
    --harness-type=*) HARNESS_TYPE="${1#*=}"; shift ;;
    --skill-dir)
      [[ $# -ge 2 && -n "$2" ]] || fail "--skill-dir requires a path"
      SKILL_DIR_VALUE="$2"
      shift 2
      ;;
    --skill-dir=*) SKILL_DIR_VALUE="${1#*=}"; shift ;;
    -h|--help) usage; exit 0 ;;
    *) fail "unknown argument: $1" ;;
  esac
done

[[ "$(uname -s)" == "Linux" ]] || fail "this source installer supports Linux only"
command -v go >/dev/null 2>&1 || fail "go is required"
command -v git >/dev/null 2>&1 || fail "git is required"
command -v tar >/dev/null 2>&1 || fail "tar is required"
command -v mktemp >/dev/null 2>&1 || fail "mktemp is required"

case "$HARNESS_TYPE" in
  generic|codex|claude) ;;
  *) fail "invalid harness type: $HARNESS_TYPE (use generic, codex, or claude)" ;;
esac
if [[ "$HARNESS_TYPE" == "generic" && -z "$SKILL_DIR_VALUE" ]]; then
  fail "--skill-dir or PROXYMA_CLIENT_VM_WORKFLOW_SKILL_DIR is required for generic harnesses"
fi

ROOT="$(absolute_existing_directory "$ROOT")"
PROJECT_DIR_VALUE="$(absolute_existing_directory "$PROJECT_DIR_VALUE")"
REPORT_VALUE="$(absolute_regular_file "$REPORT_VALUE")"

if path_is_inside "$PROJECT_DIR_VALUE" "$ROOT" || path_is_inside "$ROOT" "$PROJECT_DIR_VALUE"; then
  fail "runtime project directory must not overlap the source checkout: $PROJECT_DIR_VALUE"
fi

if [[ -z "$BIN_DIR_VALUE" ]]; then
  [[ "$BIN_PATH" == */proxyma-client-vm-workflow ]] || fail "PROXYMA_CLIENT_VM_WORKFLOW_BIN must end in /proxyma-client-vm-workflow"
  BIN_DIR_VALUE="${BIN_PATH%/*}"
else
  [[ ! -L "$BIN_DIR_VALUE" ]] || fail "binary directory must not be a symbolic link: $BIN_DIR_VALUE"
fi
ensure_directory "$BIN_DIR_VALUE"
BIN_DIR_VALUE="$(cd "$BIN_DIR_VALUE" && pwd -P)"
BIN_PATH="$BIN_DIR_VALUE/proxyma-client-vm-workflow"

if [[ "$HARNESS_TYPE" == "generic" ]]; then
  ensure_directory "$SKILL_DIR_VALUE"
  SKILL_DIR_VALUE="$(cd "$SKILL_DIR_VALUE" && pwd -P)"
fi

: "${PROXYMA_CLIENT_VM_WORKFLOW_STATE_DIR:=/var/lib/proxyma-client-vulnerability-management}"
: "${PROXYMA_CLIENT_VM_WORKFLOW_DB:=$PROXYMA_CLIENT_VM_WORKFLOW_STATE_DIR/workflow.sqlite}"
: "${PROXYMA_CLIENT_VM_WORKFLOW_INCOMING_DIR:=$PROXYMA_CLIENT_VM_WORKFLOW_STATE_DIR/incoming}"
: "${PROXYMA_CLIENT_VM_WORKFLOW_REPORTS_DIR:=$PROXYMA_CLIENT_VM_WORKFLOW_STATE_DIR/reports}"
: "${PROXYMA_CLIENT_VM_WORKFLOW_BACKUPS_DIR:=$PROXYMA_CLIENT_VM_WORKFLOW_STATE_DIR/backups}"
: "${PROXYMA_CLIENT_VM_WORKFLOW_PROXYMA_CONFIG:=$PROJECT_DIR_VALUE/harness/proxyma-client.json}"
: "${PROXYMA_CLIENT_VM_WORKFLOW_PROFILE:=$PROJECT_DIR_VALUE/harness/workflows/vulnerability-management/profiles/nessus-detailed.json}"
: "${PROXYMA_CLIENT_VM_WORKFLOW_PROMPT:=$PROJECT_DIR_VALUE/harness/workflows/vulnerability-management/prompt.md}"
: "${PROXYMA_CLIENT_VM_WORKFLOW_LAUNCHER:=$PROJECT_DIR_VALUE/harness/workflows/vulnerability-management/run-hermes-worker.sh}"

for directory in \
  "$PROXYMA_CLIENT_VM_WORKFLOW_STATE_DIR" \
  "$PROXYMA_CLIENT_VM_WORKFLOW_INCOMING_DIR" \
  "$PROXYMA_CLIENT_VM_WORKFLOW_REPORTS_DIR" \
  "$PROXYMA_CLIENT_VM_WORKFLOW_BACKUPS_DIR"; do
  ensure_directory "$directory"
done
for path in "$PROXYMA_CLIENT_VM_WORKFLOW_DB" "$PROXYMA_CLIENT_VM_WORKFLOW_DB-wal" "$PROXYMA_CLIENT_VM_WORKFLOW_DB-shm"; do
  [[ ! -L "$path" ]] || fail "refusing symbolic-link database path: $path"
done
if [[ ! -e "$PROXYMA_CLIENT_VM_WORKFLOW_DB" && ( -e "$PROXYMA_CLIENT_VM_WORKFLOW_DB-wal" || -e "$PROXYMA_CLIENT_VM_WORKFLOW_DB-shm" ) ]]; then
  fail "workflow database has orphaned SQLite sidecars; recover or remove them explicitly: $PROXYMA_CLIENT_VM_WORKFLOW_DB"
fi

BUILD_DIR="$(mktemp -d "${TMPDIR:-/tmp}/proxyma-client-vm-workflow-build.XXXXXX")"
trap 'rm -rf "$BUILD_DIR"' EXIT

TARGET_ARCH="${GOARCH:-$(go env GOARCH)}"
echo "Building Linux proxyma-client artifacts for $TARGET_ARCH from $ROOT..."
GOOS=linux GOARCH="$TARGET_ARCH" OUT_DIR="$BUILD_DIR" bash "$ROOT/scripts/build-client-release.sh"
GOOS=linux GOARCH="$TARGET_ARCH" OUT_DIR="$BUILD_DIR" bash "$ROOT/scripts/build-proxyma-client-vm-workflow-release.sh"
OUT_DIR="$BUILD_DIR" bash "$ROOT/scripts/package-client-harness.sh"

echo "Installing local binaries and harness into $PROJECT_DIR_VALUE..."
installer_args=(
  --binary "$BUILD_DIR/proxyma-client-linux-$TARGET_ARCH"
  --harness "$BUILD_DIR/proxyma-client-harness.tar.gz"
  --proxyma-client-vm-workflow "$BUILD_DIR/proxyma-client-vm-workflow-linux-$TARGET_ARCH"
  --with-proxyma-client-vm-workflow
  --harness-type "$HARNESS_TYPE"
  --project-dir "$PROJECT_DIR_VALUE"
  --bin-dir "$BIN_DIR_VALUE"
)
if [[ "$HARNESS_TYPE" == "generic" ]]; then
  installer_args+=(--skill-dir "$SKILL_DIR_VALUE")
fi
bash "$ROOT/scripts/install-proxyma-client.sh" "${installer_args[@]}"

[[ -x "$BIN_PATH" ]] || fail "installed workflow binary is not executable: $BIN_PATH"
PROXYMA_CLIENT_BIN="$BIN_DIR_VALUE/proxyma-client"
[[ -x "$PROXYMA_CLIENT_BIN" ]] || fail "installed client binary is not executable: $PROXYMA_CLIENT_BIN"

if [[ ! -f "$PROXYMA_CLIENT_VM_WORKFLOW_PROXYMA_CONFIG" || -L "$PROXYMA_CLIENT_VM_WORKFLOW_PROXYMA_CONFIG" ]]; then
  fail "Proxyma configuration is missing or unsafe: $PROXYMA_CLIENT_VM_WORKFLOW_PROXYMA_CONFIG"
fi
[[ -f "$PROXYMA_CLIENT_VM_WORKFLOW_PROFILE" && ! -L "$PROXYMA_CLIENT_VM_WORKFLOW_PROFILE" ]] || fail "workflow profile is missing or unsafe: $PROXYMA_CLIENT_VM_WORKFLOW_PROFILE"

PROJECT_DIR="$PROJECT_DIR_VALUE" \
PROXYMA_CLIENT_VM_WORKFLOW_BIN="$BIN_PATH" \
PROXYMA_CLIENT_VM_WORKFLOW_DB="$PROXYMA_CLIENT_VM_WORKFLOW_DB" \
PROXYMA_CLIENT_VM_WORKFLOW_PROXYMA_CONFIG="$PROXYMA_CLIENT_VM_WORKFLOW_PROXYMA_CONFIG" \
PROXYMA_CLIENT_VM_WORKFLOW_PROMPT="$PROXYMA_CLIENT_VM_WORKFLOW_PROMPT" \
  bash "$PROJECT_DIR_VALUE/harness/workflows/vulnerability-management/configure-hermes-worker-prompt.sh"
[[ -x "$PROXYMA_CLIENT_VM_WORKFLOW_LAUNCHER" ]] || fail "Hermes launcher is missing or not executable: $PROXYMA_CLIENT_VM_WORKFLOW_LAUNCHER"

render_cron() {
  local template="$1"
  local destination="$2"
  local content value temporary
  content="$(<"$template")"
  for placeholder_value in \
    "__PROJECT_DIR__=$PROJECT_DIR_VALUE" \
    "__PROXYMA_CLIENT_VM_WORKFLOW_BIN__=$BIN_PATH" \
    "__PROXYMA_CLIENT_VM_WORKFLOW_DB__=$PROXYMA_CLIENT_VM_WORKFLOW_DB" \
    "__PROXYMA_CLIENT_VM_WORKFLOW_PROXYMA_CONFIG__=$PROXYMA_CLIENT_VM_WORKFLOW_PROXYMA_CONFIG" \
    "__PROXYMA_CLIENT_VM_WORKFLOW_PROMPT__=$PROXYMA_CLIENT_VM_WORKFLOW_PROMPT" \
    "__PROXYMA_CLIENT_VM_WORKFLOW_LAUNCHER__=$PROXYMA_CLIENT_VM_WORKFLOW_LAUNCHER" \
    "__PROXYMA_CLIENT_VM_WORKFLOW_PROFILE__=$PROXYMA_CLIENT_VM_WORKFLOW_PROFILE" \
    "__PROXYMA_CLIENT_VM_WORKFLOW_REPORT__=$PROXYMA_CLIENT_VM_WORKFLOW_REPORT"; do
    placeholder="${placeholder_value%%=*}"
    value="${placeholder_value#*=}"
    value="$(shell_quote "$value")"
    content="${content//"$placeholder"/$value}"
  done
  [[ "$content" != *__*__* ]] || fail "workflow cron template contains an unresolved placeholder"
  temporary="${destination}.source-install.$$"
  [[ ! -e "$temporary" ]] || fail "conflicting temporary cron path: $temporary"
  printf '%s\n' "$content" >"$temporary"
  chmod 0640 "$temporary"
  mv -f -- "$temporary" "$destination"
}

if [[ -e "$PROXYMA_CLIENT_VM_WORKFLOW_DB" ]]; then
  [[ -f "$PROXYMA_CLIENT_VM_WORKFLOW_DB" && ! -L "$PROXYMA_CLIENT_VM_WORKFLOW_DB" ]] || fail "workflow database must be a regular file and not a symbolic link: $PROXYMA_CLIENT_VM_WORKFLOW_DB"
  echo "Quarantining the existing workflow database..."
  reset_output=""
  if ! reset_output="$("$BIN_PATH" --db "$PROXYMA_CLIENT_VM_WORKFLOW_DB" reset --confirm-reset --backup-dir "$PROXYMA_CLIENT_VM_WORKFLOW_BACKUPS_DIR" 2>&1)"; then
    if grep -F 'schema 1 is not supported' <<<"$reset_output" >/dev/null; then
      quarantine="${PROXYMA_CLIENT_VM_WORKFLOW_BACKUPS_DIR}/proxyma-client-vm-workflow-legacy-reset-$(date -u +%Y%m%dT%H%M%SZ).sqlite"
      [[ ! -e "$quarantine" ]] || fail "legacy database quarantine destination already exists: $quarantine"
      for suffix in "" "-wal" "-shm"; do
        source_path="$PROXYMA_CLIENT_VM_WORKFLOW_DB$suffix"
        destination_path="$quarantine$suffix"
        if [[ -e "$source_path" ]]; then
          [[ -f "$source_path" && ! -L "$source_path" ]] || fail "legacy database sidecar must be a regular file and not a symbolic link: $source_path"
          [[ ! -e "$destination_path" ]] || fail "legacy database quarantine destination already exists: $destination_path"
        fi
      done
      for suffix in "" "-wal" "-shm"; do
        source_path="$PROXYMA_CLIENT_VM_WORKFLOW_DB$suffix"
        [[ ! -e "$source_path" ]] || mv -- "$source_path" "$quarantine$suffix"
      done
      printf 'Quarantined legacy schema-1 database at %s\n' "$quarantine"
    else
      printf '%s\n' "$reset_output" >&2
      fail "workflow database reset failed"
    fi
  fi
fi

report_name="$(basename "$REPORT_VALUE")"
[[ "$report_name" != "." && "$report_name" != ".." && -n "$report_name" ]] || fail "report has an invalid filename"
REPORT_COPY="$PROXYMA_CLIENT_VM_WORKFLOW_INCOMING_DIR/$report_name"
if [[ -L "$REPORT_COPY" ]]; then
  fail "refusing symbolic-link report destination: $REPORT_COPY"
fi
if [[ ! -e "$REPORT_COPY" || ! "$REPORT_VALUE" -ef "$REPORT_COPY" ]]; then
  cp -- "$REPORT_VALUE" "$REPORT_COPY"
fi
PROXYMA_CLIENT_VM_WORKFLOW_REPORT="$REPORT_COPY"

render_cron \
  "$PROJECT_DIR_VALUE/harness/workflows/vulnerability-management/cron.example" \
  "$PROJECT_DIR_VALUE/harness/workflows/vulnerability-management/cron"

echo "Importing $REPORT_COPY..."
"$BIN_PATH" --db "$PROXYMA_CLIENT_VM_WORKFLOW_DB" \
  import --profile "$PROXYMA_CLIENT_VM_WORKFLOW_PROFILE" --input "$REPORT_COPY"

echo "Reconciling Proxyma access..."
"$BIN_PATH" --db "$PROXYMA_CLIENT_VM_WORKFLOW_DB" \
  --proxyma-config "$PROXYMA_CLIENT_VM_WORKFLOW_PROXYMA_CONFIG" reconcile-access

echo "Running workflow diagnostics..."
"$BIN_PATH" --db "$PROXYMA_CLIENT_VM_WORKFLOW_DB" \
  --proxyma-config "$PROXYMA_CLIENT_VM_WORKFLOW_PROXYMA_CONFIG" doctor --check-proxyma
"$BIN_PATH" --db "$PROXYMA_CLIENT_VM_WORKFLOW_DB" status
set +e
"$BIN_PATH" --db "$PROXYMA_CLIENT_VM_WORKFLOW_DB" \
  --proxyma-config "$PROXYMA_CLIENT_VM_WORKFLOW_PROXYMA_CONFIG" pulse --action-required
pulse_status=$?
set -e
[[ "$pulse_status" -eq 0 || "$pulse_status" -eq 1 ]] || fail "initial pulse failed with exit status $pulse_status"

printf '\nInstallation and import completed. Hermes was not started.\n'
printf 'Launch the worker with:\n  PROJECT_DIR=%s PROXYMA_CLIENT_VM_WORKFLOW_BIN=%s PROXYMA_CLIENT_VM_WORKFLOW_DB=%s PROXYMA_CLIENT_VM_WORKFLOW_PROXYMA_CONFIG=%s PROXYMA_CLIENT_VM_WORKFLOW_PROMPT=%s %s\n' \
  "$(shell_quote "$PROJECT_DIR_VALUE")" \
  "$(shell_quote "$BIN_PATH")" \
  "$(shell_quote "$PROXYMA_CLIENT_VM_WORKFLOW_DB")" \
  "$(shell_quote "$PROXYMA_CLIENT_VM_WORKFLOW_PROXYMA_CONFIG")" \
  "$(shell_quote "$PROXYMA_CLIENT_VM_WORKFLOW_PROMPT")" \
  "$(shell_quote "$PROXYMA_CLIENT_VM_WORKFLOW_LAUNCHER")"
printf 'Imported report: %s\nWorkflow database: %s\nDatabase backups: %s\n' \
  "$REPORT_COPY" "$PROXYMA_CLIENT_VM_WORKFLOW_DB" "$PROXYMA_CLIENT_VM_WORKFLOW_BACKUPS_DIR"

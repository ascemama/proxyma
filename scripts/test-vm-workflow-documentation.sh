#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
release_doc="$ROOT/docs/proxyma-client-installation-release.md"
source_doc="$ROOT/docs/proxyma-client-installation-source.md"
testing_doc="$ROOT/docs/release-testing.md"
workflow="$ROOT/.github/workflows/publish_proxyma-server_and_client-release.yml"
workflow_doc="$ROOT/docs/vulnerability-management-workflow.md"
state_doc="$ROOT/docs/vulnerability-management-state-machine.md"
cron_example="$ROOT/harness/workflows/vulnerability-management/cron.example"
worker_launcher="$ROOT/harness/workflows/vulnerability-management/run-hermes-worker.sh"
prompt_configurator="$ROOT/harness/workflows/vulnerability-management/configure-hermes-worker-prompt.sh"
source_installer="$ROOT/scripts/install-proxyma-client-vm-workflow-linux-source.sh"
source_installer_test="$ROOT/scripts/test-install-proxyma-client-vm-workflow-linux-source.sh"

fail() {
  echo "FAIL: $*" >&2
  exit 1
}

assets=(
  proxyma-client-vm-workflow-linux-amd64
  proxyma-client-vm-workflow-linux-arm64
  proxyma-client-vm-workflow-darwin-amd64
  proxyma-client-vm-workflow-darwin-arm64
  proxyma-client-vm-workflow-windows-amd64.exe
  proxyma-client-vm-workflow-windows-arm64.exe
)

for file in "$release_doc" "$source_doc" "$testing_doc" "$workflow" "$workflow_doc" "$state_doc" "$cron_example" "$worker_launcher" "$prompt_configurator" "$source_installer" "$source_installer_test"; do
  [[ -f "$file" ]] || fail "missing documentation or release workflow: $file"
done

grep -F 'install-proxyma-client-vm-workflow-linux-source.sh' "$source_doc" >/dev/null || fail "source guide omits the Linux source installer"
grep -F -- '--project-dir' "$source_doc" >/dev/null || fail "source guide omits Linux source installer project argument"
grep -F -- '--report' "$source_doc" >/dev/null || fail "source guide omits Linux source installer report argument"
grep -F 'install-proxyma-client-vm-workflow-linux-source.sh' "$workflow_doc" >/dev/null || fail "workflow guide omits the Linux source installer"
grep -F 'runtime project directory must not overlap' "$source_installer" >/dev/null || fail "Linux source installer omits overlap protection"
grep -F 'reset --confirm-reset --backup-dir' "$source_installer" >/dev/null || fail "Linux source installer omits database quarantine"
grep -F 'pulse --action-required' "$source_installer" >/dev/null || fail "Linux source installer omits initial pulse"
grep -F 'Linux source installer integration test passed' "$source_installer_test" >/dev/null || fail "Linux source installer test is incomplete"

for asset in "${assets[@]}"; do
  grep -F "$asset" "$release_doc" >/dev/null || fail "release guide omits $asset"
  grep -F "$asset" "$workflow" >/dev/null || fail "release workflow omits $asset"
done

grep -F 'scripts/build-proxyma-client-vm-workflow-release.sh' "$source_doc" >/dev/null || fail "source guide omits POSIX build command"
grep -F 'scripts\build-proxyma-client-vm-workflow-release.ps1' "$source_doc" >/dev/null || fail "source guide omits PowerShell build command"
grep -F 'vulnerability-management/README.md' "$release_doc" >/dev/null || fail "release guide omits workflow README link"
grep -F 'vulnerability-management/prompt.md' "$release_doc" >/dev/null || fail "release guide omits workflow prompt link"
grep -F 'vulnerability-management/cron.example' "$release_doc" >/dev/null || fail "release guide omits cron example link"
grep -F 'vulnerability-management-workflow.md' "$release_doc" >/dev/null || fail "release guide omits workflow documentation link"
grep -F 'vulnerability-management/README.md' "$source_doc" >/dev/null || fail "source guide omits workflow README link"
grep -F 'vulnerability-management-workflow.md' "$source_doc" >/dev/null || fail "source guide omits workflow documentation link"
grep -F 'vulnerability-management-state-machine.md' "$workflow_doc" >/dev/null || fail "workflow guide omits state-machine link"
grep -F 'vulnerability-management-state-machine.md' "$ROOT/harness/workflows/vulnerability-management/README.md" >/dev/null || fail "workflow README omits state-machine link"
grep -F 'stateDiagram-v2' "$state_doc" >/dev/null || fail "state-machine guide omits Mermaid diagrams"
for state_marker in 'ready' 'in_progress' 'waiting_proxyma' 'verification_pending' 'resolved' 'blocked' 'unsupported' 'failed' 'operation_pending' 'next_poll_at' '5 seconds' 'lease_conflict'; do
  grep -F "$state_marker" "$state_doc" >/dev/null || fail "state-machine guide omits $state_marker"
done
grep -F 'vulnerability-management-workflow.md#install-and-enable-the-workflow' "$release_doc" >/dev/null || fail "release guide omits workflow installation link"
grep -F 'vulnerability-management-workflow.md#install-and-enable-the-workflow' "$source_doc" >/dev/null || fail "source guide omits workflow installation link"
grep -F -- '--with-proxyma-client-vm-workflow' "$release_doc" >/dev/null || fail "release guide omits POSIX workflow opt-in flag"
grep -F -- '-WithProxymaClientVMWorkflow' "$release_doc" >/dev/null || fail "release guide omits PowerShell workflow opt-in flag"
grep -F -- '--with-proxyma-client-vm-workflow' "$source_doc" >/dev/null || fail "source guide omits POSIX workflow opt-in flag"
grep -F -- '-WithProxymaClientVMWorkflow' "$source_doc" >/dev/null || fail "source guide omits PowerShell workflow opt-in flag"
for doc in "$release_doc" "$source_doc"; do
  grep -F '/var/lib/proxyma-client-vulnerability-management/workflow.sqlite' "$doc" >/dev/null || fail "installation guide omits canonical workflow database path: $doc"
  if grep -F '$HOME/.local/state/proxyma-vulnerability-management/workflow.sqlite' "$doc" >/dev/null; then
    fail "installation guide contains the obsolete user-local workflow database path: $doc"
  fi
done
source_db_line=$(grep -nF 'VM_DB="/var/lib/proxyma-client-vulnerability-management/workflow.sqlite"' "$source_doc" | tail -n 1 | cut -d: -f1)
source_project_line=$(awk -v db_line="$source_db_line" '/PROJECT_DIR="\$PWD"/ && NR < db_line { line = NR } END { print line }' "$source_doc")
[[ -n "$source_project_line" && -n "$source_db_line" && "$source_project_line" -lt "$source_db_line" ]] \
  || fail "source guide must define PROJECT_DIR before the workflow database and derived paths"
grep -F 'SHA256SUMS' "$testing_doc" >/dev/null || fail "release testing guide omits checksum coverage"
grep -F 'proxyma-client-vm-workflow version' "$testing_doc" >/dev/null || fail "release testing guide omits workflow smoke check"

grep -F 'By default, the client installers do not install `proxyma-client-vm-workflow`' "$release_doc" >/dev/null || fail "release guide does not document default opt-in behavior"
grep -F 'client installer does not' "$source_doc" >/dev/null || fail "source guide does not document default opt-in behavior"
grep -F -- '--proxyma-client-vm-workflow' "$source_doc" >/dev/null || fail "source guide omits local proxyma-client-vm-workflow installer argument"
grep -F -- '-ProxymaClientVMWorkflow' "$source_doc" >/dev/null || fail "source guide omits PowerShell proxyma-client-vm-workflow argument"
grep -F '### Install without `proxyma-client-vm-workflow`' "$source_doc" >/dev/null || fail "source guide omits client-only installation subsection"
grep -F '### Install with `proxyma-client-vm-workflow`' "$source_doc" >/dev/null || fail "source guide omits workflow installation subsection"
grep -F 'same directory as `proxyma-client`' "$release_doc" >/dev/null || fail "release guide omits shared binary directory"
grep -F 'same binary directory as' "$source_doc" >/dev/null || fail "source guide omits shared binary directory"
grep -F '## Remove the source installation' "$source_doc" >/dev/null || fail "source guide omits source uninstallation heading"
grep -F 'rm -f "$BIN_DIR/proxyma-client"' "$source_doc" >/dev/null || fail "source guide omits POSIX proxyma-client removal command"
grep -F 'rm -f "$BIN_DIR/proxyma-client-vm-workflow"' "$source_doc" >/dev/null || fail "source guide omits POSIX proxyma-client-vm-workflow removal command"
grep -F 'Join-Path $BinDir "proxyma-client.exe"' "$source_doc" >/dev/null || fail "source guide omits PowerShell proxyma-client removal command"
grep -F 'Join-Path $BinDir "proxyma-client-vm-workflow.exe"' "$source_doc" >/dev/null || fail "source guide omits PowerShell proxyma-client-vm-workflow removal command"
grep -F "workflow's cron entries or Windows Task Scheduler jobs" "$source_doc" >/dev/null || fail "source guide omits scheduled-job shutdown guidance"
grep -F 'preserve `workflow.sqlite`, reports, backups' "$source_doc" >/dev/null || fail "source guide omits workflow-state preservation guidance"
grep -F 'vulnerability-management-workflow.md#5-uninstall' "$source_doc" >/dev/null || fail "source guide omits workflow uninstallation link"
grep -F '**Safe cleanup:**' "$source_doc" >/dev/null || fail "source guide omits safe cleanup choice"
grep -F '**Complete workflow purge:**' "$source_doc" >/dev/null || fail "source guide omits complete purge choice"

grep -F 'PROXYMA_CLIENT_VM_WORKFLOW_STATE_DIR="${PROXYMA_CLIENT_VM_WORKFLOW_STATE_DIR:-/var/lib/proxyma-client-vulnerability-management}"' "$workflow_doc" >/dev/null || fail "workflow documentation omits canonical workflow state directory"
grep -F 'PROJECT_DIR="${PROJECT_DIR:?Set PROJECT_DIR to the Proxyma project directory}"' "$workflow_doc" >/dev/null || fail "workflow documentation does not mark PROJECT_DIR as required"
grep -F '### POSIX/Linux/macOS shell setup' "$workflow_doc" >/dev/null || fail "workflow documentation omits POSIX environment setup heading"
grep -F '`export` makes each variable available to child processes' "$workflow_doc" >/dev/null || fail "workflow documentation does not explain export"
grep -F 'source installation: `$HOME/.local/bin/proxyma-client-vm-workflow`' "$workflow_doc" >/dev/null || fail "workflow documentation omits source binary location"
grep -F 'release installation: `$HOME/.local/bin/proxyma-client-vm-workflow`' "$workflow_doc" >/dev/null || fail "workflow documentation omits release binary location"
grep -F 'export PROXYMA_CLIENT_VM_WORKFLOW_BIN="${PROXYMA_CLIENT_VM_WORKFLOW_BIN:-$HOME/.local/bin/proxyma-client-vm-workflow}"' "$workflow_doc" >/dev/null || fail "workflow documentation omits the default workflow binary path"
grep -F 'export PROXYMA_CLIENT_VM_WORKFLOW_REPORT="${PROXYMA_CLIENT_VM_WORKFLOW_REPORT:?Set PROXYMA_CLIENT_VM_WORKFLOW_REPORT to the downloaded CSV or XLSX report path}"' "$workflow_doc" >/dev/null || fail "workflow documentation does not require the report path"
grep -F 'latest.csv' "$workflow_doc" >/dev/null || fail "workflow documentation does not explain report filename configuration"
grep -F 'export PROXYMA_CLIENT_VM_WORKFLOW_REPORT="$PROXYMA_CLIENT_VM_WORKFLOW_INCOMING_DIR/Weekly - SecNet Vulnerabilities_20261116.csv"' "$workflow_doc" >/dev/null || fail "workflow documentation omits a report path example"
grep -F '### Windows PowerShell setup' "$workflow_doc" >/dev/null || fail "workflow documentation omits PowerShell environment setup heading"
grep -F '$env:PROXYMA_CLIENT_VM_WORKFLOW_BIN' "$workflow_doc" >/dev/null || fail "workflow documentation omits PowerShell environment variables"
grep -F 'PROXYMA_CLIENT_VM_WORKFLOW_DB="${PROXYMA_CLIENT_VM_WORKFLOW_DB:-$PROXYMA_CLIENT_VM_WORKFLOW_STATE_DIR/workflow.sqlite}"' "$workflow_doc" >/dev/null || fail "workflow documentation omits database path derived from workflow state directory"
grep -F 'PROXYMA_CLIENT_VM_WORKFLOW_PROFILE' "$workflow_doc" >/dev/null || fail "workflow documentation omits profile configuration"
grep -F 'another vulnerability scanner' "$workflow_doc" >/dev/null || fail "workflow documentation omits alternate scanner profile guidance"
grep -F '/var/lib/proxyma-client-vulnerability-management/workflow.sqlite' "$cron_example" >/dev/null || fail "cron example omits canonical database path"
grep -F '/run/proxyma-client-vulnerability-management-report.lock' "$cron_example" >/dev/null || fail "cron example omits report lock path"
grep -F '/run/proxyma-client-vulnerability-management-worker.lock' "$cron_example" >/dev/null || fail "cron example omits worker lock path"
grep -F '/run/proxyma-client-vulnerability-management-pulse.lock' "$cron_example" >/dev/null || fail "cron example omits pulse lock path"
grep -F '## 1. Install and enable the workflow' "$workflow_doc" >/dev/null || fail "workflow documentation omits installation section"
grep -F '## 2. Configure scheduled operation' "$workflow_doc" >/dev/null || fail "workflow documentation omits scheduled operation section"
grep -F '## 3. Understand runtime behavior' "$workflow_doc" >/dev/null || fail "workflow documentation omits runtime behavior section"
grep -F '## 4. Monitor and troubleshoot' "$workflow_doc" >/dev/null || fail "workflow documentation omits troubleshooting section"
grep -F '## 5. Uninstall' "$workflow_doc" >/dev/null || fail "workflow documentation omits uninstall section"
grep -F 'pulse --action-required' "$workflow_doc" >/dev/null || fail "workflow documentation omits pulse setup"
grep -F 'exits `0`' "$workflow_doc" >/dev/null || fail "workflow documentation omits pulse exit code 0"
grep -F 'Exit `1`' "$workflow_doc" >/dev/null || fail "workflow documentation omits pulse exit code 1"
grep -F '2` or higher' "$workflow_doc" >/dev/null || fail "workflow documentation omits pulse error exit codes"
grep -F 'crontab -e' "$workflow_doc" >/dev/null || fail "workflow documentation omits cron installation"
grep -F '$PROJECT_DIR/harness/workflows/vulnerability-management/cron' "$workflow_doc" >/dev/null || fail "workflow documentation omits generated cron path"
grep -F 'CRON_FILE="$PROJECT_DIR/harness/workflows/vulnerability-management/cron"' "$workflow_doc" >/dev/null || fail "workflow documentation omits CRON_FILE setup"
grep -F 'crontab "$CRON_FILE"' "$workflow_doc" >/dev/null || fail "workflow documentation omits generated crontab installation"
grep -F 'replaces the current user crontab' "$workflow_doc" >/dev/null || fail "workflow documentation omits crontab replacement warning"
grep -F 'crontab -l > "$PROJECT_DIR/harness/workflows/vulnerability-management/crontab.backup"' "$workflow_doc" >/dev/null || fail "workflow documentation omits crontab backup command"
grep -F "grep -nE '^[^#[:space:]]' \"\$CRON_FILE\"" "$workflow_doc" >/dev/null || fail "workflow documentation omits generated cron verification"
if grep -F 'Install the POSIX examples from' "$workflow_doc" >/dev/null; then
  fail "workflow documentation still presents cron.example as the primary installation file"
fi
grep -F 'Task' "$workflow_doc" >/dev/null || fail "workflow documentation omits Windows scheduling"
grep -F 'Weekly report import' "$workflow_doc" >/dev/null || fail "workflow documentation omits weekly cron explanation"
grep -F 'Optional immediate worker kickoff' "$workflow_doc" >/dev/null || fail "workflow documentation omits worker kickoff explanation"
grep -F 'Five-minute pulse and readiness gate' "$workflow_doc" >/dev/null || fail "workflow documentation omits pulse explanation"
grep -F 'prompt.md' "$workflow_doc" >/dev/null || fail "workflow documentation omits prompt link"
grep -F 'Safe uninstall' "$workflow_doc" >/dev/null || fail "workflow documentation omits safe uninstall"
grep -F 'Complete purge' "$workflow_doc" >/dev/null || fail "workflow documentation omits complete purge"
grep -F 'preserve the database' "$workflow_doc" >/dev/null || fail "workflow documentation omits uninstall data preservation"
grep -F 'PROXYMA_CLIENT_VM_WORKFLOW_BIN' "$worker_launcher" >/dev/null || fail "worker launcher omits binary contract"
grep -F ': "${PROXYMA_CLIENT_VM_WORKFLOW_BIN:=${HOME}/.local/bin/proxyma-client-vm-workflow}"' "$worker_launcher" >/dev/null || fail "worker launcher default does not match installer binary location"
grep -F 'PROXYMA_CLIENT_VM_WORKFLOW_DB' "$worker_launcher" >/dev/null || fail "worker launcher omits database contract"
grep -F 'PROXYMA_CLIENT_VM_WORKFLOW_PROXYMA_CONFIG' "$worker_launcher" >/dev/null || fail "worker launcher omits Proxyma config contract"
grep -F 'PROXYMA_CLIENT_VM_WORKFLOW_WORKER_ID' "$worker_launcher" >/dev/null || fail "worker launcher omits worker ID contract"
grep -F -- '--in "$PROXYMA_CLIENT_VM_WORKFLOW_PROJECT_DIR"' "$worker_launcher" >/dev/null || fail "worker launcher omits Hermes working-directory option"
grep -F 'chat' "$worker_launcher" >/dev/null || fail "worker launcher omits Hermes chat command"
grep -F -- '--query-file "$TEMP_PROMPT"' "$worker_launcher" >/dev/null || fail "worker launcher omits temporary Hermes query-file option"
grep -F -- '--oneshot' "$worker_launcher" >/dev/null || fail "worker launcher omits Hermes one-shot option"
grep -F -- '--skill proxyma-harness' "$worker_launcher" >/dev/null || fail "worker launcher omits harness skill option"
grep -F -- '--toolsets terminal,file,skills' "$worker_launcher" >/dev/null || fail "worker launcher omits Hermes workflow toolsets"
if grep -F -- '--workdir' "$worker_launcher" >/dev/null || grep -F -- '--prompt-file' "$worker_launcher" >/dev/null; then
  fail "worker launcher contains obsolete Hermes invocation options"
fi
grep -F 'run-hermes-worker.sh' "$cron_example" >/dev/null || fail "cron example does not use worker launcher"
grep -F 'PROJECT_DIR=__PROJECT_DIR__' "$cron_example" >/dev/null || fail "cron example omits project directory placeholder"
if grep -F '/srv/' "$cron_example" "$worker_launcher" "$workflow_doc" >/dev/null; then
  fail "workflow assets or documentation contain obsolete /srv paths"
fi
grep -F 'PROXYMA_CLIENT_VM_WORKFLOW_LAUNCHER' "$cron_example" >/dev/null || fail "cron example omits launcher path"
if grep -n '\\$' "$cron_example" >/dev/null; then
  fail "cron example contains a physical-line continuation"
fi
[[ "$(grep -Ec '^(0 2|15 2|\*/5)' "$cron_example")" -eq 3 ]] || fail "cron example does not contain three single-line scheduled entries"
grep -F 'PROXYMA_CLIENT_VM_WORKFLOW_WORKER_ID' "$workflow_doc" >/dev/null || fail "workflow documentation omits worker ID contract"
grep -F 'generates the' "$workflow_doc" >/dev/null || fail "workflow documentation omits configured cron output"
grep -F 'installer does not modify the active' "$workflow_doc" >/dev/null || fail "workflow documentation omits crontab safety"
grep -F 'PROXYMA_CLIENT_VM_WORKFLOW_WORKER_ID' "$ROOT/harness/workflows/vulnerability-management/prompt.md" >/dev/null || fail "workflow prompt omits worker ID contract"
if grep -F 'PROXYMA_CLIENT_VM_WORKER_ID' "$ROOT/harness/workflows/vulnerability-management/prompt.md" >/dev/null; then
  fail "workflow prompt contains the obsolete worker ID variable"
fi
grep -F 'step block' "$ROOT/harness/workflows/vulnerability-management/prompt.md" >/dev/null || fail "workflow prompt omits step-block cascade"
grep -F 'operation_completed_without_result' "$ROOT/harness/workflows/vulnerability-management/prompt.md" >/dev/null || fail "workflow prompt omits unusable-result handling"
grep -F 'pulse' "$ROOT/harness/workflows/vulnerability-management/prompt.md" >/dev/null || fail "workflow prompt omits pulse polling contract"
if grep -F 'required_environment_variables:' "$ROOT/harness/generic/skills/proxyma-harness/SKILL.md" >/dev/null; then
  fail "generic skill contains workflow-specific environment metadata"
fi
grep -F '__PROXYMA_CLIENT_VM_WORKFLOW_BIN__' "$ROOT/harness/workflows/vulnerability-management/prompt.md" >/dev/null || fail "workflow prompt omits binary placeholder"
grep -F '__PROXYMA_CLIENT_VM_WORKFLOW_DB__' "$ROOT/harness/workflows/vulnerability-management/prompt.md" >/dev/null || fail "workflow prompt omits database placeholder"
grep -F '__PROXYMA_CLIENT_VM_WORKFLOW_PROXYMA_CONFIG__' "$ROOT/harness/workflows/vulnerability-management/prompt.md" >/dev/null || fail "workflow prompt omits Proxyma config placeholder"
grep -F "export PROXYMA_CLIENT_VM_WORKFLOW_WORKER_ID='__PROXYMA_CLIENT_VM_WORKFLOW_WORKER_ID__'" "$ROOT/harness/workflows/vulnerability-management/prompt.md" >/dev/null || fail "workflow prompt omits worker initialization marker"
grep -F 'test -n "${PROXYMA_CLIENT_VM_WORKFLOW_BIN:-}"' "$ROOT/harness/workflows/vulnerability-management/prompt.md" >/dev/null || fail "workflow prompt omits binary environment preflight"
grep -F 'test -n "${PROXYMA_CLIENT_VM_WORKFLOW_WORKER_ID:-}"' "$ROOT/harness/workflows/vulnerability-management/prompt.md" >/dev/null || fail "workflow prompt omits worker environment preflight"
grep -F 'test -x "$PROXYMA_CLIENT_VM_WORKFLOW_BIN"' "$ROOT/harness/workflows/vulnerability-management/prompt.md" >/dev/null || fail "workflow prompt omits binary validation"
grep -F 'PROJECT_DIR must identify' "$worker_launcher" >/dev/null || fail "worker launcher does not require PROJECT_DIR"
grep -F 'workflow prompt is not configured' "$worker_launcher" >/dev/null || fail "worker launcher does not reject unconfigured prompts"
grep -F 'TEMP_PROMPT' "$worker_launcher" >/dev/null || fail "worker launcher does not create a temporary worker prompt"
grep -F 'trap cleanup_prompt EXIT' "$worker_launcher" >/dev/null || fail "worker launcher does not clean up the temporary prompt"
grep -F 'configure-hermes-worker-prompt.sh' "$workflow_doc" >/dev/null || fail "workflow documentation omits manual prompt configurator"
if env -u PROJECT_DIR bash "$worker_launcher" >/dev/null 2>&1; then
  fail "worker launcher accepted a missing PROJECT_DIR"
fi
if grep -F '<worker-id>' "$ROOT/harness/workflows/vulnerability-management/prompt.md" >/dev/null; then
  fail "workflow prompt contains unresolved worker ID placeholder"
fi
if grep -F 'proxyma-client-vm-workflow claim' "$ROOT/harness/workflows/vulnerability-management/prompt.md" >/dev/null; then
  fail "workflow prompt contains an unconfigured proxyma-client-vm-workflow claim command"
fi
prompt="$ROOT/harness/workflows/vulnerability-management/prompt.md"
for command_text in \
  'status' \
  'claim --worker-id' \
  '--kind finding --finding-key' \
  '--kind plan --finding-key' \
  '--kind events --finding-key' \
  '--kind operation --operation-id' \
  '--kind access --asset-id' \
  'lease-renew --finding-key' \
  'lease-release --finding-key' \
  'plan create' \
  'plan revise' \
  'step start' \
  'step complete' \
  'step block' \
  'step skip' \
  'operation execute' \
  'finding resolve' \
  'finding block' \
  'finding unsupported' \
  'finding fail' \
  'finding requeue' \
  'pulse'; do
  grep -F -- "$command_text" "$prompt" >/dev/null || fail "workflow prompt omits command reference: $command_text"
done
grep -F 'Do not substitute `finding show`' "$prompt" >/dev/null || fail "workflow prompt does not correct finding show syntax"
grep -F 'proxyma-client-vm-workflow` has no interactive help flow' "$prompt" >/dev/null || fail "workflow prompt does not discourage help probing"
grep -F 'inspect Go source' "$prompt" >/dev/null || fail "workflow prompt does not prohibit source inspection"
grep -F 'similar exploratory' "$prompt" >/dev/null || fail "workflow prompt does not prohibit repository exploration"
grep -F 'Use the local terminal only to execute `proxyma-client-vm-workflow`' "$prompt" >/dev/null || fail "workflow prompt does not constrain local terminal use"
grep -F 'prefer `--input -` with a quoted heredoc' "$prompt" >/dev/null || fail "workflow prompt omits stdin JSON guidance"
grep -F 'Do not use `python3`, arbitrary scripts' "$prompt" >/dev/null || fail "workflow prompt does not prohibit script-generated JSON input"
grep -F -- '--input - plan create' "$prompt" >/dev/null || fail "workflow prompt omits stdin plan input"
grep -F 'Report import and database restore still require' "$prompt" >/dev/null || fail "workflow prompt omits path-only input guidance"
grep -F 'payloads submitted by' "$prompt" >/dev/null || fail "workflow prompt does not require operation payloads"
grep -F 'payload is the exact command executed on the remote target' "$prompt" >/dev/null || fail "workflow prompt omits executable payload contract"
grep -F 'Never put `ssh`, `winrm`, `winrs`, `Command:`' "$prompt" >/dev/null || fail "workflow prompt omits transport-wrapper prohibition"
grep -F 'regular non-root user' "$prompt" >/dev/null || fail "workflow prompt omits non-root target assumption"
grep -F 'non-interactive `sudo -n`' "$prompt" >/dev/null || fail "workflow prompt omits explicit sudo requirement"
grep -F 'sudo -n chown root:root' "$prompt" >/dev/null || fail "workflow prompt omits privileged payload example"
grep -F 'Never assume the' "$prompt" >/dev/null || fail "workflow prompt permits assuming root"
grep -F 'never use password injection' "$prompt" >/dev/null || fail "workflow prompt omits password-injection prohibition"
grep -F 'If sudo is' "$prompt" >/dev/null || fail "workflow prompt omits sudo failure handling"
grep -F 'requires a password or TTY' "$prompt" >/dev/null || fail "workflow prompt omits password/TTY sudo handling"
grep -F 'do not invent a sudo equivalent' "$prompt" >/dev/null || fail "workflow prompt incorrectly lacks Windows elevation boundary"
grep -F 'remote_syntax_error' "$prompt" >/dev/null || fail "workflow prompt omits remote syntax diagnosis"
grep -F 'never replay the' "$prompt" >/dev/null || fail "workflow prompt omits malformed-payload retry guard"
grep -F 'no_work` is a normal stop condition' "$prompt" >/dev/null || fail "workflow prompt omits no-work stop guidance"
grep -F 'result_summary' "$prompt" >/dev/null || fail "workflow prompt omits step result JSON shape"
grep -F 'Finding evidence and safe remediation' "$prompt" >/dev/null || fail "workflow prompt omits finding evidence guidance"
grep -F 'payload_missing_field' "$prompt" >/dev/null || fail "workflow prompt omits missing payload diagnostic"
grep -F 'read-only `assessment` operation' "$prompt" >/dev/null || fail "workflow prompt omits read-only assessment guidance"
grep -F 'remediation and verification as separate operations' "$prompt" >/dev/null || fail "workflow prompt omits separated remediation and verification guidance"
grep -F 'verification_evidence' "$prompt" >/dev/null || fail "workflow prompt omits verification evidence JSON shape"
grep -F 'same `--worker-id "$PROXYMA_CLIENT_VM_WORKFLOW_WORKER_ID"`' "$prompt" >/dev/null || fail "workflow prompt omits worker ID reuse guidance"
grep -F 'worker_id` is a CLI option, not a field in step-result' "$prompt" >/dev/null || fail "workflow prompt omits worker ID placement guidance"
grep -F 'operation_pending' "$prompt" >/dev/null || fail "workflow prompt omits duplicate-operation recovery guidance"
grep -F 'step_operation_incomplete' "$prompt" >/dev/null || fail "workflow prompt omits step completion guard guidance"
grep -F 'Wait at least five seconds' "$prompt" >/dev/null || fail "workflow prompt omits pulse backoff guidance"
grep -F 'changed_operations' "$prompt" >/dev/null || fail "workflow prompt omits changed operation guidance"
grep -F 'lease_conflict' "$prompt" >/dev/null || fail "workflow prompt omits lease conflict recovery guidance"
grep -F 'only normal' "$prompt" >/dev/null || fail "workflow prompt omits normal completion rule"
grep -F 'run_paused_for_infrastructure_reconciliation' "$prompt" >/dev/null || fail "workflow prompt omits paused-run outcome"
grep -F 'claim --worker-id "$PROXYMA_CLIENT_VM_WORKFLOW_WORKER_ID"' "$prompt" >/dev/null || fail "workflow prompt omits targeted claim recovery"
grep -F 'Do not use a global claim for this recovery' "$prompt" >/dev/null || fail "workflow prompt permits wrong-finding reclaim"
grep -F 'separate terminal/tool invocations' "$prompt" >/dev/null || fail "workflow prompt omits separate sleep/pulse invocations"
grep -F 'do not create a plan, operation, or requeue' "$prompt" >/dev/null || fail "workflow prompt omits pending-operation stop rule"
grep -F 'operation_pending` on `finding requeue`' "$prompt" >/dev/null || fail "workflow prompt omits requeue guard guidance"
for runbook_heading in \
  '## 1. Initialize and preflight' \
  '## 2. Command rules' \
  '## 3. Deterministic one-finding runbook' \
  '## 4. Result decision table' \
  '## 5. Lease and terminal transitions' \
  '## 6. Finding evidence and safe remediation' \
  '## 7. Operation payload safety' \
  '## 8. Recovery and completion'; do
  grep -F -- "$runbook_heading" "$prompt" >/dev/null || fail "workflow prompt omits runbook section: $runbook_heading"
done
for decision_marker in \
  'Plan returns `not_found`' \
  'Plan exists' \
  '`verification_pending` with a completed usable operation' \
  '`verification_pending` with a pending/unusable operation' \
  '`poll_deferred`' \
  '`operation_completed_without_result`' \
  '`step block`'; do
  grep -F -- "$decision_marker" "$prompt" >/dev/null || fail "workflow prompt omits decision routing: $decision_marker"
done
grep -F 'Run one state-changing workflow command per terminal invocation' "$prompt" >/dev/null || fail "workflow prompt omits one-mutation rule"
grep -F 'fixed claim → inspect → plan → step → operation → pulse → result → transition' "$workflow_doc" >/dev/null || fail "workflow documentation omits deterministic runbook sequence"
if grep -E 'finding show[[:space:]]+--|proxyma-client-vm-workflow[[:space:]]+finding[[:space:]]+show' "$prompt" >/dev/null; then
  fail "workflow prompt contains an unsupported finding show command"
fi
grep -F 'agent-facing `proxyma-client-vm-workflow` command contract' "$ROOT/harness/workflows/vulnerability-management/README.md" >/dev/null || fail "workflow README omits command-contract guidance"
grep -F 'no source checkout' "$workflow_doc" >/dev/null || fail "workflow documentation omits source-checkout guidance"
grep -F 'proxyma-client-vm-workflow --help' "$workflow_doc" >/dev/null || fail "workflow documentation omits help-probing guidance"
grep -F 'finding show` is not' "$workflow_doc" >/dev/null || fail "workflow documentation omits finding syntax correction"
grep -F 'payload` is the exact remote shell or PowerShell command' "$workflow_doc" >/dev/null || fail "workflow documentation omits executable payload contract"
grep -F 'remote syntax errors' "$workflow_doc" >/dev/null || fail "workflow documentation omits operation diagnostics"
grep -F 'claim` returning `no_work`' "$workflow_doc" >/dev/null || fail "workflow documentation omits normal completion rule"
grep -F 'claim --finding-key' "$workflow_doc" >/dev/null || fail "workflow documentation omits targeted claim recovery"
grep -F 'latest non-superseded plan' "$workflow_doc" >/dev/null || fail "workflow documentation omits completed-plan inspection"
grep -F 'normal worker loop ends only when `claim` returns `no_work`' "$state_doc" >/dev/null || fail "state documentation omits normal stop rule"
grep -F 'finding requeue` is rejected with `operation_pending`' "$state_doc" >/dev/null || fail "state documentation omits pending requeue guard"
grep -F 'Expired lease on a known finding' "$state_doc" >/dev/null || fail "state documentation omits targeted lease recovery"
grep -F 'regular non-root user' "$workflow_doc" >/dev/null || fail "workflow documentation omits non-root target assumption"
grep -F 'non-interactive `sudo -n`' "$workflow_doc" >/dev/null || fail "workflow documentation omits explicit sudo requirement"
grep -F 'sudo -n chown root:root' "$workflow_doc" >/dev/null || fail "workflow documentation omits privileged payload example"
grep -F 'Windows equivalent of sudo' "$workflow_doc" >/dev/null || fail "workflow documentation omits Windows elevation boundary"
grep -F 'agent-facing `proxyma-client-vm-workflow` command contract' "$ROOT/harness/workflows/vulnerability-management/README.md" >/dev/null || fail "workflow README omitted command contract"
grep -F 'regular non-root user' "$ROOT/harness/workflows/vulnerability-management/README.md" >/dev/null || fail "workflow README omits non-root target assumption"
grep -F 'sudo -n chown root:root' "$ROOT/harness/workflows/vulnerability-management/README.md" >/dev/null || fail "workflow README omits privileged payload example"

echo "proxyma-client-vm-workflow documentation validation passed."

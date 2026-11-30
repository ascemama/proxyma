param([switch]$Quiet)

$ErrorActionPreference = "Stop"
$RepoRoot = (Resolve-Path (Join-Path $PSScriptRoot "..\..")).Path
$Errors = [System.Collections.Generic.List[string]]::new()

function Add-Error([string]$Message) { $Errors.Add($Message) }
function Read-Json([string]$RelativePath) {
    $path = Join-Path $RepoRoot $RelativePath
    if (-not (Test-Path -LiteralPath $path)) { Add-Error "Missing $RelativePath"; return $null }
    try { return Get-Content -LiteralPath $path -Raw | ConvertFrom-Json }
    catch { Add-Error "Invalid JSON in ${RelativePath}: $($_.Exception.Message)"; return $null }
}
function Require-Property($Object, [string]$Name, [string]$Label) {
    if ($null -eq $Object -or $Object.PSObject.Properties.Name -notcontains $Name) { Add-Error "$Label missing $Name" }
}
function Require-Text([string]$RelativePath, [string[]]$Terms) {
    $path = Join-Path $RepoRoot $RelativePath
    if (-not (Test-Path -LiteralPath $path)) { Add-Error "Missing $RelativePath"; return }
    $content = Get-Content -LiteralPath $path -Raw
    foreach ($term in $Terms) { if (-not $content.Contains($term)) { Add-Error "$RelativePath missing '$term'" } }
}

$config = Read-Json "harness/proxyma-client.json"
foreach ($name in @("schema_version", "proxyma_base_url", "agent_config", "state_dir")) { Require-Property $config $name "harness/proxyma-client.json" }
if ($null -ne $config -and $config.schema_version -ne "2") { Add-Error "Harness config must use schema version 2" }

$credentialExample = Read-Json "harness/agent-configuration/agent.example.json"
foreach ($name in @("agent_id", "agent_jwt_signing_key")) { Require-Property $credentialExample $name "harness/agent-configuration/agent.example.json" }
if ($null -ne $credentialExample) {
    if ($credentialExample.agent_id -ne "TOBECHANGED" -or $credentialExample.agent_jwt_signing_key -ne "TOBECHANGED") {
        Add-Error "Credential example must contain placeholders only"
    }
}

$configSchema = Read-Json "harness/instruction-pack/proxyma-client.schema.json"
$stateSchema = Read-Json "harness/instruction-pack/task-state.schema.json"
if ($null -ne $stateSchema -and $stateSchema.properties.schema_version.const -ne "2") { Add-Error "Task schema must require version 2" }

$examples = @(
    foreach ($stateDir in @("active", "blocked", "closed")) {
        Get-ChildItem -LiteralPath (Join-Path $RepoRoot "harness/examples/task-state/$stateDir") -Filter "*.json" -File -ErrorAction SilentlyContinue
    }
)
if ($examples.Count -lt 2) { Add-Error "Expected at least two v2 task examples" }
foreach ($file in $examples) {
    $task = Read-Json $file.FullName.Substring($RepoRoot.Length + 1)
    foreach ($name in @("schema_version", "client_task_id", "revision", "user_goal", "status", "created_at", "updated_at", "remaining_work", "operations")) { Require-Property $task $name $file.Name }
    if ($null -ne $task -and $task.schema_version -ne "2") { Add-Error "$($file.Name) is not v2" }
    foreach ($operation in @($task.operations)) {
        foreach ($name in @("operation_id", "request_hash", "phase", "target", "payload", "payload_kind", "canonical_command", "reasoning", "harness_name", "prepared_at")) { Require-Property $operation $name "$($file.Name) operation" }
    }
}

$core = "harness/instruction-pack/proxyma-harness.md"
$codex = "harness/.agents/skills/proxyma-harness/SKILL.md"
$claude = "harness/.claude/skills/proxyma-harness/SKILL.md"
$generic = "harness/generic/skills/proxyma-harness/SKILL.md"
Require-Text $core @("proxyma-client resume", "task-complete", "Never directly use SSH", "Never read or edit", "uncertain submission", "Harness v1")
Require-Text $codex @("harness/instruction-pack/proxyma-harness.md", "proxyma-client resume", "configured", "codex", "task-complete")
Require-Text $claude @("harness/instruction-pack/proxyma-harness.md", "proxyma-client resume", "configured", "claude", "task-complete")
Require-Text $generic @("harness/instruction-pack/proxyma-harness.md", "proxyma-client resume", "configured", "default", "task-complete")

$workflowProfile = Read-Json "harness/workflows/vulnerability-management/profiles/nessus-detailed.json"
Read-Json "harness/workflows/vulnerability-management/profile.schema.json" | Out-Null
foreach ($name in @("schema_version", "profile_id", "profile_version", "formats", "columns", "identity_fields", "preserve_unmapped_columns")) {
    Require-Property $workflowProfile $name "Nessus workflow profile"
}
if ($null -ne $workflowProfile -and $workflowProfile.profile_id -ne "nessus-detailed") { Add-Error "Unexpected Nessus workflow profile id" }
Require-Text "harness/workflows/vulnerability-management/schema.sql" @("reports", "asset_access", "findings", "finding_observations", "instance_key", "remediation_plans", "remediation_steps", "finding_operations", "client_operation_id", "finding_events", "cvss_v4_base_score")
Require-Text "harness/workflows/vulnerability-management/prompt.md" @("proxyma-client-vm-workflow", "operation execute", "remediation plan", "verification", "PROXYMA_CLIENT_VM_WORKFLOW_WORKER_ID")
Require-Text "harness/workflows/vulnerability-management/cron.example" @("flock", "proxyma-client-vm-workflow", "proxyma-client", "reconcile-access", "action-required")
Require-Text "harness/workflows/vulnerability-management/run-hermes-worker.sh" @("PROXYMA_CLIENT_VM_WORKFLOW_BIN", "PROXYMA_CLIENT_VM_WORKFLOW_DB", "PROXYMA_CLIENT_VM_WORKFLOW_PROXYMA_CONFIG", "PROXYMA_CLIENT_VM_WORKFLOW_WORKER_ID", "--toolsets terminal,file,skills")
Require-Text "harness/workflows/vulnerability-management/configure-hermes-worker-prompt.sh" @("__PROXYMA_CLIENT_VM_WORKFLOW_BIN__", "__PROXYMA_CLIENT_VM_WORKFLOW_DB__", "__PROXYMA_CLIENT_VM_WORKFLOW_PROXYMA_CONFIG__", "__PROXYMA_CLIENT_VM_WORKFLOW_WORKER_ID__")
Require-Text "harness/workflows/vulnerability-management/configure-hermes-worker-prompt.ps1" @("__PROXYMA_CLIENT_VM_WORKFLOW_BIN__", "__PROXYMA_CLIENT_VM_WORKFLOW_DB__", "__PROXYMA_CLIENT_VM_WORKFLOW_PROXYMA_CONFIG__", "__PROXYMA_CLIENT_VM_WORKFLOW_WORKER_ID__")
Require-Text "harness/workflows/vulnerability-management/profiles/nessus-detailed.json" @("Plugin", "Host ID", "CVSS V4 Base Score", "CVSS V3 Base Score")

$workflowSchemaText = Get-Content -LiteralPath (Join-Path $RepoRoot "harness/workflows/vulnerability-management/schema.sql") -Raw
foreach ($forbiddenCvss in @("cvss_v2_", "cvss_v3_")) {
    if ($workflowSchemaText.Contains($forbiddenCvss)) { Add-Error "Workflow schema must not normalize $forbiddenCvss fields" }
}

foreach ($adapter in @($codex, $claude, $generic)) {
    $length = (Get-Content -LiteralPath (Join-Path $RepoRoot $adapter) -Raw).Length
    if ($length -ge 4000) { Add-Error "$adapter exceeds the 4,000-character adapter budget ($length)" }
}
$loadedBudget = (Get-Content -LiteralPath (Join-Path $RepoRoot $core) -Raw).Length + [Math]::Max(
    (Get-Content -LiteralPath (Join-Path $RepoRoot $codex) -Raw).Length,
    [Math]::Max((Get-Content -LiteralPath (Join-Path $RepoRoot $claude) -Raw).Length,
        (Get-Content -LiteralPath (Join-Path $RepoRoot $generic) -Raw).Length))
if ($loadedBudget -ge 10000) { Add-Error "Automatically loaded instruction budget exceeds 10,000 characters ($loadedBudget)" }

foreach ($scenario in @("v2-resume-uncertain.md", "v2-completed-result.md", "v2-proxyma-only.md", "v2-revision-conflict.md", "v2-adapter-coverage.md")) {
    if (-not (Test-Path -LiteralPath (Join-Path $RepoRoot "harness/tests/scenarios/$scenario"))) { Add-Error "Missing scenario $scenario" }
}

$modelFacing = @($core, $codex, $claude, $generic)
foreach ($file in $modelFacing) {
    $content = Get-Content -LiteralPath (Join-Path $RepoRoot $file) -Raw
    foreach ($forbidden in @("Authorization: Bearer", "new-proxyma-jwt", "POST /v1/agent/commands", "agent_jwt_signing_key")) {
        if ($content.Contains($forbidden)) { Add-Error "$file exposes procedural detail '$forbidden'" }
    }
}

if ($Errors.Count -gt 0) {
    if (-not $Quiet) { Write-Host "Proxyma harness v2 validation failed:"; $Errors | ForEach-Object { Write-Host "- $_" } }
    exit 1
}
if (-not $Quiet) {
    Write-Host "Proxyma harness v2 validation passed."
    Write-Host "Checked v2 config/state assets, CLI-only policy, adapters, scenarios, and instruction budgets."
}

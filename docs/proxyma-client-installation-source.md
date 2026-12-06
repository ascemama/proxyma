# Installing `proxyma-client` from source

Use this path when the installed CLI must come from a local checkout or a
specific source revision. Build and package the CLI and harness from the same
checkout, then install both into the project where Codex or Claude Code will run.

The Proxyma server and `proxyma-client` normally run on different machines. The
server should be installed using one of the [server installation guides](proxyma-server-installation.md),
while the client is installed on the workstation where Codex or Claude Code
runs.

Do not mix a source-built CLI with a release harness. The executable and
harness should always come from the same source checkout.

## Prepare a trusted source checkout

Install Git and Go, then clone Proxyma and select the source revision to use.
Go must be a version supported by the `go` directive in `go.mod`.

Linux or macOS:

```bash
git clone https://github.com/ascemama/proxyma.git
cd proxyma
git checkout v1.2.3       # replace with the trusted tag or commit
go version
```

Windows PowerShell:

```powershell
git clone https://github.com/ascemama/proxyma.git
Set-Location .\proxyma
git checkout v1.2.3       # replace with the trusted tag or commit
go version
```

For an existing checkout, run the commands from its root and verify the
revision before building:

```bash
git status --short
git rev-parse --verify HEAD
```

Before configuring the harness, obtain the UUID and JWT signing key of a
Proxyma agent authorized for the required targets. Do not put that signing key
in a prompt, installer argument, command history, or source repository.

## Build the client executable

The build scripts disable CGO and embed the selected version and commit in the
binary. They write a platform-specific executable to `dist/`.

Linux or macOS:

```bash
OUT_DIR="$PWD/dist" bash ./scripts/build-client-release.sh
```

Windows PowerShell:

```powershell
.\scripts\build-client-release.ps1 -OutDir .\dist
```

If dependencies are not already cached, the build downloads the Go module
dependencies automatically. To fetch them explicitly first, run:

```bash
go mod download
```

Confirm that the executable was created:

```bash
# Linux or macOS
ls -l "dist/proxyma-client-$(go env GOOS)-$(go env GOARCH)"
```

```powershell
# Windows PowerShell
Get-Item ".\dist\proxyma-client-$(go env GOOS)-$(go env GOARCH).exe"
```

## Package the matching harness from source

The CLI executable is not the complete client installation. Package the
instruction pack, schemas, examples, and adapters from this same checkout.
The package script deliberately excludes the development credential and local
task state.

Linux or macOS:

```bash
bash ./scripts/package-client-harness.sh
```

With no arguments, the packaging script derives the source version from
`git describe --tags --long --always --dirty` and the source commit from
`git rev-parse --short=7 HEAD`. Set `PROXYMA_VERSION`, `PROXYMA_COMMIT`, or
`OUT_DIR` when reproducible or custom metadata or an alternate output directory
is required. Source mode packages the current working tree, including regular
untracked files in the supported harness directories, regardless of whether
changes are staged. Temporary files placed in those directories are packaged
as well, so remove them before building.

Release and CI packaging continue to use the explicit version and commit
arguments; that mode copies only tracked files.

Windows PowerShell (run from Git Bash, because the packaging script is a
POSIX shell script):

```powershell
& bash ./scripts/package-client-harness.sh
```

The package includes the optional vulnerability-management assets under
`harness/workflows/vulnerability-management/`. The client installer does not
copy those assets unless explicitly requested with `--with-proxyma-client-vm-workflow` (or
`-WithProxymaClientVMWorkflow` on Windows). It does not include workflow databases,
downloaded reports, Proxyma credentials, or client task state.

## Build the optional `proxyma-client-vm-workflow` executable

`proxyma-client-vm-workflow` is a separate optional companion to `proxyma-client`. Build it
from the same checkout and revision as the client and harness so their release
metadata and workflow contract stay aligned.

Linux or macOS:

```bash
OUT_DIR="$PWD/dist" bash ./scripts/build-proxyma-client-vm-workflow-release.sh
```

Windows PowerShell:

```powershell
.\scripts\build-proxyma-client-vm-workflow-release.ps1 -OutDir .\dist
```

The expected local output is `dist/proxyma-client-vm-workflow-linux-amd64`,
`dist/proxyma-client-vm-workflow-darwin-arm64`, or the matching `windows`/architecture name.
The scripts also accept `GOOS`, `GOARCH`, `PROXYMA_VERSION`, and
`PROXYMA_COMMIT` for cross-platform or reproducible builds.

The same automatic source metadata behavior applies on Windows. Set the
corresponding environment variables before invoking the script when custom or
reproducible metadata is required.

## One-command Linux vulnerability-workflow installation

When the goal is to rebuild the client, install the matching harness, import a
Nessus report, and immediately prepare the vulnerability-management workflow,
use the Linux source installer from this checkout:

```bash
bash ./scripts/install-proxyma-client-vm-workflow-linux-source.sh \
  --project-dir "$PROJECT_DIR" \
  --report "$NESSUS_CSV"
```

This command is intentionally Linux-only and source-build-only. It builds both
`proxyma-client` and `proxyma-client-vm-workflow` for Linux, packages the
current harness working tree, and installs all three matching artifacts. The
runtime project directory must already exist and must be separate from the
source checkout; the script refuses overlapping directories and unsafe
symbolic links. The default generic Hermes skill is installed below
`$HOME/.hermes/skills`.

The report argument must be a readable regular CSV or XLSX file. The script
copies it into `PROXYMA_CLIENT_VM_WORKFLOW_INCOMING_DIR`, imports it with the
configured `PROXYMA_CLIENT_VM_WORKFLOW_PROFILE`, runs access reconciliation,
and then runs `doctor --check-proxyma`, `status`, and an initial
`pulse --action-required`. A pulse exit status of `1` only means that there is
currently no actionable work; other failures stop the installation.

All other workflow settings retain their normal environment-variable
overrides, including `PROXYMA_CLIENT_VM_WORKFLOW_BIN`, `*_STATE_DIR`, `*_DB`,
`*_INCOMING_DIR`, `*_REPORTS_DIR`, `*_BACKUPS_DIR`, `*_PROXYMA_CONFIG`,
`*_PROFILE`, `*_PROMPT`, and `*_LAUNCHER`. `PROXYMA_VERSION`, `PROXYMA_COMMIT`,
`GOARCH`, and `CGO_ENABLED` are also honored by the underlying build and
packaging scripts. Use `--bin-dir`, `--harness-type`, and `--skill-dir` for
installer-specific overrides.

If a workflow database already exists, the script does not overwrite it. It
uses the workflow binary's reset operation to quarantine the database and its
SQLite sidecars below `PROXYMA_CLIENT_VM_WORKFLOW_BACKUPS_DIR`, then creates a
fresh database before importing the report. An active lease prevents the
reset, so stop existing workers and retry rather than using a destructive
manual deletion. A legacy schema-1 database is rejected by the renamed binary;
when that exact rejection is detected, the installer quarantines the database
and its sidecars without opening or deleting them. Other reset errors still
stop the installation.

Hermes is never started automatically. After the diagnostics complete, the
script prints the exact command using the configured
`harness/workflows/vulnerability-management/run-hermes-worker.sh` launcher.
It also renders the project-local `harness/workflows/vulnerability-management/cron`
file with the selected binary, database, report, profile, prompt, and launcher
paths; review it before installing it into the active crontab. Configure the
Proxyma URL and agent credentials before running the script so access
reconciliation and the launcher can use the installed client.

## Install the built executable and harness

Set `PROJECT_DIR` to the project directory where the harness will work. This
directory receives `harness/` and must be used as the harness working directory.
For a neutral harness, also set `SKILL_DIR` to the parent skill discovery
directory. Use a separate project directory if the source checkout is only a
build checkout.

Choose one of the following installation paths before running the installer.
The first path installs only `proxyma-client`; the second path installs the
optional `proxyma-client-vm-workflow` executable and vulnerability-management assets as well.

### Install without `proxyma-client-vm-workflow`

Linux or macOS:

```bash
PROJECT_DIR="$PWD"                         # change this when needed
BIN_DIR="$HOME/.local/bin"
ASSET="dist/proxyma-client-$(go env GOOS)-$(go env GOARCH)"

bash ./scripts/install-proxyma-client.sh \
  --binary "$ASSET" \
  --harness "$PWD/dist/proxyma-client-harness.tar.gz" \
  --harness-type codex \
  --project-dir "$PROJECT_DIR" \
  --bin-dir "$BIN_DIR"
```

For Hermes or another neutral harness:

```bash
SKILL_DIR="$HOME/.hermes/skills"

bash ./scripts/install-proxyma-client.sh \
  --binary "$ASSET" \
  --harness "$PWD/dist/proxyma-client-harness.tar.gz" \
  --harness-type generic \
  --skill-dir "$SKILL_DIR" \
  --project-dir "$PROJECT_DIR" \
  --bin-dir "$BIN_DIR"
```

Windows PowerShell:

```powershell
$ProjectDir = (Get-Location).Path       # change this when needed
$BinDir = Join-Path $env:LOCALAPPDATA "Programs\Proxyma\bin"
$Asset = ".\dist\proxyma-client-$(& go env GOOS)-$(& go env GOARCH).exe"

& .\scripts\install-proxyma-client.ps1 `
  -Binary $Asset `
  -Harness ".\dist\proxyma-client-harness.tar.gz" `
  -HarnessType Codex `
  -ProjectDir $ProjectDir `
  -BinDir $BinDir
```

For a neutral harness on Windows, add `-HarnessType Generic` and an explicit
`-SkillDir`, for example:

```powershell
$SkillDir = Join-Path $HOME ".hermes\skills"

& .\scripts\install-proxyma-client.ps1 `
  -Binary $Asset `
  -Harness ".\dist\proxyma-client-harness.tar.gz" `
  -HarnessType Generic `
  -SkillDir $SkillDir `
  -ProjectDir $ProjectDir `
  -BinDir $BinDir
```

### Install with `proxyma-client-vm-workflow`

Choose this path when the project will use the vulnerability-management
workflow. It installs the matching `proxyma-client-vm-workflow` executable beside
`proxyma-client` and copies the workflow assets into
`$PROJECT_DIR/harness/workflows/vulnerability-management/`. POSIX:

```bash
PROJECT_DIR="$PWD"                         # change this when needed
BIN_DIR="$HOME/.local/bin"
ASSET="dist/proxyma-client-$(go env GOOS)-$(go env GOARCH)"
SKILL_DIR="$HOME/.hermes/skills"
PROXYMA_CLIENT_VM_WORKFLOW_ASSET="dist/proxyma-client-vm-workflow-$(go env GOOS)-$(go env GOARCH)"

bash ./scripts/install-proxyma-client.sh \
  --binary "$ASSET" \
  --harness "$PWD/dist/proxyma-client-harness.tar.gz" \
  --proxyma-client-vm-workflow "$PROXYMA_CLIENT_VM_WORKFLOW_ASSET" \
  --harness-type generic \
  --skill-dir "$SKILL_DIR" \
  --project-dir "$PROJECT_DIR" \
  --with-proxyma-client-vm-workflow
```

Windows PowerShell:

```powershell
$ProjectDir = (Get-Location).Path       # change this when needed
$BinDir = Join-Path $env:LOCALAPPDATA "Programs\Proxyma\bin"
$Asset = ".\dist\proxyma-client-$(& go env GOOS)-$(& go env GOARCH).exe"
$SkillDir = Join-Path $HOME ".hermes\skills"
$VmAsset = ".\dist\proxyma-client-vm-workflow-$(& go env GOOS)-$(& go env GOARCH).exe"

.\scripts\install-proxyma-client.ps1 `
  -Binary $Asset `
  -Harness ".\dist\proxyma-client-harness.tar.gz" `
  -ProxymaClientVMWorkflow $VmAsset `
  -HarnessType Generic `
  -SkillDir $SkillDir `
  -ProjectDir $ProjectDir `
  -WithProxymaClientVMWorkflow
```

The installer places `proxyma-client-vm-workflow` in the same binary directory as
`proxyma-client` when the opt-in flag is used. The source installation does not modify `PATH`. Add `$HOME/.local/bin` on
Linux or macOS, or `%LOCALAPPDATA%\Programs\Proxyma\bin` on Windows, to
`PATH`, then open a new terminal and restart Codex or Claude Code.

If the workflow was not installed through the opt-in installer, it can still
be installed manually in the same binary directory as the client. Linux or macOS:

```bash
install -m 0755 "dist/proxyma-client-vm-workflow-$(go env GOOS)-$(go env GOARCH)" \
  "$HOME/.local/bin/proxyma-client-vm-workflow"
proxyma-client-vm-workflow version
```

Windows PowerShell:

```powershell
$VmAsset = ".\dist\proxyma-client-vm-workflow-$(& go env GOOS)-$(& go env GOARCH).exe"
$VmPath = Join-Path $env:LOCALAPPDATA "Programs\Proxyma\bin\proxyma-client-vm-workflow.exe"
Copy-Item $VmAsset $VmPath -Force
& $VmPath version
```

Configure the workflow with the existing client configuration and keep its
database outside the tracked checkout:

```bash
PROJECT_DIR="$PWD"                         # change this to the installed project directory
VM_DB="/var/lib/proxyma-client-vulnerability-management/workflow.sqlite"
PROFILE="$PROJECT_DIR/harness/workflows/vulnerability-management/profiles/nessus-detailed.json"
PROXYMA_CONFIG="$PROJECT_DIR/harness/proxyma-client.json"
sudo install -d -m 0750 "$(dirname "$VM_DB")"
sudo chown "$USER":"$(id -gn)" "$(dirname "$VM_DB")"
proxyma-client-vm-workflow --db "$VM_DB" status
proxyma-client-vm-workflow --db "$VM_DB" --proxyma-config "$PROXYMA_CONFIG" doctor --check-proxyma
proxyma-client-vm-workflow --db "$VM_DB" import --profile "$PROFILE" --input /path/to/report.csv
```

See the [workflow README](../harness/workflows/vulnerability-management/README.md),
[Hermes prompt](../harness/workflows/vulnerability-management/prompt.md),
[cron example](../harness/workflows/vulnerability-management/cron.example),
and [workflow documentation](vulnerability-management-workflow.md#install-and-enable-the-workflow) for report
imports, access reconciliation, scheduled pulses, backups, and recovery. On
POSIX, the opt-in installer generates a project-local configured `cron` file;
review it and copy it into `crontab -e`. On Windows, configure equivalent
Task Scheduler actions.

After installation, first edit `harness/proxyma-client.json` and replace the
example `proxyma_base_url` value with the URL of the running Proxyma server.
The URL must be reachable from the workstation running `proxyma-client`; for a
local development server it may be `http://127.0.0.1:8080`. The exact JSON
layout and the remaining harness configuration steps are documented in
[Configure the harness](proxyma-client-installation-release.md#configure-the-harness).

Then copy `harness/agent-configuration/agent.example.json` to `agent.json`
and fill in the agent UUID and signing key created in the Proxyma GUI. The
example is included with the harness package; the real credential file is
local-only.

## Remove the source installation

Stop any Hermes workers before removing the installed components. Disable the
workflow's cron entries or Windows Task Scheduler jobs so they cannot start a
new worker while the installation is being removed. The detailed workflow
cleanup choices are documented in [workflow uninstallation](vulnerability-management-workflow.md#5-uninstall).

The source installation has two separate parts: executables installed in the
configured binary directory, and the source checkout/project harness. Remove
only the parts that are no longer needed. For a POSIX installation using the
variables from this guide:

```bash
PROJECT_DIR="$PWD"
BIN_DIR="$HOME/.local/bin"

rm -f "$BIN_DIR/proxyma-client"
rm -f "$BIN_DIR/proxyma-client-vm-workflow"
```

For a Windows PowerShell installation:

```powershell
Remove-Item -LiteralPath (Join-Path $BinDir "proxyma-client.exe") -Force
Remove-Item -LiteralPath (Join-Path $BinDir "proxyma-client-vm-workflow.exe") -Force
```

The `proxyma-client-vm-workflow` removal is needed only when the optional workflow was
installed. Removing these binaries does not remove the source checkout,
`dist/` build artifacts, the project harness, the workflow database, downloaded
reports, backups, Proxyma credentials, or Proxyma client state. Remove the
project harness/adapters only when the project no longer uses them. Keep the
source checkout and `dist/` unless you explicitly want to remove the build
checkout; deleting the checkout is independent from uninstalling the binaries.

### Optional workflow cleanup

Choose the cleanup level deliberately:

- **Safe cleanup:** remove the scheduled jobs and installed binaries, but
  preserve `workflow.sqlite`, reports, backups, and
  `harness/workflows/vulnerability-management/`. A later reinstall can then
  resume the existing workflow state.
- **Complete workflow purge:** back up the database first, then remove
  `harness/workflows/vulnerability-management/` and remove the workflow state
  directory only after explicit confirmation. This deletes remediation plans,
  audit history, report observations, downloaded reports, and Proxyma operation
  links. Follow the detailed [complete workflow purge guidance](vulnerability-management-workflow.md#5-uninstall)
  before doing so.

Treat the workflow database, reports, backups, and Proxyma client
configuration as deployment data, not source-installation binaries. Preserve
or remove them separately according to the retention and recovery requirements
of the deployment.

## After installation

The project layout, harness configuration, credential handling, validation
commands, and troubleshooting steps are shared with release installations:

- [Installed project layout](proxyma-client-installation-release.md#installed-project-layout)
- [Configure the harness](proxyma-client-installation-release.md#configure-the-harness)
- [Validate the installation](proxyma-client-installation-release.md#validate-the-installation)
- [Configuration discovery and troubleshooting](proxyma-client-installation-release.md#configuration-discovery-and-troubleshooting)

The harness retrieves target policy guidance lazily before the first command for
each target with `proxyma-client policy --target=<hostname-or-ip>`. It reuses the
guidance until the harness restarts; server-side command enforcement remains
authoritative.

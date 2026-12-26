# Use the Bash supplied by Git for Windows, even when WSL is first on PATH.
param(
    [Parameter(Mandatory, Position=0)]
    [ValidateSet('setup','start','stop','restart','doctor','tenant','key','revoke','backup','internal-setup','internal-journal-init','internal-journal-sync','internal-start','internal-stop','internal-restart','internal-doctor','internal-tenant','internal-key','internal-revoke','internal-backup','internal-backup-full','internal-restore','internal-apply','internal-list','internal-cert','internal-enable','internal-disable','internal-status','internal-reconcile','internal-scheduled-backup')]
    [string]$Action,
    [ValidatePattern('^relayinternal[0-9a-f]{20}$')][string]$ExpectedProject
)
$ErrorActionPreference = 'Stop'
$git = Get-Command git.exe -CommandType Application | Select-Object -First 1
$root = Split-Path -Parent (Split-Path -Parent $git.Source)
if ((Split-Path -Leaf $root) -eq 'mingw64') { $root = Split-Path -Parent $root }
$tools = Join-Path $root 'usr\bin'
$bash = Join-Path $tools 'bash.exe'
if (!(Test-Path -LiteralPath $bash -PathType Leaf)) {
    throw 'Expected Git for Windows with usr\bin\bash.exe. Use Git Bash from the repository root instead.'
}
$previous = $env:Path
$saved = @{}
foreach ($name in 'RELAY_EXPECTED_PROJECT','RELAY_BACKUP_DIR','RELAY_BACKUP_CERT','DOCKER_CONTEXT') {
    $saved[$name] = [Environment]::GetEnvironmentVariable($name)
}
Push-Location -LiteralPath $PSScriptRoot
try {
    $env:Path = "$tools;$root\mingw64\bin;$previous"
    if ($ExpectedProject -or $Action -in 'internal-enable','internal-disable','internal-status','internal-scheduled-backup','internal-reconcile') {
        $lines = @(Get-Content -LiteralPath '.relay-internal/compose.env' | Where-Object { $_ -match '^COMPOSE_PROJECT_NAME=' })
        if ($lines.Count -ne 1 -or $lines[0] -cnotmatch '^COMPOSE_PROJECT_NAME=(relayinternal[0-9a-f]{20})$') { throw 'Invalid project' }
        $project = $Matches[1]
        if ($ExpectedProject -and $ExpectedProject -cne $project) { throw 'Scheduled project mismatch' }
        $env:RELAY_EXPECTED_PROJECT = $project
        $env:DOCKER_CONTEXT = 'desktop-linux'
        if ($Action -eq 'internal-status' -and (Test-Path .relay-internal/laptop-enabled)) {
            & "$PSScriptRoot\deploy\laptop\tasks.ps1" -Action status
            if (!(Get-Process -Name 'Docker Desktop' -ErrorAction SilentlyContinue)) {
                Write-Output 'Docker Desktop closed. Relay is waiting for manual startup.'
                if (Test-Path .relay-internal/backup-due) { Write-Output 'Backup deferred.' }
                exit 0
            }
        }
        if ($Action -in 'internal-scheduled-backup','internal-reconcile') {
            if (!(Test-Path .relay-internal/laptop-enabled) -or (Test-Path .relay-internal/paused)) {
                Write-Output 'Automation inactive'
                exit 0
            }
            $pending = '.relay-internal/backup-due'
            if ($Action -eq 'internal-scheduled-backup') {
                [IO.File]::WriteAllText((Join-Path $PSScriptRoot $pending), $project)
            }
            # Never launch Docker Desktop. Avoid even invoking the CLI when closed.
            $engine = $null
            if (Get-Process -Name 'Docker Desktop' -ErrorAction SilentlyContinue) {
                try { $engine = docker.exe info --format '{{.OSType}}' 2>$null } catch { $engine = $null }
            }
            if ($engine -ne 'linux' -or $LASTEXITCODE -ne 0) {
                Write-Output 'Docker inactive. Waiting for the next scheduled check.'
                exit 0
            }
        }
        if ($Action -in 'internal-enable','internal-scheduled-backup' -or
            ($Action -eq 'internal-status' -and (Test-Path .relay-internal/laptop-enabled))) {
            . "$PSScriptRoot\deploy\laptop\storage.ps1"
        }
    }
    & $bash deploy/local/relay.sh $Action.ToLowerInvariant()
    $code = $LASTEXITCODE
    if ($code -eq 0 -and $ExpectedProject -and $Action -eq 'internal-reconcile' -and
        (Test-Path -LiteralPath $pending) -and !(Test-Path .relay-internal/paused)) {
        . "$PSScriptRoot\deploy\laptop\storage.ps1"
        & $bash deploy/local/relay.sh internal-scheduled-backup
        $code = $LASTEXITCODE
    }
} finally {
    foreach ($name in $saved.Keys) { [Environment]::SetEnvironmentVariable($name, $saved[$name]) }
    $env:Path = $previous
    Pop-Location
}
exit $code

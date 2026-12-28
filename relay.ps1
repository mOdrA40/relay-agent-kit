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
# Task Scheduler may skip a trigger entirely during sleep or logout. Count
# completed local 03:00 slots, not intervals of 24 hours since the last run.
function Test-RelayBackupDue([string]$State, [datetime]$Now, [bool]$Requested) {
    $slot = $Now.Date.AddHours(3)
    if ($Now -lt $slot) { $slot = $slot.AddDays(-1) }
    $receipt = Join-Path $State 'last-backup'
    if (!(Test-Path -LiteralPath $receipt)) {
        $enabled = Get-Item -LiteralPath (Join-Path $State 'laptop-enabled')
        return $Requested -or $enabled.LastWriteTime -le $slot
    }
    $item = Get-Item -Force -LiteralPath $receipt
    if ($item.PSIsContainer -or $item.Length -gt 512 -or ($item.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
        throw 'Unsafe backup receipt'
    }
    $line = [IO.File]::ReadAllText($receipt).Trim()
    if ($line -cnotmatch '^([0-9]{1,12}) [0-9a-f]{64} internal-[a-zA-Z0-9-]+\.tar$') {
        throw 'Invalid backup receipt'
    }
    $completed = [long]$Matches[1]
    if ($completed -gt ([DateTimeOffset]$Now).ToUnixTimeSeconds()) { throw 'Backup receipt is in the future' }
    return $completed -lt ([DateTimeOffset]$slot).ToUnixTimeSeconds()
}

function Open-RelayBackupGuard([string]$State) {
    $path = Join-Path $State 'backup-scheduler.lock'
    foreach ($item in @($State, $path, (Join-Path $State 'laptop-enabled'), (Join-Path $State 'backup-due'))) {
        if ((Test-Path -LiteralPath $item) -and ((Get-Item -Force -LiteralPath $item).Attributes -band [IO.FileAttributes]::ReparsePoint)) {
            throw 'Unsafe automation path'
        }
    }
    try { return [IO.File]::Open($path, 'OpenOrCreate', 'ReadWrite', 'None') }
    catch [IO.IOException] {
        # Sharing violation only. Other I/O failures must stay visible.
        if (($_.Exception.HResult -band 0xffff) -ne 32) { throw }
        return $null
    }
}

$backupGuard = $null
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
            $stateDir = Join-Path $PSScriptRoot '.relay-internal'
            $pending = Join-Path $stateDir 'backup-due'
            # Both task names share this OS handle until the Bash action exits.
            # A process exit releases it even if the empty file remains.
            $backupGuard = Open-RelayBackupGuard $stateDir
            if (!$backupGuard) { Write-Output 'Automation already running'; exit 0 }
            $requested = Test-Path -LiteralPath $pending
            $manual = !$ExpectedProject -and $Action -eq 'internal-scheduled-backup'
            if ($requested) {
                $marker = Get-Item -Force -LiteralPath $pending
                if ($marker.PSIsContainer -or $marker.Length -gt 128) { throw 'Invalid pending backup' }
                $owner = [IO.File]::ReadAllText($pending).Trim()
                if ($owner -cnotin @($project, "manual-$project")) { throw 'Foreign pending backup' }
                $manual = $manual -or $owner -ceq "manual-$project"
            }
            if ($Action -eq 'internal-scheduled-backup') {
                if (!$manual -and !(Test-RelayBackupDue $stateDir (Get-Date) $true)) {
                    if ($requested) { Remove-Item -LiteralPath $pending }
                    Write-Output 'Scheduled backup already completed'
                    exit 0
                }
                if (!$requested -or ($manual -and $owner -ceq $project)) {
                    $request = if ($manual) { "manual-$project" } else { $project }
                    [IO.File]::WriteAllText($pending, $request)
                }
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
        (Test-Path .relay-internal/laptop-enabled) -and !(Test-Path .relay-internal/paused)) {
        # Decide after recovery. A broken receipt must not prevent startup.
        if ($manual -or (Test-RelayBackupDue $stateDir (Get-Date) $requested)) {
            if (!$requested) { [IO.File]::WriteAllText($pending, $project) }
            . "$PSScriptRoot\deploy\laptop\storage.ps1"
            & $bash deploy/local/relay.sh internal-scheduled-backup
            $code = $LASTEXITCODE
        } elseif ($requested) {
            # A crash may leave the marker after publishing the verified receipt.
            Remove-Item -LiteralPath $pending
        }
    }
} finally {
    if ($backupGuard) { $backupGuard.Dispose() }
    foreach ($name in $saved.Keys) { [Environment]::SetEnvironmentVariable($name, $saved[$name]) }
    $env:Path = $previous
    Pop-Location
}
exit $code

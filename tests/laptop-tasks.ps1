# Test Windows' actual task XML generator with an in-memory registration sink.
$ErrorActionPreference = 'Stop'
# Load before defining mocks. Windows PowerShell otherwise auto-imports the
# cmdlets into the top-level -File scope when generating the first trigger.
Import-Module ScheduledTasks
$checkout = Split-Path -Parent $PSScriptRoot
$temporary = [IO.Path]::GetFullPath([IO.Path]::GetTempPath())
$rootPath = Join-Path $temporary ("Relay schedule " + [guid]::NewGuid().ToString('N'))
$folderPath = Join-Path $rootPath 'deploy\laptop'
$testFile = Join-Path $folderPath 'tasks.ps1'
$testEnv = Join-Path $rootPath '.relay-internal\compose.env'
$fixture = 'relayinternal0123456789abcdef0123'
$jobs = @{}
$xmlByName = @{}
$updates = [Collections.Generic.List[string]]::new()

function Get-ScheduledTask { param($TaskPath) $jobs.Values }
function Set-ScheduledTask {
    param($TaskPath, $TaskName, $Settings)
    if ($TaskPath -ne "\Relay-$fixture\" -or $TaskName -ne "Relay-$fixture-Watchdog" -or
        $Settings.ExecutionTimeLimit -ne 'PT6H') { throw 'Unexpected task update' }
    $updates.Add($TaskName)
    $jobs[$TaskName].Settings = $Settings
}
function Get-ScheduledTaskInfo {
    param($TaskPath, $TaskName)
    if (!$jobs.ContainsKey($TaskName)) { throw 'Unknown task' }
    [pscustomobject]@{ LastTaskResult = 0 }
}
function Unregister-ScheduledTask {
    param($TaskPath, $TaskName, [switch]$Confirm)
    if ($TaskPath -ne "\Relay-$fixture\" -or $Confirm) { throw 'Unexpected removal' }
    $jobs.Remove($TaskName)
}
function New-Object {
    param($ComObject)
    if ($ComObject -ne 'Schedule.Service') { throw 'Unexpected COM object' }
    $sink = [pscustomobject]@{ Jobs = $jobs; XmlByName = $xmlByName }
    $sink | Add-Member ScriptMethod Connect {}
    $sink | Add-Member ScriptMethod GetFolder { return $this }
    $sink | Add-Member ScriptMethod RegisterTask {
        param($name, $xml, $flags, $sid, $password, $logonType, $acl)
        if ($flags -ne 2 -or $logonType -ne 3 -or $password -or $acl -or $this.Jobs.ContainsKey($name)) {
            throw 'Expected password-free create-only registration'
        }
        $taskXml = ([xml]$xml).Task
        $principal = $taskXml.Principals.Principal
        if ($principal.UserId -ne $sid -or $principal.LogonType -ne 'InteractiveToken' -or
            $principal.RunLevel -ne 'LeastPrivilege' -or $xml.Contains('fake-credential')) {
            throw 'Unexpected task privileges or leaked credential'
        }
        $command = $taskXml.Actions.Exec
        $this.XmlByName[$name] = $taskXml
        $this.Jobs[$name] = [pscustomobject]@{
            TaskName = $name; TaskPath = "\Relay-$fixture\"; Description = $taskXml.RegistrationInfo.Description
            Principal = [pscustomobject]@{ UserId = $sid; RunLevel = 'Limited'; LogonType = 'Interactive' }
            Settings = [pscustomobject]@{ Enabled = $true; ExecutionTimeLimit = $taskXml.Settings.ExecutionTimeLimit }
            Actions = @([pscustomobject]@{
                Execute = $command.Command; WorkingDirectory = $command.WorkingDirectory; Arguments = $command.Arguments
            })
        }
    }
    return $sink
}
function Assert-Rejected {
    param($Action)
    try { & $testFile -Action $Action | Out-Null } catch { return }
    throw "Expected refusal for $Action"
}

try {
    $null = New-Item -ItemType Directory -Path $folderPath
    $null = New-Item -ItemType Directory -Path (Join-Path $rootPath 'bin')
    $null = New-Item -ItemType File -Path (Join-Path $rootPath 'bin\relay-laptop.exe')
    $null = New-Item -ItemType Directory -Path (Join-Path $rootPath '.relay-internal')
    Copy-Item -LiteralPath (Join-Path $checkout 'deploy\laptop\tasks.ps1') -Destination $testFile
    Set-Content -LiteralPath (Join-Path $rootPath 'relay.ps1') -Value '# fixture'
    Set-Content -LiteralPath $testEnv -Value @("COMPOSE_PROJECT_NAME=$fixture", 'API_PASSWORD=fake-credential')
    Assert-Rejected status
    & $testFile -Action install | Out-Null
    & $testFile -Action install | Out-Null
    & $testFile -Action status | Out-Null
    $watch = $xmlByName["Relay-$fixture-Watchdog"]
    $backup = $xmlByName["Relay-$fixture-Backup"]
    if ($jobs.Count -ne 2 -or $watch.Triggers.LogonTrigger -or
        $watch.Settings.ExecutionTimeLimit -ne 'PT6H' -or $backup.Settings.ExecutionTimeLimit -ne 'PT6H' -or
        $watch.Triggers.TimeTrigger.Repetition.Interval -ne 'PT5M' -or
        $watch.Triggers.TimeTrigger.Repetition.Duration -or
        $backup.Triggers.CalendarTrigger.ScheduleByDay.DaysInterval -ne '1' -or
        ([datetime]$backup.Triggers.CalendarTrigger.StartBoundary).ToLocalTime().Hour -ne 3 -or
        $backup.Settings.StartWhenAvailable -ne 'true' -or
        $backup.Settings.RestartOnFailure.Count -ne 2 -or
        $watch.Actions.Exec.Command -notlike '*\relay-laptop.exe' -or
        $backup.Actions.Exec.Command -notlike '*\relay-laptop.exe' -or
        $backup.Actions.Exec.Arguments -notlike "*internal-scheduled-backup $fixture" -or
        $watch.Actions.Exec.Arguments -notlike "*internal-reconcile $fixture") {
        throw 'Unexpected schedule or invocation'
    }
    $backupJob = $jobs["Relay-$fixture-Backup"]
    $watchJob = $jobs["Relay-$fixture-Watchdog"]
    $watchJob.Settings.ExecutionTimeLimit = 'PT15M'
    Assert-Rejected status
    $backupJob.Actions[0].Arguments = 'foreign'
    Assert-Rejected install
    if ($updates.Count -ne 0) { throw 'Partial update before ownership checks' }
    $backupJob.Actions[0].Arguments = $backup.Actions.Exec.Arguments
    & $testFile -Action install | Out-Null
    & $testFile -Action install | Out-Null
    if ($updates.Count -ne 1 -or $watchJob.Settings.ExecutionTimeLimit -ne 'PT6H') {
        throw 'Legacy watchdog upgrade not idempotent'
    }
    $backupJob.Settings.Enabled = $false
    Assert-Rejected status
    $backupJob.Settings.Enabled = $true
    $backupJob.Actions[0].Arguments = 'foreign'
    Assert-Rejected install
    Assert-Rejected remove
    if ($jobs.Count -ne 2) { throw 'Partial removal' }
    $backupJob.Actions[0].Arguments = $backup.Actions.Exec.Arguments
    & $testFile -Action remove
    & $testFile -Action remove
    if ($jobs.Count -ne 0) { throw 'Removal failed' }
    # Use temporary Windows ACLs and the same OpenSSL as the real dispatcher.
    $profileDir = $env:USERPROFILE
    $appDir = $env:LOCALAPPDATA
    $previousCert = $env:RELAY_BACKUP_CERT
    $previousArchive = $env:RELAY_BACKUP_DIR
    $root = Split-Path -Parent (Split-Path -Parent (Get-Command git.exe -CommandType Application | Select-Object -First 1).Source)
    if ((Split-Path -Leaf $root) -eq 'mingw64') { $root = Split-Path -Parent $root }
    $storage = Join-Path $checkout 'deploy\laptop\storage.ps1'
    $project = $fixture
    Push-Location -LiteralPath $rootPath
    try {
        $env:USERPROFILE = $rootPath
        $env:LOCALAPPDATA = $rootPath
        $Action = 'internal-enable'
        & $storage
        $Action = 'internal-status'
        & $storage
        $Action = 'internal-scheduled-backup'
        & $storage
        $wrongKey = Join-Path $rootPath ".relay-recovery-$fixture\recipient.key"
        & (Join-Path $root 'mingw64\bin\openssl.exe') genrsa -out $wrongKey 2048
        if ($LASTEXITCODE -ne 0) { throw 'Fixture key generation failed' }
        foreach ($Action in 'internal-scheduled-backup','internal-status','internal-reconcile') {
            try { & $storage } catch {
                if ($_.Exception.Message -eq 'Recovery certificate and key do not match') { continue }
                throw
            }
            throw 'Accepted a recovery key mismatch'
        }
    } finally {
        $env:USERPROFILE = $profileDir
        $env:LOCALAPPDATA = $appDir
        $env:RELAY_BACKUP_CERT = $previousCert
        $env:RELAY_BACKUP_DIR = $previousArchive
        Pop-Location
    }
    # Exercise the real PowerShell dispatcher in a temporary checkout.
    # Do not touch the host daemon, task registration or recovery material.
    $entry = Join-Path $rootPath 'relay.ps1'
    Copy-Item -LiteralPath (Join-Path $checkout 'relay.ps1') -Destination $entry -Force
    $local = New-Item -ItemType Directory -Path (Join-Path $rootPath 'deploy\local')
    Set-Content (Join-Path $folderPath 'storage.ps1') -Value '# fixture'
    [IO.File]::WriteAllText((Join-Path $local.FullName 'relay.sh'), @'
echo "$1" >> actions
if [[ $1 == internal-scheduled-backup && -e fail-backup ]]; then exit 23; fi
'@.Replace("`r", ''))
    $private = Split-Path -Parent $testEnv
    $enabled = Join-Path $private 'laptop-enabled'
    $null = New-Item -ItemType File -Path $enabled
    $calls = Join-Path $rootPath 'actions'
    $due = Join-Path $private 'backup-due'
    $receipt = Join-Path $private 'last-backup'
    $pause = Join-Path $private 'paused'
    $failed = Join-Path $rootPath 'fail-backup'
    function Set-FixtureReceipt([long]$Timestamp) {
        $digest = 'a' * 64
        [IO.File]::WriteAllText($receipt, "$Timestamp $digest internal-20261227T123456Z-test.tar`n")
    }
    function Assert-FixtureActions([string]$Expected) {
        $actual = ''
        if (Test-Path -LiteralPath $calls) { $actual = (Get-Content -LiteralPath $calls) -join ',' }
        if ($actual -cne $Expected) { throw "Dispatcher expected [$Expected], observed [$actual]" }
        if (Test-Path -LiteralPath $calls) { Remove-Item -LiteralPath $calls }
    }
    $probe = @{ active = $false; unexpected = $false }
    function Get-Process { if ($probe.active) { 'desktop' } }
    function docker.exe {
        if (!$probe.active -or $args[0] -ne 'info') { $probe.unexpected = $true }
        $global:LASTEXITCODE = 0
        'linux'
    }
    & $entry internal-reconcile -ExpectedProject $fixture
    & $entry internal-scheduled-backup -ExpectedProject $fixture
    if ($probe.unexpected -or (Test-Path $calls) -or !(Test-Path $due)) { throw 'Offline task activated Docker or lost backup' }
    $probe.active = $true
    & $entry internal-reconcile -ExpectedProject $fixture
    if ($probe.unexpected) { throw 'Unexpected Docker command during deferred backup' }
    # The Bash stand-in only records actions. Simulate successful completion
    # by removing the pending marker before testing a fresh installation.
    Assert-FixtureActions 'internal-reconcile,internal-scheduled-backup'
    Remove-Item -LiteralPath $due
    & $entry internal-reconcile -ExpectedProject $fixture
    Assert-FixtureActions 'internal-reconcile'
    if (Test-Path -LiteralPath $due) { throw 'New installation replayed a slot before activation' }

    # Windows missed the entire trigger, so there is no pending marker.
    # Even several missed days must coalesce into one backup after readiness.
    Set-FixtureReceipt ([DateTimeOffset]::Now.AddDays(-3).ToUnixTimeSeconds())
    $null = New-Item -ItemType File -Path $pause
    & $entry internal-reconcile -ExpectedProject $fixture
    & $entry internal-scheduled-backup -ExpectedProject $fixture
    Remove-Item -LiteralPath $pause
    Remove-Item -LiteralPath $enabled
    & $entry internal-reconcile -ExpectedProject $fixture
    & $entry internal-scheduled-backup -ExpectedProject $fixture
    $null = New-Item -ItemType File -Path $enabled
    $foreign = 'relayinternal00000000000000000000'
    $rejected = $false
    try { & $entry internal-reconcile -ExpectedProject $foreign } catch {
        if ($_.Exception.Message -cne 'Scheduled project mismatch') { throw }
        $rejected = $true
    }
    Assert-FixtureActions ''
    if (!$rejected -or (Test-Path -LiteralPath $due)) { throw 'Inactive or foreign project enqueued work' }
    $guard = [IO.File]::Open((Join-Path $private 'backup-scheduler.lock'), 'OpenOrCreate', 'ReadWrite', 'None')
    try {
        foreach ($jobAction in 'internal-reconcile','internal-scheduled-backup') {
            & $entry $jobAction -ExpectedProject $fixture
            if ($LASTEXITCODE -ne 0) { throw 'Contending task failed instead of yielding' }
        }
        Assert-FixtureActions ''
        if (Test-Path -LiteralPath $due) { throw 'Contending task published a request' }
    } finally { $guard.Dispose() }
    [IO.File]::WriteAllText($due, $foreign)
    $rejected = $false
    try {
        & $entry internal-reconcile -ExpectedProject $fixture
        $rejected = $LASTEXITCODE -ne 0
    } catch { $rejected = $true }
    if (!$rejected -or [IO.File]::ReadAllText($due) -cne $foreign) { throw 'Foreign pending request adopted' }
    Assert-FixtureActions ''
    Remove-Item -LiteralPath $due
    $null = New-Item -ItemType File -Path $failed
    & $entry internal-reconcile -ExpectedProject $fixture
    if ($LASTEXITCODE -eq 0 -or !(Test-Path -LiteralPath $due)) { throw 'Failed catch-up lost pending work' }
    Assert-FixtureActions 'internal-reconcile,internal-scheduled-backup'
    Remove-Item -LiteralPath $failed
    & $entry internal-reconcile -ExpectedProject $fixture
    if ($LASTEXITCODE -ne 0) { throw 'Catch-up retry failed' }
    Assert-FixtureActions 'internal-reconcile,internal-scheduled-backup'

    # Simulate termination between publishing last-backup and clearing
    # backup-due. Neither a delayed task nor the watchdog may back up twice.
    Set-FixtureReceipt ([DateTimeOffset]::Now.ToUnixTimeSeconds())
    & $entry internal-reconcile -ExpectedProject $fixture
    & $entry internal-scheduled-backup -ExpectedProject $fixture
    Assert-FixtureActions 'internal-reconcile'
    if (Test-Path -LiteralPath $due) { throw 'Already fulfilled request still pending' }

    # Freeze the caller's local clock without exposing a clock override to operators.
    $clock = [datetime]::new(2026, 12, 29, 2, 59, 59, [DateTimeKind]::Local)
    function Get-Date { $clock }
    Set-FixtureReceipt ([DateTimeOffset]$clock).ToUnixTimeSeconds()
    & $entry internal-reconcile -ExpectedProject $fixture
    Assert-FixtureActions 'internal-reconcile'
    $clock = $clock.AddSeconds(1)
    & $entry internal-reconcile -ExpectedProject $fixture
    Assert-FixtureActions 'internal-reconcile,internal-scheduled-backup'
    Set-FixtureReceipt ([DateTimeOffset]$clock).ToUnixTimeSeconds()
    & $entry internal-reconcile -ExpectedProject $fixture
    Assert-FixtureActions 'internal-reconcile'
    if (Test-Path -LiteralPath $due) { throw 'Boundary receipt did not satisfy 03:00' }
    foreach ($expectedError in 'Invalid backup receipt','Backup receipt is in the future') {
        if ($expectedError -eq 'Invalid backup receipt') {
            [IO.File]::WriteAllText($receipt, 'corrupt')
        } else {
            Set-FixtureReceipt (([DateTimeOffset]$clock).ToUnixTimeSeconds() + 1)
        }
        $rejected = $false
        try { & $entry internal-reconcile -ExpectedProject $fixture } catch {
            if ($_.Exception.Message -cne $expectedError) { throw }
            $rejected = $true
        }
        Assert-FixtureActions 'internal-reconcile'
        if (!$rejected -or (Test-Path -LiteralPath $due)) { throw "Expected $expectedError after recovery" }
    }
    Set-FixtureReceipt ([DateTimeOffset]$clock).ToUnixTimeSeconds()
    [IO.File]::WriteAllText($due, $fixture)
    $probe.active = $false
    & $entry internal-scheduled-backup
    Assert-FixtureActions ''
    $probe.active = $true
    & $entry internal-reconcile -ExpectedProject $fixture
    Assert-FixtureActions 'internal-reconcile,internal-scheduled-backup'
    Remove-Item -LiteralPath $due
    & $entry internal-scheduled-backup
    Assert-FixtureActions 'internal-scheduled-backup'
    if ($probe.unexpected) { throw 'Dispatcher unexpectedly contacted Docker' }
    Write-Output 'Missed trigger, retry, duplicate suppression, pause and manual backup checks passed'
    Add-Content -LiteralPath $testEnv -Value "COMPOSE_PROJECT_NAME=$fixture"
    Assert-Rejected install
    Write-Output 'Task generation, ownership, identity checks, scheduler settings and removal passed'
} finally {
    $resolved = [IO.Path]::GetFullPath($rootPath)
    if ($resolved -eq $rootPath -and (Split-Path -Parent $resolved) -eq $temporary.TrimEnd('\') -and
        (Split-Path -Leaf $resolved) -match '^Relay schedule [a-f0-9]{32}$') {
        Remove-Item -LiteralPath $resolved -Recurse -Force
    }
}

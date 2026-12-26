# Windows only. Tasks run in the current user's interactive session.
param(
    [Parameter(Mandatory)]
    [ValidateSet('install', 'remove', 'status')]
    [string]$Action
)
$ErrorActionPreference = 'Stop'
$root = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '..\..')).Path
$scriptFile = Join-Path $root 'relay.ps1'
$state = Join-Path $root '.relay-internal'
$config = Join-Path $state 'compose.env'
foreach ($path in @($state, $config, $scriptFile)) {
    if ((Get-Item -LiteralPath $path -Force).Attributes -band [IO.FileAttributes]::ReparsePoint) {
        throw 'Unsafe managed installation path'
    }
}
$lines = @(Get-Content -LiteralPath $config | Where-Object { $_ -match '^COMPOSE_PROJECT_NAME=' })
if ($lines.Count -ne 1 -or $lines[0] -cnotmatch '^COMPOSE_PROJECT_NAME=(relayinternal[0-9a-f]{20})$') {
    throw 'Invalid internal project identity'
}
$project = $Matches[1]
$identity = [Security.Principal.WindowsIdentity]::GetCurrent()
$sid = $identity.User.Value
$executable = Join-Path $root 'bin\relay-laptop.exe'
$roles = [ordered]@{ Watchdog = 'internal-reconcile'; Backup = 'internal-scheduled-backup' }
$tasks = @()
$taskPath = "\Relay-$project\"
$registered = @(Get-ScheduledTask | Where-Object TaskPath -eq $taskPath)

# Validate both names before making changes. A checkout moved or restored
# under another identity must never adopt or remove an unrelated task.
foreach ($role in $roles.Keys) {
    $name = "Relay-$project-$role"
    $description = "Relay internal $project $role for $sid"
    $arguments = '{0} {1}' -f $roles[$role], $project
    $existing = $registered | Where-Object { $_.TaskName -eq $name }
    if ($existing) {
        $principal = $existing.Principal
        $user = $principal.UserId
        if ($user -notin @($sid, $identity.Name, ($identity.Name -split '\\')[-1]) -or
            $principal.RunLevel -ne 'Limited' -or $principal.LogonType -ne 'Interactive' -or
            $existing.Description -cne $description -or @($existing.Actions).Count -ne 1 -or
            $existing.Actions[0].WorkingDirectory -ne $root -or
            $existing.Actions[0].Execute -ne $executable -or
            $existing.Actions[0].Arguments -cne $arguments) {
            throw "Refusing foreign or modified task $name"
        }
    }
    $tasks += [pscustomobject]@{
        Name = $name; Description = $description; Role = $role
        Arguments = $arguments; Existing = $existing
    }
}

if ($Action -eq 'remove') {
    foreach ($task in $tasks) {
        if ($task.Existing) {
            Unregister-ScheduledTask -TaskPath $taskPath -TaskName $task.Name -Confirm:$false
        }
    }
    return
}

if ($Action -eq 'install') {
    if (!(Test-Path -LiteralPath $executable -PathType Leaf)) { throw 'Build bin\relay-laptop.exe first.' }
    $service = New-Object -ComObject Schedule.Service
    $service.Connect()
    try { $folder = $service.GetFolder($taskPath.TrimEnd('\')) } catch [IO.FileNotFoundException] { $folder = $service.GetFolder('\').CreateFolder("Relay-$project") }
    $principal = New-ScheduledTaskPrincipal -UserId $sid -LogonType Interactive -RunLevel Limited
    foreach ($task in $tasks) {
        if ($task.Existing) {
            # Both actions may perform a full backup. Only migrate the known
            # old timeout, preserving all other settings, triggers and actions.
            if ($task.Role -eq 'Watchdog' -and $task.Existing.Settings.ExecutionTimeLimit -eq 'PT15M') {
                $settings = $task.Existing.Settings
                $settings.ExecutionTimeLimit = 'PT6H'
                $null = Set-ScheduledTask -TaskPath $taskPath -TaskName $task.Name -Settings $settings
            }
            continue
        }
        $command = New-ScheduledTaskAction -Execute $executable -Argument $task.Arguments -WorkingDirectory $root
        $options = @{
            AllowStartIfOnBatteries = $true
            DontStopIfGoingOnBatteries = $true
            StartWhenAvailable = $true
            MultipleInstances = 'IgnoreNew'
            ExecutionTimeLimit = New-TimeSpan -Hours 6
        }
        $now = Get-Date
        if ($task.Role -eq 'Watchdog') {
            $triggers = @(
                New-ScheduledTaskTrigger -Once -At $now.AddMinutes(5) -RepetitionInterval (New-TimeSpan -Minutes 5)
            )
        } else {
            $start = $now.Date.AddHours(3)
            if ($start -le $now) { $start = $start.AddDays(1) }
            $triggers = @(New-ScheduledTaskTrigger -Daily -At $start)
            $options.RestartCount = 2
            $options.RestartInterval = New-TimeSpan -Minutes 15
        }
        $settings = New-ScheduledTaskSettingsSet @options
        $definition = New-ScheduledTask -Principal $principal -Action $command -Trigger $triggers -Settings $settings -Description $task.Description
        # The exporter may shorten the account to an unqualified username.
        [xml]$xml = Export-ScheduledTask -InputObject $definition
        $xml.Task.Principals.Principal.UserId = $sid
        # TASK_CREATE (2), TASK_LOGON_INTERACTIVE_TOKEN (3). Create-only is
        # atomic even if another process claimed the name since preflight.
        $null = $folder.RegisterTask($task.Name, $xml.OuterXml, 2, $sid, $null, 3, $null)
    }
    $registered = @(Get-ScheduledTask | Where-Object TaskPath -eq $taskPath)
}

$missing = $false
foreach ($task in $tasks) {
    $current = $registered | Where-Object { $_.TaskName -eq $task.Name }
    if (!$current -or !$current.Settings.Enabled) {
        $missing = $true
        Write-Output "$($task.Name) missing or disabled"
        continue
    }
    if ($current.Settings.ExecutionTimeLimit -ne 'PT6H') {
        throw "Unexpected execution time limit for $($task.Name). Run tasks.ps1 install to upgrade a legacy Watchdog."
    }
    $info = Get-ScheduledTaskInfo -TaskPath $taskPath -TaskName $task.Name
    $last = if ($info.LastTaskResult -eq 267011) { 'not run yet' } else {
        "$($info.LastRunTime) result=$($info.LastTaskResult)"
    }
    Write-Output "$($task.Name) $($current.State) next=$($info.NextRunTime) last=$last"
}
if ($missing) { throw 'Incomplete Relay task registration' }

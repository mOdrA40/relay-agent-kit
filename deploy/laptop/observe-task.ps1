param([Parameter(Mandatory)][ValidateSet('install','status','run','remove')][string]$Action)
$ErrorActionPreference = 'Stop'
$root = (Resolve-Path "$PSScriptRoot/../..").Path
$state = Join-Path $root '.relay-internal'
$exe = Join-Path $root 'bin\relay-observe.exe'
$owner = [Security.Principal.WindowsIdentity]::GetCurrent()
$sid = $owner.User.Value
Push-Location -LiteralPath $root
try { & "$root/deploy/local/privacy.ps1" -Fresh no -State '.relay-internal' } finally { Pop-Location }
$names = @(Get-Content -LiteralPath "$state/compose.env" | Where-Object { $_ -match '^COMPOSE_PROJECT_NAME=' })
if ($names.Count -ne 1 -or $names[0] -cnotmatch '^COMPOSE_PROJECT_NAME=(relayinternal[0-9a-f]{20})$') {
    throw 'Invalid installation identity'
}
$project = $Matches[1]
$path = "\Relay-$project\"
$name = "Relay-$project-Observer"
$description = "Relay local observer $project for $sid"
$existing = Get-ScheduledTask | Where-Object { $_.TaskPath -eq $path -and $_.TaskName -eq $name }
if ($existing) {
    $principal = $existing.Principal
    if ($principal.UserId -notin @($sid,$owner.Name,($owner.Name -split '\\')[-1]) -or
        $principal.RunLevel -ne 'Limited' -or $principal.LogonType -ne 'Interactive' -or
        $existing.Description -cne $description -or @($existing.Actions).Count -ne 1 -or
        $existing.Actions[0].Execute -ne $exe -or $existing.Actions[0].WorkingDirectory -ne $root -or
        $existing.Actions[0].Arguments -cne $project) { throw 'Foreign or changed task' }
    if ($Action -eq 'remove') {
        if ($existing.State -eq 'Running') { throw 'Wait for observer to finish' }
        Unregister-ScheduledTask -TaskPath $path -TaskName $name -Confirm:$false
        return
    }
} elseif ($Action -eq 'install') {
    foreach ($file in @($exe,"$root/deploy/laptop/observe.ps1","$root/deploy/laptop/metrics.ps1",
        "$root/tests/integration/soak.sh","$state/laptop-enabled")) {
        if (!(Test-Path -LiteralPath $file -PathType Leaf) -or
            ((Get-Item -LiteralPath $file -Force).Attributes -band [IO.FileAttributes]::ReparsePoint)) {
            throw 'Observer input missing or unsafe'
        }
    }
    $service = New-Object -ComObject Schedule.Service
    $service.Connect()
    $folder = $service.GetFolder($path.TrimEnd('\'))
    $principal = New-ScheduledTaskPrincipal -UserId $sid -LogonType Interactive -RunLevel Limited
    $command = New-ScheduledTaskAction -Execute $exe -Argument $project -WorkingDirectory $root
    # Offset from the watchdog to avoid sampling an ordinary recovery cycle.
    $watch = Get-ScheduledTaskInfo -TaskPath $path -TaskName "Relay-$project-Watchdog"
    $start = $watch.NextRunTime.AddMinutes(2)
    if ($start -le (Get-Date) -or $start -gt (Get-Date).AddMinutes(8)) { throw 'Check watchdog schedule' }
    $trigger = New-ScheduledTaskTrigger -Once -At $start -RepetitionInterval (New-TimeSpan -Minutes 15)
    $options = New-ScheduledTaskSettingsSet -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -StartWhenAvailable -MultipleInstances IgnoreNew -ExecutionTimeLimit (New-TimeSpan -Minutes 13)
    $definition = New-ScheduledTask -Principal $principal -Action $command -Trigger $trigger -Settings $options -Description $description
    [xml]$xml = Export-ScheduledTask -InputObject $definition
    $xml.Task.Principals.Principal.UserId = $sid
    $null = $folder.RegisterTask($name,$xml.OuterXml,2,$sid,$null,3,$null)
} else { throw 'Observer not installed' }
$task = Get-ScheduledTask -TaskPath $path -TaskName $name
if (!$task.Settings.Enabled -or $task.Settings.MultipleInstances -ne 'IgnoreNew' -or
    $task.Settings.ExecutionTimeLimit -ne 'PT13M' -or $task.Triggers.Count -ne 1 -or
    $task.Triggers[0].Repetition.Interval -ne 'PT15M') { throw 'Review observer schedule' }
if ($Action -eq 'run') { Start-ScheduledTask -TaskPath $path -TaskName $name }
Get-ScheduledTaskInfo -TaskPath $path -TaskName $name | Select-Object TaskName,LastRunTime,LastTaskResult,NextRunTime

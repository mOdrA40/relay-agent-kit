$ErrorActionPreference = 'Stop'
. "$PSScriptRoot/../deploy/laptop/observe.ps1"
$dir = Join-Path ([IO.Path]::GetTempPath()) ("relay-observer-" + [guid]::NewGuid().ToString('N'))
$null = [IO.Directory]::CreateDirectory($dir)
$project = 'relayinternal0123456789abcdef0123'
$start = [DateTimeOffset]::Now.Date.AddHours(1)
$ts = ([DateTimeOffset]$start).ToUnixTimeSeconds()
function Assert-Observer($ok,$message) { if (!$ok) { throw $message } }
function Get-Process { return $null }
function docker.exe { throw 'Docker must stay closed' }
try {
    Assert-Observer ((Get-ObserverMode $dir) -eq 'paused') 'Missing automation'
    $null = New-Item -ItemType File "$dir/laptop-enabled"
    Assert-Observer ((Get-ObserverMode $dir) -eq 'offline') 'Docker gate'
    $null = New-Item -ItemType File "$dir/lock"
    Assert-Observer ((Get-ObserverMode $dir) -eq 'maintenance') 'Installation lock'
    $null = New-Item -ItemType File "$dir/paused"
    Assert-Observer ((Get-ObserverMode $dir) -eq 'paused') 'Operator stop'
    $d = New-Observation $project
    $metrics = @{ issues=@(); services=@{api=@{id='one';started_at='one'}}; memory_mib=12.5; db_bytes=5400; queued=2; oldest_due_s=7 }
    Update-Observation $d $ts 'offline' $null
    Assert-Observer (!$d.first -and !(Test-SoakDue $d)) 'Offline counted'
    Update-Observation $d ($ts+900) 'online' $metrics
    Assert-Observer (Test-SoakDue $d) 'First sample suppressed'
    $d.probe_at = $d.last
    Complete-Soak $d 'SOAK_OK events=2 deliveries=2 effects=2' 0
    Save-Observation $d $dir
    $d = Get-Content "$dir/status.json" -Raw | ConvertFrom-Json
    Update-Observation $d ($ts+1800) 'online' $metrics
    Assert-Observer ($d.active_s -eq 900 -and !(Test-SoakDue $d) -and $d.events -eq 2) 'Throttle'
    Update-Observation $d ($ts+9000) 'online' $metrics
    Assert-Observer ($d.active_s -eq 900) 'Sleep counted'
    $d.active_s = 21600
    Assert-Observer (Test-SoakDue $d) 'Six active hours'
    $d.probe_state = 'running'
    $metrics.services.api.started_at = 'changed'
    $d.metrics = @{services=@{api=@{id='one';started_at='one'}}}
    Update-Observation $d ($ts+9900) 'online' $metrics
    Assert-Observer ($d.probe_fail -eq 1 -and 'lifecycle_api' -in $d.issues -and !(Test-SoakDue $d)) 'Interrupted or restarted'
    Complete-Soak $d 'SOAK_OK events=2 deliveries=2 effects=3' 0
    Complete-Soak $d 'SOAK_OK events=2 deliveries=2 effects=2' 1
    Assert-Observer ($d.probe_fail -eq 3 -and $d.deliveries -eq 2) 'False positive'
    Update-Observation $d ($ts+86400) 'online' $metrics
    Assert-Observer ($d.days.Count -eq 2 -and $d.days[0].failures -eq 3) 'Daily rollover'
    $d.probe_active_s = $d.active_s
    Assert-Observer (Test-SoakDue $d) 'Daily probe'
    Update-Observation $d ($d.first+14*86400) 'online' $metrics
    Assert-Observer (!(Test-SoakDue $d)) 'Soak must end'
    foreach ($i in 15..50) { Update-Observation $d ($d.first+$i*86400) 'offline' $null }
    Assert-Observer ($d.days.Count -eq 31) 'History cap'
    Save-Observation $d $dir
    Save-Observation $d $dir
    Assert-Observer ((Get-Content "$dir/status.json" -Raw | ConvertFrom-Json).days.Count -eq 31) 'Persistence'
    $rejected=$false
    try { Update-Observation $d $ts 'offline' $null } catch { $rejected=$true }
    Assert-Observer $rejected 'Clock regression accepted'
    'Observer gates, throttle, gaps, alerts, evidence and rollover passed'
} finally {
    if ((Split-Path $dir -Leaf) -match '^relay-observer-[0-9a-f]{32}$' -and
        (Split-Path $dir -Parent) -eq ([IO.Path]::GetTempPath()).TrimEnd('\')) {
        Remove-Item -LiteralPath $dir -Recurse -Force
    }
}

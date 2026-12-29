$ErrorActionPreference = 'Stop'
. "$PSScriptRoot/../tools/laptop-readiness.ps1"
$project = 'relayinternal0123456789abcdef0123'
$now = [datetimeoffset]::Parse('2027-01-03T17:40:19+07:00').ToUnixTimeSeconds()
function New-ReviewFixture {
    $services = @{}
    foreach ($role in 'api','worker','journal','postgres') {
        $services[$role] = @{ healthy=$true; oom=$false; restarts=0 }
    }
    $days = foreach ($t in ($now-604800),$now) {
        @{
            date=[datetimeoffset]::FromUnixTimeSeconds($t).LocalDateTime.ToString('yyyy-MM-dd')
            samples=2; gaps=1; active_s=900; passes=1; failures=0; alerts=0
            issues=@(); events=2; deliveries=2; effects=2; backup_cycles=1
        }
    }
    $fixture = @{
        project=$project; first=$now-604800; last=$now; online_at=$now; mode='online'
        active_s=1800; probe_at=$now; probe_state='passed'; probe_pass=2; probe_fail=0
        events=4; deliveries=4; effects=4; issues=@(); days=$days
        metrics=@{ services=$services; issues=@(); backup_age_s=500; backup_verified=$true
            cert_days=80; log_signals=0; dead=0; expired_leases=0; oldest_due_s=0 }
    }
    $fixture | ConvertTo-Json -Depth 8 | ConvertFrom-Json
}
function Assert-Review([string]$Reason,[scriptblock]$Change,[bool]$Trusted=$true,[bool]$Idle=$true,[bool]$Same=$true,[bool]$ParentTrusted=$true) {
    $data = New-ReviewFixture
    & $Change $data
    $before = $data | ConvertTo-Json -Depth 8
    $r = Get-RelayReview $data $project $now $Trusted $Idle $Same $ParentTrusted
    if (($data | ConvertTo-Json -Depth 8) -cne $before) { throw 'Mutated input' }
    if ($Reason) {
        if ($r.decision -ne 'NO-GO' -or $Reason -notin $r.blockers) { throw "Missed $Reason" }
    } elseif ($r.decision -ne 'REVIEW' -or $r.blockers.Count) { throw 'Expected review' }
    if (($r | ConvertTo-Json) -match 'relayinternal|private-marker') { throw 'Unredacted output' }
}
Assert-Review '' {}
Assert-Review '' {param($d) $d.days[0].alerts=1; $d.days[0].issues=@('engine_wait')}
Assert-Review 'UNDER_7_DAYS' {param($d) $d.first++}
Assert-Review 'CHECKOUT_ACL' {} $false
Assert-Review 'PARENT_ACL' {} -ParentTrusted $false
Assert-Review 'MAINTENANCE_OR_PENDING' {} $true $false
Assert-Review 'VERSION_MISMATCH' {} $true $true $false
Assert-Review 'NEED_FRESH_ONLINE_SAMPLE' {param($d) $d.mode='offline'}
Assert-Review 'NEED_FRESH_ONLINE_SAMPLE' {param($d) $d.last-=1201; $d.online_at=$d.last; $d.probe_at=$d.last}
Assert-Review 'BACKUP' {param($d) $d.metrics.backup_verified=$false}
Assert-Review 'BACKUP' {param($d) $d.metrics.backup_age_s=129601}
Assert-Review 'SERVICE_worker' {param($d) $d.metrics.services.worker.oom=$true}
Assert-Review 'ALERT' {param($d) $d.issues=@('private-marker')}
Assert-Review 'HISTORICAL_INCIDENT' {param($d) $d.days[0].issues=@('log_signal')}
Assert-Review 'METRICS' {param($d) $d.metrics.log_signals=1}
Assert-Review 'DAY_TOTALS' {param($d) $d.days[0].effects++}
Assert-Review 'TOTALS' {param($d) $d.deliveries--}
Assert-Review 'PROBE' {param($d) $d.probe_state='running'}
Assert-Review 'PROBE' {param($d) $d.probe_fail++}
Assert-Review 'INCOMPLETE_HISTORY' {param($d) $d.active_s--}
Assert-Review 'INCOMPLETE_HISTORY' {param($d) $d.first-=86400}
Assert-Review 'LIMITED_EVIDENCE' {param($d) $d.days[0].backup_cycles=0; $d.days[1].backup_cycles=0}
foreach ($bad in 'project','missing','negative','future','reordered','invalid','cycles','duration') {
    $d = New-ReviewFixture
    switch ($bad) {
        project { $d.project='relayinternal0123456789abcdef0124' }
        missing { $d.PSObject.Properties.Remove('probe_fail') }
        negative { $d.days[0].events=-1 }
        future { $d.last++ }
        reordered { $d.days[1].date=$d.days[0].date }
        invalid { $d.metrics.backup_age_s='500' }
        cycles { $d.days[0].backup_cycles=3 }
        duration { $d.days[0].active_s=2401 }
    }
    $rejected = $false
    try { $null = Get-RelayReview $d $project $now $true $true $true $true } catch { $rejected = $true }
    if (!$rejected) { throw "Accepted $bad" }
}
Write-Output 'M24 review boundaries, blockers, privacy, invalid evidence and immutable input passed'

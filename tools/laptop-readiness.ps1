# Windows PowerShell 5.1. Read local evidence only. Never imports task code.
function Test-RelayCodeAccess([string]$Root, [switch]$Parent) {
    $trusted = @('S-1-5-18','S-1-5-32-544',[Security.Principal.WindowsIdentity]::GetCurrent().User.Value)
    $write = [Security.AccessControl.FileSystemRights]'Write,Delete,DeleteSubdirectoriesAndFiles,ChangePermissions,TakeOwnership'
    $paths = '.', '.git', 'relay.ps1', 'bin', 'bin/relay-laptop.exe',
        'bin/relay-observe.exe', 'deploy', 'deploy/laptop', 'deploy/laptop/observe.ps1',
        'deploy/laptop/storage.ps1', 'deploy/local', 'deploy/local/relay.sh', 'tools',
        'tools/laptop-readiness.ps1', 'tests/integration', 'tests/integration/soak.sh'
    if ($Parent) {
        # Even without DELETE_CHILD, DELETE on the parent can allow its own rename.
        $paths = @('..')
        $write = [Security.AccessControl.FileSystemRights]'Delete,DeleteSubdirectoriesAndFiles,ChangePermissions,TakeOwnership'
    }
    foreach ($name in $paths) {
        $item = Get-Item -Force -LiteralPath (Join-Path $Root $name)
        if ($item.Attributes -band [IO.FileAttributes]::ReparsePoint) { return $false }
        $acl = Get-Acl -LiteralPath $item.FullName
        if ($acl.GetOwner([Security.Principal.SecurityIdentifier]).Value -notin $trusted) { return $false }
        foreach ($rule in $acl.GetAccessRules($true,$true,[Security.Principal.SecurityIdentifier])) {
            if ($Parent -and ($rule.PropagationFlags -band [Security.AccessControl.PropagationFlags]::InheritOnly)) { continue }
            if ($rule.AccessControlType -eq 'Allow' -and $rule.IdentityReference.Value -notin $trusted -and
                (($rule.FileSystemRights -band $write) -or ([long]$rule.FileSystemRights -band 0x50000000))) { return $false }
        }
    }
    return $true
}

function Get-RelayReview($Data, [string]$Project, [long]$Now, [bool]$Trusted, [bool]$Idle, [bool]$SameVersion, [bool]$ParentTrusted) {
    Set-StrictMode -Version Latest
    if ($Project -cnotmatch '\Arelayinternal[0-9a-f]{20}\z' -or
        $Data.project -isnot [string] -or $Data.project -cne $Project) { throw 'Identity' }
    foreach ($key in 'first','last','online_at','active_s','probe_at','probe_pass','probe_fail','events','deliveries','effects') {
        if (($Data.$key -isnot [long] -and $Data.$key -isnot [int]) -or $Data.$key -lt 0) { throw 'Counter' }
    }
    if (!$Data.first -or $Data.first -gt $Data.online_at -or $Data.online_at -gt $Data.last -or
        $Data.last -gt $Now -or $Data.probe_at -gt $Data.online_at -or
        $Data.active_s -gt ($Data.online_at - $Data.first) -or $Data.days -isnot [array] -or
        !$Data.days.Count -or $Data.days.Count -gt 31 -or $Data.issues -isnot [array] -or
        $Data.mode -isnot [string] -or $Data.probe_state -isnot [string]) { throw 'History' }
    $reasons = @()
    if (!$Trusted) { $reasons += 'CHECKOUT_ACL' }
    if (!$ParentTrusted) { $reasons += 'PARENT_ACL' }
    if (!$SameVersion) { $reasons += 'VERSION_MISMATCH' }
    if (!$Idle) { $reasons += 'MAINTENANCE_OR_PENDING' }
    if ($Data.online_at - $Data.first -lt 7*86400) { $reasons += 'UNDER_7_DAYS' }
    if ($Data.mode -cne 'online' -or $Data.online_at -ne $Data.last -or
        $Now - $Data.last -gt 1200) { $reasons += 'NEED_FRESH_ONLINE_SAMPLE' }
    $m = $Data.metrics
    if ($m.issues -isnot [array] -or $Data.issues.Count -or $m.issues.Count) { $reasons += 'ALERT' }
    foreach ($key in 'backup_age_s','log_signals','dead','expired_leases','cert_days','oldest_due_s') {
        if ($m.$key -isnot [long] -and $m.$key -isnot [int]) { throw 'Metric' }
        if ($m.$key -lt 0) { $reasons += 'METRICS' }
    }
    if ($m.backup_verified -isnot [bool] -or !$m.backup_verified -or
        $null -eq $m.backup_age_s -or $m.backup_age_s -lt 0 -or
        $m.backup_age_s + ($Now - $Data.online_at) -gt 129600) { $reasons += 'BACKUP' }
    foreach ($role in 'api','worker','journal','postgres') {
        $svc = $m.services.$role
        if ($svc.healthy -isnot [bool] -or !$svc.healthy -or $svc.oom -isnot [bool] -or
            $svc.oom -or $svc.restarts -ne 0) { $reasons += "SERVICE_$role" }
    }
    if ($m.log_signals -ne 0 -or $m.dead -ne 0 -or $m.expired_leases -ne 0 -or
        $m.cert_days -lt 14 -or $null -eq $m.oldest_due_s -or $m.oldest_due_s -gt 60) { $reasons += 'METRICS' }
    if (!$Data.probe_pass -or $Data.probe_fail -or $Data.probe_state -cne 'passed' -or
        $Data.probe_at -lt $Data.first) { $reasons += 'PROBE' }
    $cycles = $alerts = $samples = $gaps = $active = $passes = $onlineDays = 0L
    $date = [datetime]::MinValue
    $firstOnline = $null
    $lastOnline = $null
    foreach ($d in $Data.days) {
        $next = [datetime]::ParseExact($d.date,'yyyy-MM-dd',[cultureinfo]::InvariantCulture)
        if ($next -le $date) { throw 'Day order' }
        $date = $next
        foreach ($key in 'samples','gaps','active_s','alerts','passes','failures','events','deliveries','effects','backup_cycles') {
            if (($d.$key -isnot [long] -and $d.$key -isnot [int]) -or $d.$key -lt 0) { throw 'Day counter' }
        }
        if ($d.issues -isnot [array] -or ($d.alerts -and !$d.issues.Count)) { throw 'Alert history' }
        if (@($d.issues | Where-Object { $_ -cne 'engine_wait' }).Count) { $reasons += 'HISTORICAL_INCIDENT' }
        if ($d.samples) {
            if (!$firstOnline) { $firstOnline = $date }
            $lastOnline = $date
            $onlineDays++
        }
        if ($d.backup_cycles -gt $d.samples -or $d.active_s -gt 1200L*$d.samples) { throw 'Day bounds' }
        $cycles += $d.backup_cycles
        $samples += $d.samples
        $gaps += $d.gaps
        $active += $d.active_s
        $passes += $d.passes
        $alerts += $d.alerts
        if ($d.failures -or $d.passes -gt $d.samples) { $reasons += 'DAY_PROBE' }
        foreach ($key in 'events','deliveries','effects') {
            if ($d.$key -ne 2L*$d.passes) { $reasons += 'DAY_TOTALS' }
        }
    }
    if ($date -ne [DateTimeOffset]::FromUnixTimeSeconds($Data.last).LocalDateTime.Date -or
        $firstOnline -ne [DateTimeOffset]::FromUnixTimeSeconds($Data.first).LocalDateTime.Date -or
        $lastOnline -ne [DateTimeOffset]::FromUnixTimeSeconds($Data.online_at).LocalDateTime.Date -or
        $active -ne $Data.active_s -or $passes -ne $Data.probe_pass) { $reasons += 'INCOMPLETE_HISTORY' }
    foreach ($key in 'events','deliveries','effects') {
        if ($Data.$key -ne 2L*$Data.probe_pass) { $reasons += 'TOTALS' }
    }
    if (!$cycles -or !$active -or $onlineDays -lt 2) { $reasons += 'LIMITED_EVIDENCE' }
    # Even a clean snapshot requires human review of history and candidate artifacts.
    [pscustomobject]@{
        decision = if ($reasons.Count) { 'NO-GO' } else { 'REVIEW' }
        blockers = @($reasons | Sort-Object -Unique)
        earliest_local = [DateTimeOffset]::FromUnixTimeSeconds($Data.first + 7*86400).ToLocalTime().ToString('o')
        online_days = $onlineDays
        samples = $samples
        gaps = $gaps
        active_hours = [math]::Round($active/3600,2)
        passed = $passes
        failed = $Data.probe_fail
        backup_cycles = $cycles
        historical_alerts_to_review = $alerts
    }
}

if ($MyInvocation.InvocationName -ne '.') {
    $ErrorActionPreference = 'Stop'
    try {
        $root = (Resolve-Path -LiteralPath "$PSScriptRoot/..").Path
        $state = "$root/.relay-internal"
        foreach ($path in $state,"$state/compose.env","$state/observation","$state/observation/status.json",
            "$state/installed-version","$root/internal/version/VERSION") {
            if ((Get-Item -Force -LiteralPath $path).Attributes -band [IO.FileAttributes]::ReparsePoint) { throw 'Path' }
        }
        $owners = @(Get-Content -LiteralPath "$state/compose.env" | Where-Object { $_ -match '^COMPOSE_PROJECT_NAME=' })
        if ($owners.Count -ne 1 -or $owners[0] -cnotmatch '^COMPOSE_PROJECT_NAME=(relayinternal[0-9a-f]{20})$') { throw 'Project' }
        $project = $Matches[1]
        $snapshot = Get-Content -Raw -LiteralPath "$state/observation/status.json" | ConvertFrom-Json
        $version = (Get-Content -Raw -LiteralPath "$root/internal/version/VERSION").Trim()
        $same = $version -ceq (Get-Content -Raw -LiteralPath "$state/installed-version").Trim() -and $version -ceq 'v0.2.0-rc.2'
        $idle = (Test-Path "$state/laptop-enabled") -and (Test-Path "$state/journal-enabled")
        foreach ($flag in 'lock','paused','applying','restoring','backup-due') {
            if (Test-Path -LiteralPath "$state/$flag") { $idle = $false }
        }
        $result = Get-RelayReview $snapshot $project ([DateTimeOffset]::UtcNow.ToUnixTimeSeconds()) (Test-RelayCodeAccess $root) $idle $same (Test-RelayCodeAccess $root -Parent)
        $result | ConvertTo-Json -Depth 3
        if ($result.decision -eq 'NO-GO') { exit 1 }
    } catch {
        Write-Output '{"decision":"NO-GO","blockers":["INVALID_OR_UNAVAILABLE_EVIDENCE"]}'
        exit 2
    }
}

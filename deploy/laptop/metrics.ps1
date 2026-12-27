# Dot sourced only. The observer checks the Docker gate before invoking this.
# Never persist raw Docker output, archive names, SQL errors, log lines or secrets.
function Invoke-RelayMetricProbe([string[]]$Arguments) {
    # Docker forwards container stderr (including ordinary application logs)
    # to stderr. Windows PowerShell wraps those lines in ErrorRecord objects.
    $ErrorActionPreference = 'Continue'
    $lines = @(& docker.exe --context desktop-linux @Arguments 2>&1)
    if ($LASTEXITCODE -ne 0) { throw 'Docker metric unavailable' }
    foreach ($line in $lines) { [string]$line }
}

function ConvertTo-RelayMiB([string]$Usage) {
    if ($Usage -cnotmatch '^([0-9]+(?:\.[0-9]+)?)(B|KiB|MiB|GiB) / ') { throw 'Invalid memory' }
    $factor = @{B=1; KiB=1KB; MiB=1MB; GiB=1GB}
    [math]::Round([double]::Parse($Matches[1], [cultureinfo]::InvariantCulture) * $factor[$Matches[2]] / 1MB, 2)
}

function Get-RelayMetrics([string]$Project, [string]$Root) {
    $ErrorActionPreference = 'Stop'
    if ($Project -cnotmatch '\Arelayinternal[0-9a-f]{20}\z') { throw 'Invalid project' }
    $state = Join-Path $Root '.relay-internal'
    $owners = @(Get-Content -LiteralPath "$state/compose.env" | Where-Object { $_ -match '^COMPOSE_PROJECT_NAME=' })
    if ($owners.Count -ne 1 -or $owners[0] -cne "COMPOSE_PROJECT_NAME=$Project") { throw 'Project mismatch' }
    $m = [ordered]@{
        issues = @(); services = [ordered]@{}; memory_mib = $null
        disk_free_bytes = $null; disk_used_pct = $null; host_free_bytes = $null
        db_bytes = $null; queued = $null; retry_wait = $null; in_flight = $null
        dead = $null; oldest_due_s = $null; expired_leases = $null; succeeded = $null
        retries_24h = $null; attempts_24h = $null; backup_age_s = $null
        backup_verified = $false; cert_days = $null; log_signals = $null
    }
    $roles = @('api','worker','postgres')
    if (Test-Path -LiteralPath "$state/journal-enabled") { $roles += 'journal' }
    $format = '{{.Id}}|{{.Name}}|{{.State.Status}}|{{if .State.Health}}{{.State.Health.Status}}{{end}}|{{.RestartCount}}|{{.State.OOMKilled}}|{{.State.StartedAt}}|{{json .Config.Labels}}'
    $ids = @{}
    $hits = 0
    $scanned = 0
    foreach ($role in $roles) {
        $name = "$Project-$role-1"
        try {
            $row = Invoke-RelayMetricProbe @('container','inspect','--format',$format,$name)
            $f = $row -split '\|',8
            if ($f.Count -ne 8 -or $f[0] -cnotmatch '^[a-f0-9]{64}$' -or $f[1] -cne "/$name" -or
                $f[4] -notmatch '^\d+$' -or $f[5] -cnotin @('true','false')) { throw 'Invalid service' }
            $labels = $f[7] | ConvertFrom-Json
            if ($labels.'com.docker.compose.project' -cne $Project -or $labels.'com.docker.compose.service' -cne $role) {
                throw 'Unexpected service'
            }
            $svc = [ordered]@{
                id=$f[0].Substring(0,12); healthy=($f[2] -ceq 'running' -and $f[3] -ceq 'healthy')
                restarts=[int]$f[4]; oom=($f[5] -ceq 'true'); memory_mib=$null
                started_at=[DateTimeOffset]::Parse($f[6]).UtcDateTime.ToString('o')
            }
            $m.services[$role] = $svc
            $ids[$role] = $f[0]
            if (!$svc.healthy) { $m.issues += "unhealthy_$role" }
            if ($svc.oom) { $m.issues += "oom_$role" }
            if ($svc.restarts -gt 0) { $m.issues += "restart_$role" }
        } catch { $m.issues += "unavailable_$role"; continue }
        try {
            # A bounded signal, not a guarantee of full log coverage.
            $lines = @(Invoke-RelayMetricProbe @('logs','--since','30m','--tail','250',$ids[$role]))
            foreach ($line in $lines) {
                if ($line -match 'rlk_[A-Za-z0-9_-]{32}|whsec_[A-Za-z0-9+/=_-]{16}|Bearer\s+\S{12}|postgres(?:ql)?://\S+:\S+@|https?://[^\s"]+\?[^\s"]+=|"(payload|response_body|webhook-signature)"\s*:') { $hits++ }
            }
            $scanned++
        } catch { $m.issues += "logs_unavailable_$role" }
    }
    if ($scanned -gt 0) { $m.log_signals = $hits }
    if ($hits -gt 0) { $m.issues += 'log_signal' }
    try {
        if (!$ids.Count) { throw 'No services' }
        $memory = Invoke-RelayMetricProbe (@('stats','--no-stream','--format','{{.Name}}|{{.MemUsage}}') + @($ids.Values))
        $sum = 0
        foreach ($role in $ids.Keys) {
            $values = @($memory | Where-Object { $_.StartsWith("$Project-$role-1|") })
            if ($values.Count -ne 1) { throw 'Incomplete memory sample' }
            $m.services[$role].memory_mib = ConvertTo-RelayMiB ($values[0].Split('|')[1])
            $sum += $m.services[$role].memory_mib
        }
        if ($ids.Count -eq $roles.Count) { $m.memory_mib = [math]::Round($sum,2) }
    } catch { $m.issues += 'memory_unavailable' }

    # Operator aggregates only. No tenant identifiers, payloads or row locks.
    $sql = @'
SELECT q.*, a.retries, a.attempts FROM (
SELECT pg_database_size(current_database()),
  count(*) FILTER (WHERE state IN ('pending','retry_wait')),
  count(*) FILTER (WHERE state='retry_wait'), count(*) FILTER (WHERE state='in_flight'),
  count(*) FILTER (WHERE state='dead'), count(*) FILTER (WHERE state='succeeded'),
  greatest(0, floor(extract(epoch FROM now()-min(next_attempt_at)
    FILTER (WHERE state IN ('pending','retry_wait')))))::bigint,
  count(*) FILTER (WHERE state='in_flight' AND lease_expires_at<=now())
FROM public.deliveries) q
CROSS JOIN (SELECT count(*) FILTER (WHERE attempt_no>1) retries, count(*) attempts
  FROM public.delivery_attempts WHERE started_at >= now()-interval '24 hours') a
'@
    try {
        if (!$ids.postgres) { throw 'Database unavailable' }
        $row = Invoke-RelayMetricProbe @('exec',$ids.postgres,'psql','-XAtqw','-U','postgres','-d','relay',
            '-v','ON_ERROR_STOP=1','-c','BEGIN READ ONLY','-c','SET LOCAL statement_timeout=3000',
            '-c','SET LOCAL lock_timeout=500','-c',$sql,'-c','ROLLBACK')
        if ($row -isnot [string] -or $row -notmatch '^\d+(\|\d+){9}$') { throw 'Invalid counters' }
        $fields = 'db_bytes','queued','retry_wait','in_flight','dead','succeeded','oldest_due_s','expired_leases','retries_24h','attempts_24h'
        $counters = $row.Split('|')
        for ($i=0; $i -lt $fields.Count; $i++) { $m[$fields[$i]] = [long]$counters[$i] }
        if ($m.dead) { $m.issues += 'dead_deliveries' }
        if ($m.expired_leases) { $m.issues += 'expired_leases' }
        if ($m.oldest_due_s -gt 60) { $m.issues += 'queue_lag' }
        if ($m.retries_24h -ge 10 -and $m.retries_24h * 10 -ge $m.attempts_24h) { $m.issues += 'retry_rate' }
    } catch { $m.issues += 'database_unavailable' }
    try {
        if (!$ids.postgres) { throw 'Database unavailable' }
        $disk = @(Invoke-RelayMetricProbe @('exec',$ids.postgres,'df','-Pk','/var/lib/postgresql'))
        if ($disk[-1] -notmatch '^\S+\s+\d+\s+\d+\s+(\d+)\s+(\d+)%\s+') { throw 'No disk sample' }
        $m.disk_free_bytes = [long]$Matches[1] * 1KB
        $m.disk_used_pct = [int]$Matches[2]
        if ($m.disk_used_pct -ge 85) { $m.issues += 'disk_low' }
    } catch { $m.issues += 'disk_unavailable' }
    try {
        $m.host_free_bytes = [IO.DriveInfo]::new([IO.Path]::GetPathRoot($env:LOCALAPPDATA)).AvailableFreeSpace
        if ($m.host_free_bytes -lt 5GB) { $m.issues += 'host_disk_low' }
    } catch { $m.issues += 'host_disk_unavailable' }
    try {
        $receipt = [IO.File]::ReadAllText("$state/last-backup").Trim()
        if ($receipt -cnotmatch '^([0-9]{1,12}) ([0-9a-f]{64}) (internal-[a-zA-Z0-9-]+\.tar)$') { throw 'Bad backup receipt' }
        $m.backup_age_s = [DateTimeOffset]::UtcNow.ToUnixTimeSeconds() - [long]$Matches[1]
        $digest = $Matches[2]
        $dir = Join-Path $env:LOCALAPPDATA "Relay-Archives-$Project"
        $file = Join-Path $dir $Matches[3]
        foreach ($path in @($dir,$file)) {
            if ((Get-Item -LiteralPath $path -Force).Attributes -band [IO.FileAttributes]::ReparsePoint) { throw 'Unsafe archive' }
        }
        if ((Get-FileHash -Algorithm SHA256 -LiteralPath $file).Hash -ne $digest) { throw 'Archive mismatch' }
        $m.backup_verified = $true
        if ($m.backup_age_s -lt 0 -or $m.backup_age_s -gt 129600) { $m.issues += 'backup_age' }
    } catch { $m.issues += 'backup_unverified' }
    try {
        $paths = @("$state/ca.crt", "$env:USERPROFILE/.relay-recovery-$Project/recipient.crt")
        foreach ($route in Get-Content -LiteralPath "$state/current/routes") {
            if ($route -notmatch '^\S+ ([a-z0-9-]+)\.relay\.internal ') { throw 'Invalid route' }
            $paths += "$state/tls/$($Matches[1])/server.crt"
        }
        $days = foreach ($path in ($paths | Sort-Object -Unique)) {
            $cert = [Security.Cryptography.X509Certificates.X509Certificate2]::new($path)
            try {
                if ($cert.NotBefore.ToUniversalTime() -gt [datetime]::UtcNow) { throw 'Certificate not valid yet' }
                [math]::Floor(($cert.NotAfter.ToUniversalTime() - [datetime]::UtcNow).TotalDays)
            } finally { $cert.Dispose() }
        }
        $m.cert_days = ($days | Measure-Object -Minimum).Minimum
        if ($m.cert_days -lt 14) { $m.issues += 'cert_expiring' }
    } catch { $m.issues += 'cert_unavailable' }
    return $m
}

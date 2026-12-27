# Windows PowerShell 5.1. No daemon access or production credentials.
$ErrorActionPreference = 'Stop'
. "$PSScriptRoot/../deploy/laptop/metrics.ps1"

function Assert-Metric($Condition, [string]$Why) {
    if (!$Condition) { throw "Metric assertion failed $Why" }
}
function New-MetricCertificate([string]$Path, [int]$Days) {
    $rsa = [Security.Cryptography.RSA]::Create()
    try {
        $req = [Security.Cryptography.X509Certificates.CertificateRequest]::new('CN=fixture',
            $rsa,[Security.Cryptography.HashAlgorithmName]::SHA256,[Security.Cryptography.RSASignaturePadding]::Pkcs1)
        $now = [DateTimeOffset]::UtcNow
        $cert = $req.CreateSelfSigned($now.AddHours(-1),$now.AddDays($Days))
        try { [IO.File]::WriteAllBytes($Path,$cert.RawData) } finally { $cert.Dispose() }
    } finally { $rsa.Dispose() }
}

$project = 'relayinternal0123456789abcdef0123'
$roles = @('api','worker','postgres','journal')
$script:fault = $false
$script:wrong = $false
$script:probes = 0
function Invoke-RelayMetricProbe([string[]]$Arguments) {
    $script:probes++
    switch ($Arguments[0]) {
        'container' {
            $name = $Arguments[-1]
            $role = $name.Split('-')[1]
            $owner = if ($script:wrong) { 'foreign' } else { $project }
            $labels = @{'com.docker.compose.project'=$owner; 'com.docker.compose.service'=$role} | ConvertTo-Json -Compress
            $health = if ($script:fault -and $role -eq 'api') { 'unhealthy|1|true' } else { 'healthy|0|false' }
            return "$('a' * 64)|/$name|running|$health|2026-12-24T01:02:03Z|$labels"
        }
        'logs' {
            if ($script:fault) { return 'sensitive_marker Bearer dummy-value-never-report' }
            return '{"msg":"ready"}'
        }
        'stats' {
            foreach ($role in $roles) { "$project-$role-1|1.25MiB / 256MiB" }
            return
        }
        'exec' {
            if ($Arguments[2] -eq 'df') {
                if ($script:fault) { return 'fs 100 92 8 92% /path' }
                return 'fs 100 10 90 10% /path'
            }
            if ($Arguments[2] -ne 'psql' -or $Arguments -notcontains 'BEGIN READ ONLY' -or
                $Arguments -notcontains 'SET LOCAL statement_timeout=3000' -or $Arguments[-1] -ne 'ROLLBACK') {
                throw 'Unsafe SQL'
            }
            if ($script:fault) { return '4096|4|2|1|1|9|61|1|10|100' }
            return '4096|0|0|0|0|9|0|0|0|9'
        }
        default { throw 'Unexpected operation' }
    }
}

$tmp = Join-Path ([IO.Path]::GetTempPath()) ('relay-metrics-' + [guid]::NewGuid().ToString('N'))
$oldLocal = $env:LOCALAPPDATA
$oldUser = $env:USERPROFILE
try {
    $env:LOCALAPPDATA = $tmp
    $env:USERPROFILE = $tmp
    $state = "$tmp/.relay-internal"
    $archive = "$tmp/Relay-Archives-$project"
    $vault = "$tmp/.relay-recovery-$project"
    foreach ($dir in @("$state/current","$state/tls/journal",$archive,$vault)) {
        $null = [IO.Directory]::CreateDirectory($dir)
    }
    [IO.File]::WriteAllText("$state/compose.env", "COMPOSE_PROJECT_NAME=$project")
    [IO.File]::WriteAllText("$state/journal-enabled", '')
    [IO.File]::WriteAllText("$state/current/routes", 'tenant journal.relay.internal endpoint')
    New-MetricCertificate "$state/ca.crt" 90
    Copy-Item -LiteralPath "$state/ca.crt" -Destination "$state/tls/journal/server.crt"
    Copy-Item -LiteralPath "$state/ca.crt" -Destination "$vault/recipient.crt"
    $file = "$archive/internal-test.tar"
    [IO.File]::WriteAllText($file,'fixture')
    $hash = (Get-FileHash -LiteralPath $file).Hash.ToLowerInvariant()
    $ts = [DateTimeOffset]::UtcNow.ToUnixTimeSeconds()
    [IO.File]::WriteAllText("$state/last-backup","$ts $hash internal-test.tar")
    $denied = $false
    try { Get-RelayMetrics 'relayinternal00000000000000000000' $tmp } catch { $denied = $true }
    Assert-Metric ($denied -and $script:probes -eq 0) 'project identity'
    $m = Get-RelayMetrics $project $tmp
    Assert-Metric ($m -is [Collections.Specialized.OrderedDictionary]) 'one sample'
    Assert-Metric ($m.services.Count -eq 4 -and $m.memory_mib -eq 5 -and $m.succeeded -eq 9) 'positive sample'
    Assert-Metric ($m.log_signals -eq 0 -and $m.backup_verified -and $m.cert_days -ge 88) 'integrity'
    Assert-Metric (@($m.issues | Where-Object { $_ -ne 'host_disk_low' }).Count -eq 0) 'unexpected issue'
    $script:fault = $true
    New-MetricCertificate "$state/tls/journal/server.crt" 3
    [IO.File]::WriteAllText("$state/last-backup","$($ts - 150000) $hash internal-test.tar")
    $m = Get-RelayMetrics $project $tmp
    foreach ($issue in @('backup_age','log_signal','unhealthy_api','oom_api','restart_api','disk_low',
        'queue_lag','expired_leases','retry_rate','dead_deliveries','cert_expiring')) {
        Assert-Metric ($m.issues -contains $issue) $issue
    }
    Assert-Metric (($m | ConvertTo-Json -Depth 6) -notmatch 'sensitive_marker|dummy-value') 'no raw log'
    $script:wrong = $true
    [IO.File]::WriteAllText($file,'tampered')
    $m = Get-RelayMetrics $project $tmp
    Assert-Metric (!$m.backup_verified -and $m.issues -contains 'backup_unverified') 'hash mismatch'
    Assert-Metric ($m.issues -contains 'unavailable_postgres' -and $null -eq $m.db_bytes) 'foreign services'
    'Metrics, service ownership, queue thresholds, certificate, backup integrity and redaction passed'
} finally {
    $env:LOCALAPPDATA = $oldLocal
    $env:USERPROFILE = $oldUser
    if ((Split-Path -Leaf $tmp) -cmatch '^relay-metrics-[a-f0-9]{32}$' -and
        [IO.Path]::GetFullPath($tmp) -eq (Join-Path ([IO.Path]::GetTempPath()) (Split-Path -Leaf $tmp)) -and
        (Test-Path -LiteralPath $tmp)) {
        Remove-Item -LiteralPath $tmp -Recurse -Force
    }
}

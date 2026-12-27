# One sample per invocation. Task Scheduler supplies the project identity.
param([string]$ExpectedProject)
$ErrorActionPreference = 'Stop'
$root = (Resolve-Path "$PSScriptRoot/../..").Path
. "$PSScriptRoot/metrics.ps1"

function Get-ObserverMode([string]$State) {
    if (!(Test-Path -LiteralPath "$State/laptop-enabled") -or (Test-Path -LiteralPath "$State/paused")) { return 'paused' }
    foreach ($flag in 'lock','applying','restoring') {
        if (Test-Path -LiteralPath "$State/$flag") { return 'maintenance' }
    }
    # No Docker CLI, Bash or application start before this check.
    if (!(Get-Process -Name 'Docker Desktop' -ErrorAction SilentlyContinue)) { return 'offline' }
    if ($env:DOCKER_HOST -or ($env:DOCKER_CONTEXT -and $env:DOCKER_CONTEXT -cne 'desktop-linux')) { return 'wrong_context' }
    try {
        $endpoint = docker.exe context inspect desktop-linux --format '{{.Endpoints.docker.Host}}' 2>$null
        if ($LASTEXITCODE -or $endpoint -cne 'npipe:////./pipe/dockerDesktopLinuxEngine') { return 'wrong_context' }
        $engine = docker.exe --context desktop-linux info --format '{{.OSType}}' 2>$null
        if ($LASTEXITCODE -or $engine -cne 'linux') { return 'engine_wait' }
    } catch { return 'engine_wait' }
    return 'online'
}

function New-Observation([string]$Project) {
    [pscustomobject]@{
        project=$Project; first=0L; last=0L; online_at=0L; mode='new'; active_s=0L
        probe_at=0L; probe_active_s=0L; probe_state='pending'; probe_pass=0; probe_fail=0
        events=0; deliveries=0; effects=0; issues=@(); metrics=$null; days=@()
    }
}

function Get-ObserverWarnings([string]$Project) {
    $path = "\Relay-$Project\"
    foreach ($role in 'Backup','Watchdog') {
        try {
            $name = "Relay-$Project-$role"
            $task = Get-ScheduledTask -TaskPath $path -TaskName $name
            $info = Get-ScheduledTaskInfo -TaskPath $path -TaskName $name
            if (!$task.Settings.Enabled -or ($task.State -ne 'Running' -and $info.LastTaskResult -notin 0,267011)) {
                "task_$role"
            }
            if ($role -eq 'Watchdog' -and $info.LastRunTime -lt (Get-Date).AddMinutes(-20)) { 'watchdog_late' }
        } catch { "task_missing_$role" }
    }
    $left = docker.exe --context desktop-linux volume ls -q --filter 'label=relay.soak.owner'
    if ($LASTEXITCODE -ne 0 -or $left) { 'soak_cleanup_required' }
}

function Update-Observation($Data, [long]$Now, [string]$Mode, $Metrics) {
    if ($Data.last -gt $Now) { throw 'Check clock before recording' }
    $date = [DateTimeOffset]::FromUnixTimeSeconds($Now).LocalDateTime.ToString('yyyy-MM-dd')
    if (!$Data.days.Count -or $Data.days[-1].date -ne $date) {
        $day = [pscustomobject]@{
            date=$date; samples=0; gaps=0; active_s=0; alerts=0; issues=@()
            peak_mib=$null; db_start=$null; db_end=$null; max_due_s=0; max_queue=0
            passes=0; failures=0; events=0; deliveries=0; effects=0; backup_cycles=0
        }
        $Data.days = @(($Data.days + $day) | Select-Object -Last 31)
    }
    $day = $Data.days[-1]
    $issues = @()
    if ($Mode -eq 'online') {
        if (!$Data.first) { $Data.first = $Now }
        $day.samples++
        $Data.online_at = $Now
        $issues = @($Metrics.issues)
        $gap = $Now - $Data.last
        if ($Data.mode -eq 'online' -and $gap -le 1200) {
            $Data.active_s += $gap
            $day.active_s += $gap
            $backupChanged = $Metrics.backup_verified -and $Data.metrics.backup_verified -and
                ($Metrics.backup_age_s -lt ($Data.metrics.backup_age_s + $gap - 60))
            if ($backupChanged) { $day.backup_cycles++ }
            foreach ($role in 'api','worker','journal','postgres') {
                $old = $Data.metrics.services.$role
                $new = $Metrics.services.$role
                if ($old -and $new -and ($old.id -ne $new.id -or
                    ($old.started_at -ne $new.started_at -and ($role -eq 'postgres' -or !$backupChanged)))) {
                    $issues += "lifecycle_$role"
                }
            }
        }
        if ($null -ne $Metrics.db_bytes) {
            if ($null -eq $day.db_start) { $day.db_start = $Metrics.db_bytes }
            $day.db_end = $Metrics.db_bytes
        }
        if ($Metrics.memory_mib -gt $day.peak_mib) { $day.peak_mib = $Metrics.memory_mib }
        if ($Metrics.oldest_due_s -gt $day.max_due_s) { $day.max_due_s = $Metrics.oldest_due_s }
        if ($Metrics.queued -gt $day.max_queue) { $day.max_queue = $Metrics.queued }
        $Data.metrics = $Metrics
    } else {
        $day.gaps++
        if ($Mode -in 'wrong_context','engine_wait','probe_error') { $issues += $Mode }
    }
    if ($Data.probe_state -eq 'running') {
        $Data.probe_state = 'interrupted'
        $Data.probe_fail++
        $day.failures++
        $issues += 'soak_interrupted'
    }
    $Data.last = $Now
    $Data.mode = $Mode
    $Data.issues = $issues
    if ($issues.Count) {
        $day.alerts++
        $day.issues = @(($day.issues + $issues) | Sort-Object -Unique)
    }
}

function Test-SoakDue($Data) {
    if ($Data.mode -ne 'online' -or $Data.issues.Count -or !$Data.first -or
        ($Data.last - $Data.first) -ge 14*86400) { return $false }
    if (!$Data.probe_at) { return $true }
    $newDate = [DateTimeOffset]::FromUnixTimeSeconds($Data.probe_at).LocalDateTime.Date -ne
        [DateTimeOffset]::FromUnixTimeSeconds($Data.last).LocalDateTime.Date
    return (($Data.active_s - $Data.probe_active_s) -ge 21600 -or
        ($newDate -and ($Data.last - $Data.probe_at) -ge 21600))
}

function Complete-Soak($Data, [string]$Line, [int]$Code) {
    $day = $Data.days[-1]
    if ($Code -eq 0 -and $Line -ceq 'SOAK_OK events=2 deliveries=2 effects=2') {
        $Data.probe_state = 'passed'
        $Data.probe_pass++
        $day.passes++
        foreach ($key in 'events','deliveries','effects') {
            $Data.$key += 2
            $day.$key += 2
        }
    } else {
        $Data.probe_state = 'failed'
        $Data.probe_fail++
        $day.failures++
        $day.alerts++
        $Data.issues += 'soak_failed'
        $day.issues = @(($day.issues + 'soak_failed') | Sort-Object -Unique)
    }
}

function Write-ObserverFile([string]$Path, [string]$Text) {
    $tmp = "$Path.new"
    foreach ($file in $Path,$tmp,"$Path.prev") {
        if ((Test-Path -LiteralPath $file) -and ((Get-Item -Force -LiteralPath $file).Attributes -band [IO.FileAttributes]::ReparsePoint)) {
            throw 'Unsafe observer output'
        }
    }
    [IO.File]::WriteAllText($tmp,$Text,[Text.UTF8Encoding]::new($false))
    if (Test-Path -LiteralPath $Path) { [IO.File]::Replace($tmp,$Path,"$Path.prev") }
    else { [IO.File]::Move($tmp,$Path) }
}

function Save-Observation($Data, [string]$Dir) {
    Write-ObserverFile "$Dir/status.json" ($Data | ConvertTo-Json -Depth 8)
    $time = [DateTimeOffset]::FromUnixTimeSeconds($Data.last).LocalDateTime.ToString('yyyy-MM-dd HH:mm:ss')
    $elapsed = if ($Data.first) { [math]::Round(($Data.last-$Data.first)/86400,2) } else { 0 }
    $phase = if (!$Data.first) { 'menunggu Docker' } elseif ($Data.last-$Data.first -ge 1209600) {
        'periode selesai, perlu evaluasi'
    } elseif ($Data.last-$Data.first -ge 604800) { 'siap ditinjau, observasi berlanjut' } else { 'observasi awal' }
    $m = $Data.metrics
    $when = if ($Data.online_at) { [DateTimeOffset]::FromUnixTimeSeconds($Data.online_at).LocalDateTime.ToString('yyyy-MM-dd HH:mm:ss') } else { 'belum ada' }
    $alerts = if ($Data.issues.Count) { $Data.issues -join ', ' } else { 'tidak ada' }
    $lines = @(
        '# Relay | Observasi laptop'
        ''
        "Pemeriksaan $time (waktu lokal) | $($Data.mode) | $phase"
        "Peringatan saat ini | $alerts"
        ''
        "Periode $elapsed hari | estimasi Docker aktif $([math]::Round($Data.active_s / 3600,2)) jam"
        "Uji terakhir $($Data.probe_state) | lulus $($Data.probe_pass) | gagal atau terputus $($Data.probe_fail)"
        "Uji terverifikasi | event $($Data.events) | pengiriman $($Data.deliveries) | efek $($Data.effects)"
        ''
        "## Sampel online terakhir | $when"
        ''
        "Antrean $($m.queued) | dalam proses $($m.in_flight) | gagal terminal $($m.dead) | percobaan ulang 24 jam $($m.retries_24h)"
        "Backup SHA-256 valid $($m.backup_verified) | usia (detik) $($m.backup_age_s) | sertifikat tersingkat (hari) $($m.cert_days)"
        "RAM (MiB) $($m.memory_mib) | disk Docker terpakai (%) $($m.disk_used_pct) | sinyal log sensitif $($m.log_signals)"
        ''
        '## Riwayat harian (31 hari tercatat terakhir)'
        ''
        '| Tanggal | Sampel | Dilewati | Aktif (menit) | RAM puncak MiB | DB akhir byte | Antrean maks | Terlambat maks (detik) | Uji lulus/gagal | Peringatan |'
        '|---|---:|---:|---:|---:|---:|---:|---:|---:|---|'
    )
    foreach ($d in $Data.days) {
        $lines += "| $($d.date) | $($d.samples) | $($d.gaps) | $([math]::Round($d.active_s/60)) | $($d.peak_mib) | $($d.db_end) | $($d.max_queue) | $($d.max_due_s) | $($d.passes)/$($d.failures) | $($d.issues -join ', ') |"
    }
    Write-ObserverFile "$Dir/report.md" ($lines -join [Environment]::NewLine)
}

function Invoke-Observation([string]$Project) {
    if ($Project -cnotmatch '\Arelayinternal[0-9a-f]{20}\z') { throw 'Invalid project' }
    $state = Join-Path $root '.relay-internal'
    & "$root/deploy/local/privacy.ps1" -Fresh no -State '.relay-internal'
    $lines = @(Get-Content -LiteralPath "$state/compose.env" | Where-Object { $_ -match '^COMPOSE_PROJECT_NAME=' })
    if ($lines.Count -ne 1 -or $lines[0] -cne "COMPOSE_PROJECT_NAME=$Project") { throw 'Observer project mismatch' }
    $dir = Join-Path $state 'observation'
    $null = [IO.Directory]::CreateDirectory($dir)
    foreach ($path in $dir,"$dir/observer.lock","$dir/status.json") {
        if ((Test-Path -LiteralPath $path) -and ((Get-Item -Force -LiteralPath $path).Attributes -band [IO.FileAttributes]::ReparsePoint)) {
            throw 'Unsafe observer state'
        }
    }
    $guard = [IO.File]::Open("$dir/observer.lock",'OpenOrCreate','ReadWrite','None')
    try {
        $data = if (Test-Path -LiteralPath "$dir/status.json") {
            Get-Content -LiteralPath "$dir/status.json" -Raw | ConvertFrom-Json
        } else { New-Observation $Project }
        if ($data.project -cne $Project) { throw 'Foreign observer history' }
        $mode = Get-ObserverMode $state
        $m = $null
        if ($mode -eq 'online') {
            $env:DOCKER_CONTEXT = 'desktop-linux'
            try {
                $m = Get-RelayMetrics -Project $Project -Root $root
                if (!$m -or !$m.services) { throw 'Metrics unavailable' }
                $m.issues += @(Get-ObserverWarnings $Project)
                if (Test-Path -LiteralPath "$state/backup-due") { $m.issues += 'backup_pending' }
                if (Test-Path -LiteralPath "$state/lock") { $mode = 'maintenance' }
            } catch { $mode = 'probe_error' }
        }
        Update-Observation $data ([DateTimeOffset]::UtcNow.ToUnixTimeSeconds()) $mode $m
        if ((Test-SoakDue $data) -and (Test-Path -LiteralPath "$state/journal-enabled") -and
            (Get-ObserverMode $state) -eq 'online') {
            # Reserve before spawning. A killed task is counted on the next tick.
            $data.probe_at = $data.last
            $data.probe_active_s = $data.active_s
            $data.probe_state = 'running'
            Save-Observation $data $dir
            $code = 1
            $line = ''
            try {
                $git = (Get-Command git.exe -CommandType Application | Select-Object -First 1).Source
                $base = Split-Path -Parent (Split-Path -Parent $git)
                if ((Split-Path -Leaf $base) -eq 'mingw64') { $base = Split-Path -Parent $base }
                $env:Path = "$base\usr\bin;$base\mingw64\bin;$env:Path"
                # Compose progress uses stderr even on success in PowerShell 5.1.
                $ErrorActionPreference = 'Continue'
                $output = @(& "$base\usr\bin\bash.exe" tests/integration/soak.sh $Project 2>$null)
                $code = $LASTEXITCODE
                if ($output.Count -eq 1) { $line = $output[0] }
            } catch { $code = 1 } finally { $ErrorActionPreference = 'Stop' }
            Complete-Soak $data $line $code
        }
        Save-Observation $data $dir
        if ($data.issues.Count) { throw 'Review observation/report.md' }
    } finally { $guard.Dispose() }
}

if ($MyInvocation.InvocationName -ne '.') {
    Push-Location -LiteralPath $root
    try { Invoke-Observation $ExpectedProject } finally { Pop-Location }
}

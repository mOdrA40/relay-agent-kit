param(
    [ValidateRange(1, 1000)] [int] $Rate,
    [ValidateRange(1, 60)] [int] $Warmup = 30,
    [ValidateRange(1, 1800)] [int] $Duration = 120,
    [ValidateRange(1, 600)] [int] $Drain = 300,
    [ValidateRange(1, 128)] [int] $WorkerSlots = 16,
    [ValidateRange(1, 64)] [int] $WorkerPool = 20,
    [ValidateRange(1, 64)] [int] $ApiPool = 20,
    [switch] $ClaimProfile,
    [switch] $SplitPhases,
    [switch] $SustainedDB,
    [string] $K6Exe,
    [string] $ToolsImage = 'relay-m0-tools'
)

$ErrorActionPreference = 'Stop'
$root = Split-Path -Parent $PSScriptRoot
if (-not $Rate) { throw 'Specify an offered rate' }
if (-not $K6Exe) { $K6Exe = Join-Path $root '.tools/k6.exe' }
$version = & $K6Exe version
if ($LASTEXITCODE -ne 0 -or $version -notmatch '^k6(?:\.exe)? v2\.4\.0 .*windows/') {
    throw 'Sizing requires Windows k6 v2.4.0'
}
$cpus = docker info --format '{{.NCPU}}'
if ($LASTEXITCODE -ne 0 -or $cpus -ne '8') { throw 'Sizing requires Docker Linux with 8 vCPUs' }

$name = 'relay-sizing-' + [guid]::NewGuid().ToString('N')
$exchange = Join-Path $root ".tools/$name"
$null = New-Item -ItemType Directory -Path $exchange
$keyFile = Join-Path $exchange 'keys.json'
$summary = Join-Path $exchange 'summary.json'
Set-Content -LiteralPath (Join-Path $exchange 'version') -Value $version -Encoding ascii
$createdNetwork = $false
$createdContainer = $false
try {
    $null = docker network create $name
    if ($LASTEXITCODE -ne 0) { throw 'Could not create sizing network' }
    $createdNetwork = $true
    $dockerArgs = @(
        'run', '--detach', '--name', $name, '--network', $name, '--publish', '127.0.0.1::39080',
        '--env', "RELAY_BENCH_RATE=$Rate", '--env', "RELAY_BENCH_WARMUP=$Warmup",
        '--env', "RELAY_BENCH_DURATION=$Duration", '--env', "RELAY_BENCH_DRAIN=$Drain",
        '--env', "RELAY_BENCH_WORKER_SLOTS=$WorkerSlots",
        '--env', "RELAY_BENCH_WORKER_POOL=$WorkerPool",
        '--env', "RELAY_BENCH_API_POOL=$ApiPool",
        '--env', "RELAY_BENCH_CLAIM_PROFILE=$([int] $ClaimProfile.IsPresent)",
        '--env', "RELAY_BENCH_SPLIT=$([int] $SplitPhases.IsPresent)",
        '--env', "RELAY_BENCH_SUSTAINED_DB=$([int] $SustainedDB.IsPresent)",
        '--env', 'RELAY_BENCH_DIAGNOSTICS=1', '--env', 'RELAY_BENCH_CONTAINER_PORT=39080',
        '--env', "RELAY_BENCH_DOCKER_NETWORK=$name",
        '--env', "RELAY_TEST_RUN_ID=$name",
        '--volume', '/var/run/docker.sock:/var/run/docker.sock', '--volume', "${root}:/src",
        '--volume', "${exchange}:/exchange", '--volume', '/root/.cache',
        '--volume', '/go/pkg/mod', '--workdir', '/src',
        $ToolsImage, 'sh', '-ec',
        'mkdir /tmp/benchbin; cp bench/k6-windows-bridge.sh /tmp/benchbin/k6; chmod 700 /tmp/benchbin/k6; PATH=/tmp/benchbin:$PATH make bench'
    )
    $null = docker @dockerArgs
    if ($LASTEXITCODE -ne 0) { throw 'Could not start Linux benchmark' }
    $createdContainer = $true
    $address = docker port $name '39080/tcp'
    if ($LASTEXITCODE -ne 0 -or $address -notmatch '^127\.0\.0\.1:[0-9]+$') {
        throw 'Benchmark listener must be published to Windows loopback'
    }
    $deadline = [DateTime]::UtcNow.AddMinutes(5)
    $ready = Join-Path $exchange 'ready'
    while (-not (Test-Path -LiteralPath $ready)) {
        if ([DateTime]::UtcNow -ge $deadline -or (docker inspect --format '{{.State.Running}}' $name) -ne 'true') {
            throw 'Linux fixture did not become ready'
        }
        Start-Sleep -Milliseconds 500
    }
    $spec = @(Get-Content -LiteralPath $ready)
    if ($spec.Count -ne 4 -or $spec[0] -ne "$Rate" -or $spec[1] -ne "$Warmup" -or
        $spec[2] -ne "$Duration" -or $spec[3] -ne '1024') {
        throw 'Unexpected fixture workload'
    }
    $previousNoProxy = $env:NO_PROXY
    try {
        $env:NO_PROXY = '127.0.0.1,localhost'
        $k6Args = @(
            'run', '--quiet', '--no-usage-report', '--summary-export', $summary,
            '--env', "RELAY_BENCH_KEYS=$keyFile", '--env', "RELAY_BENCH_ADDR=http://$address",
            '--env', "RELAY_BENCH_RATE=$Rate", '--env', "RELAY_BENCH_WARMUP=$Warmup",
            '--env', "RELAY_BENCH_DURATION=$Duration", '--env', 'RELAY_BENCH_PAYLOAD=1024',
            (Join-Path $PSScriptRoot 'publish.js')
        )
        & $K6Exe @k6Args
        $driverExit = $LASTEXITCODE
    } finally {
        $env:NO_PROXY = $previousNoProxy
    }
    $finished = Join-Path $exchange 'finished'
    Set-Content -LiteralPath "$finished.tmp" -Value $driverExit -Encoding ascii -NoNewline
    Move-Item -LiteralPath "$finished.tmp" -Destination $finished
    $fixtureExit = docker wait $name
    if ($LASTEXITCODE -ne 0 -or $driverExit -ne 0 -or "$fixtureExit" -ne '0') {
        throw 'Sizing driver or Linux fixture failed'
    }
} finally {
    if ($createdContainer) {
        docker logs $name
        $null = docker rm --force --volumes $name
        $fixtures = @(docker ps -aq --no-trunc --filter "label=relay.test.run=$name")
        if ($LASTEXITCODE -eq 0) {
            foreach ($id in $fixtures) {
                if ($id -cmatch '^[a-f0-9]{64}$') { docker rm --force --volumes $id | Out-Null }
            }
        }
    }
    if ($createdNetwork) { $null = docker network rm $name }
    if (Test-Path -LiteralPath $keyFile) { Remove-Item -LiteralPath $keyFile -Force }
}

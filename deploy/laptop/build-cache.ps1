# Cache records only. Never delete images, volumes, networks or containers.
[CmdletBinding()]
param([switch]$Apply, [switch]$Automatic)

$ErrorActionPreference = 'Stop'

function Test-PrivateRecord($Record) {
    return ($Record.ID -is [string] -and $Record.ID -cmatch '\A[a-z0-9]{25}\z' -and
        $Record.Description -is [string] -and $Record.Type -ceq 'regular' -and
        $Record.Shared -is [bool] -and !$Record.Shared -and
        $Record.Reclaimable -is [bool] -and $Record.Reclaimable)
}

function Get-RelayCachePlan($Records) {
    # Exact Relay steps only. A generic Go build is eligible only as the
    # direct parent of Relay steps, with no other children in this snapshot.
    $steps = @(
        '[integration-worker 1/1] COPY --from=integration-build /fixture/relay-worker /bin/relay-worker'
        'mount / from exec /bin/sh -c CGO_ENABLED=0 go build -mod=readonly -tags=integration -trimpath -buildvcs=false -o /fixture/relay-worker ./cmd/relay-worker'
        'mount / from exec /bin/sh -c CGO_ENABLED=1 go test -race -c -tags=integration,staging -trimpath -buildvcs=false -o /fixture/staging.test ./internal/webhook'
        'mount / from exec /bin/sh -c CGO_ENABLED=0 go build -mod=readonly -tags=internaldelivery -trimpath -buildvcs=false -o /private/ ./cmd/... ./internal/cmd/apply ./internal/cmd/journal ./internal/cmd/journalkey'
        'mount / from exec /bin/sh -c CGO_ENABLED=0 go build -mod=readonly -tags=internaldelivery -trimpath -buildvcs=false -o /private/ ./cmd/... ./internal/cmd/apply'
    )
    $build = 'mount / from exec /bin/sh -c CGO_ENABLED=0 go build -mod=readonly -trimpath -buildvcs=false -o /out/ ./cmd/...'
    $selected = @{}
    foreach ($row in $Records) {
        if ((Test-PrivateRecord $row) -and $row.Description -cin $steps) {
            $selected[$row.ID] = $true
            $row
        }
    }
    foreach ($row in $Records) {
        if (!(Test-PrivateRecord $row) -or $row.Description -cne $build) { continue }
        $children = @($Records | Where-Object { $_.Parents -ccontains $row.ID })
        if ($children.Count -and !($children | Where-Object { !$selected[$_.ID] })) { $row }
    }
}

function Invoke-RelayCacheSweep {
    if ($env:DOCKER_HOST -or $env:BUILDKIT_HOST -or $env:BUILDX_BUILDER -or
        !(Get-Process -Name 'Docker Desktop' -ErrorAction SilentlyContinue)) { return }
    $context = docker.exe context show
    if ($LASTEXITCODE -ne 0 -or $context -cne 'desktop-linux') { return }
    $endpoint = docker.exe context inspect desktop-linux --format '{{.Endpoints.docker.Host}}'
    if ($LASTEXITCODE -ne 0 -or $endpoint -cne 'npipe:////./pipe/dockerDesktopLinuxEngine') { return }
    $builder = @('--builder','desktop-linux')
    $lines = docker.exe buildx du @builder --format '{{json .}}'
    if ($LASTEXITCODE -ne 0) { throw 'Cannot inventory BuildKit cache' }
    $records = @($lines | ForEach-Object { $_ | ConvertFrom-Json })
    $plan = @(Get-RelayCachePlan $records)
    foreach ($row in $plan) {
        $id = $row.ID
        # Keep the age guard in BuildKit too, including on concurrent reuse.
        if ($Automatic -and $row.LastUsedAt -cnotmatch '^([7-9]|[1-9][0-9]+) days ago$|^[1-9][0-9]* (weeks?|months?|years?) ago$') { continue }
        $filters = @('--filter',"id=$id",'--filter','type=regular')
        $current = @(docker.exe buildx du @builder @filters --format '{{json .}}' | ForEach-Object { $_ | ConvertFrom-Json })
        if ($LASTEXITCODE -ne 0 -or $current.Count -gt 1) { throw 'Unexpected cache filter result' }
        if (!$current.Count) { continue }
        $item = $current[0]
        if ($item.ID -cne $id -or $item.Description -cne $row.Description -or !(Test-PrivateRecord $item)) { continue }
        Write-Output "Relay cache candidate $id $($item.Size)"
        if (!$Apply) { continue }
        if ($Automatic) { $filters += @('--filter','until=168h') }
        docker.exe buildx prune @builder @filters --force
        if ($LASTEXITCODE -ne 0) { throw "Cannot remove cache record $id" }
    }
}

if ($MyInvocation.InvocationName -ne '.') { Invoke-RelayCacheSweep }

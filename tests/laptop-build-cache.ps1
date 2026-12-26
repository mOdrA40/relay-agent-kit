# No daemon access. Simulate inventory, revalidation and deletion separately.
$ErrorActionPreference = 'Stop'
. "$PSScriptRoot/../deploy/laptop/build-cache.ps1" -Automatic
$env:DOCKER_HOST = $null
$env:BUILDKIT_HOST = $null
$env:BUILDX_BUILDER = $null
$fixture = '[integration-worker 1/1] COPY --from=integration-build /fixture/relay-worker /bin/relay-worker'
$build = 'mount / from exec /bin/sh -c CGO_ENABLED=0 go build -mod=readonly -trimpath -buildvcs=false -o /out/ ./cmd/...'
function New-CacheRow([string]$Letter, [string]$Step) {
    [pscustomobject]@{ID=$Letter * 25; Description=$Step; Type='regular'; Shared=$false
        Reclaimable=$true; LastUsedAt='8 days ago'; Parents=@()}
}
$parent = New-CacheRow p $build
$child = New-CacheRow c $fixture
$child.Parents = @($parent.ID)
$other = New-CacheRow o 'unrelated'
$other.Parents = @($parent.ID)
$plan = @(Get-RelayCachePlan @($parent,$child))
if ($plan.Count -ne 2 -or $plan[1].ID -ne $parent.ID) { throw 'Parent order' }
$plan = @(Get-RelayCachePlan @($parent,$child,$other))
if ($plan.Count -ne 1 -or $plan[0].ID -ne $child.ID) { throw 'Foreign sibling' }
$shared = New-CacheRow s $fixture
$shared.Shared = $true
$busy = New-CacheRow b $fixture
$busy.Reclaimable = $false
$young = New-CacheRow y $fixture
$young.LastUsedAt = '2 hours ago'
$bad = New-CacheRow x $fixture
$bad.ID = '*'
$unknown = New-CacheRow u $fixture
$unknown.Shared = $null
$lookalike = New-CacheRow l "$fixture extra"
$changed = New-CacheRow z $fixture
$inventory = @($parent,$child,$other,$shared,$busy,$young,$bad,$unknown,$lookalike,$changed)
$script:prunes = @()
$script:active = 'desktop-linux'
function Get-Process { return $true }
function docker.exe {
    $global:LASTEXITCODE = 0
    $line = $args -join ' '
    if ($line -eq 'context show') { return $script:active }
    if ($line -like 'context inspect *') { return 'npipe:////./pipe/dockerDesktopLinuxEngine' }
    if ($line -like 'buildx du --builder desktop-linux *') {
        if ($line -match 'id=([a-z0-9]+)') {
            $id = $Matches[1]
            if ($id -eq $changed.ID) { $changed.Shared = $true }
            $inventory | Where-Object ID -eq $id | ForEach-Object { $_ | ConvertTo-Json -Compress }
        } else {
            $inventory | ForEach-Object { $_ | ConvertTo-Json -Compress }
        }
        return
    }
    if ($line -like 'buildx prune *') { $script:prunes += $line; return }
    throw "Unexpected Docker operation $line"
}
$Apply = $false
Invoke-RelayCacheSweep
if ($script:prunes.Count) { throw 'Dry run removed cache' }
$Apply = $true
$script:active = 'other'
Invoke-RelayCacheSweep
if ($script:prunes.Count) { throw 'Foreign context' }
$script:active = 'desktop-linux'
$changed.Shared = $false
Invoke-RelayCacheSweep
$expected = "buildx prune --builder desktop-linux --filter id=$($child.ID) --filter type=regular --filter until=168h --force"
if ($script:prunes.Count -ne 1 -or $script:prunes[0] -cne $expected) { throw 'Incorrect retention scope' }
'Cache isolation, age, dry run and revalidation passed'

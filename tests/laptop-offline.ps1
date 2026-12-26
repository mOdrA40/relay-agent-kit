# Real Windows ACLs, OpenSSL CMS and Git Bash, disposable disk and drive mocks.
$ErrorActionPreference = 'Stop'
$checkout = Split-Path -Parent $PSScriptRoot
$temporary = [IO.Path]::GetFullPath([IO.Path]::GetTempPath())
$fixtureRoot = Join-Path $temporary ('Relay offline ' + [guid]::NewGuid().ToString('N'))
$entry = Join-Path $fixtureRoot 'deploy\laptop\offline.ps1'
$project = 'relayinternal0123456789abcdef0123'
$usb = Join-Path $fixtureRoot 'USB'
$stage = Join-Path $fixtureRoot 'stage'
$settings = @{ BusType='USB'; IsBoot=$false; IsSystem=$false; IsOffline=$false; IsReadOnly=$false }
$prior = @{}
foreach ($item in 'USERPROFILE','LOCALAPPDATA','RELAY_BACKUP_CERT','RELAY_BACKUP_DIR') {
    $prior[$item] = [Environment]::GetEnvironmentVariable($item)
}

function Get-Partition { param($DriveLetter) if ($DriveLetter -ne 'Z') { throw 'Unexpected drive' }; @{ DiskNumber=789 } }
function Get-Disk { param($Number) if ($Number -ne 789) { throw 'Unexpected disk' }; $settings }
function Get-PSDrive { param($Name,$PSProvider) if ($Name -ne 'Z') { throw 'Unexpected drive' }; @{Root='Z:\'} }
function Get-Item {
    param($LiteralPath,[switch]$Force)
    if ($LiteralPath -eq 'Z:\') { return Microsoft.PowerShell.Management\Get-Item -LiteralPath $usb }
    Microsoft.PowerShell.Management\Get-Item @PSBoundParameters
}
function Assert-Rejected([hashtable]$Parameters,[string]$Message) {
    try { & $entry @Parameters | Out-Null } catch {
        if ($_.Exception.Message -notlike "*$Message*") { throw }
        return
    }
    throw "Expected refusal: $Message"
}
function New-TestBundle([string[]]$Members) {
    & $tar -cf bundle.tar @Members
    if ($LASTEXITCODE -ne 0) { throw 'Fixture tar creation failed' }
    Copy-Item -LiteralPath bundle.tar -Destination $sourcePath -Force
    $digest = (Get-FileHash -LiteralPath $sourcePath).Hash.ToLowerInvariant()
    Set-Content -Encoding ascii -LiteralPath $receipt -Value "$timestamp $digest $fileName"
    return $digest
}

$null = New-Item -ItemType Directory -Path (Split-Path -Parent $entry),$usb,$stage,(Join-Path $fixtureRoot '.relay-internal')
Push-Location -LiteralPath $fixtureRoot
try {
    $env:USERPROFILE = $fixtureRoot
    $env:LOCALAPPDATA = $fixtureRoot
    Copy-Item -LiteralPath (Join-Path $checkout 'deploy\laptop\offline.ps1'),(Join-Path $checkout 'deploy\laptop\storage.ps1') -Destination (Split-Path -Parent $entry)
    & (Join-Path $checkout 'deploy\local\privacy.ps1') yes .relay-internal
    $root = Split-Path -Parent (Split-Path -Parent (Get-Command git.exe -CommandType Application | Select-Object -First 1).Source)
    if ((Split-Path -Leaf $root) -eq 'mingw64') { $root = Split-Path -Parent $root }
    $Action = 'internal-enable'
    . (Join-Path $fixtureRoot 'deploy\laptop\storage.ps1')
    $tar = Join-Path $root 'usr\bin\tar.exe'
    $fileName = 'internal-20261226T090000Z-abcdef.tar'
    $receipt = Join-Path $fixtureRoot '.relay-internal\last-backup'
    $sourcePath = Join-Path $archive $fileName
    $timestamp = [DateTimeOffset]::UtcNow.ToUnixTimeSeconds()
    Set-Content -LiteralPath '.relay-internal\compose.env' -Encoding ascii -Value "COMPOSE_PROJECT_NAME=$project"
    foreach ($member in 'db','state') {
        Set-Content -LiteralPath 'input' -Encoding ascii -Value "synthetic $member"
        & $openssl cms -encrypt -binary -stream -outform DER -aes-256-gcm -recip $cert -keyopt rsa_padding_mode:oaep -in input -out "$member.cms"
        if ($LASTEXITCODE -ne 0) { throw 'Fixture CMS creation failed' }
    }
    $exportParams = @{ Drive='Z' }
    $settings.BusType = 'NVMe'
    Assert-Rejected $exportParams 'physical USB'
    $settings.BusType = 'USB'
    $settings.IsSystem = $true
    Assert-Rejected $exportParams 'physical USB'
    $settings.IsSystem = $false
    $null = New-TestBundle @('state.cms')
    Assert-Rejected $exportParams 'Invalid members'
    $null = New-TestBundle @('state.cms','db.cms','input')
    Assert-Rejected $exportParams 'Invalid members'
    $null = New-TestBundle @('state.cms','db.cms','db.cms')
    Assert-Rejected $exportParams 'Invalid members'
    # A matching archive digest alone cannot prove the members decrypt.
    $bytes = [IO.File]::ReadAllBytes((Join-Path $fixtureRoot 'db.cms'))
    [IO.File]::WriteAllBytes((Join-Path $fixtureRoot 'db.cms'),$bytes[0..24])
    $null = New-TestBundle @('state.cms','db.cms')
    Assert-Rejected $exportParams 'CMS authentication'
    [IO.File]::WriteAllBytes((Join-Path $fixtureRoot 'db.cms'),$bytes)
    $hash = New-TestBundle @('state.cms','db.cms')
    Set-Content -Encoding ascii -LiteralPath $receipt -Value "1 $hash $fileName"
    Assert-Rejected $exportParams 'overdue'
    Set-Content -Encoding ascii -LiteralPath $receipt -Value "$timestamp $hash $fileName"
    Add-Content -LiteralPath $sourcePath -Value 'damage'
    Assert-Rejected $exportParams 'trusted digest'
    if (@(Get-ChildItem -Force -LiteralPath $usb).Count) { throw 'Unverified bundle copied' }
    $hash = New-TestBundle @('state.cms','db.cms')
    $message = & $entry -StageDirectory $stage
    if ($message[0] -notmatch 'Staged locally' -or (Get-FileHash -LiteralPath (Join-Path $stage $fileName)).Hash -ne $hash) {
        throw 'Stage missing or incorrect'
    }
    & $entry @exportParams | Out-Null
    Assert-Rejected $exportParams 'already exists'
    $verifyParams = @{Drive='Z';Verify=$true;Name=$fileName;SHA256=$hash;RecoveryKey=$key}
    & $entry @verifyParams | Out-Null
    $other = Join-Path $fixtureRoot 'other.key'
    & $openssl genrsa -out $other 2048
    if ($LASTEXITCODE -ne 0) { throw 'Wrong-key fixture failed' }
    $verifyParams.RecoveryKey = $other
    Assert-Rejected $verifyParams 'CMS authentication'
    $verifyParams.RecoveryKey = $key
    $destinationPath = Join-Path $usb $fileName
    Add-Content -LiteralPath $destinationPath -Value 'damage'
    Assert-Rejected $verifyParams 'trusted digest'
    if (@(Get-ChildItem -Force -LiteralPath $usb).Count -ne 1) { throw 'Unexpected export contents' }
    Write-Output 'Offline rehearsal passed. Simulated USB, real encrypted bundles, digest, authentication and refusal checks.'
} finally {
    Pop-Location
    foreach ($item in $prior.Keys) { [Environment]::SetEnvironmentVariable($item,$prior[$item]) }
    if ([IO.Path]::GetFullPath($fixtureRoot) -eq $fixtureRoot -and
        (Split-Path -Parent $fixtureRoot) -eq $temporary.TrimEnd('\') -and
        (Split-Path -Leaf $fixtureRoot) -match '^Relay offline [a-f0-9]{32}$') {
        Remove-Item -LiteralPath $fixtureRoot -Recurse -Force
    }
}

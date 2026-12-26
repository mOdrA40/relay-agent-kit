# Windows PowerShell 5.1. Explicit operator action only. Never export keys.
[CmdletBinding(DefaultParameterSetName='Export')]
param(
    [Parameter(Mandatory,ParameterSetName='Export')]
    [Parameter(Mandatory,ParameterSetName='Verify')]
    [ValidatePattern('^[A-Za-z]$')][string]$Drive,
    [Parameter(Mandatory,ParameterSetName='Stage')][string]$StageDirectory,
    [Parameter(Mandatory,ParameterSetName='Verify')][switch]$Verify,
    [Parameter(Mandatory,ParameterSetName='Verify')]
    [ValidatePattern('^internal-[A-Za-z0-9-]+\.tar\z')][string]$Name,
    [Parameter(Mandatory,ParameterSetName='Verify')]
    [ValidatePattern('^[A-Fa-f0-9]{64}\z')][string]$SHA256,
    [Parameter(Mandatory,ParameterSetName='Verify')][string]$RecoveryKey
)
$ErrorActionPreference = 'Stop'
$mode = $PSCmdlet.ParameterSetName
$root = Split-Path -Parent (Split-Path -Parent (Get-Command git.exe -CommandType Application | Select-Object -First 1).Source)
if ((Split-Path -Leaf $root) -eq 'mingw64') { $root = Split-Path -Parent $root }
$bash = Join-Path $root 'usr\bin\bash.exe'

function Get-RelayLocalItem([string]$Path) {
    if ($Path -notmatch '^[A-Za-z]:\\' -or $Path.Substring(2).Contains(':')) { throw 'Expected an absolute local path' }
    $driveInfo = [IO.DriveInfo]::new($Path.Substring(0,1))
    if ($driveInfo.DriveType -notin 'Fixed','Removable') { throw 'Expected local storage' }
    $item = Get-Item -Force -LiteralPath $Path
    $check = $item
    while ($check) {
        if ($check.Attributes -band [IO.FileAttributes]::ReparsePoint) { throw 'Unsafe linked path' }
        if ($check -is [IO.DirectoryInfo]) { $check = $check.Parent } else { $check = $check.Directory }
    }
    return $item
}

function Get-RelayUsbRoot {
    $partition = @(Get-Partition -DriveLetter $Drive)
    if ($partition.Count -ne 1) { throw 'Expected one USB partition' }
    $disk = @(Get-Disk -Number $partition[0].DiskNumber)
    if ($disk.Count -ne 1 -or $disk[0].BusType -ne 'USB' -or $disk[0].IsBoot -or
        $disk[0].IsSystem -or $disk[0].IsOffline -or ($mode -eq 'Export' -and $disk[0].IsReadOnly)) {
        throw 'Select a non-system physical USB disk'
    }
    $volume = Get-PSDrive -Name $Drive -PSProvider FileSystem
    if ($volume.Root -ne "$Drive`:\" -or $volume.DisplayRoot) { throw 'Unexpected USB mapping' }
    $directory = Get-Item -LiteralPath $volume.Root -Force
    if ($directory.Attributes -band [IO.FileAttributes]::ReparsePoint) { throw 'Linked drive root' }
    return $directory.FullName
}

function Assert-RelayBundle([string]$Path, [IO.Stream]$Stream) {
    if ((Get-FileHash -Algorithm SHA256 -InputStream $Stream).Hash -ne $SHA256) {
        throw 'Archive differs from trusted digest'
    }
    # Treat paths as arguments. Authenticate ciphertext into /dev/null. No
    # member is ever extracted to the filesystem, even for a malformed tar.
    $check = @'
set -euo pipefail
export LC_ALL=C
unset TAR_OPTIONS
entries=$(/usr/bin/tar --force-local -tf "$1" | /usr/bin/sort)
[[ $entries == $'db.cms\nstate.cms' ]]
for member in db.cms state.cms; do
    /usr/bin/tar --force-local -xOf "$1" "$member" |
        /mingw64/bin/openssl cms -decrypt -binary -inform DER -inkey "$2" -passin pass: >/dev/null 2>/dev/null
done
# end
'@
    $check.Replace("`r",'') | & $bash --noprofile --norc -s -- $Path $key
    if ($LASTEXITCODE -ne 0) { throw 'Invalid members or failed CMS authentication' }
}

if ($mode -eq 'Stage') {
    $directory = Get-RelayLocalItem $StageDirectory
    if (!$directory.PSIsContainer) { throw 'Select an existing staging directory' }
    $destination = $directory.FullName
} else {
    $destination = Get-RelayUsbRoot
}
if ($mode -eq 'Verify') {
    if (!$Verify) { throw 'Specify -Verify for independent verification' }
    $key = (Get-RelayLocalItem $RecoveryKey).FullName
    if ($key.StartsWith("$Drive`:\",[StringComparison]::OrdinalIgnoreCase)) { throw 'Keep key off the backup drive' }
    $file = (Get-RelayLocalItem (Join-Path $destination $Name)).FullName
    $stream = [IO.File]::OpenRead($file)
    try { Assert-RelayBundle $file $stream } finally { $stream.Dispose() }
    Write-Output "Verified USB archive $Name"
    return
}

$state = Join-Path (Split-Path -Parent (Split-Path -Parent $PSScriptRoot)) '.relay-internal'
$config = Join-Path $state 'compose.env'
$receipt = Join-Path $state 'last-backup'
foreach ($path in $state,$config,$receipt) { $null = Get-RelayLocalItem $path }
$lines = @(Get-Content -LiteralPath $config | Where-Object { $_ -match '^COMPOSE_PROJECT_NAME=' })
if ($lines.Count -ne 1 -or $lines[0] -cnotmatch '^COMPOSE_PROJECT_NAME=(relayinternal[0-9a-f]{20})$') {
    throw 'Invalid internal project identity'
}
$project = $Matches[1]
$Action = 'internal-status'
$previousDir = $env:RELAY_BACKUP_DIR
$previousCert = $env:RELAY_BACKUP_CERT
try { . "$PSScriptRoot\storage.ps1" } finally {
    $env:RELAY_BACKUP_DIR = $previousDir
    $env:RELAY_BACKUP_CERT = $previousCert
}
foreach ($path in $state,$config,$receipt) { Test-RelayPrivatePath $path }
$record = @(Get-Content -LiteralPath $receipt)
if ($record.Count -ne 1 -or $record[0] -cnotmatch '^(\d{1,12}) ([0-9a-f]{64}) (internal-[a-zA-Z0-9-]+\.tar)$') {
    throw 'Invalid managed backup receipt'
}
$age = [DateTimeOffset]::UtcNow.ToUnixTimeSeconds() - [long]$Matches[1]
if ($age -lt 0 -or $age -gt 129600) { throw 'Backup is overdue or clock is inconsistent' }
$SHA256 = $Matches[2]
$Name = $Matches[3]
$source = (Get-RelayLocalItem (Join-Path $archive $Name)).FullName
Test-RelayPrivatePath $source
$target = Join-Path $destination $Name
if (Test-Path -LiteralPath $target) { throw 'Destination already exists' }
$partial = Join-Path $destination ('.relay-' + [guid]::NewGuid().ToString('N') + '.partial')
$inputFile = [IO.File]::OpenRead($source)
$created = $false
try {
    Assert-RelayBundle $source $inputFile
    $inputFile.Position = 0
    $outputFile = [IO.File]::Open($partial,'CreateNew','Write','None')
    $created = $true
    try {
        $inputFile.CopyTo($outputFile)
        $outputFile.Flush($true)
    } finally { $outputFile.Dispose() }
    $copy = [IO.File]::OpenRead($partial)
    try { Assert-RelayBundle $partial $copy } finally { $copy.Dispose() }
    [IO.File]::Move($partial,$target)
    $created = $false
} finally {
    $inputFile.Dispose()
    if ($created) { Remove-Item -LiteralPath $partial -Force }
}
if ($mode -eq 'Stage') { Write-Output 'Staged locally. Offline export still required.' }
else { Write-Output 'USB copy verified. Safely eject and disconnect the drive.' }
Write-Output "Record separately  $SHA256  $Name"

# Use the Bash supplied by Git for Windows, even when WSL is first on PATH.
param(
    [Parameter(Mandatory, Position=0)]
    [ValidateSet('setup','start','stop','restart','doctor','tenant','key','revoke','backup','internal-setup','internal-start','internal-stop','internal-restart','internal-doctor','internal-tenant','internal-key','internal-revoke','internal-backup','internal-backup-full','internal-restore','internal-apply','internal-list','internal-cert')]
    [string]$Action
)
$ErrorActionPreference = 'Stop'
$git = Get-Command git.exe -CommandType Application | Select-Object -First 1
$root = Split-Path -Parent (Split-Path -Parent $git.Source)
$tools = Join-Path $root 'usr\bin'
$bash = Join-Path $tools 'bash.exe'
if (!(Test-Path -LiteralPath $bash -PathType Leaf)) {
    throw 'Expected Git for Windows with usr\bin\bash.exe. Use Git Bash from the repository root instead.'
}
$previous = $env:Path
Push-Location -LiteralPath $PSScriptRoot
try {
    $env:Path = "$tools;$previous"
    & $bash deploy/local/relay.sh $Action.ToLowerInvariant()
    $code = $LASTEXITCODE
} finally {
    $env:Path = $previous
    Pop-Location
}
exit $code

# Dot-sourced by relay.ps1 after checking the installation identity.
# Only the first explicit enable may provision a key. Unattended jobs never
# generate replacements for missing material or change permissions in place.
Import-Module (Join-Path $PSHOME 'Modules\Microsoft.PowerShell.Security\Microsoft.PowerShell.Security.psd1')
function Test-RelayPrivatePath([string]$Path) {
    $item = Get-Item -Force -LiteralPath $Path
    if ($item.Attributes -band [IO.FileAttributes]::ReparsePoint) { throw 'Unsafe recovery path' }
    $acl = Get-Acl -LiteralPath $Path
    $rules = $acl.GetAccessRules($true, $true, [Security.Principal.SecurityIdentifier])
    if (!$rules.Count) { throw 'Missing recovery ACL' }
    foreach ($rule in $rules) {
        if ($rule.AccessControlType -eq 'Allow' -and $rule.IdentityReference -ne $owner) {
            throw 'Recovery storage must be private to the operator'
        }
    }
}

$owner = [Security.Principal.WindowsIdentity]::GetCurrent().User
$archive = Join-Path $env:LOCALAPPDATA "Relay-Archives-$project"
$vault = Join-Path $env:USERPROFILE ".relay-recovery-$project"
$cert = Join-Path $vault 'recipient.crt'
$key = Join-Path $vault 'recipient.key'
$openssl = Join-Path $root 'mingw64\bin\openssl.exe'
if ($Action -eq 'internal-enable' -and !(Test-Path -LiteralPath $vault) -and
    !(Test-Path -LiteralPath $archive) -and !(Test-Path .relay-internal/last-backup) -and
    !(Test-Path .relay-internal/laptop-enabled)) {
    foreach ($path in @($vault,$archive)) {
        $dir = New-Item -ItemType Directory -Path $path -ErrorAction Stop
        $acl = [Security.AccessControl.DirectorySecurity]::new()
        $acl.SetAccessRuleProtection($true,$false)
        $acl.AddAccessRule([Security.AccessControl.FileSystemAccessRule]::new(
            $owner,'FullControl','ContainerInherit,ObjectInherit','None','Allow'))
        Set-Acl -LiteralPath $dir.FullName -AclObject $acl
        Test-RelayPrivatePath $dir.FullName
    }
    & $openssl req -x509 -newkey rsa:3072 -nodes -quiet -days 365 -subj '/CN=Relay-Local-Recovery' -keyout $key -out $cert
    if ($LASTEXITCODE -ne 0) { throw 'Recovery key provisioning failed' }
}
foreach ($path in @($vault,$archive,$cert,$key)) { Test-RelayPrivatePath $path }
# A valid archive digest cannot detect a lost or mismatched decryption key.
# Compare only public material. Never prompt during unattended execution.
$recipientPublic = (& $openssl x509 -in $cert -pubkey -noout) -join ''
if ($LASTEXITCODE -ne 0 -or !$recipientPublic) { throw 'Invalid recovery certificate' }
& $openssl pkey -in $key -passin 'pass:' -check -noout | Out-Null
if ($LASTEXITCODE -ne 0) { throw 'Invalid recovery key' }
$recoveryPublic = (& $openssl pkey -in $key -passin 'pass:' -pubout) -join ''
if ($LASTEXITCODE -ne 0 -or $recoveryPublic -cne $recipientPublic) {
    throw 'Recovery certificate and key do not match'
}
$env:RELAY_BACKUP_DIR = $archive
$env:RELAY_BACKUP_CERT = $cert

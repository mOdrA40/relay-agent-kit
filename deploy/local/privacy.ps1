# Git Bash umask does not reliably constrain inherited NTFS permissions.
param([ValidateSet('yes', 'no')][string]$Fresh,
      [ValidateSet('.relay-local', '.relay-internal')][string]$State = '.relay-local')
$ErrorActionPreference = 'Stop'
$user = [Security.Principal.WindowsIdentity]::GetCurrent().User
$directory = Get-Item -Force -LiteralPath $State
if ($directory.Attributes -band [IO.FileAttributes]::ReparsePoint) { throw 'Unsafe state path' }
if ($Fresh -eq 'yes') {
    # Only the newly created directory may be changed, before writing secrets.
    if (@(Get-ChildItem -Force -LiteralPath $directory.FullName | Where-Object Name -ne 'lock').Count) {
        throw 'Installation directory is not empty'
    }
    $acl = [Security.AccessControl.DirectorySecurity]::new()
    $acl.SetAccessRuleProtection($true, $false)
    $acl.AddAccessRule([Security.AccessControl.FileSystemAccessRule]::new(
        $user, 'FullControl', 'ContainerInherit,ObjectInherit', 'None', 'Allow'))
    $directory.SetAccessControl($acl)
}
$paths = @($directory.FullName)
if ($Fresh -eq 'no') { $paths += (Join-Path $directory.FullName 'compose.env') }
foreach ($path in $paths) {
    $item = Get-Item -Force -LiteralPath $path
    if ($item.Attributes -band [IO.FileAttributes]::ReparsePoint) { throw 'Unsafe state path' }
    $rules = $item.GetAccessControl().GetAccessRules($true, $true, [Security.Principal.SecurityIdentifier])
    if (!$rules.Count) { throw 'Missing access rules' }
    foreach ($rule in $rules) {
        if ($rule.AccessControlType -eq 'Allow' -and $rule.IdentityReference -ne $user) {
            throw 'Unexpected access to installation state'
        }
    }
}

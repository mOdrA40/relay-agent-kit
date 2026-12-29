#requires -Version 7.2
$ErrorActionPreference = 'Stop'
. "$PSScriptRoot/../tools/laptop-acl.ps1"
. "$PSScriptRoot/../tools/laptop-readiness.ps1"
function Assert-AclFailure([scriptblock]$Run,[string]$Expected) {
    try { & $Run } catch { if ($_.Exception.Message -eq $Expected) { return }; throw }
    throw 'Expected rejection'
}
$fixture = Join-Path ([IO.Path]::GetTempPath()) ('relay-acl-test-' + [guid]::NewGuid().ToString('N'))
$parent = [IO.DirectoryInfo]::new($fixture)
[IO.FileSystemAclExtensions]::Create($parent,(New-RelayDacl -Private))
$backup = $null
try {
    $shared = $parent.CreateSubdirectory('shared')
    $grant = New-RelayDacl -Private
    $grant.AddAccessRule([Security.AccessControl.FileSystemAccessRule]::new(
        [Security.Principal.SecurityIdentifier]::new('S-1-5-11'),'Modify','ContainerInherit,ObjectInherit','None','Allow'))
    Set-RelayRootAccess $shared $grant
    $root = $shared.CreateSubdirectory('checkout')
    $sibling = $shared.CreateSubdirectory('other')
    $state = $root.CreateSubdirectory('.relay-internal')
    Set-RelayRootAccess $state (New-RelayDacl -Private)
    $null = $root.CreateSubdirectory('bin')
    [IO.File]::WriteAllText("$root/bin/test.txt",'test')
    [IO.File]::WriteAllText("$state/test.txt",'private')
    $parentAcl = (Get-Acl -LiteralPath $shared.FullName).Sddl
    $siblingAcl = (Get-Acl -LiteralPath $sibling.FullName).Sddl
    $before = Get-RelayTree $root
    if (!$before.broad -or $before.entries.Count -ne 5) { throw 'Fixture inheritance' }
    $backup = Save-RelayTree $root $before $fixture
    $saved = Read-RelayDacl $root $fixture $backup.BackupId $backup.Digest
    if ($saved.GetSecurityDescriptorSddlForm('Access') -cne $before.entries['.']) { throw 'Backup round-trip' }
    Set-RelayRootAccess $root (New-RelayDacl)
    if (Test-RelayCodeAccess $root.FullName -Parent) { throw 'Parent risk hidden' }
    $after = Get-RelayTree $root
    if ($after.broad -or $after.entries['.relay-internal\test.txt'] -cne $before.entries['.relay-internal\test.txt']) { throw 'Protection' }
    Assert-AclFailure { Restore-RelayRoot $root $fixture $backup.BackupId ('0'*64) } 'Digest mismatch'
    Assert-AclFailure { Restore-RelayRoot $sibling $fixture $backup.BackupId $backup.Digest } 'Backup identity mismatch'
    Assert-AclFailure { Restore-RelayRoot $root $fixture '../bad' $backup.Digest } 'Invalid backup reference'
    Restore-RelayRoot $root $fixture $backup.BackupId $backup.Digest
    $restored = Get-RelayTree $root
    foreach ($key in $before.entries.Keys) {
        if ($restored.entries[$key] -cne $before.entries[$key]) { throw "Rollback differs for $key" }
    }
    if ($parentAcl -cne (Get-Acl -LiteralPath $shared.FullName).Sddl -or
        $siblingAcl -cne (Get-Acl -LiteralPath $sibling.FullName).Sddl) { throw 'External ACL changed' }
    $null = New-Item -ItemType HardLink -Path "$root/link.txt" -Target "$root/bin/test.txt"
    Assert-AclFailure { Get-RelayTree $root } 'Hard-linked file'
    Write-Output 'ACL isolation, protected state, digest, identity, rollback and hard-link tests passed'
} finally {
    if ($parent.FullName -ceq $fixture -and $parent.Name -cmatch '^relay-acl-test-[a-f0-9]{32}$' -and
        $parent.Parent.FullName -eq [IO.Path]::TrimEndingDirectorySeparator([IO.Path]::GetTempPath()) -and
        !($parent.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
        foreach ($relative in 'shared/checkout/link.txt','shared/checkout/bin/test.txt','shared/checkout/.relay-internal/test.txt') {
            [IO.File]::Delete((Join-Path $fixture $relative))
        }
        if ($backup) {
            [IO.File]::Delete("$fixture/$($backup.BackupId)/access.json")
            [IO.Directory]::Delete("$fixture/$($backup.BackupId)")
        }
        foreach ($relative in 'shared/checkout/bin','shared/checkout/.relay-internal','shared/checkout','shared/other','shared') {
            $path = Join-Path $fixture $relative
            if ([IO.Directory]::Exists($path)) { [IO.Directory]::Delete($path) }
        }
        $parent.Delete()
    }
}

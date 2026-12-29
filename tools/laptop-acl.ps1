#requires -Version 7.2
# Windows only. This file is never loaded by the scheduled tasks.
param([ValidateSet('Audit','Protect','Restore')][string]$Action='Audit',
      [string]$BackupId, [string]$Digest)

function New-RelayDacl([switch]$Private) {
    $acl = [Security.AccessControl.DirectorySecurity]::new()
    $acl.SetAccessRuleProtection($true,$false)
    $ids = @([Security.Principal.WindowsIdentity]::GetCurrent().User.Value)
    if (!$Private) { $ids += 'S-1-5-18','S-1-5-32-544' }
    foreach ($id in $ids) {
        $acl.AddAccessRule([Security.AccessControl.FileSystemAccessRule]::new(
            [Security.Principal.SecurityIdentifier]::new($id),'FullControl','ContainerInherit,ObjectInherit','None','Allow'))
    }
    return $acl
}

function Get-RelayTree([IO.DirectoryInfo]$Root) {
    # Inspect each directory before descending. Never follow a link into another project.
    $pending = [Collections.Generic.Stack[IO.DirectoryInfo]]::new()
    $pending.Push($Root)
    $me = [Security.Principal.WindowsIdentity]::GetCurrent().User.Value
    $trusted = $me,'S-1-5-18','S-1-5-32-544'
    $write = [Security.AccessControl.FileSystemRights]'Write,Delete,DeleteSubdirectoriesAndFiles,ChangePermissions,TakeOwnership'
    $entries = [Collections.Generic.Dictionary[string,string]]::new()
    $broad = 0
    while ($pending.Count) {
        $dir = $pending.Pop()
        if ($dir.Attributes -band [IO.FileAttributes]::ReparsePoint) { throw 'Linked directory' }
        foreach ($file in @($dir) + @($dir.GetFileSystemInfos() | Where-Object {
            if ($_.Attributes -band [IO.FileAttributes]::ReparsePoint) { throw 'Linked item' }
            if ($_ -is [IO.DirectoryInfo]) { $pending.Push($_) } else { $true }
        })) {
            if ($file -is [IO.FileInfo] -and $file.LinkType -eq 'HardLink') { throw 'Hard-linked file' }
            $acl = [IO.FileSystemAclExtensions]::GetAccessControl($file)
            $name = [IO.Path]::GetRelativePath($Root.FullName,$file.FullName)
            if ($acl.GetOwner([Security.Principal.SecurityIdentifier]).Value -notin $trusted) { throw 'Unexpected owner' }
            if ($acl.AreAccessRulesProtected -and $name -notin '.','.relay-local','.relay-internal','.relay-receivers') {
                throw 'Unexpected inheritance boundary'
            }
            $rules = $acl.GetAccessRules($true,$true,[Security.Principal.SecurityIdentifier])
            if (!$rules.Count) { throw 'Empty ACL' }
            foreach ($rule in $rules) {
                if ($rule.AccessControlType -eq 'Allow' -and $rule.IdentityReference.Value -notin $trusted -and
                    (($rule.FileSystemRights -band $write) -or ([long]$rule.FileSystemRights -band 0x50000000))) {
                    if (!$rule.IsInherited) { throw 'Unexpected explicit write access' }
                    $broad++
                }
            }
            $entries.Add($name,$acl.GetSecurityDescriptorSddlForm('Access'))
        }
    }
    foreach ($private in '.relay-internal','.relay-local','.relay-receivers') {
        if ($entries.ContainsKey($private) -and !$entries[$private].StartsWith('D:P')) { throw 'State inherits checkout access' }
    }
    [pscustomobject]@{entries=$entries; broad=$broad}
}

function Save-RelayTree([IO.DirectoryInfo]$Root,$Tree,[string]$Base) {
    $id = 'Relay-ACL-' + [guid]::NewGuid().ToString('N')
    $folder = [IO.DirectoryInfo]::new((Join-Path $Base $id))
    if ($folder.Exists -or ([IO.DirectoryInfo]::new($Base).Attributes -band [IO.FileAttributes]::ReparsePoint)) { throw 'Unsafe backup location' }
    [IO.FileSystemAclExtensions]::Create($folder,(New-RelayDacl -Private))
    $privateAcl = [IO.FileSystemAclExtensions]::GetAccessControl($folder)
    $rules = $privateAcl.GetAccessRules($true,$true,[Security.Principal.SecurityIdentifier])
    if (!$privateAcl.AreAccessRulesProtected -or $rules.Count -ne 1 -or
        $rules[0].IdentityReference.Value -ne [Security.Principal.WindowsIdentity]::GetCurrent().User.Value) {
        throw 'Backup directory must be private'
    }
    $file = Join-Path $folder.FullName 'access.json'
    $data = [ordered]@{
        root=$Root.FullName
        owner=[Security.Principal.WindowsIdentity]::GetCurrent().User.Value
        parent=(Get-Acl -LiteralPath $Root.Parent.FullName).Sddl
        entries=$Tree.entries
    }
    [IO.File]::WriteAllText($file,($data | ConvertTo-Json -Depth 4 -Compress))
    $hash = (Get-FileHash -LiteralPath $file -Algorithm SHA256).Hash
    [pscustomobject]@{BackupId=$id; Digest=$hash}
}

function Set-RelayRootAccess([IO.DirectoryInfo]$Root,[Security.AccessControl.DirectorySecurity]$Acl) {
    $Root.Refresh()
    if (!$Root.Exists -or ($Root.Attributes -band [IO.FileAttributes]::ReparsePoint)) { throw 'Unsafe root' }
    # Only the root DACL is set. Windows updates inherited ACEs, leaving protected state alone.
    [IO.FileSystemAclExtensions]::SetAccessControl($Root,$Acl)
}

function Read-RelayDacl([IO.DirectoryInfo]$Root,[string]$Base,[string]$Id,[string]$Hash) {
    if ($Id -cnotmatch '\ARelay-ACL-[a-f0-9]{32}\z' -or $Hash -notmatch '\A[a-f0-9]{64}\z') { throw 'Invalid backup reference' }
    $folder = Join-Path $Base $Id
    $file = Join-Path $folder 'access.json'
    foreach ($path in $Base,$folder,$file) {
        if ((Get-Item -Force -LiteralPath $path).Attributes -band [IO.FileAttributes]::ReparsePoint) { throw 'Linked backup path' }
    }
    $bytes = [IO.File]::ReadAllBytes($file)
    if ([Convert]::ToHexString([Security.Cryptography.SHA256]::HashData($bytes)) -ne $Hash) { throw 'Digest mismatch' }
    $data = [Text.Encoding]::UTF8.GetString($bytes) | ConvertFrom-Json -AsHashtable
    if ($data.root -cne $Root.FullName -or $data.owner -ne [Security.Principal.WindowsIdentity]::GetCurrent().User.Value -or
        $data.parent -cne (Get-Acl -LiteralPath $Root.Parent.FullName).Sddl -or !$data.entries['.']) { throw 'Backup identity mismatch' }
    $acl = [Security.AccessControl.DirectorySecurity]::new()
    $acl.SetSecurityDescriptorSddlForm($data.entries['.'],'Access')
    return $acl
}

function Restore-RelayRoot([IO.DirectoryInfo]$Root,[string]$Base,[string]$Id,[string]$Hash) {
    $original = Read-RelayDacl $Root $Base $Id $Hash
    Set-RelayRootAccess $Root $original
}

if ($MyInvocation.InvocationName -ne '.') {
    $ErrorActionPreference = 'Stop'
    if (!$IsWindows) { throw 'Windows NTFS required' }
    $root = Get-Item -LiteralPath "$PSScriptRoot/.." -Force
    if ([IO.DriveInfo]::new($root.Root.FullName).DriveFormat -ne 'NTFS' -or
        !(Test-Path -LiteralPath "$root/.git" -PathType Container) -or
        !(Test-Path -LiteralPath "$root/relay.ps1" -PathType Leaf) -or
        !(Test-Path -LiteralPath "$root/.relay-internal/laptop-enabled")) { throw 'Expected active Relay checkout' }
    $base = [Environment]::GetFolderPath('LocalApplicationData')
    if (!$base -or $base.StartsWith($root.FullName + '\',[StringComparison]::OrdinalIgnoreCase)) { throw 'Expected external backup folder' }
    $tree = Get-RelayTree $root
    Write-Output "Objects=$($tree.entries.Count) UntrustedWriteRules=$($tree.broad)"
    if ($Action -eq 'Audit') { if ($tree.broad) { exit 1 }; exit 0 }
    if ($Action -eq 'Protect' -and !$tree.broad) { Write-Output 'Already protected'; exit 0 }
    if ($Action -eq 'Protect') {
        $current = Get-Acl -LiteralPath $root.FullName
        if ($current.AreAccessRulesProtected -or $current.GetAccessRules($true,$false,[Security.Principal.SecurityIdentifier]).Count) {
            throw 'Review custom ACL'
        }
    }
    foreach ($flag in 'lock','applying','restoring','paused','backup-due','observation/status.json.new') {
        if (Test-Path -LiteralPath "$root/.relay-internal/$flag") { throw 'Maintenance in progress' }
    }
    $lines = @(Get-Content -LiteralPath "$root/.relay-internal/compose.env" | Where-Object { $_ -match '^COMPOSE_PROJECT_NAME=' })
    if ($lines.Count -ne 1 -or $lines[0] -cnotmatch '^COMPOSE_PROJECT_NAME=(relayinternal[0-9a-f]{20})$') { throw 'Project identity' }
    $project = $Matches[1]
    foreach ($role in 'Watchdog','Backup','Observer') {
        $task = Get-ScheduledTask -TaskPath "\Relay-$project\" -TaskName "Relay-$project-$role"
        $launcher = if ($role -eq 'Observer') { 'relay-observe.exe' } else { 'relay-laptop.exe' }
        if ($task.Actions.Count -ne 1 -or $task.Actions[0].Execute -ne "$($root.FullName)\bin\$launcher") { throw 'Review task ownership' }
        $next = ($task | Get-ScheduledTaskInfo).NextRunTime
        if ($task.State -ne 'Ready' -or $next -lt (Get-Date).AddSeconds(90)) { throw 'Wait for an idle window' }
    }
    if ($Action -eq 'Protect') {
        $backup = Save-RelayTree $root $tree $base
        Write-Output ($backup | ConvertTo-Json -Compress)
        $saved = Read-RelayDacl $root $base $backup.BackupId $backup.Digest
        if ($saved.GetSecurityDescriptorSddlForm('Access') -cne $tree.entries['.']) { throw 'Backup round-trip failed' }
        if ((Get-Acl -LiteralPath $root.FullName).GetSecurityDescriptorSddlForm('Access') -cne $tree.entries['.']) { throw 'Root changed' }
        Set-RelayRootAccess $root (New-RelayDacl)
    } else {
        Restore-RelayRoot $root $base $BackupId $Digest
    }
    $after = Get-RelayTree $root
    foreach ($name in $tree.entries.Keys) {
        if ($name -match '^\.relay-(internal|local|receivers)(\\|$)' -and $tree.entries[$name] -cne $after.entries[$name]) {
            throw 'Private permissions changed'
        }
    }
    if ($Action -eq 'Protect' -and $after.broad) { throw 'Review remaining write permissions' }
    Write-Output "Verified objects=$($after.entries.Count) UntrustedWriteRules=$($after.broad)"
}

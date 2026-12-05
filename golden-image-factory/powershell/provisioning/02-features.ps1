<#
.SYNOPSIS
  windows-base feature baseline: remove legacy/unsafe features, add the ones
  the image needs. Installs only from the local component store (no media).
#>
[CmdletBinding()]
param(
    [string[]] $Present = @('Windows-Server-Backup'),
    [string[]] $Absent  = @('PowerShell-V2', 'FS-SMB1', 'Telnet-Client')
)
$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'common.ps1')
Enter-ProvisionLog -Name '02-features'
try {
    foreach ($name in $Absent) {
        $f = Get-WindowsFeature -Name $name
        if ($null -eq $f) { Write-ProvisionStep $name 'not available on this edition'; continue }
        if ($f.Installed) {
            $r = Uninstall-WindowsFeature -Name $name
            Write-ProvisionStep $name "removed (restart needed: $($r.RestartNeeded))"
        } else { Write-ProvisionStep $name 'already absent' }
    }
    foreach ($name in $Present) {
        $f = Get-WindowsFeature -Name $name
        if ($null -eq $f) { throw "feature $name is not available" }
        if (-not $f.Installed) {
            $r = Install-WindowsFeature -Name $name
            if (-not $r.Success) { throw "install of $name failed" }
            Write-ProvisionStep $name "installed (restart needed: $($r.RestartNeeded))"
        } else { Write-ProvisionStep $name 'already installed' }
    }
}
finally { Exit-ProvisionLog }

<#
.SYNOPSIS
  windows-base post-install configuration. Idempotent: each step checks the
  current state first and logs what it changed.
#>
[CmdletBinding()]
param()
$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'common.ps1')
Enter-ProvisionLog -Name '01-post-install'
try {
    # Power plan: High performance (servers should not sleep).
    $highPerf = '8c5e7fda-e8bf-4a96-9a85-a6e23a8c635c'
    if ((powercfg /getactivescheme) -notmatch $highPerf) {
        powercfg /setactive $highPerf | Out-Null
        Write-ProvisionStep 'power plan' 'set to High performance'
    } else { Write-ProvisionStep 'power plan' 'already High performance' }

    # No hibernation file on a server image.
    $hib = Get-ItemProperty 'HKLM:\SYSTEM\CurrentControlSet\Control\Power' -Name HibernateEnabled -ErrorAction SilentlyContinue
    if ($null -eq $hib -or $hib.HibernateEnabled -ne 0) {
        powercfg /hibernate off | Out-Null
        Write-ProvisionStep 'hibernation' 'disabled'
    } else { Write-ProvisionStep 'hibernation' 'already disabled' }

    # Strong crypto for .NET (TLS 1.2+ by default).
    foreach ($key in 'HKLM:\SOFTWARE\Microsoft\.NETFramework\v4.0.30319', 'HKLM:\SOFTWARE\Wow6432Node\Microsoft\.NETFramework\v4.0.30319') {
        Set-RegistryValueIdempotent -Path $key -Name 'SchUseStrongCrypto' -Value 1
        Set-RegistryValueIdempotent -Path $key -Name 'SystemDefaultTlsVersions' -Value 1
    }

    # Script execution policy for the machine.
    if ((Get-ExecutionPolicy -Scope LocalMachine) -ne 'RemoteSigned') {
        Set-ExecutionPolicy -Scope LocalMachine -ExecutionPolicy RemoteSigned -Force
        Write-ProvisionStep 'execution policy' 'set to RemoteSigned'
    } else { Write-ProvisionStep 'execution policy' 'already RemoteSigned' }

    # Server Manager must not pop up at logon (no-op on Server Core).
    Set-RegistryValueIdempotent -Path 'HKLM:\SOFTWARE\Microsoft\ServerManager' -Name 'DoNotOpenServerManagerAtLogon' -Value 1

    # Image metadata for later inspection.
    Set-RegistryValueIdempotent -Path 'HKLM:\SOFTWARE\GoldenImage' -Name 'Image' -Value 'windows-base' -Type String
    Set-RegistryValueIdempotent -Path 'HKLM:\SOFTWARE\GoldenImage' -Name 'ProvisionedBy' -Value 'golden-image-factory' -Type String
}
finally { Exit-ProvisionLog }

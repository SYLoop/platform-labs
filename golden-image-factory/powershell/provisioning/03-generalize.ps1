<#
.SYNOPSIS
  windows-base cleanup / generalization before capture: component store
  cleanup, temp files, event logs, zero free space for qcow2 compression, and
  the shutdown script Packer calls. Sysprep /generalize is opt-in (-Sysprep):
  the local image keeps its WinRM certificate so the smoke test can reach it;
  see README "Decisions".
#>
[CmdletBinding()]
param([switch] $Sysprep)
$ErrorActionPreference = 'Stop'
. (Join-Path $PSScriptRoot 'common.ps1')
Enter-ProvisionLog -Name '03-generalize'
try {
    Write-ProvisionStep 'component store' 'DISM /StartComponentCleanup /ResetBase'
    & dism.exe /Online /Cleanup-Image /StartComponentCleanup /ResetBase /Quiet /NoRestart
    if ($LASTEXITCODE -notin 0, 3010) { throw "DISM cleanup failed with $LASTEXITCODE" }

    foreach ($p in "$env:SystemRoot\Temp\*", "$env:TEMP\*", "$env:SystemRoot\SoftwareDistribution\Download\*") {
        Remove-Item -Path $p -Recurse -Force -ErrorAction SilentlyContinue
    }
    Write-ProvisionStep 'temp files' 'removed'

    # Shutdown script used by Packer: clear event logs last, then optional sysprep or power off.
    $shutdown = @'
Get-WinEvent -ListLog * -ErrorAction SilentlyContinue | Where-Object { $_.RecordCount -gt 0 -and $_.IsEnabled } |
    ForEach-Object { try { [System.Diagnostics.Eventing.Reader.EventLogSession]::GlobalSession.ClearLog($_.LogName) } catch { Write-Verbose "skip $($_)" } }
__SHUTDOWN__
'@
    $cmd = if ($Sysprep) { '& "$env:SystemRoot\System32\Sysprep\sysprep.exe" /generalize /oobe /shutdown /quiet /mode:vm' } else { 'Stop-Computer -Force' }
    New-Item -ItemType Directory -Force -Path 'C:\ProgramData\GoldenImage' | Out-Null
    Set-Content -Path 'C:\ProgramData\GoldenImage\shutdown.ps1' -Value $shutdown.Replace('__SHUTDOWN__', $cmd) -Encoding UTF8
    Write-ProvisionStep 'shutdown script' "written (sysprep: $([bool]$Sysprep))"

    # Zero free space so the compressed qcow2 drops it.
    $path = 'C:\zero.fill'
    $buf = New-Object byte[] (64MB)
    $fs = [System.IO.File]::Open($path, 'Create')
    try { while ($true) { $fs.Write($buf, 0, $buf.Length) } } catch [System.IO.IOException] { Write-Verbose 'disk full' } finally { $fs.Dispose() }
    Remove-Item $path -Force
    Write-ProvisionStep 'free space' 'zeroed'
}
finally { Exit-ProvisionLog }

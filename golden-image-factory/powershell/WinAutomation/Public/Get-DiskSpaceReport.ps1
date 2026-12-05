function Get-DiskSpaceReport {
    <#
    .SYNOPSIS
      Free-space report for fixed drives, flagging those below a threshold.
    .DESCRIPTION
      Uses System.IO.DriveInfo, so it runs on Windows and under pwsh on Linux.
      Drives can be injected through -Drive (any objects with Name, DriveType,
      IsReady, TotalSize, AvailableFreeSpace) for testing.
    .EXAMPLE
      Get-DiskSpaceReport -ThresholdPercent 15 | Where-Object BelowThreshold
    #>
    [CmdletBinding()]
    [OutputType([pscustomobject])]
    param(
        [ValidateRange(0, 100)]
        [double] $ThresholdPercent = 10,

        [object[]] $Drive
    )
    if (-not $PSBoundParameters.ContainsKey('Drive')) {
        $Drive = [System.IO.DriveInfo]::GetDrives()
    }
    foreach ($d in $Drive) {
        if ("$($d.DriveType)" -ne 'Fixed' -or -not $d.IsReady -or $d.TotalSize -le 0) { continue }
        $pct = [math]::Round(100.0 * $d.AvailableFreeSpace / $d.TotalSize, 2)
        [pscustomobject]@{
            PSTypeName     = 'WinAutomation.DiskSpace'
            Name           = $d.Name
            SizeGB         = [math]::Round($d.TotalSize / 1GB, 2)
            FreeGB         = [math]::Round($d.AvailableFreeSpace / 1GB, 2)
            PercentFree    = $pct
            BelowThreshold = $pct -lt $ThresholdPercent
        }
    }
}

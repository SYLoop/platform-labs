function Get-HostHealthReport {
    <#
    .SYNOPSIS
      One health report: services, disk space and recent errors, with an
      overall Healthy flag. -AsJson returns it as JSON for pipelines.
    .EXAMPLE
      Get-HostHealthReport -Service WinRM, EventLog -AsJson
    #>
    [CmdletBinding()]
    [OutputType([pscustomobject], [string])]
    param(
        [string[]] $Service = @('EventLog', 'WinRM'),
        [double] $DiskThresholdPercent = 10,
        [int] $EventHours = 24,
        [switch] $AsJson
    )
    $services = @(Get-ServiceHealth -Name $Service)
    $disks = @(Get-DiskSpaceReport -ThresholdPercent $DiskThresholdPercent)
    $events = @(Get-EventLogSummary -Hours $EventHours -Level Error)
    $report = [pscustomobject]@{
        ComputerName = [System.Environment]::MachineName
        GeneratedAt  = (Get-Date).ToUniversalTime().ToString('o')
        Healthy      = (@($services | Where-Object { -not $_.Healthy }).Count -eq 0) -and
                       (@($disks | Where-Object BelowThreshold).Count -eq 0)
        Services     = $services
        Disks        = $disks
        RecentErrors = $events
    }
    if ($AsJson) { return ($report | ConvertTo-Json -Depth 5) }
    $report
}

function Get-EventLogSummary {
    <#
    .SYNOPSIS
      Summarises recent event-log entries by provider and event id.
    .DESCRIPTION
      Collects events from one or more logs since a point in time, at or above
      a severity (Critical=1, Error=2, Warning=3, Information=4), and returns
      one row per log/provider/id with the count and the newest message.
    .EXAMPLE
      Get-EventLogSummary -LogName System, Application -Hours 24 -Level Error
    #>
    [CmdletBinding()]
    [OutputType([pscustomobject])]
    param(
        [ValidateNotNullOrEmpty()]
        [string[]] $LogName = @('System', 'Application'),

        [ValidateRange(1, 8760)]
        [int] $Hours = 24,

        [ValidateSet('Critical', 'Error', 'Warning', 'Information')]
        [string] $Level = 'Warning',

        [ValidateRange(1, 100000)]
        [int] $MaxEvents = 5000
    )
    $levels = @{ Critical = 1; Error = 2; Warning = 3; Information = 4 }
    $since = (Get-Date).AddHours(-$Hours)
    foreach ($log in $LogName) {
        $filter = @{ LogName = $log; StartTime = $since; Level = 1..$levels[$Level] }
        $events = @(Get-WinEvent -FilterHashtable $filter -MaxEvents $MaxEvents -ErrorAction SilentlyContinue)
        $events | Group-Object -Property ProviderName, Id | ForEach-Object {
            $newest = $_.Group | Sort-Object -Property TimeCreated -Descending | Select-Object -First 1
            [pscustomobject]@{
                PSTypeName    = 'WinAutomation.EventSummary'
                LogName       = $log
                ProviderName  = $newest.ProviderName
                Id            = $newest.Id
                Level         = $newest.LevelDisplayName
                Count         = $_.Count
                LastSeen      = $newest.TimeCreated
                LatestMessage = "$($newest.Message)".Split("`n")[0].Trim()
            }
        } | Sort-Object -Property Count -Descending
    }
}

function Restart-ManagedService {
    <#
    .SYNOPSIS
      Restarts a service and waits until it is Running again.
    .DESCRIPTION
      Supports -WhatIf/-Confirm. Polls the service status every
      PollIntervalMilliseconds until Running or TimeoutSeconds elapse, retrying
      the restart up to RetryCount times. Returns a result object with the
      attempts used and elapsed time; throws when the service never comes back.
    .EXAMPLE
      Restart-ManagedService -Name Spooler -TimeoutSeconds 30
    #>
    [CmdletBinding(SupportsShouldProcess, ConfirmImpact = 'Medium')]
    [OutputType([pscustomobject])]
    param(
        [Parameter(Mandatory, ValueFromPipeline, ValueFromPipelineByPropertyName)]
        [ValidateNotNullOrEmpty()]
        [string] $Name,

        [ValidateRange(1, 3600)]
        [int] $TimeoutSeconds = 60,

        [ValidateRange(0, 10)]
        [int] $RetryCount = 1,

        [ValidateRange(10, 10000)]
        [int] $PollIntervalMilliseconds = 500
    )
    process {
        $svc = Get-Service -Name $Name -ErrorAction Stop
        if ("$($svc.StartType)" -eq 'Disabled') {
            throw "Service '$Name' is disabled; enable it before restarting."
        }
        if (-not $PSCmdlet.ShouldProcess($Name, 'Restart service')) { return }

        $watch = [System.Diagnostics.Stopwatch]::StartNew()
        for ($attempt = 1; $attempt -le ($RetryCount + 1); $attempt++) {
            Restart-Service -Name $Name -Force -ErrorAction Stop
            $deadline = (Get-Date).AddSeconds($TimeoutSeconds)
            do {
                $status = "$((Get-Service -Name $Name).Status)"
                if ($status -eq 'Running') {
                    return [pscustomobject]@{
                        PSTypeName = 'WinAutomation.RestartResult'
                        Name = $Name; Status = $status; Attempts = $attempt
                        ElapsedMs = [int]$watch.Elapsed.TotalMilliseconds
                    }
                }
                Start-Sleep -Milliseconds $PollIntervalMilliseconds
            } while ((Get-Date) -lt $deadline)
            Write-Warning "Service '$Name' not Running after attempt $attempt ($status)."
        }
        throw "Service '$Name' did not reach Running after $($RetryCount + 1) attempt(s)."
    }
}

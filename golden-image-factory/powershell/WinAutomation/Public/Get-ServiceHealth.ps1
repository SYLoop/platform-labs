function Get-ServiceHealth {
    <#
    .SYNOPSIS
      Reports whether services are in their expected state.
    .DESCRIPTION
      A service is healthy when it exists and, for start type Automatic, is
      Running; Disabled services are healthy when Stopped. Missing services are
      reported (Exists = $false) instead of throwing, so one report covers a
      whole baseline list.
    .PARAMETER Name
      Service names. Accepts pipeline input.
    .PARAMETER ExpectedStatus
      Override the expected status for every service in this call.
    .EXAMPLE
      Get-ServiceHealth -Name WinRM, EventLog
    #>
    [CmdletBinding()]
    [OutputType([pscustomobject])]
    param(
        [Parameter(Mandatory, ValueFromPipeline, ValueFromPipelineByPropertyName)]
        [ValidateNotNullOrEmpty()]
        [string[]] $Name,

        [ValidateSet('Running', 'Stopped')]
        [string] $ExpectedStatus
    )
    process {
        foreach ($n in $Name) {
            $svc = Get-Service -Name $n -ErrorAction SilentlyContinue
            if (-not $svc) {
                [pscustomobject]@{
                    PSTypeName = 'WinAutomation.ServiceHealth'
                    Name = $n; Exists = $false; Status = $null; StartType = $null
                    Expected = $ExpectedStatus; Healthy = $false
                }
                continue
            }
            $startType = "$($svc.StartType)"
            $expected = if ($ExpectedStatus) { $ExpectedStatus }
                        elseif ($startType -eq 'Automatic') { 'Running' }
                        elseif ($startType -eq 'Disabled') { 'Stopped' }
                        else { $null }
            [pscustomobject]@{
                PSTypeName = 'WinAutomation.ServiceHealth'
                Name      = $svc.Name
                Exists    = $true
                Status    = "$($svc.Status)"
                StartType = $startType
                Expected  = $expected
                Healthy   = ($null -eq $expected) -or ("$($svc.Status)" -eq $expected)
            }
        }
    }
}

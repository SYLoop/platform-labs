#Requires -Modules @{ ModuleName = 'Pester'; ModuleVersion = '5.0.0' }
# Unit tests for WinAutomation. Windows-only cmdlets are mocked, so the suite
# runs under pwsh on Linux (pipeline Validate stage) as well as on Windows.

BeforeAll {
    $modulePath = Join-Path -Path $PSScriptRoot -ChildPath '../WinAutomation/WinAutomation.psd1'
    # Windows-only cmdlets do not exist under pwsh on Linux; Pester can only
    # mock commands that exist, so define inert stubs there.
    if (-not (Get-Command Get-WinEvent -ErrorAction SilentlyContinue)) {
        function global:Get-WinEvent {
            [CmdletBinding()]
            param([hashtable] $FilterHashtable, [int] $MaxEvents)
            $null = $FilterHashtable, $MaxEvents
        }
    }
    if (-not (Get-Command Get-Service -ErrorAction SilentlyContinue)) {
        function global:Get-Service {
            [CmdletBinding()]
            param([string] $Name)
            $null = $Name
        }
    }
    if (-not (Get-Command Restart-Service -ErrorAction SilentlyContinue)) {
        function global:Restart-Service {
            [CmdletBinding(SupportsShouldProcess)]
            param([string] $Name, [switch] $Force)
            if ($PSCmdlet.ShouldProcess($Name, 'restart')) { $null = $Force }
        }
    }
    Import-Module $modulePath -Force
    function Get-FakeService {
        param([string] $Name, [string] $Status, [string] $StartType)
        [pscustomobject]@{ Name = $Name; Status = $Status; StartType = $StartType }
    }
}

AfterAll {
    Remove-Module WinAutomation -ErrorAction SilentlyContinue
}

Describe 'Module manifest' {
    It 'is a valid manifest' {
        { Test-ModuleManifest -Path (Join-Path -Path $PSScriptRoot -ChildPath '../WinAutomation/WinAutomation.psd1') } | Should -Not -Throw
    }
    It 'exports exactly the documented functions' {
        (Get-Command -Module WinAutomation).Name | Sort-Object |
            Should -Be @('Get-DiskSpaceReport', 'Get-EventLogSummary', 'Get-HostHealthReport', 'Get-ServiceHealth', 'Restart-ManagedService')
    }
    It 'every exported function has comment-based help with a synopsis and an example' {
        foreach ($cmd in Get-Command -Module WinAutomation) {
            $help = Get-Help $cmd.Name -Full
            $help.Synopsis | Should -Not -BeNullOrEmpty
            $help.Examples | Should -Not -BeNullOrEmpty
        }
    }
}

Describe 'Get-ServiceHealth' {
    It 'an Automatic service that is Running is healthy' {
        Mock -ModuleName WinAutomation Get-Service { Get-FakeService -Name 'WinRM' -Status 'Running' -StartType 'Automatic' }
        $r = Get-ServiceHealth -Name WinRM
        $r.Healthy | Should -BeTrue
        $r.Expected | Should -Be 'Running'
    }
    It 'an Automatic service that is Stopped is unhealthy' {
        Mock -ModuleName WinAutomation Get-Service { Get-FakeService -Name 'WinRM' -Status 'Stopped' -StartType 'Automatic' }
        (Get-ServiceHealth -Name WinRM).Healthy | Should -BeFalse
    }
    It 'a Disabled service is healthy only when Stopped' {
        Mock -ModuleName WinAutomation Get-Service { Get-FakeService -Name 'Spooler' -Status 'Stopped' -StartType 'Disabled' }
        (Get-ServiceHealth -Name Spooler).Healthy | Should -BeTrue
        Mock -ModuleName WinAutomation Get-Service { Get-FakeService -Name 'Spooler' -Status 'Running' -StartType 'Disabled' }
        (Get-ServiceHealth -Name Spooler).Healthy | Should -BeFalse
    }
    It 'a Manual service has no expectation and is healthy' {
        Mock -ModuleName WinAutomation Get-Service { Get-FakeService -Name 'BITS' -Status 'Stopped' -StartType 'Manual' }
        $r = Get-ServiceHealth -Name BITS
        $r.Expected | Should -BeNullOrEmpty
        $r.Healthy | Should -BeTrue
    }
    It 'reports a missing service instead of throwing' {
        Mock -ModuleName WinAutomation Get-Service { $null }
        $r = Get-ServiceHealth -Name NoSuchService
        $r.Exists | Should -BeFalse
        $r.Healthy | Should -BeFalse
    }
    It 'honours -ExpectedStatus' {
        Mock -ModuleName WinAutomation Get-Service { Get-FakeService -Name 'BITS' -Status 'Stopped' -StartType 'Manual' }
        (Get-ServiceHealth -Name BITS -ExpectedStatus Running).Healthy | Should -BeFalse
    }
    It 'accepts pipeline input and returns one row per name' {
        Mock -ModuleName WinAutomation Get-Service { Get-FakeService -Name $Name -Status 'Running' -StartType 'Automatic' }
        $r = 'A', 'B', 'C' | Get-ServiceHealth
        $r.Count | Should -Be 3
        $r.Name | Should -Be @('A', 'B', 'C')
    }
}

Describe 'Restart-ManagedService' {
    BeforeEach {
        Mock -ModuleName WinAutomation Start-Sleep { }
        Mock -ModuleName WinAutomation Restart-Service { }
    }
    It 'restarts once and returns when the service is Running' {
        Mock -ModuleName WinAutomation Get-Service { Get-FakeService -Name 'Spooler' -Status 'Running' -StartType 'Automatic' }
        $r = Restart-ManagedService -Name Spooler -Confirm:$false
        $r.Attempts | Should -Be 1
        $r.Status | Should -Be 'Running'
        Should -Invoke -ModuleName WinAutomation Restart-Service -Times 1 -Exactly
    }
    It 'does nothing under -WhatIf' {
        Mock -ModuleName WinAutomation Get-Service { Get-FakeService -Name 'Spooler' -Status 'Running' -StartType 'Automatic' }
        Restart-ManagedService -Name Spooler -WhatIf | Should -BeNullOrEmpty
        Should -Invoke -ModuleName WinAutomation Restart-Service -Times 0 -Exactly
    }
    It 'refuses a Disabled service' {
        Mock -ModuleName WinAutomation Get-Service { Get-FakeService -Name 'Spooler' -Status 'Stopped' -StartType 'Disabled' }
        { Restart-ManagedService -Name Spooler -Confirm:$false } | Should -Throw '*disabled*'
        Should -Invoke -ModuleName WinAutomation Restart-Service -Times 0 -Exactly
    }
    It 'retries when the first restart never reaches Running' {
        $script:calls = 0
        Mock -ModuleName WinAutomation Get-Service {
            $script:calls++
            # call 1: precheck; calls 2..: polling. Running from the 4th call on.
            $status = if ($script:calls -ge 4) { 'Running' } else { 'StartPending' }
            Get-FakeService -Name 'Spooler' -Status $status -StartType 'Automatic'
        }
        Mock -ModuleName WinAutomation Get-Date { [datetime]'2026-01-01T00:00:00' } -ParameterFilter { -not $PSBoundParameters.Count }
        $r = Restart-ManagedService -Name Spooler -TimeoutSeconds 1 -RetryCount 2 -Confirm:$false -WarningAction SilentlyContinue
        $r.Status | Should -Be 'Running'
    }
    It 'throws after the retries are used up' {
        Mock -ModuleName WinAutomation Get-Service { Get-FakeService -Name 'Spooler' -Status 'Stopped' -StartType 'Automatic' }
        { Restart-ManagedService -Name Spooler -TimeoutSeconds 1 -RetryCount 1 -PollIntervalMilliseconds 10 -Confirm:$false -WarningAction SilentlyContinue } |
            Should -Throw '*did not reach Running after 2 attempt*'
        Should -Invoke -ModuleName WinAutomation Restart-Service -Times 2 -Exactly
    }
    It 'propagates a missing service as an error' {
        Mock -ModuleName WinAutomation Get-Service { throw 'Cannot find any service with service name' }
        { Restart-ManagedService -Name Nope -Confirm:$false } | Should -Throw
    }
}

Describe 'Get-EventLogSummary' {
    BeforeAll {
        $now = Get-Date
        $script:fakeEvents = @(
            [pscustomobject]@{ ProviderName = 'Disk'; Id = 7; LevelDisplayName = 'Error'; TimeCreated = $now.AddMinutes(-5); Message = "bad block`nmore" }
            [pscustomobject]@{ ProviderName = 'Disk'; Id = 7; LevelDisplayName = 'Error'; TimeCreated = $now.AddMinutes(-1); Message = 'bad block again' }
            [pscustomobject]@{ ProviderName = 'Service Control Manager'; Id = 7031; LevelDisplayName = 'Error'; TimeCreated = $now.AddMinutes(-3); Message = 'service crashed' }
        )
    }
    It 'groups by provider and id, newest message first line, highest count first' {
        Mock -ModuleName WinAutomation Get-WinEvent { $script:fakeEvents }
        $r = @(Get-EventLogSummary -LogName System -Level Error)
        $r.Count | Should -Be 2
        $r[0].ProviderName | Should -Be 'Disk'
        $r[0].Count | Should -Be 2
        $r[0].LatestMessage | Should -Be 'bad block again'
    }
    It 'builds the filter from -Hours and -Level' {
        Mock -ModuleName WinAutomation Get-WinEvent { } -Verifiable -ParameterFilter {
            $FilterHashtable.LogName -eq 'Application' -and
            (Compare-Object $FilterHashtable.Level @(1, 2)) -eq $null -and
            $FilterHashtable.StartTime -lt (Get-Date).AddHours(-47)
        }
        Get-EventLogSummary -LogName Application -Hours 48 -Level Error | Should -BeNullOrEmpty
        Should -InvokeVerifiable
    }
    It 'queries every log it is given' {
        Mock -ModuleName WinAutomation Get-WinEvent { }
        Get-EventLogSummary -LogName System, Application, Security | Out-Null
        Should -Invoke -ModuleName WinAutomation Get-WinEvent -Times 3 -Exactly
    }
    It 'rejects an out-of-range -Hours' {
        { Get-EventLogSummary -Hours 0 } | Should -Throw
    }
}

Describe 'Get-DiskSpaceReport' {
    BeforeAll {
        $script:drives = @(
            [pscustomobject]@{ Name = 'C:\'; DriveType = 'Fixed'; IsReady = $true; TotalSize = 100GB; AvailableFreeSpace = 5GB }
            [pscustomobject]@{ Name = 'D:\'; DriveType = 'Fixed'; IsReady = $true; TotalSize = 200GB; AvailableFreeSpace = 150GB }
            [pscustomobject]@{ Name = 'E:\'; DriveType = 'CDRom'; IsReady = $true; TotalSize = 4GB; AvailableFreeSpace = 0 }
            [pscustomobject]@{ Name = 'F:\'; DriveType = 'Fixed'; IsReady = $false; TotalSize = 0; AvailableFreeSpace = 0 }
        )
    }
    It 'reports fixed, ready drives only' {
        (Get-DiskSpaceReport -Drive $script:drives).Name | Should -Be @('C:\', 'D:\')
    }
    It 'computes percent free and GB' {
        $c = Get-DiskSpaceReport -Drive $script:drives | Where-Object Name -eq 'C:\'
        $c.PercentFree | Should -Be 5
        $c.SizeGB | Should -Be 100
        $c.FreeGB | Should -Be 5
    }
    It 'flags drives below the threshold' {
        $r = Get-DiskSpaceReport -Drive $script:drives -ThresholdPercent 10
        ($r | Where-Object BelowThreshold).Name | Should -Be 'C:\'
    }
    It 'reads the real drives of the host when none are given' {
        $r = @(Get-DiskSpaceReport -ThresholdPercent 0)
        $r.Count | Should -BeGreaterThan 0
        $r | ForEach-Object { $_.PercentFree | Should -BeGreaterOrEqual 0 }
    }
}

Describe 'Get-HostHealthReport' {
    BeforeEach {
        Mock -ModuleName WinAutomation Get-WinEvent { }
        Mock -ModuleName WinAutomation Get-Service { Get-FakeService -Name $Name -Status 'Running' -StartType 'Automatic' }
    }
    It 'is healthy when services run and disks have space' {
        Mock -ModuleName WinAutomation Get-DiskSpaceReport { [pscustomobject]@{ Name = 'C:\'; BelowThreshold = $false } }
        (Get-HostHealthReport).Healthy | Should -BeTrue
    }
    It 'is unhealthy when a disk is below the threshold' {
        Mock -ModuleName WinAutomation Get-DiskSpaceReport { [pscustomobject]@{ Name = 'C:\'; BelowThreshold = $true } }
        (Get-HostHealthReport).Healthy | Should -BeFalse
    }
    It 'is unhealthy when a service is down' {
        Mock -ModuleName WinAutomation Get-DiskSpaceReport { }
        Mock -ModuleName WinAutomation Get-Service { Get-FakeService -Name $Name -Status 'Stopped' -StartType 'Automatic' }
        (Get-HostHealthReport -Service WinRM).Healthy | Should -BeFalse
    }
    It 'returns valid JSON with -AsJson' {
        Mock -ModuleName WinAutomation Get-DiskSpaceReport { }
        $o = Get-HostHealthReport -AsJson | ConvertFrom-Json
        $o.Services.Count | Should -Be 2
        $o.PSObject.Properties.Name | Should -Contain 'RecentErrors'
    }
}

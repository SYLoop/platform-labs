@{
    RootModule           = 'WinAutomation.psm1'
    ModuleVersion        = '1.0.0'
    GUID                 = '6f1d7c1e-3a8b-4b8e-9d0f-2a6c5e9b1f42'
    Author               = 'yansigit'
    CompanyName          = 'platform-labs'
    Copyright            = '(c) yansigit. MIT License.'
    Description          = 'Windows server operations helpers: service health and managed restarts, event-log summaries, disk-space reporting. Part of the Golden Image Factory side project.'
    PowerShellVersion    = '5.1'
    CompatiblePSEditions = @('Desktop', 'Core')
    FunctionsToExport    = @(
        'Get-ServiceHealth'
        'Restart-ManagedService'
        'Get-EventLogSummary'
        'Get-DiskSpaceReport'
        'Get-HostHealthReport'
    )
    CmdletsToExport      = @()
    VariablesToExport    = @()
    AliasesToExport      = @()
    PrivateData          = @{
        PSData = @{
            Tags       = @('Windows', 'Operations', 'Services', 'EventLog', 'Disk')
            LicenseUri = 'https://github.com/yansigit/platform-labs/blob/main/LICENSE'
            ProjectUri = 'https://github.com/yansigit/platform-labs/tree/main/golden-image-factory'
        }
    }
}

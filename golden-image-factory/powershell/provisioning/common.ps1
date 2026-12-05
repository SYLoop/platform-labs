# Shared helpers for the provisioning scripts: transcript logging under
# C:\ProgramData\GoldenImage\logs and idempotent registry writes.
function Enter-ProvisionLog {
    [CmdletBinding()]
    param([Parameter(Mandatory)] [string] $Name)
    $dir = 'C:\ProgramData\GoldenImage\logs'
    New-Item -ItemType Directory -Force -Path $dir | Out-Null
    Start-Transcript -Path (Join-Path $dir "$Name.log") -Append | Out-Null
    Write-Information "[$Name] start $(Get-Date -Format o)" -InformationAction Continue
}

function Exit-ProvisionLog {
    [CmdletBinding()]
    param()
    Stop-Transcript | Out-Null
}

function Write-ProvisionStep {
    [CmdletBinding()]
    param([Parameter(Mandatory)] [string] $Step, [Parameter(Mandatory)] [string] $Result)
    Write-Information ("  {0,-28} {1}" -f $Step, $Result) -InformationAction Continue
}

function Set-RegistryValueIdempotent {
    [CmdletBinding(SupportsShouldProcess)]
    param(
        [Parameter(Mandatory)] [string] $Path,
        [Parameter(Mandatory)] [string] $Name,
        [Parameter(Mandatory)] $Value,
        [ValidateSet('DWord', 'String', 'QWord')] [string] $Type = 'DWord'
    )
    if (-not (Test-Path $Path)) { New-Item -Path $Path -Force | Out-Null }
    $current = (Get-ItemProperty -Path $Path -Name $Name -ErrorAction SilentlyContinue).$Name
    if ($null -ne $current -and "$current" -eq "$Value") {
        Write-ProvisionStep "$Name" 'already set'
        return
    }
    if ($PSCmdlet.ShouldProcess("$Path\$Name", "set to $Value")) {
        New-ItemProperty -Path $Path -Name $Name -Value $Value -PropertyType $Type -Force | Out-Null
        Write-ProvisionStep "$Name" "set to $Value"
    }
}

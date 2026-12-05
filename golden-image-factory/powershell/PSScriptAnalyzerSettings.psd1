# Applied repo-wide by scripts/stage-validate.sh: every rule, Error + Warning
# + Information severities.
@{
    Severity     = @('Error', 'Warning', 'Information')
    IncludeDefaultRules = $true
    ExcludeRules = @()
    Rules        = @{
        PSUseCompatibleSyntax = @{ Enable = $true; TargetVersions = @('5.1', '7.4') }
        PSPlaceOpenBrace      = @{ Enable = $true; OnSameLine = $true }
    }
}

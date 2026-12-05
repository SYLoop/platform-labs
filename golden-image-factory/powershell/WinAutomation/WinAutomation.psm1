# WinAutomation: dot-sources every public function and exports the ones the
# manifest lists.
$public = Get-ChildItem -Path (Join-Path $PSScriptRoot 'Public') -Filter '*.ps1' -ErrorAction Stop
foreach ($file in $public) {
    . $file.FullName
}
Export-ModuleMember -Function $public.BaseName

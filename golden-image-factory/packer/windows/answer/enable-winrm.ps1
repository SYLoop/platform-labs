# First-logon bootstrap for windows-base: WinRM over HTTPS only (self-signed
# certificate, NTLM), so Packer and Ansible never send credentials in clear text.
# Idempotent; logs to C:\ProgramData\GoldenImage\logs\enable-winrm.log.
$ErrorActionPreference = 'Stop'
$logDir = 'C:\ProgramData\GoldenImage\logs'
New-Item -ItemType Directory -Force -Path $logDir | Out-Null
Start-Transcript -Path (Join-Path $logDir 'enable-winrm.log') -Append | Out-Null
try {
    Get-NetConnectionProfile | Where-Object NetworkCategory -ne 'DomainAuthenticated' |
        Set-NetConnectionProfile -NetworkCategory Private
    Enable-PSRemoting -SkipNetworkProfileCheck -Force | Out-Null

    $cert = Get-ChildItem Cert:\LocalMachine\My | Where-Object { $_.FriendlyName -eq 'golden-image-winrm' } | Select-Object -First 1
    if (-not $cert) {
        $cert = New-SelfSignedCertificate -DnsName $env:COMPUTERNAME, 'localhost' -CertStoreLocation Cert:\LocalMachine\My `
            -FriendlyName 'golden-image-winrm' -NotAfter (Get-Date).AddYears(5)
    }
    $https = Get-ChildItem WSMan:\localhost\Listener | Where-Object { $_.Keys -contains 'Transport=HTTPS' }
    if (-not $https) {
        New-Item -Path WSMan:\localhost\Listener -Transport HTTPS -Address * -CertificateThumbPrint $cert.Thumbprint -Force | Out-Null
    }
    Set-Item WSMan:\localhost\Service\Auth\Basic -Value $false
    Set-Item WSMan:\localhost\Service\AllowUnencrypted -Value $false
    Set-Item WSMan:\localhost\MaxTimeoutms -Value 1800000
    Set-Item WSMan:\localhost\Shell\MaxMemoryPerShellMB -Value 2048

    if (-not (Get-NetFirewallRule -Name 'GoldenImage-WinRM-HTTPS' -ErrorAction SilentlyContinue)) {
        New-NetFirewallRule -Name 'GoldenImage-WinRM-HTTPS' -DisplayName 'Windows Remote Management (HTTPS-In)' `
            -Direction Inbound -Protocol TCP -LocalPort 5986 -Action Allow -Profile Any | Out-Null
    }
    Restart-Service WinRM
    Write-Output "enable-winrm: HTTPS listener on 5986 ($($cert.Thumbprint))"
}
finally {
    Stop-Transcript | Out-Null
}

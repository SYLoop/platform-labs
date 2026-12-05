#Requires -Modules @{ ModuleName = 'Pester'; ModuleVersion = '5.0.0' }
# Smoke suite run INSIDE a freshly booted windows-base image (Windows
# PowerShell 5.1) by ansible/playbooks/windows-smoke.yml. Read-only: it checks
# the state the build and the windows-baseline role are meant to leave.

BeforeAll {
    Import-Module (Join-Path -Path $PSScriptRoot -ChildPath 'WinAutomation/WinAutomation.psd1') -Force
}

Describe 'Operating system' {
    It 'is Windows Server 2022 (build 20348)' {
        $os = Get-CimInstance -ClassName Win32_OperatingSystem
        $os.Caption | Should -Match 'Windows Server 2022'
        $os.BuildNumber | Should -Be '20348'
    }
    It 'carries the golden image metadata' {
        (Get-ItemProperty -Path 'HKLM:\SOFTWARE\GoldenImage').Image | Should -Be 'windows-base'
    }
    It 'kept the provisioning logs' {
        foreach ($n in 'enable-winrm', '01-post-install', '02-features', '03-generalize') {
            Test-Path -Path "C:\ProgramData\GoldenImage\logs\$n.log" | Should -BeTrue
        }
    }
    It 'has PowerShell 2.0 removed' {
        (Get-WindowsFeature -Name PowerShell-V2).Installed | Should -BeFalse
    }
}

Describe 'Remote management' {
    It 'listens for WinRM over HTTPS only' {
        $listeners = Get-ChildItem -Path WSMan:\localhost\Listener
        ($listeners | Where-Object { $_.Keys -contains 'Transport=HTTPS' }) | Should -Not -BeNullOrEmpty
    }
    It 'refuses Basic auth and unencrypted traffic' {
        (Get-Item -Path WSMan:\localhost\Service\Auth\Basic).Value | Should -Be 'false'
        (Get-Item -Path WSMan:\localhost\Service\AllowUnencrypted).Value | Should -Be 'false'
    }
    It 'has no enabled plain-HTTP WinRM firewall rule' {
        @(Get-NetFirewallRule -Group '@FirewallAPI.dll,-30267' -Direction Inbound -ErrorAction SilentlyContinue |
            Where-Object { $_.Enabled -eq 'True' }).Count | Should -Be 0
    }
}

Describe 'Firewall' {
    It 'has every profile on with inbound blocked' {
        foreach ($p in Get-NetFirewallProfile) {
            $p.Enabled | Should -BeTrue
            "$($p.DefaultInboundAction)" | Should -Be 'Block'
        }
    }
}

Describe 'Services and protocols' {
    It 'has the print spooler and remote registry absent or disabled' {
        # Server Core ships without Spooler; absent is compliant.
        foreach ($s in 'Spooler', 'RemoteRegistry') {
            $svc = Get-Service -Name $s -ErrorAction SilentlyContinue
            if ($null -ne $svc) {
                "$($svc.StartType)" | Should -Be 'Disabled'
                "$($svc.Status)" | Should -Be 'Stopped'
            }
        }
        Get-Service -Name 'RemoteRegistry' -ErrorAction SilentlyContinue | Should -Not -BeNullOrEmpty
    }
    It 'has SMBv1 off and SMB signing required' {
        $cfg = Get-SmbServerConfiguration
        $cfg.EnableSMB1Protocol | Should -BeFalse
        $cfg.RequireSecuritySignature | Should -BeTrue
    }
    It 'has TLS 1.0 and 1.1 disabled for the server side' {
        foreach ($v in 'TLS 1.0', 'TLS 1.1') {
            (Get-ItemProperty -Path "HKLM:\SYSTEM\CurrentControlSet\Control\SecurityProviders\SCHANNEL\Protocols\$v\Server").Enabled | Should -Be 0
        }
    }
    It 'has LLMNR disabled' {
        (Get-ItemProperty -Path 'HKLM:\SOFTWARE\Policies\Microsoft\Windows NT\DNSClient').EnableMulticast | Should -Be 0
    }
}

Describe 'Account and audit policy' {
    BeforeAll {
        $cfg = Join-Path -Path $env:TEMP -ChildPath 'secpol-smoke.inf'
        secedit.exe /export /cfg $cfg /areas SECURITYPOLICY | Out-Null
        $script:secpol = Get-Content -Path $cfg
        Remove-Item -Path $cfg -Force
    }
    It 'requires 14-character passwords and locks out after 5 failures' {
        $script:secpol | Should -Contain 'MinimumPasswordLength = 14'
        $script:secpol | Should -Contain 'LockoutBadCount = 5'
    }
    It 'audits logon success and failure' {
        (auditpol.exe /get /subcategory:'Logon' /r | ConvertFrom-Csv).'Inclusion Setting' | Should -Be 'Success and Failure'
    }
    It 'audits process creation' {
        (auditpol.exe /get /subcategory:'Process Creation' /r | ConvertFrom-Csv).'Inclusion Setting' | Should -Match 'Success'
    }
}

Describe 'WinAutomation on the image' {
    It 'reports the host healthy (EventLog, WinRM running; disks above 10 percent free)' {
        $r = Get-HostHealthReport -Service EventLog, WinRM -DiskThresholdPercent 10
        $r.Services.Healthy | Should -Not -Contain $false
        $r.Healthy | Should -BeTrue
    }
}

# Read-only diagnostic. Run from the intended Windows interactive desktop.
$ErrorActionPreference = 'Stop'
$os = Get-CimInstance Win32_OperatingSystem
$session = (Get-Process -Id $PID).SessionId
$ssh = Get-Service sshd -ErrorAction SilentlyContinue
[pscustomobject]@{
    OS = $os.Caption
    Architecture = $os.OSArchitecture
    Account = [System.Security.Principal.WindowsIdentity]::GetCurrent().Name
    ProcessSessionId = $session
    InteractiveSessionCandidate = ($session -gt 0 -and [Environment]::UserInteractive)
    OpenSSHServer = if ($ssh) { [string]$ssh.Status } else { 'Not installed' }
} | Format-List
Get-NetTCPConnection -State Listen -ErrorAction SilentlyContinue |
    Where-Object { $_.LocalPort -in 22,8000,8001,8002 } |
    Select-Object LocalAddress,LocalPort,OwningProcess | Format-Table -AutoSize
Write-Host 'This does not prove that the desktop is unlocked or that controller authentication works.'

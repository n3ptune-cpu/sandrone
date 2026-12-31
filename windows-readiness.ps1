# Read-only diagnostic. Run from the intended Windows interactive desktop.
$ErrorActionPreference = 'Stop'
$os = Get-CimInstance Win32_OperatingSystem
$session = (Get-Process -Id $PID).SessionId
$ssh = Get-Service sshd -ErrorAction SilentlyContinue
$arch = if ($env:PROCESSOR_ARCHITEW6432) { $env:PROCESSOR_ARCHITEW6432 } else { $env:PROCESSOR_ARCHITECTURE }
$interactive = ($session -gt 0 -and [Environment]::UserInteractive)
[pscustomobject]@{
    Computer = $env:COMPUTERNAME
    NativeArchitecture = $arch
    OS = $os.Caption
    Architecture = $os.OSArchitecture
    Account = [System.Security.Principal.WindowsIdentity]::GetCurrent().Name
    ProcessSessionId = $session
    InteractiveSessionCandidate = $interactive
    OpenSSHServer = if ($ssh) { [string]$ssh.Status } else { 'Not installed' }
} | Format-List
Get-NetTCPConnection -State Listen -ErrorAction SilentlyContinue |
    Where-Object { $_.LocalPort -in 22,8000,8001,8002 } |
    Select-Object LocalAddress,LocalPort,OwningProcess | Format-Table -AutoSize
Write-Host 'This does not prove that the desktop is unlocked or that controller authentication works.'

if ($arch -ne 'AMD64') { Write-Warning 'Expected a Windows x64 target.' }
if (-not $interactive) { Write-Warning 'Run this in the signed-in desktop session.' }
if (-not $ssh -or $ssh.Status -ne 'Running') { Write-Warning 'Remote setup needs an active SSH server. Verify the service and listener before registration.' }
Get-NetIPAddress -AddressFamily IPv4 -AddressState Preferred -ErrorAction SilentlyContinue |
    Where-Object { $_.IPAddress -notmatch '^(127\.|169\.254\.)' } |
    Select-Object InterfaceAlias,IPAddress | Format-Table -AutoSize
$key = Join-Path $env:ProgramData 'ssh\ssh_host_ed25519_key.pub'
if (Test-Path -LiteralPath $key -PathType Leaf) {
    Write-Host "Public host key file: $key"
    if (Get-Command ssh-keygen.exe -ErrorAction SilentlyContinue) {
        & ssh-keygen.exe -lf $key
    }
} else {
    Write-Warning 'Default Ed25519 public host key missing. Verify the SSH server configuration from this console.'
}

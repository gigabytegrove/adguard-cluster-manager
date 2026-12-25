# Installs the release on this Windows machine and checks it against the real Internet.
# It changes the DNS setup of the machine: use it on disposable systems only.
$ErrorActionPreference = 'Stop'
Set-Location "$PSScriptRoot\.."
$d = (Get-ChildItem release -Directory)[0]; $v = $d.Name
$arch = if ((Get-CimInstance Win32_Processor).Architecture -eq 12) { 'arm64' } else { 'amd64' }
$log = "$env:ProgramData\AdGuardClusterManager\logs"
function Fail($m) { Write-Host "FAIL $m"; Get-ChildItem $log -ErrorAction SilentlyContinue | ForEach-Object { Write-Host "--- $($_.Name)"; Get-Content $_.FullName -Tail 60 }; exit 1 }
function Check($name, [scriptblock]$s) { for ($i = 0; $i -lt 8; $i++) { try { if (& $s) { Write-Host "PASS $name"; return } } catch { $e = $_ }; Start-Sleep 2 }; Fail "$name $e" }
Write-Host "$((Get-CimInstance Win32_OperatingSystem).Caption) $arch, release $v"
Get-Service DNS, SharedAccess -ErrorAction SilentlyContinue | Where-Object Status -eq Running | ForEach-Object { Write-Host "stopping $($_.Name)"; Stop-Service $_ -Force }
$p = Start-Process "$($d.FullName)\adguard-cluster-manager_${v}_windows_${arch}_setup.exe" '/S' -Wait -PassThru
if ($p.ExitCode) { Fail "installer returned $($p.ExitCode)" }
$exe = "$env:ProgramFiles\AdGuard Cluster Manager\adguard-cluster-manager.exe"
Check 'silent installation, service running' { (Get-Service adguard-cluster-manager).Status -eq 'Running' }
Check 'service restarts after a failure' { (sc.exe qfailure adguard-cluster-manager | Out-String) -match 'RESTART' }
Check 'firewall rules' { @(Get-NetFirewallRule -DisplayName 'AdGuard Cluster Manager*').Count -eq 5 }
Check 'private data is not readable by ordinary users' { -not ((icacls "$env:ProgramData\AdGuardClusterManager" | Out-String) -match 'BUILTIN\\Users|Everyone') }
Set-Content -NoNewline C:\pw.txt 'a-long-test-password'
& $exe setup --unattended --create --cluster-name CI --admin-password-file C:\pw.txt
if ($LASTEXITCODE) { Fail 'setup' }
Write-Host 'PASS setup installed AdGuard Home and Unbound'
Check 'UDP resolution' { (Resolve-DnsName example.com -Server 127.0.0.1 -Type A -DnsOnly).IPAddress }
Check 'TCP resolution' { (Resolve-DnsName example.com -Server 127.0.0.1 -Type A -DnsOnly -TcpOnly).IPAddress }
Check 'DNSSEC refuses dnssec-failed.org' { try { Resolve-DnsName dnssec-failed.org -Server 127.0.0.1 -DnsOnly -ErrorAction Stop | Out-Null; $false } catch { $_.Exception.Message -match 'server failure|SERVFAIL|DNS server' } }
Check 'official AdGuard list blocks doubleclick.net' { (Resolve-DnsName doubleclick.net -Server 127.0.0.1 -Type A -DnsOnly).IPAddress -contains '0.0.0.0' }
& $exe status
$s = (& $exe status --json | ConvertFrom-Json).nodes[0]
if ($s.live.sync.status -ne 'synced' -or -not $s.live.resolver.ok) { Fail "status $($s.live.sync | ConvertTo-Json)" }
Write-Host "PASS in sync, resolver healthy; virtual addresses: $($s.vipReason)"
Stop-Service adguard-cluster-manager
Check 'DNS works while the manager is stopped' { (Resolve-DnsName www.iana.org -Server 127.0.0.1 -DnsOnly) }
Start-Service adguard-cluster-manager
$p = Start-Process "$($d.FullName)\adguard-cluster-manager_${v}_windows_${arch}_setup.exe" '/S' -Wait -PassThru
if ($p.ExitCode) { Fail "upgrade returned $($p.ExitCode)" }
Check 'reinstalling over it keeps the cluster' { (& $exe status | Out-String) -match 'accepting changes' }
Start-Process "$env:ProgramFiles\AdGuard Cluster Manager\uninstall.exe" '/S' -Wait; Start-Sleep 15
Check 'uninstall keeps DNS and settings' { -not (Get-Service adguard-cluster-manager -ErrorAction SilentlyContinue) -and (Resolve-DnsName example.net -Server 127.0.0.1 -DnsOnly) -and (Test-Path "$env:ProgramData\AdGuardClusterManager\config\node.json") }

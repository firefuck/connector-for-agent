# RelayDesk one-line installer for Windows x64, per user, no administrator rights:
#   & ([scriptblock]::Create((irm https://github.com/firefuck/connector-for-agent/releases/download/v0.1.0-preview.3/install.ps1))) -Gateway http://10.20.0.10:8787 -Code KODE
# Downloads a release into %LocalAppData%\RelayDesk, verifies SHA256SUMS, pairs
# when -Code is given, then starts the connector with the terminal menu.
param(
 [string]$Gateway,
 [string]$Code,
 [switch]$WireguardHttp,
 [switch]$Persistent,
 [switch]$Window,
 [switch]$NoStart,
 [string]$Version = $env:RELAYDESK_VERSION
)
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12
$repo = 'firefuck/connector-for-agent'
if ($Code -and -not $Gateway) { throw '-Code needs -Gateway' }
if (-not [Environment]::Is64BitOperatingSystem) { throw 'Only Windows x64 builds are published' }

if (-not $Version) {
 $releases = Invoke-RestMethod "https://api.github.com/repos/$repo/releases?per_page=1" -Headers @{ 'User-Agent' = 'relaydesk-install' }
 $Version = @($releases)[0].tag_name
 if (-not $Version) { throw 'Could not find the newest release; pass -Version TAG' }
}
# The tag becomes part of a URL path; reject anything but tag characters.
if ($Version -notmatch '^[0-9A-Za-z_+][0-9A-Za-z._+-]*$' -or $Version.Contains('..')) { throw "Invalid release tag: $Version" }
$base = $env:RELAYDESK_DOWNLOAD_BASE
if (-not $base) { $base = "https://github.com/$repo/releases/download/$Version" }
# SHA256SUMS comes from the same place, so the transport must be trusted.
if ($base -notmatch '^https://' -and $base -notmatch '^http://(127\.0\.0\.1|localhost|\[::1\])([:/]|$)') {
 throw 'RELAYDESK_DOWNLOAD_BASE must be an https:// URL or a loopback http:// mirror'
}

$dir = Join-Path $env:LOCALAPPDATA 'RelayDesk'
$exe = Join-Path $dir 'relaydesk.exe'
$tmp = Join-Path ([IO.Path]::GetTempPath()) ('relaydesk-' + [Guid]::NewGuid())
New-Item -ItemType Directory -Force $tmp | Out-Null
try {
 Write-Host "Downloading RelayDesk $Version..."
 Invoke-WebRequest "$base/SHA256SUMS" -OutFile (Join-Path $tmp 'SHA256SUMS') -UseBasicParsing
 $sums = @{}
 foreach ($line in Get-Content (Join-Path $tmp 'SHA256SUMS')) {
  if ($line -match '^([0-9a-f]{64})  (\S+)$') { $sums[$Matches[2]] = $Matches[1] }
 }
 foreach ($name in @('relaydesk.exe', 'LICENSE', 'NOTICE', 'THIRD_PARTY_NOTICES.md')) {
  $file = Join-Path $tmp $name
  Invoke-WebRequest "$base/$name" -OutFile $file -UseBasicParsing
  if (-not $sums.ContainsKey($name)) { throw "$name is not listed in SHA256SUMS" }
  if ((Get-FileHash $file -Algorithm SHA256).Hash.ToLower() -ne $sums[$name]) { throw "Checksum mismatch for $name" }
 }
 # Help goes to stderr. Windows PowerShell 5.1 turns redirected stderr into a
 # terminating error under 'Stop', so relax it for this call only.
 $help = & { $ErrorActionPreference = 'Continue'; & (Join-Path $tmp 'relaydesk.exe') connector --help 2>&1 | Out-String }
 if ($help -notmatch '-terminal') { throw "Release $Version predates the terminal menu; pass -Version with a newer release" }
 $running = Get-Process -Name relaydesk -ErrorAction SilentlyContinue | Where-Object { $_.Path -eq $exe }
 if ($running) { throw 'Stop the running RelayDesk connector (q or close its window), then rerun.' }
 New-Item -ItemType Directory -Force $dir | Out-Null
 $userSid = [Security.Principal.WindowsIdentity]::GetCurrent().User.Value
 & icacls.exe $dir /inheritance:r /grant:r "*${userSid}:(OI)(CI)F" '*S-1-5-18:(OI)(CI)F' | Out-Null
 if ($LASTEXITCODE -ne 0) { throw 'Could not restrict application folder permissions' }
 foreach ($name in @('relaydesk.exe', 'LICENSE', 'NOTICE', 'THIRD_PARTY_NOTICES.md')) {
  Copy-Item (Join-Path $tmp $name) (Join-Path $dir $name) -Force
 }
} finally {
 Remove-Item $tmp -Recurse -Force -ErrorAction SilentlyContinue
}
Write-Host "Installed $exe"

$config = Join-Path ([Environment]::GetFolderPath('ApplicationData')) 'relaydesk\connector.json'
if ($Code) {
 if (Test-Path $config) {
  Write-Host "Already paired ($config); the new code was not used."
 } else {
  $pairArgs = @('pair', '--gateway', $Gateway)
  if ($Gateway -match '^http://' -and $Gateway -notmatch '^http://(127\.0\.0\.1|localhost|\[::1\])') {
   if (-not $WireguardHttp) {
    if ((Read-Host "Is $Gateway on your trusted WireGuard network? (yes/no)") -ne 'yes') { throw 'Use an https:// gateway or confirm with yes' }
   }
   $pairArgs += '--wireguard-http'
  }
  $env:RELAYDESK_PAIR_CODE = $Code
  try { & $exe @pairArgs } finally { Remove-Item Env:RELAYDESK_PAIR_CODE -ErrorAction SilentlyContinue }
  if ($LASTEXITCODE -ne 0) { throw 'Pairing failed' }
 }
}
if ($NoStart) { Write-Host "Done. Start with: & '$exe' connector --terminal"; return }
if (-not (Test-Path $config)) { & $exe; return }
$runArgs = @('connector')
if (-not $Window) { $runArgs += '--terminal' }
if ($Persistent) { $runArgs += '--persistent' }
& $exe @runArgs

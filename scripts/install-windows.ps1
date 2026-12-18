# Croncrow agent installer for Windows. In PowerShell, as an administrator:
#
#   $env:CRONCROW_TOKEN='ccen_...'
#   & ([scriptblock]::Create((irm https://croncrow.example.com/install-windows.ps1))) -Server https://croncrow.example.com
#   Remove-Item Env:CRONCROW_TOKEN
#
# The enrollment token comes from CRONCROW_TOKEN or -TokenFile PATH, never
# from the command line (any local user can see it in the process list).
#
# Downloads croncrow-agent-windows-amd64.exe, checks it against the
# release's checksums.txt, installs it in Program Files\Croncrow, registers
# it with the server (the configuration goes to ProgramData\Croncrow, which
# only SYSTEM and Administrators can open) and runs it as the
# croncrow-agent service. Running it again upgrades the binary and keeps
# the configuration (-ForceRegister registers again). -Uninstall removes
# the service and the binary; -Purge also removes the configuration and
# the state.

[CmdletBinding()]
param(
	[string]$Server,
	[string]$TokenFile,
	[string]$Hostname,
	[switch]$Insecure,
	[switch]$SelfUpdate,
	[switch]$ForceRegister,
	[switch]$Uninstall,
	[switch]$Purge
)

$ErrorActionPreference = 'Stop'
Set-StrictMode -Version 3

$Version = '__CRONCROW_VERSION__'
$DownloadUrl = '__CRONCROW_DOWNLOAD_URL__'
$ServiceName = 'croncrow-agent'
$Asset = 'croncrow-agent-windows-amd64.exe'
$BinDir = Join-Path $env:ProgramFiles 'Croncrow'
$BinPath = Join-Path $BinDir 'croncrow-agent.exe'
$DataDir = Join-Path $env:ProgramData 'Croncrow'
$ConfigPath = Join-Path $DataDir 'agent.yml'

function Say([string]$Message) { Write-Host "croncrow: $Message" }
function Die([string]$Message) { Write-Host "croncrow: error: $Message" -ForegroundColor Red; exit 1 }

$principal = New-Object Security.Principal.WindowsPrincipal([Security.Principal.WindowsIdentity]::GetCurrent())
if (-not $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
	Die 'run this script in PowerShell as an administrator'
}

function Remove-AgentService {
	$svc = Get-Service -Name $ServiceName -ErrorAction SilentlyContinue
	if ($null -ne $svc) {
		if ($svc.Status -ne 'Stopped') { Stop-Service -Name $ServiceName -Force }
		& sc.exe delete $ServiceName | Out-Null
		Say "service $ServiceName removed"
	}
}

if ($Uninstall) {
	Remove-AgentService
	if ([Diagnostics.EventLog]::SourceExists($ServiceName)) { Remove-EventLog -Source $ServiceName }
	if (Test-Path $BinDir) { Remove-Item -Recurse -Force $BinDir; Say "removed $BinDir" }
	if ($Purge) {
		if (Test-Path $DataDir) { Remove-Item -Recurse -Force $DataDir; Say "removed $DataDir" }
	} elseif (Test-Path $DataDir) {
		Say "kept the configuration and state in $DataDir (-Purge removes them; remove the host in Croncrow too)"
	}
	exit 0
}

$arch = $env:PROCESSOR_ARCHITECTURE
if ($env:PROCESSOR_ARCHITEW6432) { $arch = $env:PROCESSOR_ARCHITEW6432 }
# ARM64 runs the amd64 binary through emulation (Windows 11).
if ($arch -ne 'AMD64' -and $arch -ne 'ARM64') { Die "unsupported architecture: $arch (64-bit Windows is required)" }

$register = -not (Test-Path $ConfigPath) -or $ForceRegister
$token = $null
if ($register) {
	if (-not $Server) { Die 'missing -Server URL' }
	if ($Server -notmatch '^https?://[^\s''"]+$') { Die 'the server URL must start with https://' }
	if ($Server.StartsWith('http://') -and -not $Insecure) { Die 'the server URL uses http://: use https:// or add -Insecure' }
	if ($TokenFile) {
		$token = (Get-Content -Raw -LiteralPath $TokenFile).Trim()
	} else {
		$token = $env:CRONCROW_TOKEN
	}
	if (-not $token) { Die 'no enrollment token: set $env:CRONCROW_TOKEN (or use -TokenFile)' }
}

# Windows PowerShell 5.1 may not offer TLS 1.2 by default.
[Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

# The server fills both in; served from elsewhere, the script installs the
# latest release from GitHub. (The placeholders are split so that the
# server does not replace them here too.)
if ($DownloadUrl -eq ('__CRONCROW_' + 'DOWNLOAD_URL__')) { $DownloadUrl = 'https://github.com/achedon12/croncrow/releases' }
if (-not $Version -or $Version -eq 'latest' -or $Version -eq ('__CRONCROW_' + 'VERSION__')) {
	$base = "$DownloadUrl/latest/download"
} else {
	$base = "$DownloadUrl/download/v$($Version.TrimStart('v'))"
}
if (-not $base.StartsWith('https://')) { Die "refusing to download over plain http: $base" }

$tmp = Join-Path ([IO.Path]::GetTempPath()) ("croncrow-" + [Guid]::NewGuid().ToString('N'))
New-Item -ItemType Directory -Path $tmp | Out-Null
try {
	$exe = Join-Path $tmp $Asset
	$sums = Join-Path $tmp 'checksums.txt'
	Say "downloading $Asset from $base"
	try {
		Invoke-WebRequest -UseBasicParsing -Uri "$base/$Asset" -OutFile $exe -TimeoutSec 300
		Invoke-WebRequest -UseBasicParsing -Uri "$base/checksums.txt" -OutFile $sums -TimeoutSec 60
	} catch {
		Die "download failed: $($_.Exception.Message)"
	}
	$expected = $null
	foreach ($line in Get-Content -LiteralPath $sums) {
		$fields = $line.Trim() -split '\s+'
		if ($fields.Count -eq 2 -and ($fields[1] -eq $Asset -or $fields[1] -eq "*$Asset")) { $expected = $fields[0].ToLowerInvariant() }
	}
	if (-not $expected) { Die "no checksum listed for $Asset in checksums.txt" }
	if ($expected -notmatch '^[0-9a-f]{64}$') { Die "invalid checksum entry for $Asset in checksums.txt" }
	$actual = (Get-FileHash -Algorithm SHA256 -LiteralPath $exe).Hash.ToLowerInvariant()
	if ($actual -ne $expected) { Die "checksum mismatch for ${Asset}: expected $expected, got $actual" }
	Say 'checksum verified'

	# Configuration directory: SYSTEM and Administrators only, nothing
	# inherited from ProgramData (where every user may create files).
	if (-not (Test-Path $DataDir)) { New-Item -ItemType Directory -Path $DataDir | Out-Null }
	& icacls.exe $DataDir /inheritance:r /grant:r '*S-1-5-18:(OI)(CI)F' '*S-1-5-32-544:(OI)(CI)F' /Q | Out-Null
	if ($LASTEXITCODE -ne 0) { Die "cannot restrict access to $DataDir" }
	& icacls.exe $DataDir /setowner '*S-1-5-32-544' /Q | Out-Null
	foreach ($ace in (Get-Acl -LiteralPath $DataDir).Access) {
		$sid = $ace.IdentityReference.Translate([Security.Principal.SecurityIdentifier]).Value
		if ($ace.AccessControlType -eq 'Allow' -and $sid -ne 'S-1-5-18' -and $sid -ne 'S-1-5-32-544') {
			& icacls.exe $DataDir /remove:g "*$sid" /Q | Out-Null
		}
	}

	$svc = Get-Service -Name $ServiceName -ErrorAction SilentlyContinue
	if ($null -ne $svc -and $svc.Status -ne 'Stopped') {
		Stop-Service -Name $ServiceName -Force
		(Get-Service -Name $ServiceName).WaitForStatus('Stopped', [TimeSpan]::FromSeconds(30))
	}
	if (-not (Test-Path $BinDir)) { New-Item -ItemType Directory -Path $BinDir | Out-Null }
	Copy-Item -Force -LiteralPath $exe -Destination $BinPath
	Remove-Item -Force -ErrorAction SilentlyContinue "$BinPath.old"
	Say "installed $(& $BinPath version) to $BinPath"
} finally {
	Remove-Item -Recurse -Force -ErrorAction SilentlyContinue $tmp
}

if ($register) {
	$regArgs = @('register', '--server', $Server, '--config', $ConfigPath)
	if ($Insecure) { $regArgs += '--insecure' }
	if ($SelfUpdate) { $regArgs += '--self-update' }
	if ($Hostname) { $regArgs += @('--hostname', $Hostname) }
	# The token goes through the environment of this process only, and is
	# never printed.
	$previous = $env:CRONCROW_TOKEN
	$env:CRONCROW_TOKEN = $token
	try {
		& $BinPath @regArgs
		if ($LASTEXITCODE -ne 0) { Die 'registration failed' }
	} finally {
		$env:CRONCROW_TOKEN = $previous
		$token = $null
	}
} else {
	Say "keeping the existing configuration in $ConfigPath"
}

if (-not [Diagnostics.EventLog]::SourceExists($ServiceName)) {
	New-EventLog -LogName Application -Source $ServiceName
}

$binaryPath = "`"$BinPath`" daemon --config `"$ConfigPath`""
if ($null -eq (Get-Service -Name $ServiceName -ErrorAction SilentlyContinue)) {
	New-Service -Name $ServiceName -BinaryPathName $binaryPath -DisplayName 'Croncrow agent' `
		-Description 'Reports the Task Scheduler''s tasks and runs to Croncrow.' -StartupType Automatic | Out-Null
} else {
	& sc.exe config $ServiceName binPath= $binaryPath start= auto | Out-Null
}
# Restart after a crash or an exit in error, which is also how the agent
# starts its new binary after a self-update.
& sc.exe failure $ServiceName reset= 86400 actions= restart/10000/restart/10000/restart/60000 | Out-Null
& sc.exe failureflag $ServiceName 1 | Out-Null
Start-Service -Name $ServiceName
Say "service $ServiceName started (logs: Event Viewer, Windows Logs > Application, source croncrow-agent)"

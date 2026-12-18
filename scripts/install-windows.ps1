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
#
# The configuration folder, C:\ProgramData\Croncrow, is the security
# boundary: the service runs as SYSTEM with what agent.yml says, and every
# user may create files in ProgramData. Keep this order; each step relies
# on the one before:
#
#   1. Lock the folder itself, and only it: Administrators as owner, a
#      protected access list for SYSTEM and Administrators. From then on
#      no other user can add, replace or change anything inside.
#   2. Only then check the whole tree (links, owners, access lists). Do
#      not check first and lock afterwards: a user could change the
#      folder in between.
#   3. Never repair what the check finds: no icacls /reset /T or
#      /setowner /T on the children. Re-owning a file a user planted
#      would make it look trusted. Anything not already private stops the
#      script; with -Force the folder is moved aside (moved, not deleted,
#      since a delete follows links) and a new one is created, which must
#      not exist yet and must be empty once locked.
#   4. Keep or write agent.yml only after that.
#
# Every icacls call has /L, to act on a link itself, never on its target.

[CmdletBinding()]
param(
	[string]$Server,
	[string]$TokenFile,
	[string]$Hostname,
	[switch]$Insecure,
	[switch]$SelfUpdate,
	[switch]$ForceRegister,
	[switch]$Force,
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

$TrustedSids = @('S-1-5-18', 'S-1-5-32-544')

# Get-Tree lists a folder and everything in it without entering links
# (junctions, symbolic links), which are listed but not followed.
function Get-Tree([string]$Path) {
	$item = Get-Item -LiteralPath $Path -Force
	$item
	if (-not ($item.Attributes -band [IO.FileAttributes]::ReparsePoint) -and $item.PSIsContainer) {
		foreach ($child in Get-ChildItem -LiteralPath $Path -Force) { Get-Tree $child.FullName }
	}
}

function Get-OwnerSid($Acl) {
	try { return ([Security.Principal.NTAccount]$Acl.Owner).Translate([Security.Principal.SecurityIdentifier]).Value } catch { return $Acl.Owner }
}

# Test-Private lists what is wrong with the configuration folder: links,
# items a non-admin owns and, with -Acl, access granted to anyone else.
function Test-Private([string]$Path, [switch]$Acl) {
	$problems = @()
	foreach ($item in Get-Tree $Path) {
		if ($item.Attributes -band [IO.FileAttributes]::ReparsePoint) { $problems += "$($item.FullName) is a link"; continue }
		$itemAcl = Get-Acl -LiteralPath $item.FullName
		$owner = Get-OwnerSid $itemAcl
		if ($TrustedSids -notcontains $owner) { $problems += "$($item.FullName) is owned by $owner" }
		if ($Acl) {
			foreach ($ace in $itemAcl.Access) {
				$sid = $ace.IdentityReference.Translate([Security.Principal.SecurityIdentifier]).Value
				if ($ace.AccessControlType -eq 'Allow' -and $TrustedSids -notcontains $sid) { $problems += "$($item.FullName) lets $sid in" }
			}
		}
	}
	return $problems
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
		if (Test-Path -LiteralPath $DataDir) {
			# Removing follows links: only a folder known to be private.
			if (@(Test-Private $DataDir -Acl).Count -gt 0) { Die "$DataDir is not private to SYSTEM and Administrators: remove it by hand" }
			Remove-Item -Recurse -Force -LiteralPath $DataDir
			Say "removed $DataDir"
		}
	} elseif (Test-Path $DataDir) {
		Say "kept the configuration and state in $DataDir (-Purge removes them; remove the host in Croncrow too)"
	}
	exit 0
}

$arch = $env:PROCESSOR_ARCHITECTURE
if ($env:PROCESSOR_ARCHITEW6432) { $arch = $env:PROCESSOR_ARCHITEW6432 }
# ARM64 runs the amd64 binary through emulation (Windows 11).
if ($arch -ne 'AMD64' -and $arch -ne 'ARM64') { Die "unsupported architecture: $arch (64-bit Windows is required)" }

# Configuration folder: lock it, then check it (see the top of the
# script), before anything in it is read.
function Lock-DataDir {
	& icacls.exe $DataDir /setowner '*S-1-5-32-544' /L /Q | Out-Null
	if ($LASTEXITCODE -ne 0) { Die "cannot take ownership of $DataDir" }
	& icacls.exe $DataDir /inheritance:r /grant:r '*S-1-5-18:(OI)(CI)F' '*S-1-5-32-544:(OI)(CI)F' /L /Q | Out-Null
	if ($LASTEXITCODE -ne 0) { Die "cannot restrict access to $DataDir" }
	foreach ($ace in (Get-Acl -LiteralPath $DataDir).Access) {
		$sid = $ace.IdentityReference.Translate([Security.Principal.SecurityIdentifier]).Value
		if ($TrustedSids -notcontains $sid) {
			& icacls.exe $DataDir /remove "*$sid" /L /Q | Out-Null
			if ($LASTEXITCODE -ne 0) { Die "cannot restrict access to $DataDir" }
		}
	}
	$acl = Get-Acl -LiteralPath $DataDir
	if (-not $acl.AreAccessRulesProtected -or $TrustedSids -notcontains (Get-OwnerSid $acl)) { Die "cannot lock $DataDir" }
}

# New-DataDir creates the folder, which must not exist, and locks it; it
# must then be empty.
function New-DataDir {
	try {
		New-Item -ItemType Directory -Path $DataDir | Out-Null
	} catch {
		Die "$DataDir appeared again while being replaced: someone is creating it, check this computer"
	}
	Lock-DataDir
	if (@(Get-ChildItem -LiteralPath $DataDir -Force).Count -ne 0) { Die "$DataDir was filled while being created: check this computer" }
	$problems = @(Test-Private $DataDir -Acl)
	if ($problems.Count -gt 0) { $problems | ForEach-Object { Write-Host "croncrow:   $_" }; Die "cannot make $DataDir private" }
}

$item = Get-Item -LiteralPath $DataDir -Force -ErrorAction SilentlyContinue
if ($null -eq $item) {
	New-DataDir
} else {
	if ($item.Attributes -band [IO.FileAttributes]::ReparsePoint) {
		$problems = @("$DataDir is a link")
	} else {
		Lock-DataDir
		$problems = @(Test-Private $DataDir -Acl)
	}
	if ($problems.Count -gt 0) {
		$problems | ForEach-Object { Write-Host "croncrow:   $_" }
		if (-not $Force) {
			Die "$DataDir holds things an administrator did not create: someone may have planted a configuration. Check it, then run again with -Force to move it aside and start afresh"
		}
		$aside = "$DataDir.untrusted-" + (Get-Date -Format 'yyyyMMddHHmmss')
		Move-Item -LiteralPath $DataDir -Destination $aside
		Say "moved the untrusted $DataDir to $aside"
		New-DataDir
	}
}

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

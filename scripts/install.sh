#!/bin/sh
# Croncrow agent installer.
#
#   curl -fsSL 'https://croncrow.example.com/install.sh' |
#     CRONCROW_TOKEN='ccen_...' sudo --preserve-env=CRONCROW_TOKEN sh -s -- \
#     --server 'https://croncrow.example.com'
#
# The enrollment token comes from CRONCROW_TOKEN, --token-file PATH, or
# --token TOKEN (the last one is visible to every local user in the process
# list while the script runs). It is handed to the agent in its
# environment, never on a command line.
#
# Downloads croncrow-agent for this machine's system and architecture,
# registers it with the server (writing its configuration) and installs it
# as a service: a systemd unit on Linux, an rc.d script on FreeBSD, a
# LaunchDaemon on macOS. Run it again to upgrade the binary; registration
# is skipped when a configuration already exists (use --force-register to
# redo it).
#
#                 Linux                       FreeBSD                            macOS
#   binary        /usr/local/bin              /usr/local/bin                     /opt/croncrow/bin
#   configuration /etc/croncrow/agent.yml     /usr/local/etc/croncrow/agent.yml  /etc/croncrow/agent.yml
#   state         /var/lib/croncrow           /var/db/croncrow                   /var/db/croncrow
#
# The binary is downloaded over https only and checked against the
# release's checksums.txt; the script stops when either is not possible.
set -eu

VERSION="__CRONCROW_VERSION__"
DOWNLOAD_URL="__CRONCROW_DOWNLOAD_URL__"
BIN_PATH="/usr/local/bin/croncrow-agent"
CONFIG_PATH="/etc/croncrow/agent.yml"
STATE_DIR="/var/lib/croncrow"
UNIT_PATH="/etc/systemd/system/croncrow-agent.service"
RC_PATH="/usr/local/etc/rc.d/croncrow_agent"
PLIST_LABEL="io.github.achedon12.croncrow-agent"
PLIST_PATH="/Library/LaunchDaemons/$PLIST_LABEL.plist"

SERVER=""
TOKEN="${CRONCROW_TOKEN:-}"
TOKEN_FILE=""
INSECURE=""
INSECURE_HTTP=""
NO_EDITS=""
SELF_UPDATE=""
HOSTNAME_OVERRIDE=""
LOCAL_BINARY=""
FORCE_REGISTER=""

say() { printf '%s\n' "croncrow: $*"; }
die() { printf '%s\n' "croncrow: error: $*" >&2; exit 1; }

usage() {
	cat <<'USAGE'
Usage: CRONCROW_TOKEN=TOKEN install.sh --server URL [options]

Options:
  --server URL          Croncrow server URL (https://...)
  --token-file PATH     read the enrollment token from a file
  --token TOKEN         enrollment token (less safe: other local users can
                        see it in the process list; prefer CRONCROW_TOKEN)
  --insecure            allow a plain http:// server URL
  --insecure-http       also allow downloading the agent over plain http://
                        (testing only: the checksums still have to match)
  --no-crontab-edits    never let the server change crontabs (no full tracking)
  --hostname NAME       name to report instead of the system hostname
  --self-update         let admins update the agent from Croncrow
                        (self_update: true; the binary is then writable
                        by the service)
  --version X.Y.Z       agent version to install (default: the server's)
  --binary PATH         install this local binary instead of downloading
  --force-register      register again even if a configuration exists
USAGE
}

while [ $# -gt 0 ]; do
	case "$1" in
		--server) SERVER="${2:-}"; shift 2 ;;
		--token) TOKEN="${2:-}"; shift 2 ;;
		--token-file) TOKEN_FILE="${2:-}"; shift 2 ;;
		--insecure) INSECURE=1; shift ;;
		--insecure-http) INSECURE=1; INSECURE_HTTP=1; shift ;;
		--no-crontab-edits) NO_EDITS=1; shift ;;
		--hostname) HOSTNAME_OVERRIDE="${2:-}"; shift 2 ;;
		--self-update) SELF_UPDATE=1; shift ;;
		--version) VERSION="${2:-}"; shift 2 ;;
		--binary) LOCAL_BINARY="${2:-}"; shift 2 ;;
		--force-register) FORCE_REGISTER=1; shift ;;
		-h|--help) usage; exit 0 ;;
		*) usage >&2; die "unknown option $1" ;;
	esac
done

[ "$(id -u)" -eq 0 ] || die "run as root (the agent reads every crontab and the system logs)"
case "$(uname -s)" in
	Linux) OS="linux" ;;
	FreeBSD)
		OS="freebsd"
		CONFIG_PATH="/usr/local/etc/croncrow/agent.yml"
		STATE_DIR="/var/db/croncrow"
		;;
	Darwin)
		OS="darwin"
		# Not /usr/local/bin: Homebrew may hand /usr/local to an admin
		# user, who could then replace a binary that runs as root.
		BIN_PATH="/opt/croncrow/bin/croncrow-agent"
		STATE_DIR="/var/db/croncrow"
		;;
	*) die "unsupported system $(uname -s): Linux, FreeBSD and macOS are (Windows has install-windows.ps1)" ;;
esac
# The .deb and .rpm packages put the agent in /usr/bin and link it here.
if [ -L "$BIN_PATH" ] && [ "$(readlink "$BIN_PATH")" = "/usr/bin/croncrow-agent" ]; then
	die "the agent is installed from a package on this host: upgrade it with apt or dnf"
fi

case "$OS/$(uname -m)" in
	*/x86_64|*/amd64) ARCH="amd64" ;;
	linux/aarch64|linux/arm64|darwin/arm64) ARCH="arm64" ;;
	linux/armv7l|linux/armv7*|linux/armhf) ARCH="armv7" ;;
	*) die "unsupported architecture $(uname -m) on $(uname -s)" ;;
esac

if [ ! -f "$CONFIG_PATH" ] || [ -n "$FORCE_REGISTER" ]; then
	[ -n "$SERVER" ] || die "--server is required"
	if [ -n "$TOKEN_FILE" ]; then
		[ -r "$TOKEN_FILE" ] || die "cannot read $TOKEN_FILE"
		TOKEN="$(head -n 1 "$TOKEN_FILE")"
	fi
	[ -n "$TOKEN" ] || die "no enrollment token: set CRONCROW_TOKEN (or use --token-file)"
	case "$SERVER" in
		https://*) ;;
		http://*) [ -n "$INSECURE" ] || die "the server URL uses http://: use https:// or add --insecure" ;;
		*) die "--server must start with https://" ;;
	esac
fi

fetch() {
	# fetch URL DEST: https only (redirects included) unless --insecure-http.
	case "$1" in
		https://*) ;;
		http://*) [ -n "$INSECURE_HTTP" ] || die "refusing to download over plain http: $1 (use https, or --insecure-http for testing)" ;;
		*) die "unsupported download URL: $1" ;;
	esac
	if command -v curl >/dev/null 2>&1; then
		if [ -n "$INSECURE_HTTP" ]; then
			curl -fsSL --retry 3 -o "$2" "$1"
		else
			curl -fsSL --retry 3 --proto '=https' --proto-redir '=https' --tlsv1.2 -o "$2" "$1"
		fi
	elif command -v wget >/dev/null 2>&1; then
		if [ -n "$INSECURE_HTTP" ]; then
			wget -q -O "$2" "$1"
		elif wget --help 2>&1 | grep -q -- '--https-only'; then
			wget -q --https-only -O "$2" "$1"
		else
			die "this wget cannot be limited to https: install curl"
		fi
	elif [ "$OS" = "freebsd" ] && command -v fetch >/dev/null 2>&1; then
		# FreeBSD's fetch(1) checks the server's certificate; it cannot
		# refuse a redirect to http, but the checksums are verified all
		# the same.
		fetch -q -o "$2" "$1"
	else
		die "curl or wget is required"
	fi
}

sha256_of() {
	# sha256_of FILE: prints the file's SHA-256 in hex.
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | awk '{print $1}'
	elif command -v shasum >/dev/null 2>&1; then
		shasum -a 256 "$1" | awk '{print $1}'
	elif command -v sha256 >/dev/null 2>&1; then
		sha256 -q "$1"
	else
		die "sha256sum or shasum is required to check the download"
	fi
}

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT INT TERM

ASSET="croncrow-agent-${OS}-${ARCH}"
if [ -n "$LOCAL_BINARY" ]; then
	cp "$LOCAL_BINARY" "$TMP/$ASSET"
else
	if [ -z "$VERSION" ] || [ "$VERSION" = "latest" ] || [ "$VERSION" = "__CRONCROW_VERSION__" ]; then
		BASE="$DOWNLOAD_URL/latest/download"
	else
		BASE="$DOWNLOAD_URL/download/v${VERSION#v}"
	fi
	say "downloading $ASSET from $BASE"
	# Check for a SHA-256 tool before downloading anything.
	command -v sha256sum >/dev/null 2>&1 || command -v shasum >/dev/null 2>&1 || command -v sha256 >/dev/null 2>&1 ||
		die "sha256sum or shasum is required to check the download"
	fetch "$BASE/$ASSET" "$TMP/$ASSET" || die "download failed: $BASE/$ASSET"
	fetch "$BASE/checksums.txt" "$TMP/checksums.txt" || die "download failed: $BASE/checksums.txt (the binary cannot be checked)"
	EXPECTED="$(awk -v f="$ASSET" '$2 == f || $2 == "*" f { print $1 }' "$TMP/checksums.txt")"
	case "$EXPECTED" in
		"") die "no checksum listed for $ASSET in checksums.txt" ;;
		*[!0-9a-f]*) die "invalid checksum entry for $ASSET in checksums.txt" ;;
	esac
	[ "${#EXPECTED}" -eq 64 ] || die "invalid checksum entry for $ASSET in checksums.txt"
	ACTUAL="$(sha256_of "$TMP/$ASSET")"
	[ "$EXPECTED" = "$ACTUAL" ] || die "checksum mismatch for $ASSET: expected $EXPECTED, got $ACTUAL"
	say "checksum verified"
fi

if [ "$OS" = "darwin" ]; then
	# Every folder above the binary must be root's alone.
	install -d -m 0755 -o 0 -g 0 /opt/croncrow /opt/croncrow/bin
	for d in /opt /opt/croncrow /opt/croncrow/bin; do
		[ ! -L "$d" ] && [ "$(stat -f '%u' "$d")" = 0 ] && [ "$(( 0$(stat -f '%Lp' "$d") & 022 ))" -eq 0 ] ||
			die "$d must be a folder of root that others cannot write to"
	done
fi
install -m 0755 -o 0 -g 0 "$TMP/$ASSET" "$BIN_PATH"
say "installed $("$BIN_PATH" version) to $BIN_PATH"

if [ ! -f "$CONFIG_PATH" ] || [ -n "$FORCE_REGISTER" ]; then
	set -- register --server "$SERVER" --config "$CONFIG_PATH"
	[ -n "$INSECURE" ] && set -- "$@" --insecure
	[ -n "$NO_EDITS" ] && set -- "$@" --no-crontab-edits
	[ -n "$HOSTNAME_OVERRIDE" ] && set -- "$@" --hostname "$HOSTNAME_OVERRIDE"
	[ -n "$SELF_UPDATE" ] && set -- "$@" --self-update
	# The token goes through the environment of this one command only.
	CRONCROW_TOKEN="$TOKEN" "$BIN_PATH" "$@"
else
	say "keeping the existing configuration in $CONFIG_PATH"
fi

# State directory. The inbox, where wrapped jobs running as other users
# drop their results, is sticky and write-only for others: each user writes
# into inbox/<uid>/, a 0700 directory of their own.
install -d -m 0755 -o 0 -g 0 "$STATE_DIR"
install -d -m 1733 -o 0 -g 0 "$STATE_DIR/inbox"

if [ "$OS" = "freebsd" ]; then
	install -d -m 0755 "$(dirname "$RC_PATH")"
	cat > "$RC_PATH" <<'RCD'
#!/bin/sh
#
# PROVIDE: croncrow_agent
# REQUIRE: LOGIN NETWORKING syslogd
# KEYWORD: shutdown
#
# Croncrow agent. Add to /etc/rc.conf (or run sysrc):
#
#   croncrow_agent_enable="YES"
#   croncrow_agent_config="/usr/local/etc/croncrow/agent.yml"  # optional
#
# daemon(8) runs the agent as root (it reads every crontab and
# /var/log/cron), starts it again 10 s after it stops (a self-update
# ends it on purpose), and writes its output to /var/log/croncrow-agent.log.

. /etc/rc.subr

name="croncrow_agent"
rcvar="croncrow_agent_enable"

load_rc_config "$name"

: "${croncrow_agent_enable:=NO}"
: "${croncrow_agent_config:=/usr/local/etc/croncrow/agent.yml}"
: "${croncrow_agent_logfile:=/var/log/croncrow-agent.log}"

pidfile="/var/run/${name}.pid"
procname="/usr/sbin/daemon"
command="/usr/sbin/daemon"
command_args="-r -R 10 -P ${pidfile} -o ${croncrow_agent_logfile} /usr/local/bin/croncrow-agent daemon --config ${croncrow_agent_config}"
required_files="${croncrow_agent_config}"

run_rc_command "$1"
RCD
	chmod 0555 "$RC_PATH"
	sysrc -q croncrow_agent_enable=YES >/dev/null
	service croncrow_agent restart >/dev/null 2>&1 || service croncrow_agent start
	say "service croncrow_agent started (logs: /var/log/croncrow-agent.log)"
elif [ "$OS" = "darwin" ]; then
	cat > "$TMP/agent.plist" <<'PLIST'
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>io.github.achedon12.croncrow-agent</string>
	<key>ProgramArguments</key>
	<array>
		<string>/opt/croncrow/bin/croncrow-agent</string>
		<string>daemon</string>
		<string>--config</string>
		<string>/etc/croncrow/agent.yml</string>
	</array>
	<key>UserName</key>
	<string>root</string>
	<key>RunAtLoad</key>
	<true/>
	<key>KeepAlive</key>
	<true/>
	<key>ThrottleInterval</key>
	<integer>10</integer>
	<key>ProcessType</key>
	<string>Background</string>
	<key>Umask</key>
	<integer>63</integer>
	<key>StandardOutPath</key>
	<string>/var/log/croncrow-agent.log</string>
	<key>StandardErrorPath</key>
	<string>/var/log/croncrow-agent.log</string>
</dict>
</plist>
PLIST
	install -m 0644 -o 0 -g 0 "$TMP/agent.plist" "$PLIST_PATH"
	# Reload: stop the running agent (if any), then load the new definition.
	launchctl bootout "system/$PLIST_LABEL" >/dev/null 2>&1 || true
	i=0
	until launchctl bootstrap system "$PLIST_PATH" 2>/dev/null; do
		i=$((i + 1))
		[ "$i" -lt 10 ] || die "launchctl bootstrap system $PLIST_PATH failed"
		sleep 1
	done
	say "LaunchDaemon $PLIST_LABEL started (logs: /var/log/croncrow-agent.log)"
elif command -v systemctl >/dev/null 2>&1 && [ -d /run/systemd/system ]; then
	cat > "$UNIT_PATH" <<'UNIT'
[Unit]
Description=Croncrow agent
Documentation=https://github.com/achedon12/croncrow
After=network-online.target
Wants=network-online.target

[Service]
ExecStart=/usr/local/bin/croncrow-agent daemon --config /etc/croncrow/agent.yml
Restart=always
RestartSec=10
# Reads every crontab and the system journal, edits a crontab line only
# when full tracking is switched on for it (see allow_crontab_edits).
User=root
MemoryMax=64M
Nice=10
UMask=0077

# Hardening: the agent only needs to read the system, write its state
# directory and the crontab files and spool, and connect to the server.
NoNewPrivileges=yes
ProtectSystem=strict
StateDirectory=croncrow
ReadWritePaths=-/etc/crontab -/etc/cron.d -/var/spool/cron -/etc/crontabs
ProtectHome=read-only
PrivateTmp=yes
PrivateDevices=yes
DevicePolicy=closed
ProtectKernelTunables=yes
ProtectKernelModules=yes
ProtectKernelLogs=yes
ProtectControlGroups=yes
ProtectClock=yes
ProtectHostname=yes
RestrictNamespaces=yes
RestrictRealtime=yes
RestrictSUIDSGID=yes
LockPersonality=yes
MemoryDenyWriteExecute=yes
SystemCallArchitectures=native
SystemCallFilter=@system-service
SystemCallErrorNumber=EPERM
RestrictAddressFamilies=AF_UNIX AF_INET AF_INET6
KeyringMode=private
# Read every file, write crontabs as their owners' (crontab -u), nothing more.
CapabilityBoundingSet=CAP_DAC_OVERRIDE CAP_DAC_READ_SEARCH CAP_CHOWN CAP_FOWNER CAP_SETUID CAP_SETGID CAP_AUDIT_WRITE

[Install]
WantedBy=multi-user.target
UNIT
	# Self-update writes the new binary next to the current one: the only
	# change to the sandbox above, and only when the configuration asks.
	DROPIN_DIR="/etc/systemd/system/croncrow-agent.service.d"
	if grep -Eq '^self_update:[[:space:]]*true[[:space:]]*$' "$CONFIG_PATH" 2>/dev/null; then
		install -d -m 0755 "$DROPIN_DIR"
		printf '%s\n' '[Service]' '# Written by install.sh: self_update is on in /etc/croncrow/agent.yml.' \
			'ReadWritePaths=/usr/local/bin' > "$DROPIN_DIR/self-update.conf"
	else
		rm -f "$DROPIN_DIR/self-update.conf"
	fi
	systemctl daemon-reload
	systemctl enable croncrow-agent >/dev/null 2>&1
	systemctl restart croncrow-agent
	say "service croncrow-agent started (logs: journalctl -u croncrow-agent)"
else
	say "systemd not found: start the agent with '$BIN_PATH daemon' from your init system"
fi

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
# Downloads croncrow-agent for this machine's architecture, registers it
# with the server (writing /etc/croncrow/agent.yml) and installs a systemd
# service. Run it again to upgrade the binary; registration is skipped when
# a configuration already exists (use --force-register to redo it).
#
# The binary is downloaded over https only and checked against the
# release's checksums.txt; the script stops when either is not possible.
set -eu

VERSION="__CRONCROW_VERSION__"
DOWNLOAD_URL="__CRONCROW_DOWNLOAD_URL__"
BIN_PATH="/usr/local/bin/croncrow-agent"
CONFIG_PATH="/etc/croncrow/agent.yml"
UNIT_PATH="/etc/systemd/system/croncrow-agent.service"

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

[ "$(id -u)" -eq 0 ] || die "run as root (the agent reads every crontab and the system journal)"
[ "$(uname -s)" = "Linux" ] || die "only Linux is supported"
# The .deb and .rpm packages put the agent in /usr/bin and link it here.
if [ -L "$BIN_PATH" ] && [ "$(readlink "$BIN_PATH")" = "/usr/bin/croncrow-agent" ]; then
	die "the agent is installed from a package on this host: upgrade it with apt or dnf"
fi

case "$(uname -m)" in
	x86_64|amd64) ARCH="amd64" ;;
	aarch64|arm64) ARCH="arm64" ;;
	armv7l|armv7*|armhf) ARCH="armv7" ;;
	*) die "unsupported architecture $(uname -m)" ;;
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
	else
		die "curl or wget is required"
	fi
}

sha256() {
	# sha256 FILE: prints the file's SHA-256 in hex.
	if command -v sha256sum >/dev/null 2>&1; then
		sha256sum "$1" | awk '{print $1}'
	elif command -v shasum >/dev/null 2>&1; then
		shasum -a 256 "$1" | awk '{print $1}'
	else
		die "sha256sum or shasum is required to check the download"
	fi
}

TMP="$(mktemp -d)"
trap 'rm -rf "$TMP"' EXIT INT TERM

ASSET="croncrow-agent-linux-${ARCH}"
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
	command -v sha256sum >/dev/null 2>&1 || command -v shasum >/dev/null 2>&1 ||
		die "sha256sum or shasum is required to check the download"
	fetch "$BASE/$ASSET" "$TMP/$ASSET" || die "download failed: $BASE/$ASSET"
	fetch "$BASE/checksums.txt" "$TMP/checksums.txt" || die "download failed: $BASE/checksums.txt (the binary cannot be checked)"
	EXPECTED="$(awk -v f="$ASSET" '$2 == f || $2 == "*" f { print $1 }' "$TMP/checksums.txt")"
	case "$EXPECTED" in
		"") die "no checksum listed for $ASSET in checksums.txt" ;;
		*[!0-9a-f]*) die "invalid checksum entry for $ASSET in checksums.txt" ;;
	esac
	[ "${#EXPECTED}" -eq 64 ] || die "invalid checksum entry for $ASSET in checksums.txt"
	ACTUAL="$(sha256 "$TMP/$ASSET")"
	[ "$EXPECTED" = "$ACTUAL" ] || die "checksum mismatch for $ASSET: expected $EXPECTED, got $ACTUAL"
	say "checksum verified"
fi

install -m 0755 "$TMP/$ASSET" "$BIN_PATH"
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
install -d -m 0755 -o root -g root /var/lib/croncrow
install -d -m 1733 -o root -g root /var/lib/croncrow/inbox

if command -v systemctl >/dev/null 2>&1 && [ -d /run/systemd/system ]; then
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

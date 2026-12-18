#!/bin/sh
# Croncrow agent installer.
#
#   curl -fsSL https://croncrow.example.com/install.sh | sudo sh -s -- \
#     --server https://croncrow.example.com --token ccen_...
#
# Downloads croncrow-agent for this machine's architecture, registers it
# with the server (writing /etc/croncrow/agent.yml) and installs a systemd
# service. Run it again to upgrade the binary; registration is skipped when
# a configuration already exists (use --force-register to redo it).
set -eu

VERSION="__CRONCROW_VERSION__"
DOWNLOAD_URL="__CRONCROW_DOWNLOAD_URL__"
BIN_PATH="/usr/local/bin/croncrow-agent"
CONFIG_PATH="/etc/croncrow/agent.yml"
UNIT_PATH="/etc/systemd/system/croncrow-agent.service"

SERVER=""
TOKEN=""
INSECURE=""
NO_EDITS=""
HOSTNAME_OVERRIDE=""
LOCAL_BINARY=""
FORCE_REGISTER=""

say() { printf '%s\n' "croncrow: $*"; }
die() { printf '%s\n' "croncrow: error: $*" >&2; exit 1; }

usage() {
	cat <<'USAGE'
Usage: install.sh --server URL --token TOKEN [options]

Options:
  --server URL          Croncrow server URL (https://...)
  --token TOKEN         enrollment token created in Settings > Agents
  --insecure            allow a plain http:// server URL
  --no-crontab-edits    never let the server change crontabs (no full tracking)
  --hostname NAME       name to report instead of the system hostname
  --version X.Y.Z       agent version to install (default: the server's)
  --binary PATH         install this local binary instead of downloading
  --force-register      register again even if a configuration exists
USAGE
}

while [ $# -gt 0 ]; do
	case "$1" in
		--server) SERVER="${2:-}"; shift 2 ;;
		--token) TOKEN="${2:-}"; shift 2 ;;
		--insecure) INSECURE=1; shift ;;
		--no-crontab-edits) NO_EDITS=1; shift ;;
		--hostname) HOSTNAME_OVERRIDE="${2:-}"; shift 2 ;;
		--version) VERSION="${2:-}"; shift 2 ;;
		--binary) LOCAL_BINARY="${2:-}"; shift 2 ;;
		--force-register) FORCE_REGISTER=1; shift ;;
		-h|--help) usage; exit 0 ;;
		*) usage >&2; die "unknown option $1" ;;
	esac
done

[ "$(id -u)" -eq 0 ] || die "run as root (the agent reads every crontab and the system journal)"
[ "$(uname -s)" = "Linux" ] || die "only Linux is supported"

case "$(uname -m)" in
	x86_64|amd64) ARCH="amd64" ;;
	aarch64|arm64) ARCH="arm64" ;;
	armv7l|armv7*|armhf) ARCH="armv7" ;;
	*) die "unsupported architecture $(uname -m)" ;;
esac

if [ ! -f "$CONFIG_PATH" ] || [ -n "$FORCE_REGISTER" ]; then
	[ -n "$SERVER" ] || die "--server is required"
	[ -n "$TOKEN" ] || die "--token is required"
	case "$SERVER" in
		https://*) ;;
		http://*) [ -n "$INSECURE" ] || die "the server URL uses http://: use https:// or add --insecure" ;;
		*) die "--server must start with https://" ;;
	esac
fi

fetch() {
	# fetch URL DEST
	if command -v curl >/dev/null 2>&1; then
		curl -fsSL --retry 3 -o "$2" "$1"
	elif command -v wget >/dev/null 2>&1; then
		wget -q -O "$2" "$1"
	else
		die "curl or wget is required"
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
	fetch "$BASE/$ASSET" "$TMP/$ASSET" || die "download failed: $BASE/$ASSET"
	if fetch "$BASE/checksums.txt" "$TMP/checksums.txt" 2>/dev/null; then
		if command -v sha256sum >/dev/null 2>&1; then
			EXPECTED="$(grep " $ASSET\$" "$TMP/checksums.txt" | awk '{print $1}')"
			ACTUAL="$(sha256sum "$TMP/$ASSET" | awk '{print $1}')"
			[ -n "$EXPECTED" ] || die "no checksum listed for $ASSET"
			[ "$EXPECTED" = "$ACTUAL" ] || die "checksum mismatch for $ASSET"
			say "checksum verified"
		fi
	fi
fi

install -m 0755 "$TMP/$ASSET" "$BIN_PATH"
say "installed $("$BIN_PATH" version) to $BIN_PATH"

if [ ! -f "$CONFIG_PATH" ] || [ -n "$FORCE_REGISTER" ]; then
	set -- register --server "$SERVER" --token "$TOKEN" --config "$CONFIG_PATH"
	[ -n "$INSECURE" ] && set -- "$@" --insecure
	[ -n "$NO_EDITS" ] && set -- "$@" --no-crontab-edits
	[ -n "$HOSTNAME_OVERRIDE" ] && set -- "$@" --hostname "$HOSTNAME_OVERRIDE"
	"$BIN_PATH" "$@"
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

[Install]
WantedBy=multi-user.target
UNIT
	systemctl daemon-reload
	systemctl enable croncrow-agent >/dev/null 2>&1
	systemctl restart croncrow-agent
	say "service croncrow-agent started (logs: journalctl -u croncrow-agent)"
else
	say "systemd not found: start the agent with '$BIN_PATH daemon' from your init system"
fi

#!/bin/sh
# After installing or upgrading the croncrow-agent package (.deb postinst,
# .rpm %post).
#
# The service is enabled on a first install but only started once the agent
# is registered (/etc/croncrow/agent.yml holds an API key). An upgrade
# restarts it only if it was running. Nothing here fails when systemd is not
# running (containers, chroots).
set -e

BIN=/usr/bin/croncrow-agent
# Full tracking writes this path into the crontab lines it wraps, and
# scripts/install.sh installs the binary there: the link keeps those lines,
# and hosts that move from the install script to the package, working.
COMPAT=/usr/local/bin/croncrow-agent
CONFIG=/etc/croncrow/agent.yml
STATE=/var/lib/croncrow
REMOVED="$STATE/.package-removed"

first=""
case "$1" in
	configure)
		# .deb: $2 is the version configured before, empty on a first
		# install. A package removed but not purged is reinstalled with
		# that old version: postremove left a mark for that case.
		if [ -z "${2:-}" ] || [ -e "$REMOVED" ]; then first=1; fi ;;
	1) first=1 ;; # .rpm: one version installed, this one
	[0-9]*) ;;    # .rpm upgrade
	*) exit 0 ;;  # .deb abort-upgrade, abort-remove...: nothing to do
esac
rm -f "$REMOVED"

install -d -m 0700 -o root -g root /etc/croncrow
# The inbox, where wrapped jobs running as other users drop their results,
# is sticky and write-only for others (as scripts/install.sh sets it up).
install -d -m 0755 -o root -g root "$STATE"
install -d -m 1733 -o root -g root "$STATE/inbox"

if [ -L "$COMPAT" ] && [ "$(readlink "$COMPAT")" = "$BIN" ]; then
	:
elif [ -d "$COMPAT" ]; then
	echo "croncrow-agent: $COMPAT is a directory: crontab lines wrapped for full tracking need it to be the agent" >&2
else
	if [ -e "$COMPAT" ] || [ -L "$COMPAT" ]; then
		echo "croncrow-agent: replacing $COMPAT (from the install script) with a link to $BIN"
	fi
	install -d -m 0755 /usr/local/bin
	ln -sfn "$BIN" "$COMPAT"
fi

registered=""
if [ -f "$CONFIG" ] && grep -Eq '^[[:space:]]*api_key:[[:space:]]*"?[^"[:space:]]' "$CONFIG"; then
	registered=1
fi

systemd=""
if command -v systemctl >/dev/null 2>&1 && [ -d /run/systemd/system ]; then
	systemd=1
	systemctl daemon-reload || true
fi
if [ -n "$first" ] && command -v systemctl >/dev/null 2>&1; then
	# Works offline too: it only creates the link in multi-user.target.wants.
	systemctl enable croncrow-agent >/dev/null 2>&1 || true
fi

if [ -e /etc/systemd/system/croncrow-agent.service ]; then
	echo "croncrow-agent: /etc/systemd/system/croncrow-agent.service (written by the install script) overrides the package's unit."
	echo "  Remove it to use the package's: sudo rm /etc/systemd/system/croncrow-agent.service && sudo systemctl daemon-reload"
fi

if [ -n "$registered" ]; then
	if [ -n "$systemd" ]; then
		if [ -n "$first" ]; then
			systemctl restart croncrow-agent || true
		else
			systemctl try-restart croncrow-agent || true
		fi
	fi
	exit 0
fi

if [ -n "$first" ]; then
	cat <<'EOF'

croncrow-agent is installed but not started: register it with your Croncrow
server first, with an enrollment token from Settings -> Agents:

  sudo croncrow-agent register --server https://croncrow.example.com --token-file /path/to/token

(or pass the token in the CRONCROW_TOKEN environment variable), then start it:

  sudo systemctl start croncrow-agent

EOF
fi
exit 0

#!/bin/sh
# After removing the croncrow-agent package (.deb postrm, .rpm %postun).
#
# Removing keeps the configuration and the state (crontab backups, offline
# spool); purging the .deb deletes them. Erasing the .rpm keeps them, as rpm
# does with configuration: delete /etc/croncrow and /var/lib/croncrow by hand.
set -e

BIN=/usr/bin/croncrow-agent
COMPAT=/usr/local/bin/croncrow-agent
STATE=/var/lib/croncrow

case "$1" in
	remove | 0)
		if [ -L "$COMPAT" ] && [ "$(readlink "$COMPAT")" = "$BIN" ]; then
			rm -f "$COMPAT"
		fi
		if command -v systemctl >/dev/null 2>&1 && [ -d /run/systemd/system ]; then
			systemctl daemon-reload || true
		fi
		# A .deb removed but not purged is reinstalled as an upgrade from
		# the removed version: this mark tells postinstall it is not one.
		if [ "$1" = remove ] && [ -d "$STATE" ]; then
			: > "$STATE/.package-removed"
		fi
		;;
	purge)
		rm -rf /etc/croncrow "$STATE"
		;;
esac
exit 0

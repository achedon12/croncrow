#!/bin/sh
# Before removing the croncrow-agent package (.deb prerm, .rpm %preun).
# An upgrade leaves the service alone: postinstall restarts it if it runs.
set -e

case "$1" in
	remove | 0) ;;
	*) exit 0 ;;
esac

if command -v systemctl >/dev/null 2>&1; then
	if [ -d /run/systemd/system ]; then
		systemctl stop croncrow-agent >/dev/null 2>&1 || true
	fi
	systemctl disable croncrow-agent >/dev/null 2>&1 || true
fi

# A crontab line wrapped for full tracking runs the agent: once it is gone,
# that job fails with "command not found" every time it is due.
wrapped=""
for f in /etc/crontab /etc/cron.d/* /var/spool/cron/crontabs/* /var/spool/cron/* /etc/crontabs/*; do
	[ -f "$f" ] || continue
	if grep -q 'croncrow-agent run --job ' "$f" 2>/dev/null; then
		wrapped="$wrapped $f"
	fi
done
if [ -n "$wrapped" ]; then
	echo "croncrow-agent: WARNING: these crontabs still have lines wrapped for full tracking:" >&2
	for f in $wrapped; do echo "  $f" >&2; done
	echo "  Without the agent those jobs no longer run. Reinstall it and turn full tracking off" >&2
	echo "  in the interface, or restore the lines by hand (backups in /var/lib/croncrow/backups):" >&2
	echo "  https://achedon12.github.io/croncrow/security#reverting-full-tracking" >&2
fi
exit 0

#!/bin/sh
# Installs, upgrades and removes the agent's packages in Debian 12, Ubuntu
# 24.04 and Rocky Linux 9 containers, and checks what each step leaves.
#
#   scripts/test-packages.sh OLD_DIR NEW_DIR
#
# OLD_DIR and NEW_DIR hold the amd64 .deb and .rpm of two versions
# (packaging/build.sh, or `make test-packages`). IMAGES overrides the list of
# images. Needs Docker.
#
# By default the containers run without systemd, as most do. SYSTEMD=1 boots
# systemd in each one instead (privileged containers, and network access to
# install systemd) and also checks the service: enabled but stopped until
# registered, restarted by an upgrade when it runs, stopped by a removal.
set -eu

[ $# -eq 2 ] || { echo "usage: $0 OLD_DIR NEW_DIR" >&2; exit 2; }
old="$(cd "$1" && pwd)"
new="$(cd "$2" && pwd)"
here="$(cd "$(dirname "$0")/.." && pwd)"

# Runs inside each container, as root. The packages are in /old and /new.
inner() {
	cat <<'EOF'
set -eu
fail() { echo "FAIL: $*" >&2; exit 1; }
ok() { echo "  ok: $*"; }
mode() { stat -c '%a %U:%G' "$1"; }
expect_mode() { [ "$(mode "$1")" = "$2" ] || fail "$1 is $(mode "$1"), want $2"; ok "$1 $2"; }
same() { [ "$(sha256sum < "$1")" = "$(sha256sum < "$2")" ]; }
absent() { [ ! -e "$1" ] && [ ! -L "$1" ] || fail "$1 is still there"; ok "$1 removed"; }

if command -v apt-get >/dev/null 2>&1; then
	kind=deb
	export DEBIAN_FRONTEND=noninteractive
	pkg() { ls "$1"/croncrow-agent_*_amd64.deb; }
	install_pkg() { apt-get install -y -q "$1"; }
	reinstall_pkg() { apt-get install -y -q --reinstall "$1"; }
	remove_pkg() { apt-get remove -y -q croncrow-agent; }
	installed() { dpkg-query -W -f '${Status}' croncrow-agent 2>/dev/null | grep -q '^install ok installed'; }
else
	kind=rpm
	pkg() { ls "$1"/croncrow-agent-*.x86_64.rpm; }
	install_pkg() { dnf install -y --disablerepo='*' "$1"; }
	reinstall_pkg() { dnf reinstall -y --disablerepo='*' "$1"; }
	remove_pkg() { dnf remove -y croncrow-agent; }
	installed() { rpm -q croncrow-agent >/dev/null 2>&1; }
fi
old_pkg="$(pkg /old)"
new_pkg="$(pkg /new)"
old_version="$(basename "$old_pkg" | sed -E 's/^croncrow-agent[_-]([0-9][^_-]*).*/\1/')"
new_version="$(basename "$new_pkg" | sed -E 's/^croncrow-agent[_-]([0-9][^_-]*).*/\1/')"
wants=/etc/systemd/system/multi-user.target.wants/croncrow-agent.service
has_systemctl=""
command -v systemctl >/dev/null 2>&1 && has_systemctl=1
booted=""
[ -d /run/systemd/system ] && booted=1
state() { systemctl is-active croncrow-agent 2>/dev/null || true; }
main_pid() { systemctl show -p MainPID --value croncrow-agent; }
expect_state() {
	[ -n "$booted" ] || return 0
	i=0
	while [ "$(state)" != "$1" ] && [ $i -lt 20 ]; do sleep 0.5; i=$((i + 1)); done
	[ "$(state)" = "$1" ] || { systemctl status croncrow-agent --no-pager || true; fail "service $(state), want $1"; }
	if [ "$1" = active ]; then
		# Running, not restarting in a loop under the hardened unit.
		sleep 2
		[ "$(systemctl show -p NRestarts --value croncrow-agent)" = 0 ] && [ "$(state)" = active ] ||
			{ journalctl -u croncrow-agent --no-pager | tail -20; fail "service does not stay up"; }
	fi
	ok "service $1"
}
echo "  $kind, systemctl: ${has_systemctl:-no}, systemd running: ${booted:-no}, $old_version -> $new_version"

# A host set up by the install script: its binary in /usr/local/bin, and a
# crontab line wrapped for full tracking that runs it.
mkdir -p /usr/local/bin /etc/cron.d
printf '#!/bin/sh\necho from-install-sh\n' > /usr/local/bin/croncrow-agent
chmod 0755 /usr/local/bin/croncrow-agent
wrapped="/usr/local/bin/croncrow-agent run --job 3f9c2a -- /bin/sh -c 'echo job-output; exit 3'"
echo "30 2 * * * root $wrapped" > /etc/cron.d/croncrow-test

echo "== install $old_version"
out="$(install_pkg "$old_pkg" 2>&1)" || { echo "$out"; fail "install"; }
echo "$out" | grep -q 'croncrow-agent register --server' || { echo "$out"; fail "no next step printed"; }
ok "prints the next step"
echo "$out" | grep -q 'replacing /usr/local/bin/croncrow-agent' || { echo "$out"; fail "install script binary not replaced"; }
expect_mode /usr/bin/croncrow-agent "755 root:root"
[ "$(readlink /usr/local/bin/croncrow-agent)" = /usr/bin/croncrow-agent ] || fail "/usr/local/bin/croncrow-agent is not a link to /usr/bin/croncrow-agent"
ok "/usr/local/bin/croncrow-agent -> /usr/bin/croncrow-agent"
expect_mode /usr/lib/systemd/system/croncrow-agent.service "644 root:root"
same /usr/lib/systemd/system/croncrow-agent.service /unit/croncrow-agent.service || fail "unit differs from packaging/croncrow-agent.service"
ok "unit as in packaging/"
expect_mode /etc/croncrow "700 root:root"
expect_mode /var/lib/croncrow "755 root:root"
expect_mode /var/lib/croncrow/inbox "1733 root:root"
[ "$(croncrow-agent version)" = "$old_version" ] || fail "version $(croncrow-agent version)"
[ "$(/usr/local/bin/croncrow-agent version)" = "$old_version" ] || fail "link version"
ok "croncrow-agent version: $old_version"
if [ -n "$has_systemctl" ]; then
	[ -L "$wants" ] || fail "service not enabled"
	ok "service enabled"
fi
expect_state inactive
installed || fail "not installed"

# What `croncrow-agent register` writes (the server is not reachable: the
# wrapper must still run the job and pass its exit code through).
cat > /etc/croncrow/agent.yml <<'YML'
server_url: "http://127.0.0.1:9"
api_key: "ccak_test"
insecure: true
YML
chmod 0600 /etc/croncrow/agent.yml
cp /etc/croncrow/agent.yml /tmp/agent.yml
code=0
job="$(sh -c "$wrapped" 2>/dev/null)" || code=$?
[ "$job" = job-output ] && [ "$code" = 3 ] || fail "wrapped line: output '$job', exit $code"
ok "wrapped crontab line runs the job (exit 3 passed through)"
pid=""
if [ -n "$booted" ]; then
	systemctl start croncrow-agent
	expect_state active
	pid="$(main_pid)"
fi

echo "== upgrade to $new_version"
out="$(install_pkg "$new_pkg" 2>&1)" || { echo "$out"; fail "upgrade"; }
echo "$out" | grep -q 'croncrow-agent register --server' && { echo "$out"; fail "next step printed on a registered host"; }
[ "$(croncrow-agent version)" = "$new_version" ] || fail "version after upgrade $(croncrow-agent version)"
[ "$(/usr/local/bin/croncrow-agent version)" = "$new_version" ] || fail "link version after upgrade"
ok "croncrow-agent version: $new_version"
same /etc/croncrow/agent.yml /tmp/agent.yml || fail "configuration changed"
expect_mode /etc/croncrow/agent.yml "600 root:root"
code=0
job="$(sh -c "$wrapped" 2>/dev/null)" || code=$?
[ "$job" = job-output ] && [ "$code" = 3 ] || fail "wrapped line after upgrade: output '$job', exit $code"
ok "wrapped crontab line still runs"
if [ -n "$has_systemctl" ]; then
	[ -L "$wants" ] || fail "service no longer enabled"
	ok "service still enabled"
fi
expect_state active
if [ -n "$booted" ]; then
	[ "$(main_pid)" != "$pid" ] || fail "service not restarted"
	[ "$(readlink "/proc/$(main_pid)/exe")" = /usr/bin/croncrow-agent ] || fail "service runs $(readlink "/proc/$(main_pid)/exe")"
	ok "service restarted on the new binary"
fi

echo "== remove"
out="$(remove_pkg 2>&1)" || { echo "$out"; fail "remove"; }
echo "$out" | grep -q '/etc/cron.d/croncrow-test' || { echo "$out"; fail "no warning about the wrapped line"; }
ok "warns about the wrapped crontab line"
installed && fail "still installed"
expect_state inactive
absent /usr/bin/croncrow-agent
absent /usr/local/bin/croncrow-agent
absent /usr/lib/systemd/system/croncrow-agent.service
absent "$wants"
same /etc/croncrow/agent.yml /tmp/agent.yml || fail "configuration not kept"
ok "configuration kept"
[ -d /var/lib/croncrow/inbox ] || fail "state not kept"
ok "state kept"

echo "== install $new_version again"
out="$(install_pkg "$new_pkg" 2>&1)" || { echo "$out"; fail "reinstall"; }
[ "$(readlink /usr/local/bin/croncrow-agent)" = /usr/bin/croncrow-agent ] || fail "link not restored"
ok "link restored"
if [ -n "$has_systemctl" ]; then
	[ -L "$wants" ] || fail "service not enabled again"
	ok "service enabled again"
fi
# Registered already: a first install starts it.
expect_state active
[ -e /var/lib/croncrow/.package-removed ] && fail "removal mark left"
if [ -n "$booted" ]; then
	echo "== upgrade a stopped service"
	systemctl stop croncrow-agent
	reinstall_pkg "$new_pkg" >/dev/null 2>&1 || fail "reinstall"
	expect_state inactive
fi

if [ "$kind" = deb ]; then
	echo "== purge"
	apt-get purge -y -q croncrow-agent >/dev/null 2>&1 || fail "purge"
	expect_state inactive
	absent /usr/bin/croncrow-agent
	absent /usr/local/bin/croncrow-agent
	absent /etc/croncrow
	absent /var/lib/croncrow
	dpkg-query -W croncrow-agent >/dev/null 2>&1 && fail "dpkg still knows the package"
	ok "nothing left"
else
	echo "== erase"
	remove_pkg >/dev/null 2>&1 || fail "erase"
	installed && fail "still installed"
	expect_state inactive
	absent /usr/bin/croncrow-agent
	absent /usr/local/bin/croncrow-agent
	same /etc/croncrow/agent.yml /tmp/agent.yml || fail "configuration not kept"
	ok "configuration and state kept, as rpm does"
fi
[ -f /etc/cron.d/croncrow-test ] || fail "a crontab was removed"
echo "PASS"
EOF
}

# docker run with the packages and the unit mounted.
docker_run() {
	docker run -v "$old:/old:ro" -v "$new:/new:ro" -v "$here/packaging:/unit:ro" "$@"
}

# Starts IMAGE with systemd as its init and waits for it to be up.
boot() {
	docker_run -d --privileged --cgroupns=private --tmpfs /run --tmpfs /run/lock \
		"$1" sh -c '
			if command -v apt-get >/dev/null; then
				apt-get update -q && DEBIAN_FRONTEND=noninteractive apt-get install -y -q systemd
			else
				dnf install -y -q systemd
			fi >/tmp/setup.log 2>&1 || { cat /tmp/setup.log; exit 1; }
			exec /usr/lib/systemd/systemd'
}

test_image() {
	if [ -z "${SYSTEMD:-}" ]; then
		inner | docker_run --rm -i --network none "$1" sh -s
		return
	fi
	container="$(boot "$1")"
	trap 'docker rm -f "$container" >/dev/null 2>&1' EXIT
	i=0
	until docker exec "$container" systemctl is-system-running 2>/dev/null | grep -Eq '^(running|degraded)$'; do
		i=$((i + 1))
		if [ $i -gt 300 ] || [ "$(docker inspect -f '{{.State.Running}}' "$container")" != true ]; then
			docker logs "$container" | tail -20
			echo "systemd did not start" >&2
			return 1
		fi
		sleep 1
	done
	code=0
	inner | docker exec -i "$container" sh -s || code=$?
	docker rm -f "$container" >/dev/null 2>&1
	trap - EXIT
	return $code
}

status=0
for image in ${IMAGES:-debian:12 ubuntu:24.04 rockylinux:9}; do
	echo "### $image${SYSTEMD:+ with systemd}"
	if ! test_image "$image"; then
		echo "### $image: FAILED"
		status=1
	fi
done
exit "$status"

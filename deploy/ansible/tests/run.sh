#!/bin/sh
# End-to-end test of the croncrow_agent role, with Docker only:
#
#   sh deploy/ansible/tests/run.sh
#
# 1. starts a Croncrow server (the release image) and creates an enrollment
#    token through its API;
# 2. serves a copy of a real release (agent binary and checksums.txt) from a
#    local HTTP server, next to two broken ones: a wrong checksum, and no
#    checksum for the asset;
# 3. runs the role in a Debian container with systemd, and checks that the
#    agent is installed, registered and running, that the enrollment token is
#    never printed, that a second run changes nothing, and that a binary whose
#    checksum does not match is refused.
#
# VERSION selects the release (default 0.4.0). Everything is removed at the end.
set -eu

VERSION="${VERSION:-0.4.0}"
HERE="$(cd "$(dirname "$0")" && pwd)"
ROLE_DIR="$(cd "$HERE/.." && pwd)"
PREFIX="croncrow-ansible-test-$$"
NET="$PREFIX"
WORK="$(mktemp -d)"
SETUP_TOKEN="setup-$(od -An -N12 -tx1 /dev/urandom | tr -d ' \n')"
CURL_IMAGE="curlimages/curl:8.17.0"
SERVE_IMAGE="python:3.13-alpine"

case "$(uname -m)" in
	x86_64|amd64) ARCH=amd64 ;;
	aarch64|arm64) ARCH=arm64 ;;
	*) echo "unsupported test architecture $(uname -m)" >&2; exit 1 ;;
esac
ASSET="croncrow-agent-linux-$ARCH"

say() { printf '\n==> %s\n' "$*"; }
fail() { printf 'FAIL: %s\n' "$*" >&2; exit 1; }

cleanup() {
	docker rm -f -v "$PREFIX-host" "$PREFIX-server" "$PREFIX-release" >/dev/null 2>&1 || true
	docker network rm "$NET" >/dev/null 2>&1 || true
	docker image rm "$PREFIX-image" >/dev/null 2>&1 || true
	rm -rf "$WORK"
}
trap cleanup EXIT INT TERM

say "fake release v$VERSION from the real one"
mkdir -p "$WORK/release/download/v$VERSION" "$WORK/release/download/v9.9.9" "$WORK/release/download/v9.9.8" "$WORK/test"
BASE="https://github.com/achedon12/croncrow/releases/download/v$VERSION"
curl -fsSL --proto '=https' -o "$WORK/release/download/v$VERSION/$ASSET" "$BASE/$ASSET"
curl -fsSL --proto '=https' -o "$WORK/checksums.txt" "$BASE/checksums.txt"
(cd "$WORK/release/download/v$VERSION" && grep " $ASSET\$" "$WORK/checksums.txt" > checksums.txt && sha256sum -c checksums.txt)
# v9.9.9: the binary served is not the one checksums.txt lists.
printf '#!/bin/sh\necho genuine\n' > "$WORK/genuine"
echo "$(sha256sum < "$WORK/genuine" | cut -d' ' -f1)  $ASSET" > "$WORK/release/download/v9.9.9/checksums.txt"
printf '#!/bin/sh\necho tampered\n' > "$WORK/release/download/v9.9.9/$ASSET"
# v9.9.8: no checksum for the asset.
cp "$WORK/release/download/v$VERSION/$ASSET" "$WORK/release/download/v9.9.8/$ASSET"
echo "0000000000000000000000000000000000000000000000000000000000000000  other-file" > "$WORK/release/download/v9.9.8/checksums.txt"
chmod -R a+rX "$WORK"

docker network create "$NET" >/dev/null
docker run -d --name "$PREFIX-release" --network "$NET" --network-alias release \
	-v "$WORK/release:/srv:ro" -w /srv "$SERVE_IMAGE" python -m http.server 8000 >/dev/null

say "server achedon12/croncrow:$VERSION"
docker run -d --name "$PREFIX-server" --network "$NET" --network-alias server \
	-e CRONCROW_SETUP_TOKEN="$SETUP_TOKEN" -e CRONCROW_ANONYMOUS_STATS=false \
	"achedon12/croncrow:$VERSION" >/dev/null

api() {
	# api SCRIPT: runs SCRIPT in a curl container on the test network.
	docker run --rm --network "$NET" -e SETUP_TOKEN="$SETUP_TOKEN" -v "$WORK/test:/test" \
		--user "$(id -u):$(id -g)" --entrypoint sh "$CURL_IMAGE" -c "$1"
}

api 'for i in $(seq 30); do curl -fs http://server:8080/api/health >/dev/null && exit 0; sleep 1; done; exit 1' ||
	fail "the server did not start"
api '
set -e
curl -fsS -c /test/jar -o /test/setup.json -H "Content-Type: application/json" \
  -d "{\"setup_token\":\"$SETUP_TOKEN\",\"email\":\"admin@example.com\",\"password\":\"correct horse battery staple\"}" \
  http://server:8080/api/setup
csrf=$(sed -n "s/.*\"csrf_token\":\"\([^\"]*\)\".*/\1/p" /test/setup.json)
curl -fsS -b /test/jar -H "X-CSRF-Token: $csrf" -H "Content-Type: application/json" \
  -d "{\"name\":\"ansible test\",\"uses\":1}" http://server:8080/api/enrollment-tokens > /test/enroll.json
'
ENROLL_TOKEN="$(sed -n 's/.*"token":"\([^"]*\)".*/\1/p' "$WORK/test/enroll.json")"
[ -n "$ENROLL_TOKEN" ] || fail "no enrollment token"

say "test host (Debian, systemd, Ansible)"
docker build -q -t "$PREFIX-image" "$HERE" >/dev/null
docker run -d --name "$PREFIX-host" --hostname ansible-test-host --network "$NET" \
	--privileged --cgroupns=host -v /sys/fs/cgroup:/sys/fs/cgroup:rw \
	--tmpfs /run --tmpfs /run/lock --tmpfs /tmp \
	-v "$ROLE_DIR:/ansible:ro" -v "$WORK/test:/test" "$PREFIX-image" >/dev/null
docker exec "$PREFIX-host" sh -c 'for i in $(seq 60); do s=$(systemctl is-system-running 2>/dev/null); case "$s" in running|degraded) exit 0;; esac; sleep 1; done; exit 1' ||
	fail "systemd did not start in the test container"

vars() {
	# vars VERSION: the role's variables for one run.
	cat > "$WORK/test/vars.yml" <<EOF
croncrow_agent_server_url: http://server:8080
croncrow_agent_insecure: true
croncrow_agent_download_url: http://release:8000
croncrow_agent_insecure_download: true
croncrow_agent_version: "$1"
croncrow_agent_allow_run_now: true
croncrow_agent_enrollment_token: "$ENROLL_TOKEN"
EOF
}

play() {
	# play LOG: runs the test playbook, its output in LOG; returns its status.
	docker exec -e ANSIBLE_CONFIG=/ansible/ansible.cfg -e ANSIBLE_FORCE_COLOR=0 -w /ansible "$PREFIX-host" \
		ansible-playbook -v tests/test.yml > "$WORK/$1" 2>&1
}

recap() { grep -E '^localhost +:' "$WORK/$1"; }

say "check mode on a host without the agent"
vars "$VERSION"
docker exec -e ANSIBLE_CONFIG=/ansible/ansible.cfg -w /ansible "$PREFIX-host" \
	ansible-playbook --check tests/test.yml > "$WORK/check0.log" 2>&1 || { cat "$WORK/check0.log"; fail "check mode failed"; }
recap check0.log
docker exec "$PREFIX-host" test ! -e /usr/local/bin/croncrow-agent || fail "check mode installed the binary"

say "first run"
play run1.log || { cat "$WORK/run1.log"; fail "first run failed"; }
recap run1.log
docker exec "$PREFIX-host" systemctl is-active --quiet croncrow-agent || fail "croncrow-agent is not running"
docker exec "$PREFIX-host" systemctl is-enabled --quiet croncrow-agent || fail "croncrow-agent is not enabled"
docker exec "$PREFIX-host" /usr/local/bin/croncrow-agent version
[ "$(docker exec "$PREFIX-host" stat -c %a /etc/croncrow/agent.yml)" = 600 ] || fail "agent.yml is not 0600"
[ "$(docker exec "$PREFIX-host" stat -c %a /var/lib/croncrow/inbox)" = 1733 ] || fail "the inbox is not 1733"
docker exec "$PREFIX-host" grep -q '^allow_run_now: true$' /etc/croncrow/agent.yml || fail "allow_run_now not set"
docker exec "$PREFIX-host" grep -q '^api_key: "..*"$' /etc/croncrow/agent.yml || fail "no API key in agent.yml"
docker exec "$PREFIX-host" cmp /ansible/croncrow_agent/files/croncrow-agent.service /etc/systemd/system/croncrow-agent.service
docker exec "$PREFIX-host" systemctl show -p ExecStart croncrow-agent | grep -q 'path=/usr/local/bin/croncrow-agent' ||
	fail "the unit does not run /usr/local/bin/croncrow-agent"
for log in run1.log; do
	if grep -qF "$ENROLL_TOKEN" "$WORK/$log"; then fail "the enrollment token is in the output of $log"; fi
done
api 'for i in $(seq 30); do curl -fsS -b /test/jar http://server:8080/api/hosts | grep -q "\"ansible-test-host\"" && exit 0; sleep 2; done; exit 1' ||
	fail "the host did not show up on the server"
echo "host registered and reporting"

say "second run: nothing to change"
play run2.log || { cat "$WORK/run2.log"; fail "second run failed"; }
recap run2.log
recap run2.log | grep -q ' changed=0 ' || { cat "$WORK/run2.log"; fail "the second run changed something"; }

say "check mode: nothing to change"
docker exec -e ANSIBLE_CONFIG=/ansible/ansible.cfg -w /ansible "$PREFIX-host" \
	ansible-playbook --check tests/test.yml > "$WORK/check.log" 2>&1 || { cat "$WORK/check.log"; fail "check mode failed"; }
recap check.log | grep -q ' changed=0 ' || { cat "$WORK/check.log"; fail "check mode reports changes"; }

BEFORE="$(docker exec "$PREFIX-host" sha256sum /usr/local/bin/croncrow-agent)"

say "a binary that does not match checksums.txt is refused"
vars 9.9.9
if play bad.log; then cat "$WORK/bad.log"; fail "a tampered binary was accepted"; fi
grep -q 'did not match' "$WORK/bad.log" || { cat "$WORK/bad.log"; fail "unexpected error"; }
[ "$(docker exec "$PREFIX-host" sha256sum /usr/local/bin/croncrow-agent)" = "$BEFORE" ] || fail "the binary was replaced"
echo "refused, binary unchanged"

say "checksums.txt without the asset is refused"
vars 9.9.8
if play missing.log; then cat "$WORK/missing.log"; fail "a binary without a checksum was accepted"; fi
grep -q 'No valid checksum' "$WORK/missing.log" || { cat "$WORK/missing.log"; fail "unexpected error"; }
[ "$(docker exec "$PREFIX-host" sha256sum /usr/local/bin/croncrow-agent)" = "$BEFORE" ] || fail "the binary was replaced"
echo "refused, binary unchanged"

for log in check0.log run2.log check.log bad.log missing.log; do
	if grep -qF "$ENROLL_TOKEN" "$WORK/$log"; then fail "the enrollment token is in the output of $log"; fi
done

say "all checks passed"

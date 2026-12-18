#!/bin/sh
# Builds the agent's .deb and .rpm packages from the release binaries.
#
#   packaging/build.sh BIN_DIR OUT_DIR VERSION
#
# BIN_DIR holds croncrow-agent-linux-{amd64,arm64,armv7} (make agents, or the
# release workflow); both directories are relative to the repository's root,
# where this runs. ARCHES limits the architectures ("amd64" for a quick test).
# nfpm runs from its official image, pinned by digest; set NFPM to the path of
# an nfpm binary to use that instead.
set -eu

NFPM_IMAGE="goreleaser/nfpm:v2.49.2@sha256:e99e1949b642d2062086ad5d26e83259ff063ee5e05d7dfec2d031af6d3e9c61"

[ $# -eq 3 ] || { echo "usage: $0 BIN_DIR OUT_DIR VERSION" >&2; exit 2; }
bin_dir="${1%/}"
out_dir="${2%/}"
VERSION="${3#v}"
export VERSION
case "$bin_dir $out_dir" in
	/* | *" /"* | *..*) echo "$0: BIN_DIR and OUT_DIR must be relative to the repository's root" >&2; exit 2 ;;
esac
[ -f packaging/nfpm.yaml ] || { echo "$0: run it from the repository's root" >&2; exit 2; }
mkdir -p "$out_dir" packaging/.build
trap 'rm -rf packaging/.build' EXIT INT TERM

nfpm() {
	if [ -n "${NFPM:-}" ]; then
		"$NFPM" "$@"
	else
		docker run --rm --user "$(id -u):$(id -g)" -v "$PWD:/src" -w /src \
			-e VERSION -e ARCH "$NFPM_IMAGE" "$@"
	fi
}

for arch in ${ARCHES:-amd64 arm64 armv7}; do
	case "$arch" in
		amd64 | arm64) ARCH="$arch" ;;
		armv7) ARCH=arm7 ;;
		*) echo "$0: unknown architecture $arch" >&2; exit 2 ;;
	esac
	export ARCH
	binary="$bin_dir/croncrow-agent-linux-$arch"
	[ -f "$binary" ] || { echo "$0: $binary is missing" >&2; exit 1; }
	# nfpm.yaml takes the binary from there.
	cp "$binary" packaging/.build/croncrow-agent
	for packager in deb rpm; do
		nfpm package --config packaging/nfpm.yaml --packager "$packager" --target "$out_dir/"
	done
done

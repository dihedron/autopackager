#!/usr/bin/env bash
# Installs the amd64 Linux packages of a build in containers without network, runs
# autopackager and checks that removal leaves nothing (SPEC-002 AC3).
#
#   packaging/check-packages.sh [DIST]
set -euo pipefail
dist=$(cd "${1:-dist}" && pwd)

check() { # image extension install-command remove-command
	local image=$1 ext=$2 install=$3 remove=$4 pkgs
	pkgs=("$dist"/autopackager_*_linux_amd64."$ext")
	[ ${#pkgs[@]} -eq 1 ] && [ -f "${pkgs[0]}" ] || { echo "expected one $ext in $dist" >&2; exit 1; }
	docker run --rm --network none -v "$dist:/dist:ro" "$image" sh -euc "
		$install /dist/$(basename "${pkgs[0]}")
		autopackager version -v
		$remove autopackager
		for f in /usr/bin/autopackager /usr/share/doc/autopackager/LICENSE /usr/share/doc/autopackager/README.md; do
			if [ -e \$f ]; then echo \"\$f left behind\" >&2; exit 1; fi
		done"
	echo "check-packages: $ext OK"
}

check debian:stable-slim deb "dpkg -i" "dpkg -r"
check almalinux:9 rpm "rpm -i" "rpm -e"
# apk packages are not signed (see .goreleaser.yaml)
check alpine:latest apk "apk add --allow-untrusted --no-network --repositories-file /dev/null" "apk del --no-network --repositories-file /dev/null"

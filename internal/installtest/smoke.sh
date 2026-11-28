#!/bin/sh
# Installation test of one package, run INSIDE a container of the target distribution.
# Usage: smoke.sh <package name> <package file> [<previous package file>|""] -- <command>...
# The directory of the script holds the packages and the public keys.
# Checks: a tampered copy is rejected, the genuine package verifies and installs (over
# the previous one, if given), the command runs, removal leaves no packaged file.
set -eu
name=$1 pkg=$2 previous=$3
shift 4 # name, package, previous, --
dir=$(dirname "$0")
tmp=$(mktemp -d)

die() { echo "SMOKE FAIL: $*" >&2; exit 1; }

case "$pkg" in
*.deb)
	export GNUPGHOME="$tmp/gnupg"; mkdir -m700 "$GNUPGHOME"
	gpg --batch --quiet --import "$dir/$name.gpg.pub"
	verify() { # dpkg does not check _gpgorigin: verify it over the three members
		ar p "$1" _gpgorigin > "$tmp/sig" &&
		members=$(ar t "$1" | grep -v '^_gpg') &&
		ar p "$1" $members | gpg --batch --verify "$tmp/sig" - 2>/dev/null
	}
	install() { dpkg -i "$1"; }
	upgrade() { dpkg -i "$1"; }
	list() { dpkg -L "$name"; }
	remove() { dpkg -r "$name"; }
	;;
*.rpm)
	rpm --import "$dir/$name.gpg.pub"
	verify() { rpm -K "$1" | grep -q 'digests signatures OK\|pgp.*OK'; }
	install() { rpm -i "$1"; }
	upgrade() { rpm -U "$1"; }
	list() { rpm -ql "$name"; }
	remove() { rpm -e "$name"; }
	;;
*.apk)
	cp "$dir/$name.rsa.pub" /etc/apk/keys/
	# a full install into a scratch root: apk checks signature and data hashes while unpacking
	verify() { rm -rf "$tmp/root"; apk add --root "$tmp/root" --keys-dir /etc/apk/keys --repositories-file /dev/null --no-network --initdb --no-scripts --no-progress "$1" >/dev/null 2>&1; }
	install() { apk add --repositories-file /dev/null --no-network --no-progress "$1"; }
	upgrade() { install "$1"; }
	list() { apk info -Lq "$name" | sed -n 's|^[^ ]\{1,\}$|/&|p'; }
	remove() { apk del --repositories-file /dev/null --no-network "$name"; }
	;;
*) die "unknown package type $pkg" ;;
esac

verify "$dir/tampered-$pkg" && die "tampered package was accepted"
verify "$dir/$pkg" || die "genuine package failed verification"
if [ -n "$previous" ]; then
	install "$dir/$previous" || die "previous package does not install"
	upgrade "$dir/$pkg" || die "upgrade failed"
else
	install "$dir/$pkg" || die "installation failed"
fi
echo "<<<command output"
"$@" 2>&1 || die "command failed: $*"
echo
echo "command output>>>"
list > "$tmp/files" || die "cannot list the package files"
# keep files and links only; directories may be shared with other packages
: > "$tmp/packaged"
while IFS= read -r f; do
	if [ -L "$f" ] || [ -f "$f" ]; then printf '%s\n' "$f" >> "$tmp/packaged"; fi
done < "$tmp/files"
[ -s "$tmp/packaged" ] || die "the package lists no file"
remove || die "removal failed"
while IFS= read -r f; do
	if [ -L "$f" ] || [ -e "$f" ]; then die "$f left behind"; fi
done < "$tmp/packaged"
echo "SMOKE OK: $pkg"

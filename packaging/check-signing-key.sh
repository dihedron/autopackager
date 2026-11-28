#!/usr/bin/env bash
# Fails unless packaging/signing-key.asc, or the given file, is the public half of the key
# with the given fingerprint (SPEC-002 R5).
#
#   packaging/check-signing-key.sh FINGERPRINT [PUBLIC_KEY]
set -euo pipefail
want=${1:?fingerprint required}
public=${2:-$(dirname "$0")/signing-key.asc}
published=$(gpg --batch --show-keys --with-colons "$public" | awk -F: '$1 == "fpr" && !seen { print $10; seen = 1 }')
if [ "$published" != "$want" ]; then
	echo "$public ($published) is not the signing key ($want)" >&2
	exit 1
fi

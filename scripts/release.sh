#!/usr/bin/env bash
# Releases autopackager (SPEC-002): tags the head of main as the next vX.Y.Z and pushes
# the tag, which starts .github/workflows/release.yml.
#
#   scripts/release.sh major|minor|patch      (or: make release-major|minor|patch)
#
# RC=n makes the release candidate vX.Y.Z-rc.n; DRY_RUN=1 only prints the version.
set -euo pipefail
die() { echo "release: $*" >&2; exit 1; }

kind=${1:-}
case "$kind" in major | minor | patch) ;; *) die "usage: $0 major|minor|patch" ;; esac
rc=${RC:-}
[[ -z "$rc" || "$rc" =~ ^[1-9][0-9]*$ ]] || die "RC must be a positive number"

[ "$(git rev-parse --abbrev-ref HEAD)" = main ] || die "not on main"
[ -z "$(git status --porcelain)" ] || die "working tree not clean"
git fetch -q --tags origin main
[ "$(git rev-parse HEAD)" = "$(git rev-parse origin/main)" ] || die "main differs from origin/main (push or pull first)"

# the last release proper: candidates do not count
last=$(git tag --list --sort=-v:refname | grep -Em1 '^v[0-9]+\.[0-9]+\.[0-9]+$' || [ $? -eq 1 ])
IFS=. read -r major minor patch <<<"${last:-v0.0.0}"
major=${major#v}
case "$kind" in
major) major=$((major + 1)) minor=0 patch=0 ;;
minor) minor=$((minor + 1)) patch=0 ;;
patch) patch=$((patch + 1)) ;;
esac
next="v$major.$minor.$patch${rc:+-rc.$rc}"
[ -z "$(git tag --list "$next")" ] || die "tag $next exists"
echo "release: ${last:-none} -> $next"
[ -z "${DRY_RUN:-}" ] || exit 0

make lint test
govulncheck ./...
gitleaks git --no-banner --redact .
trufflehog git "file://$PWD" --no-update --results=verified,unknown --fail

git tag -a "$next" -m "Release $next"
git push origin "refs/tags/$next"

# A release is a pushed tag vX.Y.Z, which starts .github/workflows/release.yml;
# scripts/release.sh checks main and computes the version. RC=n tags a release
# candidate, DRY_RUN=1 only prints the version.

.PHONY: release-major release-minor release-patch
release-major release-minor release-patch: release-%: ## tag and push the next major|minor|patch version
	@RC="$(RC)" DRY_RUN="$(DRY_RUN)" scripts/release.sh $*

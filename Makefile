LDFLAGS = -X github.com/dihedron/autopackager/pkg/metadata.Version=$(shell git describe --tags --always --dirty 2>/dev/null || echo dev) \
	-X github.com/dihedron/autopackager/pkg/metadata.Commit=$(shell git rev-parse --short HEAD 2>/dev/null || echo unknown) \
	-X github.com/dihedron/autopackager/pkg/metadata.Date=$(shell date -u +%Y-%m-%dT%H:%M:%SZ)

.PHONY: all build test lint docs snapshot release clean
all: build

build: ## build bin/autopackager
	go build -ldflags "$(LDFLAGS)" -o bin/autopackager ./cmd/autopackager

test: ## run the tests with the race detector
	go test -race ./...

lint: ## check formatting and run go vet
	@test -z "$$(gofmt -l .)" || { gofmt -l .; exit 1; }
	go vet ./...

docs: ## build the PDF guide into build/docs/ (needs docker or podman)
	@docs/build.sh

# packages are signed when GPG_KEY_FILE (armored private key, passphrase in
# NFPM_PASSPHRASE) is set, the checksums when GPG_FINGERPRINT is too
snapshot: docs ## build every release artifact into dist/, publishing nothing
	goreleaser release --snapshot --clean $(if $(GPG_FINGERPRINT),,--skip=sign)

release: lint docs ## publish the release of the current tag (used by the release workflow)
	@test -n "$(GPG_FINGERPRINT)" && test -r "$(GPG_KEY_FILE)" || { echo "a release must be signed: set GPG_FINGERPRINT and GPG_KEY_FILE" >&2; exit 1; }
	goreleaser release --clean

include release.mk help.mk

clean: ## remove the binary and the distribution directory
	rm -rf bin dist

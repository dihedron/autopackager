LDFLAGS = -X github.com/dihedron/autopackager/pkg/metadata.Version=$(shell git describe --tags --always --dirty 2>/dev/null || echo dev) \
	-X github.com/dihedron/autopackager/pkg/metadata.Commit=$(shell git rev-parse --short HEAD 2>/dev/null || echo unknown) \
	-X github.com/dihedron/autopackager/pkg/metadata.Date=$(shell date -u +%Y-%m-%dT%H:%M:%SZ)

.PHONY: all build test lint clean
all: build

build:
	go build -ldflags "$(LDFLAGS)" -o bin/autopackager ./cmd/autopackager

test:
	go test -race ./...

lint:
	@test -z "$$(gofmt -l .)" || { gofmt -l .; exit 1; }
	go vet ./...

clean:
	rm -rf bin dist

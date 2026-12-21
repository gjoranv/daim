.PHONY: build install test vet fmt clean

BIN := daim

# Build metadata stamped into the binary so `daim version` can answer which build
# is installed. VERSION prefers an exact tag and falls back to a described commit.
# A build made without these (a plain `go build`) still reports its commit, from
# the toolchain's own VCS stamp; see cmd/daim/version.go.
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT ?= $(shell git rev-parse HEAD 2>/dev/null)
BUILD_DATE ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)

LDFLAGS := -X main.version=$(VERSION) -X main.commit=$(COMMIT) -X main.buildDate=$(BUILD_DATE)

build:
	go build -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/daim

install:
	go install -ldflags "$(LDFLAGS)" ./cmd/daim

test:
	go test ./...

vet:
	go vet ./...

fmt:
	gofmt -l -w .

clean:
	rm -f $(BIN)

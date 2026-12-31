BINARY := xteink
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT  ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
DATE    ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS := -s -w \
	-X github.com/ewijaya/xteink-cli/internal/version.Version=$(VERSION) \
	-X github.com/ewijaya/xteink-cli/internal/version.Commit=$(COMMIT) \
	-X github.com/ewijaya/xteink-cli/internal/version.Date=$(DATE)

.PHONY: build install test vet tidy clean

build:
	go build -ldflags "$(LDFLAGS)" -o bin/$(BINARY) ./cmd/xteink

install:
	go install -ldflags "$(LDFLAGS)" ./cmd/xteink

test:
	go test -race -v ./...

vet:
	go vet ./...

tidy:
	go mod tidy

clean:
	rm -rf bin dist

GO      ?= go
BIN     := feedmesh
PREFIX  ?= $(HOME)/.local
# CGO off keeps the binary static (pure-Go resolver), so it runs on any distro.
CGO_ENABLED ?= 0
VERSION := $(shell git describe --tags --always 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)
# staticcheck is pinned and installed on demand: it never enters go.mod, so the
# module graph stays empty.
STATICCHECK_VERSION := 2026.2.2

.PHONY: all build test vet fmt lang staticcheck check install clean run

all: check build

build:
	CGO_ENABLED=$(CGO_ENABLED) $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/feedmesh

test:
	$(GO) test ./...

vet:
	$(GO) vet ./...

fmt:
	gofmt -l -w .

lang:
	go run ./tools/langcheck

staticcheck:
	$(GO) run honnef.co/go/tools/cmd/staticcheck@$(STATICCHECK_VERSION) ./...

check: vet test lang staticcheck
	@test -z "$$(gofmt -l .)" || { echo "gofmt needed:"; gofmt -l .; exit 1; }

install: build
	mkdir -p $(PREFIX)/bin
	install -m 0755 $(BIN) $(PREFIX)/bin/$(BIN)

run: build
	./$(BIN) serve --listen 127.0.0.1:3000

clean:
	rm -f $(BIN)

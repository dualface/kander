GO ?= go
PKG := ./cmd/kander
GOFLAGS ?=
LDFLAGS ?=
VERSION ?= $(shell if git describe --tags --match 'v*' >/dev/null 2>&1; then git describe --tags --match 'v*' --always; else echo dev; fi)
VERSION_PACKAGE := github.com/dualface/kander/v2/internal/version
VERSION_LDFLAGS := -X $(VERSION_PACKAGE).Version=$(VERSION)

ifeq ($(OS),Windows_NT)
BIN ?= kander.exe
else
BIN ?= kander
endif

.PHONY: all build test vet fmt fmt-check clean install help

all: build

## build: build the kander binary into the repository root
build:
	$(GO) build $(GOFLAGS) -ldflags '$(VERSION_LDFLAGS) $(LDFLAGS)' -o $(BIN) $(PKG)

## test: run the whole test suite
test:
	$(GO) test ./...

## vet: run static analysis
vet:
	$(GO) vet ./...

## fmt: format all Go sources
fmt:
	$(GO) fmt ./...

## fmt-check: only report unformatted files, never rewrite them
fmt-check:
	@out=$$(gofmt -l .); \
	if [ -n "$$out" ]; then echo "$$out"; exit 1; fi

## clean: remove build artifacts
clean:
	rm -f kander kander.exe

## install: build, then run the interactive installer
install: build
	./$(BIN) install

## help: list the available targets
help:
	@grep -E '^## ' $(MAKEFILE_LIST) | sed 's/^## //'

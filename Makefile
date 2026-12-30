SHELL := /bin/sh

VERSION ?= 0.1.0
GO      ?= go
DIST    := dist
LDFLAGS := -s -w -X github.com/subsll/firstload/internal/app.Version=$(VERSION)

.PHONY: all build local test race vet fmt linux checksums clean

all: build

## build: native binary for the current platform
build:
	@mkdir -p $(DIST)
	CGO_ENABLED=0 $(GO) build -trimpath -buildvcs=false -ldflags "$(LDFLAGS)" \
		-o $(DIST)/firstload ./cmd/firstload

## linux: static Linux binaries for amd64 and arm64
linux:
	@mkdir -p $(DIST)
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO) build -trimpath -buildvcs=false -ldflags "$(LDFLAGS)" -o $(DIST)/firstload_$(VERSION)_linux_amd64 ./cmd/firstload
	CGO_ENABLED=0 GOOS=linux GOARCH=arm64 $(GO) build -trimpath -buildvcs=false -ldflags "$(LDFLAGS)" -o $(DIST)/firstload_$(VERSION)_linux_arm64 ./cmd/firstload

test:
	$(GO) test ./...

race:
	$(GO) test -race ./...

vet:
	$(GO) vet ./...

fmt:
	fmt -w .

checksums:
	@cd $(DIST) && shasum -a 256 firstload_* > SHA256SUMS && cat SHA256SUMS

clean:
	rm -rf $(DIST)

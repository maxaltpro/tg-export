# tg-export build targets. Binaries are static (CGO disabled) and have no
# runtime dependencies.

BINARY  := tg-export
PKG     := maxalt.pro/tg-export
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X $(PKG)/internal/cli.Version=$(VERSION)
GO      ?= go
GOBUILD := CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)"

PLATFORMS := linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64 windows/arm64

.PHONY: all build install test vet fmt release clean

all: vet test build

build:
	$(GOBUILD) -o bin/$(BINARY) ./cmd/tg-export

install: build
	install -Dm755 bin/$(BINARY) $(HOME)/.local/bin/$(BINARY)

test:
	$(GO) test ./...

vet:
	$(GO) vet ./...

fmt:
	gofmt -w cmd internal

release:
	@mkdir -p dist
	@for p in $(PLATFORMS); do \
		os=$${p%/*}; arch=$${p#*/}; ext=; \
		[ $$os = windows ] && ext=.exe; \
		echo "building $$os/$$arch"; \
		GOOS=$$os GOARCH=$$arch $(GOBUILD) -o dist/$(BINARY)-$(VERSION)-$$os-$$arch$$ext ./cmd/tg-export || exit 1; \
	done
	@cd dist && sha256sum $(BINARY)-$(VERSION)-* > SHA256SUMS

clean:
	rm -rf bin dist

GOLANGCI_VERSION ?= v2.13.2

.PHONY: help mod-verify vet lint staticcheck build test test-race all

# Private go-fzfx period: ignore local go.work and use committed vendor/.
GO_VENDOR := GOWORK=off go
GO_VENDOR_FLAGS := -mod=vendor

help:
	@echo "Targets:"
	@echo "  mod-verify   check vendored go-fzfx (private-module period)"
	@echo "  vet          go vet -mod=vendor ./..."
	@echo "  lint         golangci-lint via go run ($(GOLANGCI_VERSION))"
	@echo "  staticcheck  staticcheck ./..."
	@echo "  build        go build -mod=vendor -v ./..."
	@echo "  test         go test -mod=vendor ./..."
	@echo "  test-race    go test -mod=vendor -race ./..."
	@echo "  all          mod-verify, lint, build, test-race"

mod-verify:
	test -d vendor/github.com/kaliv0/go-fzfx

vet:
	$(GO_VENDOR) vet $(GO_VENDOR_FLAGS) ./...

lint:
	# Tool install uses the module network. Analysis uses modules-download-mode: vendor.
	GOWORK=off go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_VERSION) run ./...

staticcheck:
	GOWORK=off go run honnef.co/go/tools/cmd/staticcheck@latest ./...

build:
	$(GO_VENDOR) build $(GO_VENDOR_FLAGS) -v ./...

test:
	$(GO_VENDOR) test $(GO_VENDOR_FLAGS) ./...

test-race:
	$(GO_VENDOR) test $(GO_VENDOR_FLAGS) -race ./...

all: mod-verify lint build test-race

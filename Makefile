GOLANGCI_VERSION ?= v2.15.0

.PHONY: help mod-verify vet lint staticcheck build test test-race all

help:
	@echo "Targets:"
	@echo "  tidy         go mod tidy"
	@echo "  vet          go vet ./..."
	@echo "  lint         golangci-lint via go run ($(GOLANGCI_VERSION))"
	@echo "  staticcheck  staticcheck ./..."
	@echo "  build        go build -v ./..."
	@echo "  test         go test -cover ./... (coverage per package)"
	@echo "  test-race    go test -race -cover ./... (race detector + coverage)"
	@echo "  all          mod-verify, lint, build, test-race"

tidy:
	go mod tidy

vet:
	go vet ./...

lint:
	go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_VERSION) run ./...

staticcheck:
	go run honnef.co/go/tools/cmd/staticcheck@latest ./...

build:
	go build -v ./...

test:
	go test -cover ./...

test-race:
	go test -race -cover ./...

all: tidy lint build test-race

GOLANGCI_LINT ?= $(shell command -v golangci-lint || echo 'go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.11.3')

.PHONY: run dev check test lint fmt
run:
	go run ./cmd/v2archive

dev:
	DEV_MODE=true go run ./cmd/v2archive

check: test lint
	go vet ./...
	go mod tidy -diff

test:
	go test -race ./...

lint:
	$(GOLANGCI_LINT) run ./...

fmt:
	$(GOLANGCI_LINT) fmt ./...

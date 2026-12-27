BINARY_NAME := tovi
BINARY = bin/$(BINARY_NAME)$(shell go env GOEXE)
PLATFORMS := darwin/amd64 darwin/arm64 linux/amd64 linux/arm64 windows/amd64 windows/arm64

.PHONY: build help run dist clean deps fmt lint test check show-platform

build:
	go build -o $(BINARY) .

help:
	@echo "Build and run"
	@echo "  make build          Build Tovi in bin/"
	@echo "  make run            Build and run Tovi (ARGS=--version)"
	@echo "  make dist           Build binaries in bin/dist/ (PLATFORMS=linux/arm64)"
	@echo "  make show-platform  Show host and target platforms"
	@echo "  make clean          Remove build outputs"
	@echo
	@echo "Development"
	@echo "  make deps           Download Go modules"
	@echo "  make fmt            Format Go files"
	@echo "  make lint           Check formatting and run go vet"
	@echo "  make test           Run all tests"
	@echo "  make check          Lint, test, and build"

run: build
	./$(BINARY) $(ARGS)

dist:
	@set -e; for platform in $(PLATFORMS); do \
		export GOOS=$${platform%/*} GOARCH=$${platform#*/} CGO_ENABLED=0; \
		echo "Building $$platform"; \
		go build -trimpath -ldflags="-s -w" -o bin/dist/$(BINARY_NAME)-$$GOOS-$$GOARCH$$(go env GOEXE) .; \
	done

show-platform:
	@echo "Host:   $$(go env GOHOSTOS)/$$(go env GOHOSTARCH)"
	@echo "Build:  $$(go env GOOS)/$$(go env GOARCH)"
	@echo "Dist:   $(PLATFORMS)"

clean:
	rm -f bin/$(BINARY_NAME) bin/$(BINARY_NAME).exe bin/dist/$(BINARY_NAME)-*

deps:
	go mod download

fmt:
	go fmt ./...

lint:
	@files=$$(gofmt -l .) || exit 1; \
	if [ -n "$$files" ]; then printf 'Run make fmt to format:\n%s\n' "$$files"; exit 1; fi
	go vet ./...

test:
	go test ./...

check: lint test build

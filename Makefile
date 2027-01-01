BINARY := mayamcp
STATICCHECK_VERSION := v0.8.2
VERSION ?= dev
MODULE ?= newmodule
NAME := $(notdir $(MODULE))
CURRENT_MODULE := $(shell sed -n 's/^module //p' go.mod)
RENAME_DOCS := $(shell find . -type f \( -name '*.go' -o -name '*.md' \) -not -path './.git/*' -not -path './TaskDev/*')

.PHONY: build release test check cover cover-gate consumer-test appliance-test clean rename help

help: ## Show available targets
	@awk 'BEGIN {FS = ":.*## "; printf "Targets:\n"} /^[a-zA-Z0-9_-]+:.*## / {printf "  %-18s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

build: ## Build mayamcp binary
	go build -ldflags "-X main.defaultVersion=$(VERSION)" -o $(BINARY) ./cmd/mayamcp

release: ## Cross-compile release binaries into dist/
	@mkdir -p dist
	@for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64 windows/amd64; do \
		goos=$${target%/*}; goarch=$${target#*/}; \
		ext=""; [ "$$goos" = "windows" ] && ext=".exe"; \
		CGO_ENABLED=0 GOOS=$$goos GOARCH=$$goarch \
			go build -ldflags "-X main.defaultVersion=$(VERSION)" \
			-o dist/$(BINARY)-$$goos-$$goarch$$ext ./cmd/mayamcp; \
	done
	@ls -lh dist

test: ## Run all tests
	go test -count=1 ./...

cover: ## Run tests with coverage summary
	go test -count=1 -coverprofile=coverage.out ./...
	go tool cover -func=coverage.out | tail -1

COVERAGE_MIN ?= 86

cover-gate: ## Fail if total coverage < COVERAGE_MIN (%)
	go test -count=1 -coverprofile=coverage.out ./...
	@total=$$(go tool cover -func=coverage.out | awk '/^total:/ {gsub(/%/,"",$$3); print $$3}'); \
	echo "total coverage: $${total}% (minimum $(COVERAGE_MIN)%)"; \
	awk -v t=$$total -v m=$(COVERAGE_MIN) 'BEGIN { exit (t >= m ? 0 : 1) }' \
		|| (echo "coverage below $(COVERAGE_MIN)%" && exit 1)

check: ## Format, vet, staticcheck, race tests
	@out="$$(gofmt -l .)"; if [ -n "$$out" ]; then echo "not gofmt-clean:"; echo "$$out"; exit 1; fi
	go vet ./...
	@if command -v staticcheck >/dev/null 2>&1; then \
		staticcheck ./...; \
	else \
		go run honnef.co/go/tools/cmd/staticcheck@$(STATICCHECK_VERSION) ./...; \
	fi
	go test -count=1 -race ./...

# Build and test a separate Go module that imports only mayamcp/api.
consumer-test: ## Test external consumer module (api only)
	cd consumer && GOWORK=off go test -count=1 ./...

# Test the opt-in appliance module (its own go.mod).
appliance-test: ## Test appliance module
	cd appliance && GOWORK=off go test -count=1 -race ./...

clean: ## Remove build artifacts
	rm -f $(BINARY) coverage.out

# Instantiate the template under a new Go module path. The binary name and
# cmd/ directory follow the module basename. Review the diff afterwards.
rename: ## Rename module/binary (MODULE=github.com/acme/x)
	@test -n "$(MODULE)" || (echo "MODULE is required" && exit 1)
	@test "$(MODULE)" != "$(CURRENT_MODULE)" || (echo "module path unchanged: $(MODULE)" && exit 1)
	go mod edit -module "$(MODULE)"
	@for f in $(RENAME_DOCS); do \
		sed -i 's|$(CURRENT_MODULE)/api|$(MODULE)/api|g; s|$(CURRENT_MODULE)/internal|$(MODULE)/internal|g; s|mayamcp/api|$(MODULE)/api|g; s|mayamcp/internal|$(MODULE)/internal|g; s|"mayamcp"|"$(NAME)"|g; s|\./cmd/mayamcp|./cmd/$(NAME)|g; s|\./mayamcp|./$(NAME)|g' "$$f"; \
	done
	@sed -i 's|^BINARY := [A-Za-z0-9_-]*|BINARY := $(NAME)|; s|-o $$(BINARY) ./cmd/[A-Za-z0-9_-]*|-o $$(BINARY) ./cmd/$(NAME)|' Makefile
	@sed -i 's|./cmd/mayamcp|./cmd/$(NAME)|g' .github/workflows/ci.yml
	@cd consumer && go mod edit \
		-droprequire=$(CURRENT_MODULE) -dropreplace=$(CURRENT_MODULE) \
		-require=$(MODULE)@v0.0.0 -replace=$(MODULE)=../
	@sed -i 's|^/mayamcp|/$(NAME)|' .gitignore
	@if [ -d cmd/mayamcp ] && [ "$(NAME)" != "mayamcp" ]; then mv cmd/mayamcp cmd/$(NAME); fi
	@echo "renamed to $(MODULE) (binary $(NAME)); run make check and review the diff"

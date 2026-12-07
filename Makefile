BINARY := bin/x-rest-api
# Exclude helper-projects/ (reference-only projects, some with loose .go files)
# and docs/ (its node_modules ships third-party Go packages, which go list does
# not skip) so they never leak into the module's build, vet, or test runs.
PKG := $(shell go list ./... | grep -v -e /helper-projects/ -e /docs/)

.PHONY: build run test vet fmt tidy clean docs-spec

build: ## Compile the server binary into bin/
	go build -o $(BINARY) ./cmd/x-rest-api

run: ## Run the server (PORT and DB_PATH come from the shell; .env is not loaded)
	go run ./cmd/x-rest-api

test: ## Run tests with the cache disabled
	go test -count=1 $(PKG)

docs-spec: ## Regenerate docs/public/openapi*.json from the route tables
	go test -count=1 -run '^TestDocsSpecUpToDate$$' ./internal/server/ -update

vet: ## Run go vet
	go vet $(PKG)

fmt: ## Format the code
	gofmt -w cmd internal

tidy: ## Sync go.mod / go.sum
	go mod tidy

clean: ## Remove build output
	rm -rf bin

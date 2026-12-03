# Sprintless follows its own contract: these are the only targets a pipeline calls.
GO := mise exec -- go

.PHONY: setup up test-unit package

setup: ## Install the pinned toolchain and dependencies
	mise install
	$(GO) mod download

up: ## Run the server with demo data on http://127.0.0.1:7700
	$(GO) run ./cmd/sprintless server

test-unit: ## Run the unit tests
	$(GO) test ./...

package: ## Build a single binary into dist/
	$(GO) build -o dist/sprintless ./cmd/sprintless

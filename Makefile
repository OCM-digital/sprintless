# Sprintless follows its own contract: these are the only targets a pipeline calls.
GO := mise exec -- go

.PHONY: setup up test-unit package down demo

setup: ## Install the pinned toolchain and dependencies
	mise install
	$(GO) mod download

up: ## Run the server on http://127.0.0.1:7700, on a Gitea in a container in place of GitHub
	docker compose -f dev/compose.yml up --detach --wait --quiet-pull
	dev/seed.sh
	$(GO) run ./cmd/sprintless server -org acme -env dev/.env -data dev/sprintless-acme.json

test-unit: ## Run the unit tests
	$(GO) test ./...

package: ## Build a single binary into dist/
	$(GO) build -o dist/sprintless ./cmd/sprintless

# For working on Sprintless itself; no pipeline calls these.
down: ## Stop the server and the Gitea that `make up` started. Add WIPE=1 to throw away what is in the Gitea
	@# Only a server started from this folder, by `make up` or `make demo`; one installed elsewhere is left alone.
	@stopped=; for pid in $$(pgrep -f 'sprintless[ ]server'); do \
		if [ "$$(readlink /proc/$$pid/cwd)" = "$(CURDIR)" ] && kill $$pid 2>/dev/null; then stopped=yes; fi; \
	done; \
	if [ -n "$$stopped" ]; then echo "Stopped the Sprintless server"; else echo "No Sprintless server was running from here"; fi
	docker compose -f dev/compose.yml down $(if $(WIPE),--volumes)

demo: ## Run the server with made-up projects and no Gitea, on http://127.0.0.1:7700
	$(GO) run ./cmd/sprintless server

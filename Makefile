# Sprintless follows its own contract: these are the only targets a pipeline calls.
GO := mise exec -- go

.PHONY: setup up test-unit package down demo

setup: ## Install the pinned toolchain and dependencies
	mise install
	$(GO) mod download

up: ## Run the server on http://127.0.0.1:7700, on a Gitea in a container in place of GitHub. It restarts and the page reloads when the code changes
	docker compose -f dev/compose.yml up --detach --wait --quiet-pull
	dev/seed.sh
	dev/watch.sh "$(GO)" -org acme -env dev/.env -data dev/sprintless-acme.json

test-unit: ## Run the unit tests
	$(GO) test ./...

# The kinds of machine developers get the sprintless tool for.
PLATFORMS := linux-amd64 linux-arm64 darwin-amd64 darwin-arm64

package: ## Build a single binary into dist/, carrying the sprintless tool for Linux and macOS
	@# The tool for each kind of machine, packed into the server, which hands them out.
	rm -rf internal/tools/builds && mkdir -p internal/tools/builds
	@for p in $(PLATFORMS); do \
		echo "sprintless for $$p"; \
		CGO_ENABLED=0 GOOS=$${p%-*} GOARCH=$${p#*-} $(GO) build -trimpath -tags slim -o internal/tools/builds/sprintless-$$p ./cmd/sprintless || exit 1; \
		gzip -9 -f internal/tools/builds/sprintless-$$p || exit 1; \
	done
	$(GO) build -tags tools -o dist/sprintless ./cmd/sprintless

# For working on Sprintless itself; no pipeline calls these.
down: ## Stop the server and the Gitea that `make up` started, and the previews and development environments that server ran. Add WIPE=1 to throw away what is in the Gitea
	@# Only a server started from this folder, by `make up` or `make demo`; one installed elsewhere is left alone.
	@stopped=; for pid in $$(pgrep -f 'sprintless[ ]server'); do \
		if [ "$$(readlink /proc/$$pid/cwd)" = "$(CURDIR)" ] && kill $$pid 2>/dev/null; then stopped=yes; fi; \
	done; \
	if [ -n "$$stopped" ]; then echo "Stopped the Sprintless server"; else echo "No Sprintless server was running from here"; fi
	@# The containers that server started for acme, the organization `make up` runs it for: previews of
	@# changes and development environments. They are stopped and kept, so the next `make up` has them.
	@boxes=$$(docker ps --quiet --filter label=sprintless.org=acme); \
	if [ -n "$$boxes" ]; then docker stop $$boxes >/dev/null && echo "Stopped $$(echo $$boxes | wc -w) of the server's containers"; fi
	docker compose -f dev/compose.yml down $(if $(WIPE),--volumes)

demo: ## Run the server with made-up projects and no Gitea, on http://127.0.0.1:7700
	$(GO) run ./cmd/sprintless server

# The Sprintless contract: every project answers to the same commands, so a
# developer's machine, the Sprintless server and GitHub all run it the same way.
#
# Every `test-<name>` target is a test suite. Add one and Sprintless finds it.

NPM := mise exec -- npm

# The port the whole project is on while it is developed and tested: the app,
# the admin under /admin and the API under /api. Sprintless sets it to the one
# the project has there; this is the one it has by hand. Not 3000, where
# another program nearly always is already.
PORT ?= 4790
export PORT

.PHONY: setup seed up down test-unit test-api test-e2e package

# Install the tools and packages the project needs.
setup:
	mise install
	$(NPM) ci
	$(NPM) exec -- playwright install chromium

# Fill the database with test data, so there is something to look at. It
# starts the database itself when it is not running, and can be run again:
# it adds only what is missing. Sprintless runs it after `make setup`.
seed:
	mise exec -- node run/seed.js

# Run everything: the database in a container, the API, the worker, the app
# and the admin. It is on PORT and no other port you need to know: when another
# program is on it, this stops and says so. Ctrl-C stops all of it.
up:
	$(NPM) run dev

# Stop the containers of this folder, when a `make up` was killed and left them.
down:
	mise exec -- node run/down.js

# The logic on its own, without a database or a browser.
test-unit:
	$(NPM) run test:unit

# The API and the worker against a real database, in a container of its own.
test-api:
	$(NPM) run test:api

# The whole project in a real browser: the app, the admin, the API and the worker.
test-e2e:
	$(NPM) run test:e2e

# Build what gets deployed: dist/app.tar.gz, started with `npm ci --omit=dev`
# and `node run/up.js`, with DATABASE_URL and PORT set.
package:
	mkdir -p dist
	tar -czf dist/app.tar.gz --exclude='*.test.js' package.json package-lock.json apps packages run services

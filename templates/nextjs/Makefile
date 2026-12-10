# The Sprintless contract: every project answers to the same commands, so a
# developer's machine, the Sprintless server and GitHub all run it the same way.
#
# Every `test-<name>` target is a test suite. Add one and Sprintless finds it.

NPM := mise exec -- npm

# The port the website is on while it is developed and tested. Sprintless
# sets it to the one the project has there; this is the one it has by hand.
# Not 3000, where another program nearly always is already.
PORT ?= 4780
export PORT

.PHONY: setup up test-unit test-types test-e2e test-links package

# Install the tools and packages the project needs.
setup:
	mise install
	$(NPM) ci
	$(NPM) exec -- playwright install chromium

# Run the website with its backend. It is on PORT and no other port: when another
# program is on it, this stops and says so.
up:
	$(NPM) run dev

# The logic on its own, without a browser or a running website.
test-unit:
	$(NPM) run test:unit

# The types fit together.
test-types:
	$(NPM) run test:types

# The website in a real browser, backend included.
test-e2e:
	$(NPM) run test:e2e

# Every link on the website leads to a page that works.
test-links:
	$(NPM) run test:links

# Build what gets deployed: dist/website.tar.gz, started with `node server.js`.
package:
	$(NPM) run build
	cp -r .next/static .next/standalone/.next/static
	cp -r public .next/standalone/public
	mkdir -p dist
	tar -czf dist/website.tar.gz -C .next/standalone .

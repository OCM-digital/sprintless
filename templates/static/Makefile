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

.PHONY: setup up test-html test-e2e test-links package

# Install the tools and packages the project needs.
setup:
	mise install
	$(NPM) ci
	$(NPM) exec -- playwright install chromium

# Serve the website as it is in site/. It is on PORT and no other port: when another
# program is on it, this stops and says so.
up:
	$(NPM) run dev

# Every page is whole and points at files that are there. No browser needed.
test-html:
	$(NPM) run test:html

# The website in a real browser.
test-e2e:
	$(NPM) run test:e2e

# Every link on the website leads to a page that works.
test-links:
	$(NPM) run test:links

# Build what gets deployed: dist/website.tar.gz, the files any web server can serve.
package:
	$(NPM) run build
	tar -czf dist/website.tar.gz -C dist/site .

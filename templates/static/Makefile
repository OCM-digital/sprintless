# The Sprintless contract: every project answers to the same commands, so a
# developer's machine, the Sprintless server and GitHub all run it the same way.
#
# Every `test-<name>` target is a test suite. Add one and Sprintless finds it.

NPM := mise exec -- npm

.PHONY: setup up test-html test-e2e test-links package

# Install the tools and packages the project needs.
setup:
	mise install
	$(NPM) ci
	$(NPM) exec -- playwright install chromium

# Serve the website as it is in site/. PORT picks the port; 3000 if not set.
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

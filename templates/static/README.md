# Static website, no backend

A starting point for a Sprintless project: a website made of plain HTML, CSS
and pictures. There is no backend, no framework and nothing to compile, so
what is in `site/` is what a visitor gets.

## Use it

You need [mise](https://mise.jdx.dev) and `make`.

    mise trust
    make setup
    make up

The website is then on http://localhost:4780. Set `PORT` to use another port; Sprintless sets it
to the port the project has there.
Save a file and reload the page to see the change.

## The commands

Every Sprintless project answers to the same commands, so a developer's
machine, the Sprintless server and GitHub all run it the same way.

| Command           | What it does                                                   |
| ----------------- | -------------------------------------------------------------- |
| `make setup`      | Installs Node, the packages and the browser for the tests      |
| `make up`         | Serves the website as it is in `site/`                         |
| `make test-html`  | Checks that every page is whole and points at files that exist |
| `make test-e2e`   | Tests the website in a real browser                            |
| `make test-links` | Follows every link and fails on a dead or broken page          |
| `make package`    | Builds `dist/website.tar.gz`, the files for any web server     |

Every `test-<name>` target in the Makefile is a test suite. Add one and
Sprintless finds it; where it runs and whether a gate requires it is decided
in Sprintless, not here.

## Where things are

- `site/` holds the website: every `.html` file is a page, and the rest is
  served as it is. The front page only says that the website is new: replace
  it with yours. `404.html` is shown for an address with no page.
- `checks/` holds the test that reads the pages without a browser.
- `e2e/` holds the browser tests.
- `crawl/` holds the test that follows every link on the website.
- `serve.js` serves `site/` on your machine, and `build.js` copies it to
  `dist/site` for deploying.
- `netlify.toml` tells Netlify how to build the website, when it is hosted there.
- `mise.toml` pins the Node version.
- `AGENTS.md` tells AI agents how to work here; `CLAUDE.md` points Claude Code to it.

## Addresses

Pages point at each other and at their files with relative addresses:
`about.html` and `style.css`, not `/about.html` and `/style.css`. The website
then also works when it is served under a path of another one, such as
`example.com/podcast`. `404.html` is the exception, since it is shown at any
address.

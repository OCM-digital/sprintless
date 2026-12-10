# Next.js website with a backend

A starting point for a Sprintless project: a Next.js website whose backend is
its own `/api` routes. There is no database yet.

## Use it

You need [mise](https://mise.jdx.dev) and `make`. Linux only.

    mise trust
    make setup
    make up

The website is then on http://localhost:4780. Set `PORT` to use another port; Sprintless sets it
to the port the project has there.

## The commands

Every Sprintless project answers to the same commands, so a developer's
machine, the Sprintless server and GitHub all run it the same way.

| Command           | What it does                                              |
| ----------------- | --------------------------------------------------------- |
| `make setup`      | Installs Node, the packages and the browser for the tests |
| `make up`         | Runs the website with its backend                         |
| `make test-unit`  | Tests the logic in `lib/` on its own                      |
| `make test-types` | Checks that the types fit together                        |
| `make test-e2e`   | Tests the website in a real browser, backend included     |
| `make test-links` | Follows every link and fails on a dead or broken page     |
| `make package`    | Builds `dist/website.tar.gz`, started with `node server.js` |

Every `test-<name>` target in the Makefile is a test suite. Add one and
Sprintless finds it; where it runs and whether a gate requires it is decided
in Sprintless, not here.

## Where things are

- `app/` holds the pages, and `app/api/` the backend routes. The front page
  only says that the website is new: replace it with yours.
- `public/` holds the pictures, served as they are.
- `lib/` holds the logic, with its unit tests next to it.
- `e2e/` holds the browser tests.
- `crawl/` holds the test that follows every link on the website.
- `netlify.toml` tells Netlify how to build the website, when it is hosted there.
- `mise.toml` pins the Node version.
- `AGENTS.md` tells AI agents how to work here; `CLAUDE.md` points Claude Code to it.

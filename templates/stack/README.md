# App with an API, a worker, an admin and a database

A starting point for a Sprintless project that is more than one website:
several programs that run together, and a database beside them in a
container. It is small on purpose. What it shows is how such a project
answers to the same few commands as any other.

## Use it

You need [mise](https://mise.jdx.dev), `make` and [Docker](https://docs.docker.com/get-docker/).

    mise trust
    make setup
    make up

Everything is then behind one address:

| Address                     | What                                  |
| --------------------------- | ------------------------------------- |
| http://localhost:4790       | The app                               |
| http://localhost:4790/admin | The admin                             |
| http://localhost:4790/api   | The API, which both of them ask       |

Set `PORT` to use another port; Sprintless sets it to the port the project
has there. Save a file and its program starts again by itself. Ctrl-C stops
all of it, the database's container too.

## The commands

Every Sprintless project answers to the same commands, so a developer's
machine, the Sprintless server and GitHub all run it the same way.

| Command          | What it does                                                         |
| ---------------- | -------------------------------------------------------------------- |
| `make setup`     | Installs Node, the packages and the browser for the tests            |
| `make seed`      | Fills the database with test data; safe to run again                 |
| `make up`        | Runs the database, the API, the worker, the app and the admin        |
| `make test-unit` | Tests the logic on its own, with no database and no browser          |
| `make test-api`  | Tests the API and the worker against a real database                 |
| `make test-e2e`  | Tests the whole project in a real browser                            |
| `make package`   | Builds `dist/app.tar.gz`, what gets deployed                         |
| `make down`      | Stops this folder's containers, when a `make up` was killed          |

Every `test-<name>` target in the Makefile is a test suite. Add one and
Sprintless finds it; where it runs and whether a gate requires it is decided
in Sprintless, not here.

## How the parts fit

    browser ──► the door (PORT) ──► /        the app      apps/web
                                ├─► /admin   the admin    apps/admin
                                └─► /api     the API      services/api ──► database
                                                          services/worker ─┘

- **One door.** Each program listens on a port only this machine knows, picked
  when it starts. `run/door.js` listens on `PORT` and passes each request
  on. A browser needs one address, and the app reaches the API at its own
  address, so there is no address of the API to configure anywhere.
- **Containers of the folder's own.** `infra/compose.yaml` names what the
  project needs beside its programs. `run/services.js` starts them as a set
  named after the folder, on ports Docker picks, with the data in `.data/`.
  A second copy of the project on the same machine has its own database and
  takes no port from the first.
- **The database brings itself up to date.** `make up` applies the files in
  `services/api/migrations/` that the database has not had yet, before the
  API starts.
- **One contract.** `packages/contract` holds every shape that goes between
  the API and those who call it.

## Without Docker

Set `DATABASE_URL` to a PostgreSQL database that is already there, and
`make up` and the tests use it and start no container:

    DATABASE_URL=postgres://user:password@host:5432/name make up

That is how the project runs where it is deployed, and how it can run on a
machine that has no Docker. In Sprintless, put `DATABASE_URL` among the
secrets of an environment and it is in `.env` where that environment runs.
`make test-api` makes a database of its own beside the one it is given, so
that user must be allowed to create one.

## Where things are

- `apps/web/site/` and `apps/admin/site/` hold the pages of the app and the
  admin. The front page adds notes and the admin removes them, to show the
  parts working together: replace both with yours.
- `services/api/app.js` holds the API's addresses, and
  `services/api/migrations/` the database's tables.
- `services/worker/work.js` is what the worker does with one job.
- `packages/contract/` holds the shapes; `packages/static/` serves a folder
  of pages.
- `run/` holds what starts and stops it all: `up.js`, `door.js`,
  `services.js`, and `seed.js` with the test data.
- `infra/compose.yaml` names the containers.
- `e2e/` holds the browser tests.
- `mise.toml` pins the Node version.
- `AGENTS.md` tells AI agents how to work here; `CLAUDE.md` points Claude Code to it.

## Before others can reach it

Nobody signs in. Anyone who reaches the admin can remove notes, and anyone
who reaches the API can add them. Add signing in before the project is put
where others can reach it.

## A new program or a new container

- **A program** (a second API, a console) is a folder with a file that
  listens on `PORT`, a line in `run/up.js` that starts it, and a line in
  `route` in `run/door.js` that says which addresses are its own.
- **A container** (object storage, a mail catcher, a sign-in service) is a
  block in `infra/compose.yaml` with no fixed port, and a line in
  `run/services.js` that asks Docker where it is and hands the address to
  the programs.

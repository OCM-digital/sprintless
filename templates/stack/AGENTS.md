# Working in this project

This is a Sprintless project. People and AI agents work in it the same way.

## The commands

Use the Makefile, not the tools behind it. A developer's machine, the
Sprintless server and GitHub all run the same targets.

- `make setup` installs the pinned tools and the packages.
- `make up` runs everything on http://localhost:4790: the app, the admin
  under `/admin` and the API under `/api`, with the database in a container.
- `make seed` fills the database with test data.
- `make test-unit`, `make test-api` and `make test-e2e` run the tests.
- `make package` builds what gets deployed.

## The project

- It is several programs: the API (`services/api`), the worker
  (`services/worker`), the app (`apps/web`) and the admin (`apps/admin`).
  `run/up.js` starts them all, and `run/door.js` puts them behind one
  address. The README says how the parts fit.
- **The contract is the only place a shape is written.** What the API reads
  and answers is in `packages/contract`. When a shape is wrong or missing,
  change it there, and use it on both sides.
- **A change to the database is a new file** in `services/api/migrations/`,
  numbered after the last one. Never edit one that exists: it has already
  been applied somewhere.
- **What takes time is the worker's.** The API writes a job and answers; the
  worker does it. A job is taken with `for update skip locked`, so two
  workers never do the same one.
- **The pages ask the API at a relative address** (`api/notes` from the app,
  `../api/notes` from the admin), never at a host or a port.

## Changes

- Work happens on the branch of a change, never on `main`. A change is
  started in Sprintless (the website, or `sprintless` in a terminal), which
  creates the branch and checks it out.
- Commit often. Every commit is pushed to the change's branch and the checks
  for local development run on it.
- Do not open, merge or close pull requests by hand. The developer opens one
  from Sprintless when the checks have passed, and it is merged when its gate
  is met.

## Tests

- A test suite is a Makefile target called `test-<name>`. To add one, add the
  target; Sprintless finds it once the change is merged.
- `make test-unit` needs nothing running. `make test-api` starts a database
  of its own and makes its own rows. `make test-e2e` starts the whole project,
  or uses the one that is running on `PORT`.
- Which tests a gate requires is decided in Sprintless, not in this
  repository. Do not skip or delete a test to get a change through.

## Keeping this a Sprintless project

Sprintless works with a project through a few things in this repository.
Whatever else changes, make sure these still hold when you are done:

- **The Makefile answers to the same commands.** `setup`, `up`, `package`
  and every `test-<name>` keep their names. Change what a target does, not
  what it is called. A renamed or removed test target is a check that every
  open change fails.
- **Tools come from `mise.toml`.** Every command in the Makefile runs through
  `mise exec --`, and `make setup` installs everything a fresh copy needs. A
  new tool is pinned in `mise.toml` and a new package in `package.json`,
  never installed on the machine by hand: the Sprintless server and GitHub
  start from a fresh copy and run `make setup` only.
- **`make up` starts everything, and stops everything.** One command brings
  up the containers, the database's tables and every program, and stays
  until it is stopped. When it is stopped it takes its containers with it.
  Nothing is started by hand first.
- **Everything is behind `PORT`.** It is 4790 when it is not set, never 3000,
  and when the port is taken `make up` stops instead of moving to another
  one. Sprintless shows the running project through that port alone, so a
  page that asks another port for something works on the developer's machine
  and nowhere else.
- **No other port is fixed.** The programs get free ports from `run/up.js`
  and the containers from Docker (`"127.0.0.1::5432"` in the compose file, never
  `"5432:5432"`). A fixed port is a second copy of the project that cannot
  start.
- **A folder's containers and data are its own.** They are named by
  `setName` in `run/services.js` and keep their data in `.data/`. Never give
  a container, a network or a volume a fixed name: Sprintless tests every
  commit in a fresh copy beside the one being worked in, and the two must
  not meet.
- **`make seed` works by itself and can be run again.** Sprintless runs it
  after `make setup`, on a fresh copy too, so it starts the database it
  needs and adds only what is missing. The tests do not lean on it: each
  makes its own rows.
- **Tests run on a fresh copy.** After `make setup`, every `make test-<name>`
  passes or fails by itself, with no server started by hand, no login and no
  file that is not in the repository. A test that needs the database or the
  running project starts it itself.
- **`DATABASE_URL` replaces the container.** When it is set, nothing is
  started in Docker. Keep that working: it is how the project runs where it
  is deployed.
- **`make package` leaves `dist/app.tar.gz`**, which is what gets deployed.
- **`.env` belongs to Sprintless.** It is written from the secrets of an
  environment and replaced whenever they change. Do not edit or commit it,
  and never put a secret in a file that is committed. Code reads a new
  setting from the environment, and the developer adds its value in
  Sprintless.
- **Leave what Sprintless put here as it is:**
  `.github/workflows/sprintless.yml` (how a test is run on GitHub; its
  inputs and run-name are how Sprintless finds the run).
- **Keep this file and `CLAUDE.md`**, and add to them when the project gets
  rules of its own.

When a request cannot be met without breaking one of these, say so and ask
before going on.

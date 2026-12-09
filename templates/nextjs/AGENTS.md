# Working in this project

This is a Sprintless project. People and AI agents work in it the same way.

## The commands

Use the Makefile, not the tools behind it. A developer's machine, the
Sprintless server and GitHub all run the same targets.

- `make setup` installs the pinned tools and the packages.
- `make up` runs the website with its backend on http://localhost:3000.
- `make test-unit`, `make test-types`, `make test-e2e` and `make test-links`
  run the tests.
- `make package` builds what gets deployed.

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
- Logic goes in `lib/` with its unit test next to it. What a visitor sees is
  tested in `e2e/`. `make test-links` follows every link from the front page,
  so a new page is covered once something links to it.
- Which tests a gate requires is decided in Sprintless, not in this
  repository. Do not skip or delete a test to get a change through.

<!-- BEGIN:nextjs-agent-rules -->

## This is NOT the Next.js you know

This version has breaking changes — APIs, conventions, and file structure may all differ from your training data. Read the relevant guide in `node_modules/next/dist/docs/` (resolved from this file's directory; in monorepos the `next` package may not be visible from the repo root) before writing any code. Heed deprecation notices.

This block is written and re-added by `next dev` — verify at `node_modules/next/dist/server/lib/generate-agent-files.js`. Removing it from a diff only re-creates the uncommitted change; committing it with your work keeps the tree clean.

<!-- END:nextjs-agent-rules -->

<!-- BEGIN:nextjs-agent-upgrade -->

## Next.js upgrade reminders

Upgrade reminders emitted by this project's installed Next.js CLI during `next dev` or `next build` are part of the `experimental.agentUpgrade` workflow. Follow these reminders' instructions while respecting user instructions declining upgrades.

<!-- END:nextjs-agent-upgrade -->

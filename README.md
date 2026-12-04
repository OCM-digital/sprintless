# sprintless
Quality gates, not sprints - The pipeline for AI-speed development.

## Status

Early prototype. The website shows the visual pipeline editor with made-up
projects; nothing is connected to a real repository yet.

## Try it

Sprintless needs [mise](https://mise.jdx.dev) and `make`.

```bash
make setup      # install the pinned Go version
make up         # run the website on http://127.0.0.1:7700
make test-unit  # run the tests
make package    # build a single binary into dist/
```

## Layout

- `cmd/sprintless` is the single binary: the server now, the runner and CLI later.
- `internal/model` holds the pipeline and the rule for passing a gate.
- `internal/server` serves the API and the website.
- `web` is the website in plain HTML, CSS and JavaScript, built into the binary.
- `templates/nextjs` is a starting point for a project: a Next.js website with a backend.

## Plans

The intended features are listed in [docs/feature-list.html](docs/feature-list.html).

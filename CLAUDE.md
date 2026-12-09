# Harbor

A personal save-anything library: one Go binary with a SvelteKit shell embedded,
SQLite, and all AI through Nova with one OpenRouter key. The shape is in
`docs/design.md`, the build sequence in `docs/plans/`, the interface in
`design/mockup/`, and the commands that actually work are in the `Makefile`.

## Working here

- `make check` is the gate: fmt, vet, race, svelte-check, vitest, the watcher and
  packaging rules. The image checks (`make docker-check`) need Docker.
- The frontend and the Worker have their own lockfiles under `web/` and `worker/`.
  Build the frontend with `make web` before anything that embeds it.
- Python is ruled out; the parser is Go.
- User-facing copy says what the person gets, never where the work sits in the
  build plan. No phase numbers, pipeline names (`enrichment`, `lastError`) or
  implementation details (`VACUUM INTO`, `/healthz`) on the canvas: the design
  documents are inputs to the design, not to the strings (#107).
- Commit as `Autumn Brown <autumn@grove.place>`, Conventional Commits, one branch
  and one pull request at a time. Never commit secrets or build output.
- Prefer the project's own `make` targets over ad-hoc commands. Ask before
  touching anything outside the repository.

## Reviews

The review rule is in `AGENTS.md`; the reviewer's own guidance, including what has broken here before,
is `.github/REVIEW.md`. `AGENTS.md`, `CLAUDE.md` and `.github/REVIEW.md` are all read from the base
commit of a pull request, so one cannot rewrite its own review.

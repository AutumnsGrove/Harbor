# CI

The workflow is [`.github/workflows/ci.yml`](../.github/workflows/ci.yml). If `make check` is green locally,
the test jobs are green there; the image and publish jobs are the parts a laptop cannot do.

## 1. On every pull request and push to `main`

| Job | Name in the checks list | Runs |
|---|---|---|
| `check` | Go (fmt, vet, race) | `make fmt-check`, `make vet`, `make test` |
| `fuzz` | Fuzz (30s per target) | `FUZZTIME=30s make fuzz` |
| `web` | Web (svelte-check, vitest) | Frozen install, `make web-check` |
| `e2e` | Web e2e (feed order) | Playwright against `web/build` |
| `worker` | Worker (typecheck, vitest) | Frozen install, typecheck and Vitest in workerd |
| `watcher` | Update watcher (shell) | `make watcher-check`: the watcher and the firewall script, with fakes |
| `rsync` | Rsync copy (shell) | `make rsync-check` |
| `packaging` | Packaging rules | Builds the shell, then `make packaging` |
| `image` | Image (uid, no Node, healthz) | Builds the image and runs `scripts/image-check.sh` |

`packaging` is where the can't-forget rules live: `web/build` holds only `.gitkeep`, the image context is
source only, the runtime image is non-root and labelled, the publish job is gated on `main`, the shell
references no off-host address, and every direct Go dependency has a row in `STACK.md`.

## 2. On a push to `main`

`publish` needs every job above and runs only on a push to `main` or a manual dispatch. It builds
`linux/amd64` and `linux/arm64` and publishes `ghcr.io/autumnsgrove/harbor` tagged `latest` and the short
SHA. The version stamp is `r<commit count>.<short sha>`, passed in as a build argument.

- A pull request can never reach the registry.
- A manual dispatch publishes a spare tag (default `broken-test`) and never moves `latest`. The rollback drill
  moves `latest` on purpose from a machine with `write:packages`; it is written down in
  [`update.md`](update.md).
- The box only ever pulls; it never builds.

## 3. Review

`pi-review` reviews every pull request from [`.github/pi-review.json`](../.github/pi-review.json); its row is
`review / review`. The rules for working with it, including **not pushing while it reads**, are in
[`AGENTS.md`](../AGENTS.md), and the reviewer's own guidance is [`.github/REVIEW.md`](../.github/REVIEW.md).
Both are read from the base commit, so a pull request cannot rewrite its own review.

## 4. Local, nightly and manual

| What | How | Why it is not a PR check |
|---|---|---|
| Wider lint | `make lint` | Not yet clean on the existing code; see section 6 |
| Longer fuzz | `FUZZTIME=10m make fuzz` | Minutes per target |
| Scored enrichment set | `make enrich-score` | Paid and networked; a model's noise must not block an unrelated change |
| Restore drill | `make drill` | Runs a server; the timing a person records is the point |
| Worker deploy | `deploy-worker.yml` | Pushes to Cloudflare; manual by design |

## 5. Public-repo rules

The repo is public, so its logs are public. Synthetic data only in fixtures, tests and CI output; no real saves,
no real keys. Workflows take `permissions: contents: read` and widen it only on the job that needs it
(`publish` takes `packages: write`). No `pull_request_target`, no self-hosted runner.

## 6. Known gaps

- `golangci-lint` is not a CI job yet. `make lint` reports findings in code that predates `.golangci.yml`, so it
  joins `make check` and `ci.yml` once that baseline is burned down, in its own pull request.
- Actions are pinned by major tag, not by commit SHA.
- `gitleaks`, `govulncheck` and CodeQL are not run.

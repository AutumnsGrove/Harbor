# Testing

The reasoning and the full strategy are in [`plans/testing.md`](plans/testing.md), settled 2026-11-03. This file
is the working summary: what to run, what each layer is for, and what counts as tested.

Harbor's inputs are arbitrary HTML, PDFs, URLs and model output from the public internet, and its
non-negotiable property is that a save never fails. Neither is testable by clicking around.

## 1. The three routes

Every boundary gets a happy, a bad and a sad test, written in the same red-green step and named that way:

| Route | Means | Example |
|---|---|---|
| Happy | The input is what the code was built for | A well-formed link saves and is queued |
| Bad | The input is wrong or hostile | A `javascript:` link, an oversized note, an unknown field |
| Sad | The input is fine and the world is not | The fetch times out, the model returns truncated JSON, the disk is full |

`contracts/fixtures/` is the worked example: one file per route for each schema, checked in Go and in the
Worker.

## 2. Layers

| Layer | Tool | Rule |
|---|---|---|
| Unit | `testing`, table-driven | Pure functions, no I/O |
| Store | real `modernc.org/sqlite` in `t.TempDir()` | Real migrations; never mock the database |
| Handler | `net/http/httptest` | The full middleware chain, including the `Host` check and the identity lock |
| Property | `pgregory.net/rapid` | Invariants over generated input, seeded |
| Fuzz | `testing.F` | Untrusted-input boundaries only; seeds committed, crashers kept |
| Golden | `testdata/` plus `-update` | Extraction output, exported Markdown; the diff is the review |
| Web | Vitest, Testing Library | Pure logic and stateful components |
| Browser | Playwright | Geometry jsdom cannot see. Functional, never a screenshot comparison |
| Worker | Vitest in workerd, `fast-check` | Real D1 and R2 in-process |
| Shell | `deploy/watcher/test.sh`, `deploy/firewall/test.sh`, `deploy/test-rsync.sh` | Fake `docker`, `curl`, `ssh` and `rsync`; never the network or the real `.env` |

No sleeping, no wall clock and no network beyond `httptest`: inject the clock and identifiers. Fakes for the
model and the network live in test-only packages so they are never linked into the binary.

## 3. Fuzzing

`make fuzz` runs every `Fuzz*` target for `FUZZTIME` (30 seconds in CI, ten minutes nightly). Go fuzzes one
target per invocation, which is why it is `scripts/fuzz.sh` and not a Makefile loop. A target with no seed
corpus is not a target. Fuzz every parser and every security-boundary validator.

## 4. The model

No test calls OpenRouter. `make enrich-score` runs the labelled set against the real model, costs money, and
gates a phase exit, never a pull request; its key is read from the operator's own file for that one target.
`make drill` runs the restore drill and is also operator-run.

## 5. Running it

| Command | Runs |
|---|---|
| `make check` | The gate: fmt, vet, `go test -race`, web check and tests, Worker, shell suites, packaging |
| `make fuzz` | Every fuzz target |
| `make web-e2e` | The Playwright flows |
| `make docker-check` | The image: uid, no Node, `/healthz`, the container `HEALTHCHECK`. Needs Docker |
| `make lint` | The wider `golangci-lint` set |

## 6. Definition of done for a change

- [ ] A failing test came first, and failed for the right reason.
- [ ] The three routes exist for every new boundary.
- [ ] Every new parser has a fuzz target with seeds.
- [ ] A bug fix has a regression test that fails without the fix.
- [ ] `make check` is green, with `-race`.

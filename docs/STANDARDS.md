# Standards

How code is written here. The product's rules are in [`design.md`](design.md) (§2 "Hard constraints" is the
short list); this file is the house practice around them, so a change can be checked against one page.
`CLAUDE.md` wins if the two ever disagree.

## 1. Workflow

- Test first: a failing test for the right reason, the least code to pass it, then refactor. Every bug starts
  with a test that reproduces it. The full contract is [`plans/testing.md`](plans/testing.md).
- One branch per piece of work, cut from `main`, one pull request. Autumn merges in the GitHub UI.
- Commit as `Autumn Brown <autumn@grove.place>`, in [Conventional Commits](https://www.conventionalcommits.org):
  `type(scope): subject`, lowercase, present tense, imperative, under 50 characters, no full stop. The body says
  why, not what.
- Docs change in the same commit as the code that made them true. A decision goes at the end of the decisions
  log in `design.md` §13; an existing entry is never edited.
- Never commit secrets, `.env` files, keys or build output (`web/build` holds only `.gitkeep`).

## 2. Go

- Pure Go, `CGO_ENABLED=0` for everything that ships. The race detector needs cgo, so `go test -race` is the one
  exception.
- `server/cmd/harbor` is thin; logic lives in `server/internal/`. Nothing outside `cmd/` calls `os.Exit`.
- Standard library first: `net/http` pattern mux, `log/slog`, `database/sql`, `embed`. A new dependency needs a
  row in [`STACK.md`](../STACK.md) in the same commit, and `make packaging` fails without one.
- `gofmt` and `go vet` gate every change (`make check`). `.golangci.yml` is the wider house lint set; run it with
  `make lint`.
- Wrap errors with `%w` and test with `errors.Is` / `errors.As`. Log or return an error, never both.
- Context first, a deadline on every network call, and one owner and a shutdown path for every goroutine.
- Pure functions get table tests and, where they parse untrusted input, a fuzz target.
- No Python anywhere. The parser is Go.

## 3. Data

- SQLite through `modernc.org/sqlite`, WAL, file mode `0600`, migrations append-only.
- One writer; a second concurrent write connection is how "database is locked" starts. Never hold a transaction
  across network I/O.
- Prefer the database enforcing a rule (constraint, trigger) over code remembering it.
- A snapshot is taken before every update by the app's own `backup` subcommand, never by copying a live file.

## 4. Failure paths

A save never fails ([`design.md`](design.md) §2). Anything that can go wrong after the save is recorded and
retried by the queue, and what the person sees says what happened and what they can do, not which stage failed.

## 5. Exposure and secrets

- Listen on loopback; `tailscale serve` is the only way in. No accounts, no Funnel.
- Refuse a request whose `Host` is not allowlisted, and a state-changing request whose `Origin` does not match.
  `/healthz` is exempt from both and returns exactly `{"status":"ok","version":"..."}`, touching nothing.
- Fetching saved pages is the job, so outbound to the public web is a deliberate exception. The SSRF guard at
  dial time and the `DOCKER-USER` firewall rule are the reference; do not loosen either for tidiness.
- Secrets live in `~/Harbor/.env`, mode `0600`, never in config, logs, errors, responses or fixtures. The repo is
  public, so fixtures and CI logs hold synthetic data only.
- Container: non-root, `read_only`, `cap_drop: [ALL]`, `no-new-privileges`, no Docker socket.

## 6. Frontend

- Svelte 5 runes, `adapter-static`, TypeScript strict, pnpm with a committed lockfile and `--frozen-lockfile` in
  CI.
- Plain CSS from the token file in `design/mockup/`. No Tailwind, no component library, no CSS-in-JS.
- No third-party font, icon or script at runtime; the packaging check fails on any off-host address in the shell.
- `design/mockup/` is the interface spec. A visual change is reviewed by a person against it, not by a pixel diff.
- Copy says what the person gets. No phase numbers, pipeline names or implementation details on the canvas
  (#107), no em dashes, no emojis, second person and present tense.
- Accessibility is part of done: 44 px targets, visible focus, reduced motion, and state never by colour alone.

## 7. Definition of done

- [ ] A test demanded the change, and was seen failing first.
- [ ] `make check` is green; `make docker-check` too if the image or its inputs changed.
- [ ] Docs and `STACK.md` updated in the same commit.
- [ ] No secret, build output or real personal data in the diff.
- [ ] The tree is clean: committed, nothing half-finished.

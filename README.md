<div align="center">

<img width="180" height="180" src="web/static/icon-512.png" alt="Harbor's icon: a harbor at dusk seen from across the water — three rows of docks, a boat tied alongside, and a lamp at the end of the nearest dock with its light on the water">

# Harbor

[![ci](https://github.com/AutumnsGrove/Harbor/actions/workflows/ci.yml/badge.svg?branch=main)](https://github.com/AutumnsGrove/Harbor/actions/workflows/ci.yml)
[![Go 1.27](https://img.shields.io/badge/Go-1.27-00ADD8?logo=go&logoColor=white)](https://go.dev)
[![MIT licence](https://img.shields.io/badge/licence-MIT-f2b866)](LICENSE)

</div>

A personal save-anything library for one person, built to replace a Raindrop Pro + mymind subscription
with something owned outright.

Not a Raindrop clone. Raindrop is a *library*; mymind is a *gesture*. This is built around the
gesture — saving has to be as easy as `Cmd+D` or sharing a link to a chat — with an AI-enriched
library that files itself behind it. Your library, in a file you own, that no product can take away.

**The rule that shapes everything:** the save path must never fail. Everything else is enrichment
that can be added, rebuilt or skipped without breaking it.

## How it works

```
iOS Shortcut / Telegram          browser / quick-save page
        │                                │
        │ HTTPS, always works            │ tailnet
        ▼                                ▼
  Cloudflare Worker  ──public, write-only
  POST /save + /upload → D1 queue + R2 intake
        ▲
        │ the potato polls outbound (no tunnel, no open ports)
        ▼
  the potato ── private, read-write
  SQLite + FTS5 + in-process vectors · enrichment through Nova
  the web UI you read and edit in
```

The Worker can't reach the tailnet, so the potato polls the Worker — the potato is the client, never
the server. Public tokens can only *append*; they can never claim, read or delete. Saves survive the
potato being down, and a nightly snapshot goes to R2 and to this MacBook.

## What it does

- **Saves from anywhere:** iPhone Shortcut, a Telegram bot, a quick-save page, the Android share
  target, and the in-app composer. Links and notes, plus PDFs saved as links — their text is read
  and searchable.
- **Files itself:** a model reads each save for its kind, title, tags and summary, and searches over
  it (full text plus local vectors) without you filing anything.
- **Tags and Spaces** for the handful of things you do want to group, with bulk actions.
- **Import** from Raindrop CSV or Netscape HTML, so the switch from the paid service is real.
- **Owned outright:** one SQLite file, a full export, and a nightly backup you can restore from.

Images and document uploads, reader view and highlights, video transcripts, archiving, and a browser
 extension are planned, not built. Each phase and its state is in
[docs/plans/README.md](docs/plans/README.md#progress).

## Stack

Go + embedded SvelteKit in one static binary, SQLite (`modernc`), all AI through **Nova** with one
OpenRouter key, shipped inside a distroless Docker image on `ghcr.io`. The Worker is Hono on
Cloudflare. No Python, no Postgres, no search cluster — the whole thing runs on a small box besides
the rest of the homelab. Every dependency is listed in [STACK.md](STACK.md).

```bash
make check        # fmt, vet, race, svelte-check, vitest, worker, watcher, packaging
make dev          # the shell on http://127.0.0.1:8080
make docker-check # build the image, prove uid 1000, no Node, healthy
```

## Docs

| File | What it is |
|---|---|
| [docs/design.md](docs/design.md) | The concept, data flow, data model and settled decisions |
| [docs/plans/](docs/plans/README.md) | The build plan, phase by phase, and what is done |
| [docs/open-questions.md](docs/open-questions.md) | Every design question, its answer, and why the alternatives lost |
| [design/mockup/](design/mockup/README.md) | The clickable mockup: every screen on desktop and phone |
| [docs/doors.md](docs/doors.md) | Setting up the Telegram bot, Shortcut and tokens |
| [docs/update.md](docs/update.md) | How the box updates itself, and rolls back |

## Not yet

No browser extension, no native app, no collaboration, no sharing. CNCF Harbor, the container
registry, is a known name collision this does not touch. Prior art that came close: Karakeep,
Linkwarden, linkding, Shiori — each heavier, and none of them plugged into Polaris.

## Licence

MIT — see [LICENSE](LICENSE).

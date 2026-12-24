# Stack

Every direct dependency Harbor takes, with its licence, the reason it is here and what it costs. A direct
Go dependency without a row in the runtime table fails `make packaging`
([`scripts/packaging-check.sh`](scripts/packaging-check.sh)). Standard library first: if a sentence here
cannot say why the standard library was not enough, the dependency does not belong.

The server is `net/http` with the pattern mux, logging is `log/slog`, the frontend is embedded with
`embed`, and the database is `database/sql`. Everything below is pure Go, so `CGO_ENABLED=0` holds and the
arm64 image cross-compiles.

## Runtime (Go)

| Module | Licence | Why | Cost |
|---|---|---|---|
| `modernc.org/sqlite` | BSD-3-Clause | The pure-Go SQLite driver. No cgo, no C library in a distroless image. The house choice | About 5 MB of binary |
| `github.com/AutumnsGrove/nova` | MIT | All AI goes through Nova with one OpenRouter key, so Harbor does not write a second provider layer | Pinned to a pseudo-version until a tag carries what Harbor needs |
| `github.com/go-shiori/go-readability` | MIT | Pulls the article out of a fetched page | Pure Go, pulls `go-shiori/dom` |
| `github.com/JohannesKaufmann/html-to-markdown/v2` | MIT | Turns the extracted article into the Markdown Harbor stores and exports | Pulls `JohannesKaufmann/dom` |
| `github.com/PuerkitoBio/goquery` | BSD-3-Clause | Selects inside fetched HTML: OpenGraph, JSON-LD and the readability input | Pulls `cascadia` |
| `github.com/ledongthuc/pdf` | BSD-3-Clause | Reads text out of a saved PDF without shelling out | Pure Go |
| `github.com/yuin/goldmark` | MIT | Renders extracted Markdown (and the owner's notes) to HTML for the reader; already in the graph under html-to-markdown | Pure Go, raw HTML left off by default |
| `github.com/microcosm-cc/bluemonday` | BSD-3-Clause | The allowlist sanitiser over that HTML, so the reader and note preview never carry a script, a handler or an image | Pure Go, pulls `aymerick/douceur` and `gorilla/css` |
| `github.com/santhosh-tekuri/jsonschema/v6` | Apache-2.0 | Validates the Worker contract in Go against the same schemas the Worker validates against | Pure Go |
| `github.com/klauspost/compress` | BSD-3-Clause | `zstd` for the nightly backup and its verification; the standard library has none | Pure Go |
| `github.com/google/uuid` | BSD-3-Clause | Identifiers for items, highlights, spaces, media and import runs | Tiny |
| `golang.org/x/image` | BSD-3-Clause | Scales cover thumbnails and decodes WebP, which the standard library cannot | Pure Go |
| `golang.org/x/net` | BSD-3-Clause | The HTML tokenizer and parser, and IDNA for normalising internationalised hostnames in URL canonicalisation | Pure Go |
| `golang.org/x/text` | BSD-3-Clause | Unicode NFC and case folding for canonicalisation and for the one normalised text highlights anchor in | Pure Go, also pulled by jsonschema |
| `pgregory.net/rapid` | MPL-2.0 | Property tests over generated input; the only dependency added purely for tests ([`docs/plans/testing.md`](docs/plans/testing.md)) | Test-only, never linked into the binary |

## Runtime (frontend)

`web/` has no runtime dependencies: SvelteKit is compiled away by `adapter-static` and the built shell is
embedded. Everything in `web/package.json` is a dev dependency.

| Package | Licence | Why |
|---|---|---|
| `svelte`, `@sveltejs/kit`, `@sveltejs/adapter-static`, `@sveltejs/vite-plugin-svelte`, `vite`, `typescript` | MIT | The app shell, built statically. Svelte 5 runes |
| `vitest`, `jsdom`, `@testing-library/svelte`, `svelte-check` | MIT | Unit and component tests, and type-checking of `.svelte` files |
| `@autumnsgrove/shell` | MIT | The house shell-caching service worker (homelab rule 2.16): policy, worker factory, build digest and conformance test-kit. Pinned to a shared-shell commit and bundled into the worker at build time |
| `@autumnsgrove/readalong` | MIT | The shared read-along client (Glimmer D60): clock math, multi-part audio controller and moving-word overlay boxes, pinned to a Glimmer commit and bundled into the shell at build time |
| `@playwright/test` | Apache-2.0 | The functional browser checks for geometry jsdom cannot see. No screenshot comparison |

## Runtime (Worker)

`worker/` is a second runtime with its own lockfile, deployed to Cloudflare, never to the box.

| Package | Licence | Why |
|---|---|---|
| `hono` | MIT | Routing for the Worker, where there is no `net/http` |
| `@cfworker/json-schema` | MIT | JSON Schema validation that works inside Workers, which forbid `eval` and `new Function` (Ajv's default needs them) |
| `aws4fetch` | MIT | Signs the R2 presigned URLs without the heavyweight AWS SDK |
| `@cloudflare/puppeteer` | Apache-2.0 | Drives the Browser Rendering session for `/render` (one session per page for HTML, screenshot and PDF; S4 2026-12-23). Workers-only and bundled at deploy time — the Worker upload went from 863 KiB to 1,047 KiB (214 KiB gzip). The single-file archive inliner (`src/inline.ts`, 2026-12-24) adds no dependency: +6.3 KiB raw / +3.2 KiB gzip (Worker upload now 1,069 KiB / 220 KiB gzip) |

Dev only: `wrangler`, `@cloudflare/vitest-pool-workers`, `@cloudflare/workers-types`, `fast-check`,
`vitest`, `typescript`, `vite`.

## Build and CI tools (never shipped)

`gofmt`, `go vet`, `golangci-lint` (GPL-3, a binary run on its own, never linked in), `gofumpt` (BSD-3),
`pnpm` (MIT), Playwright's browsers, Docker Buildx.

GPL-3 tooling is acceptable because it runs as a separate process on the operator's machine and in CI. If
that ever changes, the tool goes.

## Container bases

| Image | Pinned by | Why |
|---|---|---|
| `node:22-bookworm` | tag | The frontend build stage, pinned to `$BUILDPLATFORM` so it never runs under emulation |
| `golang:1.27-alpine` | tag | The Go build stage with `CGO_ENABLED=0`, also on `$BUILDPLATFORM` |
| `gcr.io/distroless/static-debian12:nonroot` | tag | The run stage: no shell, no package manager, non-root |

## Deliberately not used

- **A web framework** (Echo, Chi, Gin): the standard library's pattern mux covers routing.
- **A logging library**: `log/slog` is in the standard library.
- **An ORM**: plain `database/sql`.
- **`mattn/go-sqlite3`**: it needs cgo, which breaks the arm64 cross-compile.
- **Tailwind or CSS-in-JS**: plain CSS with the tokens from `design/mockup/`.
- **Python**: ruled out; the parser is Go.

# The runbook

Written for a tired person at 2 a.m. Every command here is one this binary actually has; if one
disappears, this file is wrong and the change that removed it has to fix it.

**The one sentence that matters:** `harbor.db` is the irreplaceable thing. Everything else —
containers, images, the Worker, R2, the frontend — can be rebuilt, re-pulled or replaced. Back it up,
verify the backups, and never run two Harbors against one data directory.

---

## Where things live

| What | Where |
|---|---|
| The library | `~/Harbor/data/harbor.db` (+ `-wal`, `-shm` beside it) |
| Media | `~/Harbor/data/media/<sha256>` |
| Backups | `~/Harbor/data/backups/harbor-<UTC>.db.zst`, thirty of them |
| Pre-restore snapshots | `~/Harbor/data/backups/pre-restore-<UTC>.db` |
| The lock | `~/Harbor/data/.lock`, held by `serve` for its whole life |
| Compose project | `harbor` |
| Port | 8897 → 8080, loopback, behind `tailscale serve` |
| Box env | `~/Harbor/.env`, mode 600 (`sudo grep …` to read; never paste secrets). `HARBOR_R2_HOST` must be set to the R2 account host for archive screenshots and the archived-HTML iframe to load — the CSP widens `img-src`/`frame-src` to exactly that https host. `HARBOR_INGEST_TOKEN` (the token minted for harbor in Inky, never printed) and `HARBOR_INGEST_URL` (`http://127.0.0.1:8902`) are what `harbor export --format notebook --push` uses |

---

## Start here: Settings → Status

Open **Settings → Status** (`/settings/status`) before reading a log. It answers, in one page: last
Worker poll and why it is failing, enrichment queue depth, Needs attention count, mirror-pending
count, last backup and its size (amber when missing or older than 36 h), last link check, disk
used/left against the `HARBOR_DISK_WARN_PCT` guardrail (default 85%), the search vector cache,
version/uptime and next maintenance. `docker compose logs` is for when this page says something is
wrong, not the first stop.

---

## Daily checks

```bash
harbor backup --list      # is last night's backup there, and is it the size you expect?
harbor backup --verify    # do they all still open?
```

The nightly job is `deploy/harbor-backup.timer` → `harbor backup --upload`: it takes the snapshot, prunes the local thirty, and sends
the new one through the Worker to the `harbor-backups` bucket (the potato holds no R2 credential). If
the Worker is unreachable the local backup still happens and the command exits non-zero — the copy
that survives the potato is the one worth being loud about.

`--verify` exits non-zero if any backup does not open. A non-zero exit on a timer run is the alarm,
not noise.

---

## Take a backup right now

```bash
# The image's entrypoint is /app/harbor, so `exec` needs the path and `run` does not.
docker compose exec harbor /app/harbor backup
# or, on the host with the container stopped:
harbor backup --keep 30
```

It prints the new file and how many are kept. If it prints `warning: … did not verify and was kept`,
a backup that was too old to keep could not be verified and was **not deleted**. Look at it before
deleting it by hand: it may be the only one that opens.

---

## Enrich a library that was imported without the model

An import defaults to `--no-enrich` (plans/05): the links, notes, tags and highlights land, and the
model never sees them. Queue that backlog when you are ready to pay for it:

```bash
docker compose exec harbor /app/harbor enrich --dry-run    # how many are waiting
docker compose exec harbor /app/harbor enrich --limit 50    # a slice first
docker compose exec harbor /app/harbor enrich               # all of it
```

Queueing is a row update, not a model call: it returns in a second and the `serve` loop drains at its
own pace, behind anything saved by hand. `docker compose logs -f harbor` shows each failed item; the
Needs attention page shows the ones that gave up. It refuses to run without
`OPENROUTER_API_KEY`, and an item the model has already read is never queued again.

## Give imageless saves a painted cover

A save without an `og:image` wears one of eight abstract cover feels, picked by a small Jev decide
call (`feel.v1.md`) that is separate from classify so a bad answer can never fail a save. New saves
get the pick from the pipeline; rows read before that question existed are filled in by:

```bash
docker compose exec harbor /app/harbor feel --dry-run    # count + estimate; calls nothing, writes nothing
docker compose exec harbor /app/harbor feel --limit 50    # a slice first
docker compose exec harbor /app/harbor feel               # all of it
```

Read the `--dry-run` number and the estimate before spending: it costs one small decide call per
uncovered item and the mean comes from `usage_calls`. Only rows that will draw a feel are selected
(no `og_json` image/cover, no uploaded media, not note/tweet/image). A model error stops the run and
names the item; picks already written are kept, and a pick made on an item page is never overwritten.

**What the model cost, and where the number lives.** Every call writes a `usage_calls` row with its
model and `cost_usd`, and Settings → usage reads that table. The table arrived with #62/#64 on
2026-11-25, so spend from *before* it is not in Harbor at all: the 2026-11-23/24 enrichment of 1,476
saves (~954 calls, about $0.51) is in the OpenRouter dashboard and nowhere else. An empty month in the
sparkline means "nothing since the table existed", not "free".

## Restore from a backup

**Stop the container first.** The restore refuses to run while another Harbor holds `data/.lock`, and
that refusal is the feature.

```bash
docker compose stop harbor

# `run` goes through the entrypoint (/app/harbor), so the subcommand is `restore`,
# not a path to the binary.

# 1. Look first. This changes nothing.
docker compose run --rm harbor restore \
    /data/backups/harbor-20261122T180000Z.db.zst --dry-run

# 2. Then do it.
docker compose run --rm harbor restore \
    /data/backups/harbor-20261122T180000Z.db.zst --yes

docker compose up -d harbor
```

The restore, in order: takes the lock, verifies the backup, **preserves the current database** (a
`pre-restore-<UTC>.db` snapshot when it opens, a moved-aside `pre-restore-<UTC>.corrupt/` directory
when it does not), decompresses into a temp file beside the database, verifies it again, and renames
it into place. Then it prints the replay command to run next.

Everything the Worker queued after the backup was taken is missing from the restored library, and the
save path of phase 12's invariant 9 is how it comes back:

```bash
harbor replay --since <the RFC 3339 time the restore printed>
```

**If it refuses:** read the reason. `the database is in use` means the container is still running.
`restore: … does not verify` means the backup is bad and the library was not touched.

---

## Restore drill (run it before you need it)

Two drills, and they are different things.

### 1. The procedure, repeatable: `make drill`

`scripts/drill.sh` builds a library through the API, backs it up, **moves the whole data directory
away**, restores from the backup, and checks the library came back — then exports what it restored and
checks the export agrees. Everything happens in a temp directory with a dev data dir, so it cannot
touch a real Harbor, and nothing needs the network.

```bash
make drill                 # 300 items
COUNT=2000 make drill      # a bigger library
KEEP=1 make drill          # leave the temp directory behind to look at
```

Measured on this MacBook Air, 2026-11-22:

| Items | Database | Backup (zstd) | Backup | Restore | Export | Notes |
|---|---|---|---|---|---|---|
| 300 | 1.5 MB | 36 KB | 0.06 s | 0.06 s | 0.06 s | whole drill, build included: ~5 s |
| 2000 | 10 MB | — | 0.16 s | 0.12 s | 0.42 s | 2000 markdown files |

### 2. The real library, on a clean box (not yet run)

The phase-12 exit criterion is this one: the actual `harbor.db` from the potato, restored somewhere
that is not the potato. `make drill` proves the procedure and the code; it cannot prove the potato's
backup, because that backup has never been taken.

```bash
# on the Mac, with a copy of the newest backup from the potato
mkdir -p /tmp/drill2/data
cp <newest>.db.zst /tmp/drill2/
HARBOR_DATA_DIR=/tmp/drill2/data HARBOR_DEPLOYMENT=dev HARBOR_DEV_NO_AUTH=1 \
  harbor restore /tmp/drill2/<newest>.db.zst --yes
HARBOR_DATA_DIR=/tmp/drill2/data HARBOR_DEPLOYMENT=dev HARBOR_DEV_NO_AUTH=1 harbor serve
```

Then check in the browser and with `harbor export`: item count, tags, Spaces, one image, one PDF, a
highlight with its note, and a search for a phrase you know is in an article body — the last two only
once phases 6, 8 and 10 have landed.

| Date | Backup | Box | Time to a working library | Notes |
|---|---|---|---|---|
| 2026-11-22 | fixture, 300 & 2000 items | this MacBook Air | 0.06 s / 0.12 s restore | `make drill`, procedure only |
| 2026-11-22 | the potato's `pre-update.db` (real schema, real box) | this MacBook Air | 0.05 s backup, 0.05 s restore | see below |
| 2026-11-23 | **the potato's library with 1,476 real saves in it** (912 KiB `.zst`) | **the potato itself** | 0.1 s backup, 0.1 s restore of a 3.7 MB database | the real one, below |

The second row is the real one, with two things it is honest to record:

- **The backup came from `data/backups/pre-update.db`, not a nightly `.zst`**, because no
  `harbor-<UTC>.db.zst` exists on the potato yet: the nightly timer merged on 2026-11-22 and the box has
  not taken the update that ships it. It is still the potato's real database, taken by the update
  watcher, and it restored on a machine that is not the potato.
- **The potato's library is empty** — 0 items, one Space, because nothing has been saved to Harbor yet.
  To have something to lose, 40 saves were added locally to that copy through the API (one then
  soft-deleted) before the backup. Everything after that was real: 39 live items and 1 in Recently
  deleted came back, `harbor export` agreed with the file, and the whole round trip was 0.1 s.

The first genuinely real drill ran on **2026-11-23**, after the Raindrop import put 1,476 saves on the
box: `harbor backup` (911.7 KiB `.zst`, integrity check 272 ms), the container stopped, `restore
--dry-run`, `restore --yes` (integrity check 245 ms, the current database kept as
`pre-restore-20261123T192435Z.db`), container up. The library came back identical — 1,476 items, 268
highlights, 25 Spaces, 1,482 memberships, 7,412 item tags, 2,051 tags — and `/api/status` agreed
5.7 s after the restart. The restore drill on the same box is the one that matters, because it is the
recovery a bad update would actually need.

What is still outstanding is the *other* half of the milestone: a restore **from R2 on a clean box**.
Both prerequisites that used to be listed here are done, so what is left is the drill itself — nothing
in the tree blocks it.

- **The presign route takes backup keys.** `presignKeyScope` (`worker/src/presign.ts`) accepts
  `backups/<valid name>`, and `bucketFor` signs a backup against the `BACKUPS` bucket rather than the
  intake one — signing it against intake answers 404 and looks like a missing snapshot (issues #60,
  #70). A backup key is proved by its own name, not by a D1 row, because the database cannot be a
  prerequisite for restoring the database.
- **The Worker holds the R2 credential.** `R2_ACCOUNT_ID`, `R2_ACCESS_KEY_ID` and
  `R2_SECRET_ACCESS_KEY` are set as Worker secrets (checked with `npx wrangler secret list` in
  `worker/` on 2026-11-27), so `/presign` no longer answers "not configured".

To take it: `harbor backup --list` for the newest snapshot name, then
`GET <worker>/presign?key=backups/<name>` with the potato token, and `harbor restore` the file it
returns on a box that is not the potato. The bucket stays private and the Worker never becomes a read
surface for the library: the download is a presigned GET, which is the same capability media reads use.

---

## Listen with Glimmer

The reader's Listen button is on only when both variables are in `~/Harbor/.env`:

```
HARBOR_GLIMMER_URL=http://172.31.240.1:8900
HARBOR_GLIMMER_TOKEN=<the value of GLIMMER_TOKEN_HARBOR in ~/Glimmer/.env>
```

Recreate the container after changing them (`cd ~/Harbor && docker compose up -d`). With either line
empty the button is absent and the reader is unchanged. Harbor sends the reader's normalised text to
Glimmer when Listen is pressed (Glimmer returns the existing document for the same text), polls the
narration job, and streams the audio through Harbor's own proxy. Glimmer's address and token never
reach the browser.

Two box facts to check before the first live Listen:

- **Network.** Glimmer listens on loopback only, so the container reaches it through Glimmer's
  `glimmer-bridge.socket` on Harbor's Docker gateway, which is why the URL is
  `http://172.31.240.1:8900` (the unit is in Glimmer's `deploy/bridge`, installed by its
  `deploy/install.sh` when `harbor_egress` exists). The bridge forwards to Glimmer's
  bearer-only loopback listener `127.0.0.1:8901`, which refuses the Tailscale header, so only the
  token opens it. Harbor's egress firewall is unchanged: the gateway address is host-local
  (`docker/security-notes.md`).
- **Cost.** Glimmer tries the voice boxes first and falls through to the paid entry when they are
  asleep. A Listen can therefore spend about $0.05 an audio-hour.

If the dock says the narration service did not answer, check Glimmer first
(`curl -fsS https://lepotato.taild95077.ts.net:8900/healthz` from the host) and the token second:
Glimmer's `doctor` reports `GLIMMER_TOKEN_HARBOR` as present or empty and never prints it. To turn
listening off, blank either line and recreate the container. Nothing else needs undoing.

---

## Update and roll back

The update watcher pulls by digest and drills the rollback; its record is in
[plans/00-foundations.md](plans/00-foundations.md#deploy-record-2026-11-19) (176 s, 2026-11-19).

```bash
cd ~/Harbor
docker compose pull && docker compose up -d      # or let the watcher do it
docker compose logs -f harbor                    # watch for "listening"
curl -sf localhost:8897/healthz                  # the two-field health answer
```

A failed update rolls back to the pinned digest. A failed *migration* does not roll back the database:
restore the `pre-update.db` snapshot the update took, then pull the previous digest.

---

## Disaster recovery

| Lost | Recoverable? | How |
|---|---|---|
| The container | Yes | `docker compose up -d` |
| The image | Yes | it is on `ghcr.io`, digest-pinned in `.env` |
| The Worker | Yes, with a gap | script/secrets rebuild; D1 jobs not yet pulled are the gap — see [Lost Worker](#lost-worker) |
| R2 | Partly | local media and local backups survive; remote-only intake blobs and R2-only archives do not — see [Lost R2](#lost-r2) |
| The potato | Yes, if the backups left it | restore the newest `harbor-<UTC>.db.zst` and the media directory; run `harbor replay --since` — see [Lost potato](#lost-potato) |
| The potato **and** the backups | Only what you exported | `harbor export --out … --include-media` is the copy that needs nothing else |

That last row is why the export exists. Keep one somewhere that is neither the potato nor R2.

### Lost Worker

**What still works:** the potato, the library, in-app saves and enrichment, local media, and
everything already in `harbor.db`. **What stops:** Telegram/Shortcut saves (their `/save` has nowhere
to land), archive renders and PDFs, mirroring new media, backup uploads, and R2 presign; the poll
loop logs `worker rejected the potato token` or a transport error and Settings → Status shows the
poll loop failing with its last error.

**What is recoverable:**

- The Worker script, buckets and secrets are configuration. Rebuild from `worker/README.md`'s
  first-deploy list: `wrangler d1 create harbor`, `wrangler r2 bucket create harbor-intake` and
  `harbor-backups`, `wrangler d1 migrations apply harbor --remote`, the R2/Telegram secrets, then
  `pnpm deploy` (or let a `worker/**` push on `main` deploy it).
- **Worker D1 migrations are manual.** `deploy-worker` ships code only; whenever a
  `worker/migrations/*.sql` merges, run `cd worker && pnpm migrate` on a machine with wrangler auth
  before the new Worker relies on the column.
- If R2 survived, backups, saved archives and mirrored media are still there; a restored Worker
  presigns them again. Check `HARBOR_R2_HOST` in `~/Harbor/.env` is still set, or archive
  screenshots and the viewer iframe are blocked by the CSP.
- Jobs sitting in D1 are pulled after the poll loop reconnects (Settings → Status turns from
  Failing/Stale back to Polling).

**What is not recoverable:** if D1 is gone too, jobs that never reached the potato are gone. Saves
made through Telegram or the Shortcut while the Worker was down have no queue to wait in; in-app
saves are local and unaffected. All tokens — including the potato's own — live hashed in D1; the UI
(Settings → Sources and tokens, `/settings/doors`) cannot mint them because it authenticates with
the rejected potato scope. Recover in this order:

1. Mint the potato token directly per `worker/README.md` (`node scripts/mint-token.mjs potato
   potato`), apply the SQL it prints, put the token in `HARBOR_WORKER_TOKEN` in `~/Harbor/.env`, and
   recreate the container (`docker compose up -d`). The poll loop claims again and the UI works.
2. Rotate the Telegram and Shortcut doors from **Settings → Sources and tokens**. Rotating Telegram
   mints the webhook secret and calls `setWebhook` with it (the Worker needs its
   `TELEGRAM_BOT_TOKEN` secret for that call; if the dialog says Telegram could not be told, set the
   secret and rotate again). Copy the new Shortcut token into the Shortcut. These UI rotations need
   no manual `mint-token.mjs` step and no BotFather change — the door token is Telegram's webhook
   `secret_token`, not the bot token.

### Lost R2

**What still works:** the library and local media on the potato (the UI serves media from the local
copy), backups in `~/Harbor/data/backups/` and the rsync copy on the MacBook Air, and all app
features that do not need presigned R2 URLs.

**What is recoverable:**

- Local media originals are content-addressed under `~/Harbor/data/media/` and survive; the UI
  keeps serving them from there. The R2 mirror does not rebuild itself: existing rows already carry
  a `r2_key` (the dead bucket's key), `mirror_pending` counts only rows with an empty key, so it
  stays 0, and `serve` has no mirror loop to re-upload anyway. Re-mirroring old media needs a
  separate pass (clearing `r2_key` or a future tool), not a wait on the Status count.
- Archives (HTML, screenshot, PDF) live only in R2. The potato's `archives` rows survive, and the
  archive backfill only queues items with neither an `archives` nor an `archive_jobs` row — so it
  skips every item that was archived before the loss. Re-render by selecting items in the library
  and using the bulk **Refresh** action, which is capped at 50 items per call; a Refresh also
  requeues enrichment, so re-rendering the whole library costs model calls as well as browser time.
  Renders need the Worker and its browser binding.
- Backups in `harbor-backups` are gone, but the thirty local snapshots and the Mac's copy remain;
  the next nightly run starts filling a new bucket.
- Recreate the buckets per `worker/README.md` (private `harbor-intake` and `harbor-backups`) and put
  the R2 API token secrets back. New remote saves land in intake again; the old media mirror and
  archives do not refill on their own.

**What is not recoverable:** intake blobs for jobs the potato had not pulled yet (remote saves
still in D1 with only an R2 key), and archive artifacts for old items until they are rendered again.

### Lost potato

The SD card, the board or the whole box. The database is the irreplaceable part; media is the
second thing that must come back, because the DB alone shows broken images and documents.

**What is recoverable:**

- `harbor.db` from the newest `harbor-<UTC>.db.zst` in `harbor-backups` (via the Worker's presigned
  GET) or the Mac's rsync copy, restored with `harbor restore <snapshot> --yes` into a fresh
  `data/` (see [Restore from a backup](#restore-from-a-backup)).
- Media from a backup that copied `data/media/` (`./deploy/harbor-rsync.sh --media`) or from a
  `harbor export --include-media` folder. The export is not an import: its blobs sit flat under
  `media/<sha256>` and the manifest only records the hashes written at export time (nothing verifies
  them on restore), and Harbor has no import-from-export path. To rebuild `data/media/`, copy each
  `media/<sha256>` to `data/media/<path>` using the `path` value in that blob's entry under
  `items[].media[]` in `library.json` (normally `<sha[:2]>/<sha256>`), and check the hash yourself
  (`shasum -a 256`) before trusting a copied blob.
- Remote saves made after the snapshot: with the Worker's D1 intact, run
  `harbor replay --since <snapshot time>` as the restore prints.
- R2 archive artifacts survive as long as the bucket does; restored `archives` rows point at them
  again. Cache/derived files are rebuilt; a cached PDF can be rendered on demand.
- Rebuild the box from the repo: copy `~/Harbor/.env` (including `HARBOR_R2_HOST`), restore `data/`,
  `docker compose up -d`, then read Settings → Status to confirm the poll loop, backup and disk.

**What is not recoverable:** anything saved after the newest backup that the Worker no longer holds
(in-app saves from that window), and media or archives that existed only on the dead potato — no
backup, no rsync copy, no export. Keep the `--media` rsync or an export with media so that list
stays empty.

## The copy on the MacBook Air

`deploy/harbor-rsync.sh` runs on the machine that **receives** the copy and pulls over ssh; the
distroless image has no rsync, so nothing is pushed from inside the container. Run it from cron or a
launchd job:

```bash
./deploy/harbor-rsync.sh                        # ~/Backups/Harbor, backups only
./deploy/harbor-rsync.sh --media --prune        # media too, and mirror deletions
./deploy/harbor-rsync.sh --dry-run
```

- **An unreachable potato exits 0** with a note. A laptop that is asleep is not an error, and a job
  that cries every time it is offline trains people to ignore it.
- **A failed copy exits 1** and says so in `<dest>/.last-rsync.json`. The file answers two questions:
  what happened last night (`outcome`, `detail`, `at`), and when the last *good* copy happened
  (`last_ok_at`, `last_ok_host`, `last_ok_files`, `last_ok_bytes`). A bad night does not overwrite
  the second, so "copied an hour ago, one bad night since" never reads like "not copied in months".
- **`--prune` is opt-in.** By default the destination only ever grows, so a wrong `--from` cannot
  delete the copies you were keeping.

---

## When something looks wrong

| Symptom | Look at |
|---|---|
| A compose/setting change "did not apply" | the watcher syncs `~/Harbor` from git before it recreates (step 2 in [update.md](update.md)); `cat ~/Harbor/update-signal/status.json` says so if the checkout was dirty or could not fast-forward. After a hand edit, `git -C ~/Harbor status` first |
| Saves do not appear | `harbor serve` logs: is the ingest loop polling, and does the Worker answer? |
| Items stay `queued` | the enrichment loop; `OPENROUTER_API_KEY` set? |
| Items go `failed` | the attention strip on Home, and the log line carrying the cause |
| `fetch: … address is not allowed: 0.0.0.0` | a resolver answer of `0.0.0.0`, which is what a filtering DNS says for "blocked". The container pins `dns: [1.1.1.1, 1.0.0.1]` in `docker-compose.yml` and does not use the host's AdGuard/unbound chain, so this should mean the pin was lost — check `docker inspect harbor-harbor-1 --format '{{.HostConfig.Dns}}'` |
| Backups stop appearing | `harbor backup` by hand: the error is printed, not swallowed |
| `data/.lock` exists but nothing runs | harmless: the lock dies with the process, and the file is only a handle |
| Disk full | Settings → Status warns at `HARBOR_DISK_WARN_PCT` (default 85%) with what to do: export a copy, prune old archives, delete media. Saves still work; the warning appears on the page and in the Disk used row |

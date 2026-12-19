# syntax=docker/dockerfile:1.7
#
# Harbor ships as one container: the SvelteKit build is embedded in the Go
# binary, so there is no Node, no reverse proxy and no second process. The
# potato never builds — CI publishes this image and the watcher pins its digest
# (design.md §3).
#
# Build stages are pinned to BUILDPLATFORM so the frontend and the Go compile run
# natively once, not under QEMU per architecture. Only the distroless runtime is
# assembled per target.

# ── frontend ────────────────────────────────────────────────────────────────
FROM --platform=$BUILDPLATFORM node:22-bookworm AS web

WORKDIR /src
RUN corepack enable && corepack prepare pnpm@10.32.1 --activate

COPY web/ ./
RUN pnpm install --frozen-lockfile && pnpm build

# ── server ──────────────────────────────────────────────────────────────────
FROM --platform=$BUILDPLATFORM golang:1.27-alpine AS server

ARG TARGETOS
ARG TARGETARCH
ARG VERSION=dev

WORKDIR /src

COPY go.mod go.sum ./
RUN go mod download

COPY . .
# The context excludes web/build (source only), so the embed directory comes from
# the frontend stage. This is the only place the two halves are assembled.
COPY --from=web /src/build ./web/build

RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} \
	go build -trimpath \
		-ldflags "-s -w -X github.com/AutumnsGrove/Harbor/server/internal/build.version=${VERSION}" \
		-o /out/harbor ./server/cmd/harbor

# ── transcript tools ────────────────────────────────────────────────────────
# Phase 7's caption source (spike S8): yt-dlp with the web_embedded client, and
# quickjs-ng as the JS runtime that solves YouTube's n challenge. Both are
# pinned downloads checked against a sha256, so a yt-dlp fix for YouTube's
# anti-bot changes rides a normal image update. yt-dlp's standalone binary
# bundles Python and is glibc-linked; quickjs is static. The runtime stage is
# distroless/cc for that libc. Neither is built from source here.
# The stage runs on the build platform (no QEMU in the publish job) and only
# downloads TARGETARCH's files, so nothing target-specific ever executes here.
# distroless/cc carries glibc but not zlib, and yt-dlp's standalone binary links
# against libz.so.1; Debian's own zlib1g .deb supplies that one library.
FROM --platform=$BUILDPLATFORM alpine:3.20 AS transcript-tools
ARG TARGETARCH
RUN apk add --no-cache ca-certificates wget binutils xz && mkdir -p /out
RUN set -eu; \
	case "${TARGETARCH}" in \
		amd64) ytdlp=yt-dlp_linux;        ytdlp_sum=57fb976d662123be366065e364f0f4a8924007c2988c7b1ca3b309201333cc7a; \
		       qjs=qjs-linux-x86_64;       qjs_sum=85ded23b9fabe8c1644fc40a8d2bbdd71157affcbd807359c618cc717ee24d7d; \
		       zlib=zlib1g_1.2.13.dfsg-1_amd64.deb; zlib_sum=d7dd1d1411fedf27f5e27650a6eff20ef294077b568f4c8c5e51466dc7c08ce4; \
		       triple=x86_64-linux-gnu ;; \
		arm64) ytdlp=yt-dlp_linux_aarch64; ytdlp_sum=13bfe554bc33a4c476a57f95484ddc3003a67d57381002ce2193005b84cbb81a; \
		       qjs=qjs-linux-aarch64;      qjs_sum=2c005c7171424a598d31c53c8dc4a0ae2e4958eb6fbb37908c885a307c78187c; \
		       zlib=zlib1g_1.2.13.dfsg-1_arm64.deb; zlib_sum=52b8b8a145bbe1956bba82034f77022cbef0c3d0885c9e32d9817a7932fe1913; \
		       triple=aarch64-linux-gnu ;; \
		*) echo "unsupported architecture: ${TARGETARCH}" >&2; exit 1 ;; \
	esac; \
	wget -q -O /out/yt-dlp "https://github.com/yt-dlp/yt-dlp/releases/download/2026.12.12/${ytdlp}"; \
	echo "${ytdlp_sum}  /out/yt-dlp" | sha256sum -c -; \
	wget -q -O /out/qjs "https://github.com/quickjs-ng/quickjs/releases/download/v0.18.0/${qjs}"; \
	echo "${qjs_sum}  /out/qjs" | sha256sum -c -; \
	chmod 755 /out/yt-dlp /out/qjs; \
	wget -q -O /tmp/zlib.deb "https://deb.debian.org/debian/pool/main/z/zlib/${zlib}"; \
	echo "${zlib_sum}  /tmp/zlib.deb" | sha256sum -c -; \
	cd /tmp && ar x zlib.deb data.tar.xz && tar -xJf data.tar.xz; \
	found=$(find /tmp/lib /tmp/usr/lib -name libz.so.1 | head -1); \
	test -n "${found}"; \
	mkdir -p "/out/usr/lib/${triple}"; \
	cp -L "${found}" "/out/usr/lib/${triple}/libz.so.1"

# ── runtime ─────────────────────────────────────────────────────────────────
FROM gcr.io/distroless/cc-debian12:nonroot

LABEL org.opencontainers.image.source="https://github.com/AutumnsGrove/Harbor" \
      org.opencontainers.image.title="Harbor" \
      org.opencontainers.image.description="A library that files itself."

# The data volume is owned by the same uid the host mounts; the compose file
# repeats it with HARBOR_UID/HARBOR_GID so a host mismatch is explicit.
USER 1000:1000

ENV HARBOR_DEPLOYMENT=docker \
    HARBOR_DATA_DIR=/data \
    HARBOR_UPDATE_DIR=/update-signal \
    HARBOR_PORT=8080 \
    TMPDIR=/tmp \
    PATH=/app:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin

COPY --from=transcript-tools /out/usr/lib/ /usr/lib/
COPY --from=server /out/harbor /app/harbor
COPY --from=transcript-tools /out/yt-dlp /app/yt-dlp
COPY --from=transcript-tools /out/qjs /app/qjs

EXPOSE 8080

# Distroless has no shell and no curl; the binary probes itself (design.md §3).
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
	CMD ["/app/harbor", "healthcheck"]

ENTRYPOINT ["/app/harbor"]
CMD ["serve"]

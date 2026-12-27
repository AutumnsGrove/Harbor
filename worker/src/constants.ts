// Caps as constants, so a test can cite them and a reviewer can see them in one
// place. Design.md §5 and §11 are where the numbers come from.

export const MAX_UPLOAD_BYTES = 25 * 1024 * 1024;
// A compressed snapshot of a personal library. Larger than an intake file
// because it is the whole database, and capped because nothing here is unbounded
// (design.md invariant 7).
export const MAX_BACKUP_BYTES = 100 * 1024 * 1024;
export const MAX_SAVE_BODY_BYTES = 96 * 1024;
export const MAX_NOTE_CHARS = 65536;
export const MAX_LINK_CHARS = 2048;

// Phase 11 archives (design.md §11, plans/11). One session per page holds at most
// one array of each kind in memory, so the caps bound Worker memory as much as
// the R2 object.
export const ARCHIVE_HTML_MAX_BYTES = 20 * 1024 * 1024;
export const ARCHIVE_SCREENSHOT_MAX_BYTES = 20 * 1024 * 1024;
export const ARCHIVE_PDF_MAX_BYTES = 20 * 1024 * 1024;
export const SCREENSHOT_WIDTH = 1200;
export const SCREENSHOT_HEIGHT = 630;
export const SCREENSHOT_JPEG_QUALITY = 55;
export const RENDER_NAV_TIMEOUT_MS = 20_000;
export const RENDER_WAIT_AFTER_LOAD_MS = 1500;
export const RENDER_STAGE_TIMEOUT_MS = 30_000;
export const RENDER_CLOSE_TIMEOUT_MS = 5000;

// Single-file archive inlining (plans/11): external stylesheets and images under
// this per-asset cap are fetched by the Worker and embedded; bigger ones are
// skipped and counted. Styling fonts are never inlined, and the finished HTML
// must still fit under ARCHIVE_HTML_MAX_BYTES.
export const ARCHIVE_ASSET_MAX_BYTES = 200 * 1024;
export const ARCHIVE_INLINE_TIMEOUT_MS = 5000;
export const ARCHIVE_INLINE_DEADLINE_MS = 10_000;

// S4 (2026-12-23): the free plan includes 10 browser-minutes a day (600 s).
// Scheduled renders (link checker + backfill) stop at 75% of it; the remaining
// 150 s is headroom so a new save or a user-requested render is never blocked
// by scheduled work.
export const FREE_DAILY_BROWSER_MS = 600_000;
export const SCHEDULED_BROWSER_BUDGET_MS = 450_000;

/** Ten minutes: a potato that dies mid-job must not strand a save. */
export const LEASE_SECONDS = 600;
/** How long a Telegram album is held so its later files land in the same job. */
export const ALBUM_HOLD_SECONDS = 10;
/** After this many claims the job stops being served and becomes visible as failed. */
export const MAX_ATTEMPTS = 4;
/** Orphaned `incoming/` objects are deleted after this long. */
export const ORPHAN_AGE_SECONDS = 7 * 24 * 60 * 60;
/** Presigned GETs are short-lived on purpose (design.md §11). */
export const PRESIGN_TTL_SECONDS = 300;

export const CONTENT_TYPE_ALLOWLIST = [
	/^image\/[a-z0-9][a-z0-9.+-]*$/i,
	/^application\/pdf$/i,
	/^text\/plain$/i,
	/^text\/markdown$/i,
];

export function contentAllowed(type: string): boolean {
	return CONTENT_TYPE_ALLOWLIST.some((re) => re.test(type));
}

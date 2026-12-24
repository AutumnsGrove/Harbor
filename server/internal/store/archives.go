package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
)

// ItemsWithArchiveScreenshot says which of ids have an archive screenshot
// stored, in one query for a page of cards (the cover preference falls back to
// the screenshot when a page has no usable image).
func (s *Store) ItemsWithArchiveScreenshot(ctx context.Context, ids []string) (map[string]bool, error) {
	out := make(map[string]bool, len(ids))
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	rows, err := s.db.QueryContext(ctx,
		`SELECT item_id FROM archives WHERE screenshot_key <> '' AND item_id IN (`+placeholders+`)`, args...)
	if err != nil {
		return nil, fmt.Errorf("listing archive screenshots: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scanning archive screenshot: %w", err)
		}
		out[id] = true
	}
	return out, rows.Err()
}

// ErrItemGone is returned when a render result arrives for an item that was
// purged while the render was in flight. The caller queues the R2 keys for
// cleanup; the job row is already gone with the item.
var ErrItemGone = errors.New("store: item no longer exists")

// ErrStaleArchive is returned when a render result belongs to a superseded job
// generation (a re-save or URL edit requeued the item while /render was in
// flight). The result is ignored rather than marking the fresh cycle done.
var ErrStaleArchive = errors.New("store: archive job was requeued")

// ArchiveResult is what one render attempt reports back to the store: the
// artifacts that succeeded (empty fields leave an existing key alone), the
// HTML content hash, and the job's next state. Keeping the archive upsert and
// the job update in one transaction means a crash cannot mark a job done
// without storing what it produced.
type ArchiveResult struct {
	HTMLKey         string
	ScreenshotKey   string
	PDFKey          string
	ContentHash     string
	HTMLBytes       int64
	ScreenshotBytes int64
	PDFBytes        int64

	Attempts      int
	State         string
	NextAttemptAt *time.Time
	LastError     string
	Now           time.Time
	Generation    int64
}

const archiveColumns = `item_id, html_key, screenshot_key, pdf_key, bytes, html_bytes, screenshot_bytes, pdf_bytes, content_hash, created_at, updated_at`

func scanArchive(row interface{ Scan(dest ...any) error }) (model.Archive, error) {
	var (
		a       model.Archive
		created string
		updated string
	)
	if err := row.Scan(&a.ItemID, &a.HTMLKey, &a.ScreenshotKey, &a.PDFKey, &a.Bytes, &a.HTMLBytes, &a.ScreenshotBytes, &a.PDFBytes, &a.ContentHash, &created, &updated); err != nil {
		return model.Archive{}, err
	}
	var err error
	if a.CreatedAt, err = parseStamp(created); err != nil {
		return model.Archive{}, err
	}
	if a.UpdatedAt, err = parseStamp(updated); err != nil {
		return model.Archive{}, err
	}
	return a, nil
}

func getArchiveTx(ctx context.Context, tx *sql.Tx, itemID string) (model.Archive, error) {
	a, err := scanArchive(tx.QueryRowContext(ctx, `SELECT `+archiveColumns+` FROM archives WHERE item_id = ?`, itemID))
	if errors.Is(err, sql.ErrNoRows) {
		return model.Archive{}, ErrNotFound
	}
	if err != nil {
		return model.Archive{}, fmt.Errorf("reading archive for %s: %w", itemID, err)
	}
	return a, nil
}

// ArchiveForItem returns the stored archive row, or ErrNotFound when the item
// has not been archived yet (still queued, parked, or a note with no URL).
func (s *Store) ArchiveForItem(ctx context.Context, itemID string) (model.Archive, error) {
	a, err := scanArchive(s.db.QueryRowContext(ctx, `SELECT `+archiveColumns+` FROM archives WHERE item_id = ?`, itemID))
	if errors.Is(err, sql.ErrNoRows) {
		return model.Archive{}, ErrNotFound
	}
	if err != nil {
		return model.Archive{}, fmt.Errorf("reading archive for %s: %w", itemID, err)
	}
	return a, nil
}

const archiveJobColumns = `j.item_id, i.url, j.state, j.attempts, j.next_attempt_at, j.scheduled, j.generation, j.last_error, j.html_rendered, j.screenshot_rendered, j.created_at, j.updated_at`

func scanArchiveJob(row interface{ Scan(dest ...any) error }) (model.ArchiveJob, error) {
	var (
		j                  model.ArchiveJob
		next               sql.NullString
		scheduled          int
		htmlRendered       int
		screenshotRendered int
		created, updated   string
	)
	if err := row.Scan(&j.ItemID, &j.URL, &j.State, &j.Attempts, &next, &scheduled, &j.Generation, &j.LastError, &htmlRendered, &screenshotRendered, &created, &updated); err != nil {
		return model.ArchiveJob{}, err
	}
	j.Scheduled = scheduled != 0
	j.HTMLRendered = htmlRendered != 0
	j.ScreenshotRendered = screenshotRendered != 0
	if next.Valid && strings.TrimSpace(next.String) != "" {
		t, err := parseStamp(next.String)
		if err != nil {
			return model.ArchiveJob{}, err
		}
		j.NextAttemptAt = &t
	}
	var err error
	if j.CreatedAt, err = parseStamp(created); err != nil {
		return model.ArchiveJob{}, err
	}
	if j.UpdatedAt, err = parseStamp(updated); err != nil {
		return model.ArchiveJob{}, err
	}
	return j, nil
}

// ArchiveJobForItem returns the job row for an item, or ErrNotFound.
func (s *Store) ArchiveJobForItem(ctx context.Context, itemID string) (model.ArchiveJob, error) {
	j, err := scanArchiveJob(s.db.QueryRowContext(ctx, `
		SELECT `+archiveJobColumns+`
		FROM archive_jobs j JOIN items i ON i.id = j.item_id
		WHERE j.item_id = ?`, itemID))
	if errors.Is(err, sql.ErrNoRows) {
		return model.ArchiveJob{}, ErrNotFound
	}
	if err != nil {
		return model.ArchiveJob{}, fmt.Errorf("reading archive job for %s: %w", itemID, err)
	}
	return j, nil
}

// enqueueArchiveTx queues (or re-queues) an item's archive render. It is called
// from writeItemTx so a save and its archive job commit together: a crash
// cannot leave a new save with no archive work, and a re-save refreshes it.
func enqueueArchiveTx(ctx context.Context, tx *sql.Tx, itemID string, scheduled bool, now time.Time) error {
	if strings.TrimSpace(itemID) == "" {
		return nil
	}
	sched := 0
	if scheduled {
		sched = 1
	}
	stamp := Stamp(now.UTC())
	_, err := tx.ExecContext(ctx, `
		INSERT INTO archive_jobs (item_id, state, attempts, next_attempt_at, scheduled, last_error, created_at, updated_at)
		VALUES (?, 'queued', 0, NULL, ?, '', ?, ?)
		ON CONFLICT(item_id) DO UPDATE SET
		  state = 'queued',
		  attempts = 0,
		  next_attempt_at = NULL,
		  scheduled = excluded.scheduled,
		  generation = generation + 1,
		  last_error = '',
		  html_rendered = 0,
		  screenshot_rendered = 0,
		  updated_at = excluded.updated_at`,
		itemID, sched, stamp, stamp)
	if err != nil {
		return fmt.Errorf("queueing archive for %s: %w", itemID, err)
	}
	return nil
}

// QueueArchiveJob queues one item's archive outside the save path (manual
// Refresh/re-archive, retry). A note with no URL is refused.
func (s *Store) QueueArchiveJob(ctx context.Context, itemID string, scheduled bool) error {
	now := time.Now().UTC()
	return s.withTx(ctx, func(tx *sql.Tx) error {
		var url sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT url FROM items WHERE id = ? AND deleted_at IS NULL`, itemID).Scan(&url)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if !url.Valid || strings.TrimSpace(url.String) == "" {
			return fmt.Errorf("store: item %s has no URL to archive", itemID)
		}
		return enqueueArchiveTx(ctx, tx, itemID, scheduled, now)
	})
}

// SeedArchiveBackfill queues the existing library in bounded batches: URL
// items with neither an archive nor a job yet. The backfill is scheduled work,
// so it shares the daily budget and yields to new saves.
func (s *Store) SeedArchiveBackfill(ctx context.Context, limit int) (int, error) {
	if limit <= 0 {
		limit = 200
	}
	stamp := Stamp(time.Now().UTC())
	res, err := s.db.ExecContext(ctx, `
		INSERT INTO archive_jobs (item_id, state, attempts, next_attempt_at, scheduled, last_error, created_at, updated_at)
		SELECT i.id, 'queued', 0, NULL, 1, '', ?, ?
		FROM items i
		LEFT JOIN archive_jobs j ON j.item_id = i.id
		LEFT JOIN archives a ON a.item_id = i.id
		WHERE i.deleted_at IS NULL AND i.url IS NOT NULL AND trim(i.url) <> ''
		  AND j.item_id IS NULL AND a.item_id IS NULL
		LIMIT ?`, stamp, stamp, limit)
	if err != nil {
		return 0, fmt.Errorf("seeding archive backfill: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	return int(n), nil
}

// DueArchiveJobs returns queued jobs whose retry time has arrived, priority
// (new-save) jobs first, then scheduled work, oldest saved first.
func (s *Store) DueArchiveJobs(ctx context.Context, now time.Time, limit int) ([]model.ArchiveJob, error) {
	if limit <= 0 {
		limit = 50
	}
	rows, err := s.db.QueryContext(ctx, `
		SELECT `+archiveJobColumns+`
		FROM archive_jobs j JOIN items i ON i.id = j.item_id
		WHERE j.state = 'queued'
		  AND i.deleted_at IS NULL AND i.url IS NOT NULL AND trim(i.url) <> ''
		  AND (j.next_attempt_at IS NULL OR j.next_attempt_at <= ?)
		ORDER BY j.scheduled ASC, j.next_attempt_at IS NULL DESC, j.next_attempt_at ASC, i.saved_at ASC, i.seq ASC
		LIMIT ?`, Stamp(now), limit)
	if err != nil {
		return nil, fmt.Errorf("due archive jobs: %w", err)
	}
	defer rows.Close()
	jobs := make([]model.ArchiveJob, 0, limit)
	for rows.Next() {
		j, err := scanArchiveJob(rows)
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, j)
	}
	return jobs, rows.Err()
}

// ApplyArchiveResult writes a render outcome: it merges the artifacts that
// succeeded into the archive row, leaves existing keys for kinds that failed,
// and advances the job's state in the same transaction. A repeat with the same
// content hash and keys is a no-op (no row rewrite, updated_at unchanged).
func (s *Store) ApplyArchiveResult(ctx context.Context, itemID string, r ArchiveResult) (model.Archive, error) {
	now := r.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	now = now.UTC()
	var out model.Archive
	gone := false
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		var present int
		if err := tx.QueryRowContext(ctx, `SELECT 1 FROM items WHERE id = ?`, itemID).Scan(&present); errors.Is(err, sql.ErrNoRows) {
			// The item was purged while /render was in flight. Queue its artifact
			// keys here, in this transaction, so a crash or failed second write
			// cannot drop them; the committed ErrItemGone tells the loop cleanup
			// is already recorded.
			gone = true
			if qerr := queueR2CleanupTx(ctx, tx, []string{r.HTMLKey, r.ScreenshotKey, r.PDFKey}, now); qerr != nil {
				return fmt.Errorf("%w: %v", ErrItemGone, qerr)
			}
			return nil
		} else if err != nil {
			return fmt.Errorf("checking item %s for archive: %w", itemID, err)
		}
		var currentGeneration int64
		if err := tx.QueryRowContext(ctx, `SELECT generation FROM archive_jobs WHERE item_id = ?`, itemID).Scan(&currentGeneration); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrStaleArchive
			}
			return fmt.Errorf("checking archive job %s: %w", itemID, err)
		}
		if currentGeneration != r.Generation {
			return ErrStaleArchive
		}
		existing, err := getArchiveTx(ctx, tx, itemID)
		exists := true
		if errors.Is(err, ErrNotFound) {
			exists = false
			existing = model.Archive{ItemID: itemID}
		} else if err != nil {
			return err
		}
		next := existing
		next.ItemID = itemID
		// Did this result actually change the page's HTML or screenshot? The
		// archive loop always reports both keys on a render, even when the Worker
		// found the artifacts unchanged and skipped the R2 puts; only a real
		// change starts a new cycle and invalidates a cached PDF.
		htmlChanged := r.HTMLKey != "" && (!exists || r.HTMLKey != existing.HTMLKey ||
			r.HTMLBytes != existing.HTMLBytes ||
			(r.ContentHash != "" && r.ContentHash != existing.ContentHash))
		screenshotChanged := r.ScreenshotKey != "" && (!exists || r.ScreenshotKey != existing.ScreenshotKey ||
			r.ScreenshotBytes != existing.ScreenshotBytes)
		if r.HTMLKey != "" {
			next.HTMLKey = r.HTMLKey
			next.HTMLBytes = r.HTMLBytes
		}
		if r.ScreenshotKey != "" {
			next.ScreenshotKey = r.ScreenshotKey
			next.ScreenshotBytes = r.ScreenshotBytes
		}
		if r.PDFKey != "" {
			next.PDFKey = r.PDFKey
			next.PDFBytes = r.PDFBytes
		}
		if r.ContentHash != "" {
			next.ContentHash = r.ContentHash
		}
		// A fresh HTML or screenshot belongs to a new archive cycle: a PDF cached
		// against the previous page is stale unless this result carries a new one.
		if (htmlChanged || screenshotChanged) && r.PDFKey == "" {
			next.PDFKey = ""
			next.PDFBytes = 0
		}
		// bytes is always the sum of the per-kind sizes, so a partial retry that
		// adds screenshot to an already-stored HTML keeps both counts.
		next.Bytes = next.HTMLBytes + next.ScreenshotBytes + next.PDFBytes
		hasArchive := next.HTMLKey != "" || next.ScreenshotKey != "" || next.PDFKey != ""
		if hasArchive {
			changed := !exists || next.HTMLKey != existing.HTMLKey || next.ScreenshotKey != existing.ScreenshotKey ||
				next.PDFKey != existing.PDFKey || next.HTMLBytes != existing.HTMLBytes ||
				next.ScreenshotBytes != existing.ScreenshotBytes || next.PDFBytes != existing.PDFBytes ||
				next.ContentHash != existing.ContentHash
			if changed {
				stamp := Stamp(now)
				if !exists {
					next.CreatedAt = now
					next.UpdatedAt = now
					if _, err := tx.ExecContext(ctx, `
						INSERT INTO archives (item_id, html_key, screenshot_key, pdf_key, bytes, html_bytes, screenshot_bytes, pdf_bytes, content_hash, created_at, updated_at)
						VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
						itemID, next.HTMLKey, next.ScreenshotKey, next.PDFKey, next.Bytes,
						next.HTMLBytes, next.ScreenshotBytes, next.PDFBytes,
						next.ContentHash, stamp, stamp); err != nil {
						return fmt.Errorf("inserting archive for %s: %w", itemID, err)
					}
				} else {
					next.UpdatedAt = now
					if _, err := tx.ExecContext(ctx, `
						UPDATE archives SET html_key = ?, screenshot_key = ?, pdf_key = ?, bytes = ?,
						  html_bytes = ?, screenshot_bytes = ?, pdf_bytes = ?, content_hash = ?, updated_at = ?
						WHERE item_id = ?`,
						next.HTMLKey, next.ScreenshotKey, next.PDFKey, next.Bytes,
						next.HTMLBytes, next.ScreenshotBytes, next.PDFBytes,
						next.ContentHash, stamp, itemID); err != nil {
						return fmt.Errorf("updating archive for %s: %w", itemID, err)
					}
				}
			}
		}
		if r.State != "" {
			message := r.LastError
			if len(message) > 1_000 {
				message = message[:1_000]
			}
			if _, err := tx.ExecContext(ctx, `
				UPDATE archive_jobs
				SET state = ?, attempts = ?, next_attempt_at = ?, last_error = ?, updated_at = ?,
				  html_rendered = CASE WHEN ? THEN 1 ELSE html_rendered END,
				  screenshot_rendered = CASE WHEN ? THEN 1 ELSE screenshot_rendered END
				WHERE item_id = ? AND generation = ?`,
				r.State, r.Attempts, nullableStamp(r.NextAttemptAt), message, Stamp(now),
				r.HTMLKey != "", r.ScreenshotKey != "", itemID, r.Generation); err != nil {
				return fmt.Errorf("updating archive job for %s: %w", itemID, err)
			}
		}
		out = next
		return nil
	})
	if err != nil {
		return model.Archive{}, err
	}
	if gone {
		return model.Archive{}, ErrItemGone
	}
	return out, nil
}

func queueR2CleanupTx(ctx context.Context, tx *sql.Tx, keys []string, now time.Time) error {
	stamp := Stamp(now)
	for _, key := range keys {
		if key == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO cleanup_queue (kind, ref, created_at) VALUES ('r2', ?, ?)
			 ON CONFLICT(kind, ref) DO NOTHING`, key, stamp); err != nil {
			return fmt.Errorf("queueing r2 cleanup %q: %w", key, err)
		}
	}
	return nil
}

// QueueR2Cleanup records R2 keys that must be deleted when their item is
// already gone (a render that finished after a purge): the purge loop drains
// cleanup_queue through the Worker's DELETE /objects, which also drops the
// Worker's renders proof so the orphan sweep does not keep them.
func (s *Store) QueueR2Cleanup(ctx context.Context, keys []string) (int, error) {
	if len(keys) == 0 {
		return 0, nil
	}
	now := Stamp(time.Now().UTC())
	queued := 0
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		for _, key := range keys {
			if key == "" {
				continue
			}
			res, err := tx.ExecContext(ctx,
				`INSERT INTO cleanup_queue (kind, ref, created_at) VALUES ('r2', ?, ?)
				 ON CONFLICT(kind, ref) DO NOTHING`, key, now)
			if err != nil {
				return fmt.Errorf("queueing r2 cleanup %q: %w", key, err)
			}
			if affected, _ := res.RowsAffected(); affected > 0 {
				queued++
			}
		}
		return nil
	})
	return queued, err
}

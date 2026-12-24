// Hard deletes and the 30-day purge (phase 9, I4). Content addressing means
// media files are shared by sha, so a purge reports a path or R2 key only when
// no media row still references it.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// PurgeResult is what a hard delete did: the rows deleted, and how many
// cleanup entries the commit recorded for the files and R2 keys that became
// unreferenced.
type PurgeResult struct {
	Deleted int
	Cleanup int
}

// BulkPurge hard-deletes rows, retracting FTS first, and records in
// cleanup_queue the local media paths and R2 keys that no remaining row
// references. It is one transaction: the deletion and the cleanup entries
// commit together, so a failed or cancelled cleanup is retried later rather
// than leaking the object. Media is reference-counted by sha256: a file is
// orphaned only when no media row still carries that hash (an empty r2_key
// means unmirrored, not a shared reference).
func (s *Store) BulkPurge(ctx context.Context, ids []string) (PurgeResult, error) {
	ids = uniqueIDs(ids)
	if err := checkBatch(ids); err != nil {
		return PurgeResult{}, err
	}
	var result PurgeResult
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		result = PurgeResult{}
		items, err := bulkItemsTx(ctx, tx, ids)
		if err != nil {
			return err
		}
		type candidate struct{ sha, path, key string }
		var candidates []candidate
		for _, item := range items {
			rows, err := tx.QueryContext(ctx,
				`SELECT sha256, local_path, r2_key FROM media WHERE item_id = ?`, item.ID)
			if err != nil {
				return fmt.Errorf("reading media for %s: %w", item.ID, err)
			}
			for rows.Next() {
				var sha, path, key string
				if err := rows.Scan(&sha, &path, &key); err != nil {
					rows.Close()
					return err
				}
				candidates = append(candidates, candidate{sha: sha, path: path, key: key})
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return err
			}
			// Archive keys are deterministic (`archives/<item>/<kind>`) and owned
			// by this item alone. Queue every fixed key, not only the columns: a
			// cleared pdf_key (after a re-archive) still names an R2 object and a
			// Worker renders row that would otherwise survive the purge.
			var htmlKey, shotKey, pdfKey string
			err = tx.QueryRowContext(ctx,
				`SELECT html_key, screenshot_key, pdf_key FROM archives WHERE item_id = ?`, item.ID).
				Scan(&htmlKey, &shotKey, &pdfKey)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return fmt.Errorf("reading archive keys for %s: %w", item.ID, err)
			}
			if err == nil {
				for _, key := range []string{
					htmlKey, shotKey, pdfKey,
					"archives/" + item.ID + "/html",
					"archives/" + item.ID + "/screenshot",
					"archives/" + item.ID + "/pdf",
				} {
					if key != "" {
						candidates = append(candidates, candidate{key: key})
					}
				}
			}
			if item.DeletedAt == nil {
				if err := ftsDelete(ctx, tx, item); err != nil {
					return err
				}
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM items WHERE id = ?`, item.ID); err != nil {
				return fmt.Errorf("purge %s: %w", item.ID, err)
			}
			result.Deleted++
		}
		// A local file is addressed by its sha, so it goes when no media row
		// still carries that hash. An R2 key is not: the same bytes can live
		// under incoming/<job>/<n> and media/<sha[0:2]>/<sha> (design §11), so
		// each key is counted on its own.
		now := Stamp(time.Now().UTC())
		seenPath := map[string]bool{}
		seenKey := map[string]bool{}
		for _, c := range candidates {
			if c.path != "" && !seenPath[c.path] {
				seenPath[c.path] = true
				var n int
				if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM media WHERE sha256 = ?`, c.sha).Scan(&n); err != nil {
					return err
				}
				if n == 0 {
					res, err := tx.ExecContext(ctx,
						`INSERT INTO cleanup_queue (kind, ref, created_at) VALUES ('local', ?, ?)
						 ON CONFLICT(kind, ref) DO NOTHING`, c.path, now)
					if err != nil {
						return fmt.Errorf("queueing local cleanup %q: %w", c.path, err)
					}
					if affected, _ := res.RowsAffected(); affected > 0 {
						result.Cleanup++
					}
				}
			}
			if c.key != "" && !seenKey[c.key] {
				seenKey[c.key] = true
				var n int
				if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM media WHERE r2_key = ?`, c.key).Scan(&n); err != nil {
					return err
				}
				if n == 0 {
					res, err := tx.ExecContext(ctx,
						`INSERT INTO cleanup_queue (kind, ref, created_at) VALUES ('r2', ?, ?)
						 ON CONFLICT(kind, ref) DO NOTHING`, c.key, now)
					if err != nil {
						return fmt.Errorf("queueing r2 cleanup %q: %w", c.key, err)
					}
					if affected, _ := res.RowsAffected(); affected > 0 {
						result.Cleanup++
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		return PurgeResult{}, err
	}
	if result.Deleted > 0 {
		s.notifyEmbeddingsRemoved(ids)
	}
	return result, nil
}

// PendingCleanup lists the recorded cleanup work, oldest first.
func (s *Store) PendingCleanup(ctx context.Context) (localPaths []string, r2Keys []string, err error) {
	rows, err := s.db.QueryContext(ctx, `SELECT kind, ref FROM cleanup_queue ORDER BY created_at, kind, ref`)
	if err != nil {
		return nil, nil, fmt.Errorf("reading cleanup queue: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var kind, ref string
		if err := rows.Scan(&kind, &ref); err != nil {
			return nil, nil, err
		}
		switch kind {
		case "local":
			localPaths = append(localPaths, ref)
		case "r2":
			r2Keys = append(r2Keys, ref)
		}
	}
	return localPaths, r2Keys, rows.Err()
}

// ClearCleanup removes the entries whose removal succeeded. Empty slices are a
// no-op.
func (s *Store) ClearCleanup(ctx context.Context, kind string, refs []string) error {
	if len(refs) == 0 {
		return nil
	}
	return s.withTx(ctx, func(tx *sql.Tx) error {
		for _, ref := range refs {
			if _, err := tx.ExecContext(ctx, `DELETE FROM cleanup_queue WHERE kind = ? AND ref = ?`, kind, ref); err != nil {
				return fmt.Errorf("clearing cleanup %s %q: %w", kind, ref, err)
			}
		}
		return nil
	})
}

// ExpiredDeleted returns the ids of items soft-deleted before cutoff, oldest
// deletion first, for the daily 30-day purge.
func (s *Store) ExpiredDeleted(ctx context.Context, cutoff time.Time) ([]string, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id FROM items WHERE deleted_at IS NOT NULL AND deleted_at < ? ORDER BY deleted_at`, Stamp(cutoff))
	if err != nil {
		return nil, fmt.Errorf("reading expired deleted items: %w", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

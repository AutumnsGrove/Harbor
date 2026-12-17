// Hard deletes and the 30-day purge (phase 9, I4). Content addressing means
// media files are shared by sha, so a purge reports a path or R2 key only when
// no media row still references it.
package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"
)

// PurgeResult is what a hard delete leaves behind: the local media paths and R2
// keys no remaining row references, which the caller removes from disk and R2.
type PurgeResult struct {
	Deleted    int
	LocalPaths []string
	R2Keys     []string
}

// BulkPurge hard-deletes rows, retracting FTS first, and reports the media that
// became unreferenced. The whole batch is one transaction.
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
		type candidate struct{ path, key string }
		var candidates []candidate
		seenSHA := map[string]bool{}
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
				if !seenSHA[sha] {
					seenSHA[sha] = true
					candidates = append(candidates, candidate{path: path, key: key})
				}
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return err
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
		seenPath := map[string]bool{}
		seenKey := map[string]bool{}
		for _, c := range candidates {
			var n int
			if err := tx.QueryRowContext(ctx,
				`SELECT count(*) FROM media WHERE local_path = ? OR r2_key = ?`, c.path, c.key).Scan(&n); err != nil {
				return err
			}
			if n == 0 {
				if c.path != "" && !seenPath[c.path] {
					seenPath[c.path] = true
					result.LocalPaths = append(result.LocalPaths, c.path)
				}
				if c.key != "" && !seenKey[c.key] {
					seenKey[c.key] = true
					result.R2Keys = append(result.R2Keys, c.key)
				}
			}
		}
		return nil
	})
	if err != nil {
		return PurgeResult{}, err
	}
	return result, nil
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

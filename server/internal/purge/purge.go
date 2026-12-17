// The cleanup half of a hard delete: remove the local media files and ask the
// Worker to delete the R2 keys that no row references any more, plus the daily
// loop that purges items deleted more than 30 days ago.
package purge

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/AutumnsGrove/Harbor/server/internal/store"
)

// Retention is the undo window settled in open-questions I4.
const Retention = 30 * 24 * time.Hour

// ObjectDeleter is the Worker's DELETE /objects. Nil means no Worker is
// configured: local files still go and the R2 keys stay queued (a later pass
// retries when a Worker is back).
type ObjectDeleter interface {
	DeleteObjects(ctx context.Context, keys []string) (int, error)
}

// Queue is the durable cleanup work (cleanup_queue): what a committed purge
// still has to remove from disk and R2. The store implements it.
type Queue interface {
	PendingCleanup(ctx context.Context) (localPaths []string, r2Keys []string, err error)
	ClearCleanup(ctx context.Context, kind string, refs []string) error
}

// Cleanup drains the pending cleanup queue: removes local media files under
// dataDir/media and asks the Worker to delete the R2 keys. An entry is cleared
// only when its removal actually succeeded, so a failure or cancellation leaves
// it queued for the next pass instead of leaking the object. Paths from the
// database are still checked: nothing relative may escape the media directory.
func Cleanup(ctx context.Context, dataDir string, objects ObjectDeleter, log *slog.Logger, queue Queue) error {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if queue == nil {
		return nil
	}
	local, keys, err := queue.PendingCleanup(ctx)
	if err != nil {
		return err
	}
	mediaDir := filepath.Join(dataDir, "media")
	removed := make([]string, 0, len(local))
	for _, rel := range local {
		cleaned := filepath.Clean(filepath.FromSlash(rel))
		if cleaned == "." || cleaned == ".." || filepath.IsAbs(cleaned) ||
			strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
			log.Warn("dropping a cleanup path outside the media directory", "path", rel)
			removed = append(removed, rel) // drop it: retrying can never succeed
			continue
		}
		if err := os.Remove(filepath.Join(mediaDir, cleaned)); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Warn("removing a purged media file", "path", rel, "error", err)
			continue // leave queued for the next pass
		}
		removed = append(removed, rel)
	}
	if err := queue.ClearCleanup(ctx, "local", removed); err != nil {
		return err
	}
	if len(keys) == 0 || objects == nil {
		return nil
	}
	deleted, err := objects.DeleteObjects(ctx, keys)
	if err != nil {
		log.Warn("asking the Worker to delete purged objects", "keys", len(keys), "error", err)
		return err
	}
	if deleted != len(keys) {
		log.Warn("Worker deleted fewer objects than asked", "asked", len(keys), "deleted", deleted)
		// The Worker deletes idempotently and answers the count it processed;
		// clear only when it confirms the whole batch so a partial failure is
		// retried rather than lost.
		return fmt.Errorf("purge: Worker deleted %d of %d objects", deleted, len(keys))
	}
	log.Info("deleted purged objects", "count", deleted)
	return queue.ClearCleanup(ctx, "r2", keys)
}

// Loop runs the 30-day purge: immediately on start, then once a day. A Pass
// failure is logged and retried on the next tick.
type Loop struct {
	Store   *store.Store
	DataDir string
	Objects ObjectDeleter
	Log     *slog.Logger
	Now     func() time.Time
	Cadence time.Duration
}

// Pass purges the expired ids in batches of store.MaxBulkBatch and cleans up
// what each batch reports. It returns how many rows it deleted.
func (l *Loop) Pass(ctx context.Context) (int, error) {
	if l.Store == nil {
		return 0, errors.New("purge: no store")
	}
	now := time.Now
	if l.Now != nil {
		now = l.Now
	}
	ids, err := l.Store.ExpiredDeleted(ctx, now().Add(-Retention))
	if err != nil {
		return 0, err
	}
	total := 0
	for start := 0; start < len(ids); start += store.MaxBulkBatch {
		end := min(start+store.MaxBulkBatch, len(ids))
		result, err := l.Store.BulkPurge(ctx, ids[start:end])
		if err != nil {
			return total, err
		}
		total += result.Deleted
	}
	// Always drain leftovers too: a previous pass's failed cleanup, or an
	// HTTP purge that was cancelled after commit.
	if err := Cleanup(ctx, l.DataDir, l.Objects, l.Log, l.Store); err != nil {
		return total, err
	}
	return total, nil
}

// Run is the goroutine: an immediate pass, then one per cadence until cancel.
func (l *Loop) Run(ctx context.Context) {
	log := l.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	cadence := l.Cadence
	if cadence <= 0 {
		cadence = 24 * time.Hour
	}
	log.Info("purge loop started", "cadence", cadence.String(), "retention", Retention.String())
	defer log.Info("purge loop stopped")
	ticker := time.NewTicker(cadence)
	defer ticker.Stop()
	for {
		deleted, err := l.Pass(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			log.Error("purge pass failed", "deleted", deleted, "error", err)
		} else if deleted > 0 {
			log.Info("purge pass finished", "deleted", deleted)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

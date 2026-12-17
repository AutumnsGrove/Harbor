// The cleanup half of a hard delete: remove the local media files and ask the
// Worker to delete the R2 keys that no row references any more, plus the daily
// loop that purges items deleted more than 30 days ago.
package purge

import (
	"context"
	"errors"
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
// configured: local files still go and the keys stay (a later purge cannot see
// them, so the Worker's orphan sweep is the backstop).
type ObjectDeleter interface {
	DeleteObjects(ctx context.Context, keys []string) (int, error)
}

// Cleanup removes the local files under dataDir/media and the R2 keys a purge
// reported. Paths from the database are still checked: nothing relative may
// escape the media directory.
func Cleanup(ctx context.Context, dataDir string, objects ObjectDeleter, log *slog.Logger, result store.PurgeResult) {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	mediaDir := filepath.Join(dataDir, "media")
	for _, rel := range result.LocalPaths {
		cleaned := filepath.Clean(filepath.FromSlash(rel))
		if cleaned == "." || cleaned == ".." || filepath.IsAbs(cleaned) ||
			strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
			log.Warn("refusing a purge path outside the media directory", "path", rel)
			continue
		}
		if err := os.Remove(filepath.Join(mediaDir, cleaned)); err != nil && !errors.Is(err, os.ErrNotExist) {
			log.Warn("removing a purged media file", "path", rel, "error", err)
		}
	}
	if objects != nil && len(result.R2Keys) > 0 {
		deleted, err := objects.DeleteObjects(ctx, result.R2Keys)
		if err != nil {
			log.Warn("asking the Worker to delete purged objects", "keys", len(result.R2Keys), "error", err)
			return
		}
		log.Info("deleted purged objects", "requested", len(result.R2Keys), "deleted", deleted)
	}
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
		Cleanup(ctx, l.DataDir, l.Objects, l.Log, result)
		total += result.Deleted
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

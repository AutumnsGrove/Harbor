// Package archive queues and records the Worker's rendered snapshots (phase 11,
// plans/11). The Worker does the browser work and writes bytes to R2; the
// potato keeps one job row per item, calls /render, and stores the returned
// keys in `archives`. An archive failure is a retryable job, never an item
// failure: the save is already durable when this loop sees it.
package archive

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
	"github.com/AutumnsGrove/Harbor/server/internal/workerclient"
)

const (
	// MaxAttempts is the archive job's retry budget before it parks.
	MaxAttempts = 3
	// ScheduledDailyBudgetMs is 75% of the Worker free plan's 600 s/day (S4,
	// 2026-12-23). The Worker enforces it too; the loop stops locally at the
	// same line so a busy backfill does not keep asking for a 429.
	ScheduledDailyBudgetMs = 450_000
)

// RetryDelay is the wait before the next archive attempt.
func RetryDelay(attempt int) time.Duration {
	if attempt <= 1 {
		return 15 * time.Minute
	}
	return 45 * time.Minute
}

// Renderer is the Worker client's /render call. Tests use a fake.
type Renderer interface {
	Render(ctx context.Context, req workerclient.RenderRequest) (workerclient.RenderResult, error)
}

// Loop drains archive jobs: new saves first, then the scheduled backfill and
// link-check re-renders within the daily scheduled budget.
type Loop struct {
	Store    *store.Store
	Renderer Renderer
	Log      *slog.Logger
	Now      func() time.Time
	Cadence  time.Duration

	backfillDone     bool
	day              string
	scheduledMs      int64
	blockedUntil     time.Time
	hardBlockedUntil time.Time
	pendingCleanup   []string
}

func (l *Loop) now() time.Time {
	if l.Now != nil {
		return l.Now().UTC()
	}
	return time.Now().UTC()
}

func (l *Loop) rollDay(now time.Time) {
	day := now.Format("2006-01-02")
	if l.day != day {
		l.day = day
		l.scheduledMs = 0
		l.blockedUntil = time.Time{}
		l.hardBlockedUntil = time.Time{}
	}
}

func (l *Loop) scheduledAllowed(now time.Time) bool {
	l.rollDay(now)
	if now.Before(l.blockedUntil) {
		return false
	}
	return l.scheduledMs < ScheduledDailyBudgetMs
}

func (l *Loop) addScheduled(now time.Time, ms int64) {
	l.rollDay(now)
	if ms > 0 {
		l.scheduledMs += ms
	}
}

func (l *Loop) blockScheduled(until time.Time) {
	if until.After(l.blockedUntil) {
		l.blockedUntil = until
	}
}

// Pass seeds a bounded backfill batch, then works due jobs. Scheduled jobs are
// processed one at a time per pass and only when no priority work is due, so a
// backfill never starves a new save's archive.
func (l *Loop) Pass(ctx context.Context) (int, error) {
	if l.Store == nil {
		return 0, errors.New("archive: no store")
	}
	if l.Renderer == nil {
		return 0, errors.New("archive: no renderer")
	}
	now := l.now()
	if err := l.flushPendingCleanup(ctx); err != nil {
		return 0, err
	}

	if !l.backfillDone {
		seeded, err := l.Store.SeedArchiveBackfill(ctx, 500)
		if err != nil {
			return 0, err
		}
		if seeded < 500 {
			l.backfillDone = true
		}
	}

	jobs, err := l.Store.DueArchiveJobs(ctx, now, 50)
	if err != nil {
		return 0, err
	}

	processed := 0
	scheduledThisPass := 0
	for _, job := range jobs {
		if err := ctx.Err(); err != nil {
			return processed, err
		}
		if now.Before(l.hardBlockedUntil) {
			break
		}
		if job.Scheduled {
			// Due jobs order priority first, scheduled last; a blocked line
			// means every remaining scheduled job waits for the next UTC day.
			if !l.scheduledAllowed(now) || scheduledThisPass >= 1 {
				break
			}
		}
		req := workerclient.RenderRequest{
			ItemID:    job.ItemID,
			URL:       job.URL,
			Kinds:     []string{"html", "screenshot"},
			Scheduled: job.Scheduled,
		}
		res, renderErr := l.Renderer.Render(ctx, req)
		if renderErr != nil {
			var apiErr *workerclient.Error
			if errors.As(renderErr, &apiErr) && apiErr.Status == 429 {
				retry := apiErr.RetryAfter
				if retry <= 0 {
					retry = time.Hour
				}
				until := now.Add(retry)
				message := "daily browser budget spent: " + renderErr.Error()
				if job.Scheduled {
					l.blockScheduled(until)
				} else {
					l.rollDay(now)
					if until.After(l.hardBlockedUntil) {
						l.hardBlockedUntil = until
					}
					message = "browser time limit: " + renderErr.Error()
				}
				if err := l.applyArchive(ctx, job.ItemID, store.ArchiveResult{
					Attempts:      job.Attempts,
					State:         model.ArchiveQueued,
					NextAttemptAt: &until,
					LastError:     message,
					Now:           now,
					Generation:    job.Generation,
				}); err != nil {
					return processed, err
				}
				processed++
				break
			}
			processed++
			if err := l.recordFailure(ctx, job, renderErr, now); err != nil {
				return processed, err
			}
			continue
		}
		processed++
		if job.Scheduled {
			scheduledThisPass++
			l.addScheduled(now, res.BrowserMS)
		}
		if err := l.applyResult(ctx, job, res, now); err != nil {
			return processed, err
		}
	}
	return processed, nil
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	return s[:max]
}

// applyArchive writes the result and handles a race with another save or a
// purge: a superseded generation is ignored, and an item purged in flight has
// its artifact keys recorded for cleanup (atomically in the store; if that
// write itself fails, retried from memory on the next pass).
func (l *Loop) applyArchive(ctx context.Context, itemID string, out store.ArchiveResult) error {
	_, err := l.Store.ApplyArchiveResult(ctx, itemID, out)
	if err == nil {
		return nil
	}
	if errors.Is(err, store.ErrStaleArchive) {
		l.log().Debug("archive result ignored: job was requeued", "item", itemID)
		return nil
	}
	if errors.Is(err, store.ErrItemGone) {
		keys := archiveKeys(out)
		if len(keys) == 0 {
			return nil
		}
		if _, qerr := l.Store.QueueR2Cleanup(ctx, keys); qerr != nil {
			l.pendingCleanup = append(l.pendingCleanup, keys...)
			l.log().Warn("archive cleanup deferred to the next pass", "item", itemID, "keys", len(keys), "error", qerr)
			return nil
		}
		l.log().Info("item purged while rendering; archive keys queued for cleanup", "item", itemID, "keys", len(keys))
		return nil
	}
	return err
}

func archiveKeys(out store.ArchiveResult) []string {
	var keys []string
	for _, key := range []string{out.HTMLKey, out.ScreenshotKey, out.PDFKey} {
		if key != "" {
			keys = append(keys, key)
		}
	}
	return keys
}

func (l *Loop) flushPendingCleanup(ctx context.Context) error {
	if len(l.pendingCleanup) == 0 {
		return nil
	}
	if _, err := l.Store.QueueR2Cleanup(ctx, l.pendingCleanup); err != nil {
		return err
	}
	l.pendingCleanup = nil
	return nil
}

func (l *Loop) recordFailure(ctx context.Context, job model.ArchiveJob, renderErr error, now time.Time) error {
	attempts := job.Attempts + 1
	message := truncate(renderErr.Error(), 1_000)
	out := store.ArchiveResult{Attempts: attempts, LastError: message, Now: now, Generation: job.Generation}
	if attempts >= MaxAttempts {
		out.State = model.ArchiveParked
	} else {
		next := now.Add(RetryDelay(attempts))
		out.NextAttemptAt = &next
		out.State = model.ArchiveQueued
	}
	if err := l.applyArchive(ctx, job.ItemID, out); err != nil {
		return err
	}
	l.log().Warn("archive render failed", "item", job.ItemID, "attempt", attempts, "state", out.State, "error", message)
	return nil
}

func (l *Loop) applyResult(ctx context.Context, job model.ArchiveJob, res workerclient.RenderResult, now time.Time) error {
	html := res.Results["html"]
	shot := res.Results["screenshot"]
	// Completion is judged against the artifacts THIS archive cycle has landed
	// (the job's flags from earlier attempts plus this attempt), never against
	// a previous archive row from before a re-save or re-archive.
	htmlPresent := job.HTMLRendered || (html.OK && html.Key != "")
	shotPresent := job.ScreenshotRendered || (shot.OK && shot.Key != "")
	complete := htmlPresent && shotPresent

	out := store.ArchiveResult{
		ContentHash: res.ContentHash,
		Attempts:    job.Attempts,
		Now:         now,
		Generation:  job.Generation,
	}
	if html.OK && html.Key != "" {
		out.HTMLKey = html.Key
		out.HTMLBytes = html.Bytes
	}
	if shot.OK && shot.Key != "" {
		out.ScreenshotKey = shot.Key
		out.ScreenshotBytes = shot.Bytes
	}

	if complete {
		out.State = model.ArchiveDone
		if err := l.applyArchive(ctx, job.ItemID, out); err != nil {
			return err
		}
		l.log().Debug("archive rendered", "item", job.ItemID, "browser_ms", res.BrowserMS)
		return nil
	}

	attempts := job.Attempts + 1
	out.Attempts = attempts
	var reasons []string
	if !htmlPresent {
		reasons = append(reasons, "html: "+stageError(html))
	}
	if !shotPresent {
		reasons = append(reasons, "screenshot: "+stageError(shot))
	}
	out.LastError = truncate("archive incomplete: "+strings.Join(reasons, "; "), 1_000)
	if attempts >= MaxAttempts {
		out.State = model.ArchiveParked
	} else {
		next := now.Add(RetryDelay(attempts))
		out.NextAttemptAt = &next
		out.State = model.ArchiveQueued
	}
	if err := l.applyArchive(ctx, job.ItemID, out); err != nil {
		return err
	}
	l.log().Warn("archive render incomplete", "item", job.ItemID, "attempt", attempts, "state", out.State, "error", out.LastError)
	return nil
}

func stageError(a workerclient.RenderArtifact) string {
	if strings.TrimSpace(a.Error) != "" {
		return a.Error
	}
	return "no artifact returned"
}

func (l *Loop) log() *slog.Logger {
	if l.Log == nil {
		return slog.New(slog.DiscardHandler)
	}
	return l.Log
}

// Run is the goroutine: every few seconds, with an immediate first pass so a
// restart does not leave new saves waiting for their archive.
func (l *Loop) Run(ctx context.Context) {
	log := l.log()
	cadence := l.Cadence
	if cadence <= 0 {
		cadence = 5 * time.Second
	}
	log.Info("archive loop started", "cadence", cadence.String())
	defer log.Info("archive loop stopped")
	ticker := time.NewTicker(cadence)
	defer ticker.Stop()
	for {
		if processed, err := l.Pass(ctx); err != nil {
			if ctx.Err() != nil {
				return
			}
			log.Error("archive pass failed", "error", fmt.Sprintf("%v", err))
		} else if processed > 0 {
			log.Debug("archive pass finished", "processed", processed)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

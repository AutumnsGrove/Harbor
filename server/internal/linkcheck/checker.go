// Package linkcheck re-checks older saved links on the potato (phase 11,
// design.md §11): a staggered slice of ready URL items older than 30 days that
// have not been checked in 7 days, capped at 50 a day. It fetches the page with
// the same caps and SSRF guard enrichment uses, hashes the extracted text, and
// only when that text changed does it queue the scheduled archive re-render
// (which shares the Worker's 450 s/day browser budget with the archive loop).
//
// A 404/410 or NXDOMAIN is `dead`; any other failure is `error`; a 2xx is `ok`.
// A row enrichment already marked `dead` is never reset to `error` by a
// transient failure — the checker confirms or revives its own verdict. A dead
// link keeps the archive it already has.
package linkcheck

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/AutumnsGrove/Harbor/server/internal/extract"
	"github.com/AutumnsGrove/Harbor/server/internal/fetch"
	"github.com/AutumnsGrove/Harbor/server/internal/model"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
)

const (
	// TaskName is the row this checker owns in task_runs (design.md §7).
	TaskName = "link_check"
	// MinAge is how old a save must be before the checker re-fetches it.
	MinAge = 30 * 24 * time.Hour
	// RecheckEvery is the shortest gap between checks of one item.
	RecheckEvery = 7 * 24 * time.Hour
	// DailyCap bounds the fetches a UTC day may make, politely and by design.
	DailyCap = 50
)

// Page is one fetched body on disk (or in memory in tests), with the final URL
// and content type the extractors need.
type Page struct {
	Body        io.ReadSeeker
	URL         *url.URL
	ContentType string
	Size        int64
	close       func() error
}

// Close releases the page.
func (p *Page) Close() error {
	if p.close != nil {
		return p.close()
	}
	if closer, ok := p.Body.(io.Closer); ok {
		return closer.Close()
	}
	return nil
}

// Fetcher retrieves a URL with the production caps and SSRF guard; tests fake it.
type Fetcher interface {
	Fetch(ctx context.Context, rawURL string) (*Page, error)
}

// HTTPFetcher adapts fetch.Client, the same security boundary enrichment uses.
type HTTPFetcher struct {
	Client *fetch.Client
}

// Fetch retrieves rawURL.
func (f HTTPFetcher) Fetch(ctx context.Context, rawURL string) (*Page, error) {
	page, err := f.Client.Get(ctx, rawURL)
	if err != nil {
		return nil, err
	}
	return &Page{Body: page.Body, URL: page.URL, ContentType: page.ContentType, Size: page.Size, close: page.Close}, nil
}

// Checker runs the staggered link check. Pass is the unit tests drive; Run is
// the goroutine main starts.
type Checker struct {
	Store   *store.Store
	Fetcher Fetcher
	Log     *slog.Logger
	Now     func() time.Time
	Cadence time.Duration
}

func (c *Checker) now() time.Time {
	if c.Now != nil {
		return c.Now().UTC()
	}
	return time.Now().UTC()
}

func (c *Checker) log() *slog.Logger {
	if c.Log == nil {
		return slog.New(slog.DiscardHandler)
	}
	return c.Log
}

func utcDayOf(t time.Time) string {
	return t.UTC().Format("2006-01-02")
}

// Pass runs at most one day's slice. It is a no-op on a day that already ran
// (task_runs remembers), and it stamps each item as it goes so a crash or
// shutdown mid-slice resumes with the remaining items instead of re-checking
// the same ones (the daily cap is counted from last_checked_at as well).
func (c *Checker) Pass(ctx context.Context) (int, error) {
	if c.Store == nil {
		return 0, errors.New("linkcheck: no store")
	}
	if c.Fetcher == nil {
		return 0, errors.New("linkcheck: no fetcher")
	}
	now := c.now()
	run, err := c.Store.TaskRun(ctx, TaskName)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return 0, err
	}
	if err == nil && run.LastRunAt != nil && utcDayOf(*run.LastRunAt) == utcDayOf(now) {
		return 0, nil
	}

	dayStart := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	dayEnd := dayStart.AddDate(0, 0, 1)
	doneToday, err := c.Store.CountLinkChecksBetween(ctx, dayStart, dayEnd)
	if err != nil {
		return 0, err
	}
	allowance := DailyCap - doneToday
	if allowance <= 0 {
		if err := c.Store.RecordTaskRun(ctx, TaskName, now, nil); err != nil {
			return 0, err
		}
		return 0, nil
	}

	items, err := c.Store.DueLinkChecks(ctx, now.Add(-MinAge), now.Add(-RecheckEvery), allowance)
	if err != nil {
		return 0, err
	}
	checked := 0
	for _, item := range items {
		if err := ctx.Err(); err != nil {
			// The run is stopping, not the item failing; nothing is written for
			// it, so the next pass picks it up (a crash is treated the same way).
			return checked, err
		}
		if err := c.checkItem(ctx, item, now); err != nil {
			if ctx.Err() != nil {
				return checked, ctx.Err()
			}
			if errors.Is(err, store.ErrNotFound) {
				// Purged or deleted while the fetch was in flight.
				continue
			}
			_ = c.Store.RecordTaskRun(ctx, TaskName, c.now(), err)
			return checked, err
		}
		checked++
	}
	if err := c.Store.RecordTaskRun(ctx, TaskName, now, nil); err != nil {
		return checked, err
	}
	return checked, nil
}

func (c *Checker) checkItem(ctx context.Context, item model.Item, now time.Time) error {
	if item.URL == nil {
		return store.ErrNotFound
	}
	page, err := c.Fetcher.Fetch(ctx, *item.URL)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		status := model.LinkError
		if isDeadFetch(err) || item.LinkStatus == model.LinkDead {
			// A transient failure never turns enrichment's `dead` verdict (or
			// the checker's own) into `error`: it might be the site's bad day.
			status = model.LinkDead
		}
		// No text observed, so the baseline stays where it was.
		return c.Store.ApplyLinkCheck(ctx, item.ID, status, "", now)
	}
	defer func() { _ = page.Close() }()

	text, readable, err := pageText(page)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		status := model.LinkError
		if item.LinkStatus == model.LinkDead {
			status = model.LinkDead
		}
		return c.Store.ApplyLinkCheck(ctx, item.ID, status, "", now)
	}
	observed := ""
	if readable {
		observed = textHash(text)
		// Compare against the last text a check observed; before the first
		// check, enrichment's content_text is the baseline. The observed hash is
		// stored on every readable 2xx so a changed page queues one render, not
		// one every 7 days.
		baseline := item.LastTextHash
		if baseline == "" {
			baseline = textHash(item.ContentText)
		}
		if observed != baseline {
			// The page changed. Queue the scheduled archive re-render rather than
			// rendering here: the archive loop owns retries and the shared daily
			// browser budget, and unchanged pages never reach this branch.
			if err := c.Store.QueueArchiveJob(ctx, item.ID, true); err != nil && !errors.Is(err, store.ErrNotFound) {
				return err
			}
		}
	}
	return c.Store.ApplyLinkCheck(ctx, item.ID, model.LinkOK, observed, now)
}

func isDeadFetch(err error) bool {
	var httpErr *fetch.HTTPError
	if errors.As(err, &httpErr) && httpErr.Dead() {
		return true
	}
	return errors.Is(err, fetch.ErrDeadLink)
}

func textHash(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// pageText extracts the same readable text enrichment stores. readable is false
// for a content type Harbor has no reader for (an image link, say): the page
// answered, so it is alive, but there is no text to compare.
func pageText(page *Page) (text string, readable bool, err error) {
	head := make([]byte, 5)
	n, readErr := io.ReadFull(page.Body, head)
	if readErr != nil && !errors.Is(readErr, io.ErrUnexpectedEOF) && !errors.Is(readErr, io.EOF) {
		return "", false, fmt.Errorf("linkcheck: reading the head: %w", readErr)
	}
	if _, err := page.Body.Seek(0, io.SeekStart); err != nil {
		return "", false, fmt.Errorf("linkcheck: rewinding: %w", err)
	}
	head = head[:n]
	base := page.URL
	if base == nil {
		base = &url.URL{}
	}
	switch {
	case extract.LooksLikePDF(head):
		result, err := pdfResult(page)
		if err != nil {
			return "", true, err
		}
		return result.Text, true, nil
	case extract.IsHTML(page.ContentType):
		result, err := extract.HTML(page.Body, base)
		if err != nil {
			return "", true, err
		}
		return result.Text, true, nil
	case extract.IsDocument(page.ContentType):
		result, err := extract.Document(page.Body, page.ContentType, base)
		if err != nil {
			return "", true, err
		}
		return result.Text, true, nil
	default:
		return "", false, nil
	}
}

func pdfResult(page *Page) (*extract.Result, error) {
	if ra, ok := page.Body.(io.ReaderAt); ok && page.Size > 0 {
		return extract.PDF(ra, page.Size, "")
	}
	raw, err := io.ReadAll(page.Body)
	if err != nil {
		return nil, err
	}
	return extract.PDF(bytes.NewReader(raw), int64(len(raw)), "")
}

// Run is the goroutine: the first pass happens immediately so a restart picks
// up an unfinished day's slice; after that it wakes on the cadence and Pass
// itself decides whether today's run has already happened.
func (c *Checker) Run(ctx context.Context) {
	log := c.log()
	cadence := c.Cadence
	if cadence <= 0 {
		cadence = 5 * time.Minute
	}
	log.Info("link checker started", "cadence", cadence.String())
	defer log.Info("link checker stopped")
	ticker := time.NewTicker(cadence)
	defer ticker.Stop()
	for {
		if checked, err := c.Pass(ctx); err != nil {
			if ctx.Err() != nil {
				return
			}
			log.Error("link check pass failed", "error", shorten(err.Error()), "checked", checked)
		} else if checked > 0 {
			log.Info("link check pass finished", "checked", checked)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func shorten(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 300 {
		return s[:300]
	}
	return s
}

package model

import "time"

// Archive is one item's Worker-rendered snapshot (design.md §7). The bytes live
// in R2 under the keys; the potato stores only the references. Latest copy only.
type Archive struct {
	ItemID          string    `db:"item_id"`
	HTMLKey         string    `db:"html_key"`
	ScreenshotKey   string    `db:"screenshot_key"`
	PDFKey          string    `db:"pdf_key"`
	Bytes           int64     `db:"bytes"`
	HTMLBytes       int64     `db:"html_bytes"`
	ScreenshotBytes int64     `db:"screenshot_bytes"`
	PDFBytes        int64     `db:"pdf_bytes"`
	ContentHash     string    `db:"content_hash"`
	CreatedAt       time.Time `db:"created_at"`
	UpdatedAt       time.Time `db:"updated_at"`
}

// Archive job states. A queued job is due now or waiting out a retry delay; a
// parked job used its attempts and waits for a manual retry or a link-check
// re-render.
const (
	ArchiveQueued = "queued"
	ArchiveDone   = "done"
	ArchiveParked = "parked"
)

// ArchiveJob is one item's pending render request. The Worker is the renderer;
// the job row is the potato's memory of attempts and retry timing, so an
// archive failure is a retryable job and never an item failure.
type ArchiveJob struct {
	ItemID             string
	URL                string
	State              string
	Attempts           int
	NextAttemptAt      *time.Time
	Scheduled          bool
	Generation         int64
	LastError          string
	HTMLRendered       bool
	ScreenshotRendered bool
	CreatedAt          time.Time
	UpdatedAt          time.Time
}

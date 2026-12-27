// Package model holds the shared types every later phase builds on: the rows
// of design.md §7 as Go structs, and the enums that constrain them. There is
// no SQL and no behaviour here; the store owns persistence, and the rules
// (canonicalisation, merge) live in their own packages.
//
// Each field's `db` tag is its column name. A test reads the DDL out of
// docs/design.md and compares, so the structs cannot drift from the schema.
package model

import "time"

// Item is one saved thing: a link, a note, or an upload.
type Item struct {
	Seq         int64   `db:"seq"` // FTS5 rowid; never reused
	ID          string  `db:"id"`  // the public id (uuid)
	URL         *string `db:"url"` // canonical; nil for a pure note
	URLOriginal string  `db:"url_original"`
	Title       string  `db:"title"`
	Note        string  `db:"note"`

	Kind       Kind       `db:"kind"`
	KindSource KindSource `db:"kind_source"`
	Summary    string     `db:"summary"`

	ContentText string `db:"content_text"`
	ContentMD   string `db:"content_md"`
	DetailsJSON string `db:"details_json"`
	OGJSON      string `db:"og_json"`
	CoverFeel   Feel   `db:"cover_feel"` // '' = the seeded fallback draws (phase 15)
	TagsText    string `db:"tags_text"`  // denormalised tag names, for FTS5 only

	// EditedFields is the comma-separated set of fields a person changed by
	// hand; enrichment and re-save leave them alone (phase 16).
	EditedFields string `db:"edited_fields"`
	// CoverSource is ""|"page"|"custom"|"none". CoverKey is the cover-store ref
	// of the person's own picture when CoverSource is "custom".
	CoverSource string `db:"cover_source"`
	CoverKey    string `db:"cover_key"`

	Source    Source `db:"source"`
	ImportRef string `db:"import_ref"`

	// The potato's enrichment queue.
	State          State      `db:"state"`
	Priority       int        `db:"priority"` // 0 interactive, -1 import backlog
	Attempts       int        `db:"attempts"`
	NextAttemptAt  *time.Time `db:"next_attempt_at"`
	LastError      string     `db:"last_error"`
	PromptVersion  string     `db:"prompt_version"`
	ExtractVersion string     `db:"extract_version"`
	ExtractError   string     `db:"extract_error"`
	EnrichedAt     *time.Time `db:"enriched_at"`
	// QueueMode is '' for the normal read, or fetch/summarize for an explicit
	// item-page force (phase 17).
	QueueMode string `db:"queue_mode"`

	TranscriptText      string     `db:"transcript_text"`
	TranscriptState     string     `db:"transcript_state"`
	TranscriptLang      string     `db:"transcript_lang"`
	TranscriptFetchedAt *time.Time `db:"transcript_fetched_at"`

	LinkStatus    string     `db:"link_status"` // ok|dead|error
	LastCheckedAt *time.Time `db:"last_checked_at"`
	// LastTextHash is the sha256 of the extracted text the link checker last
	// observed for this item (phase 11). Enrichment owns content_text and never
	// rewrites it from a check, so this is the comparison baseline that keeps a
	// changed page from queueing a re-render every 7 days.
	LastTextHash string `db:"last_text_hash"`
	// Paywalled is the classifier's judgement that the page is a paywalled
	// teaser or login wall rather than the article (phase 15 classification,
	// surfaced as an amber badge beside link rot in phase 11).
	Paywalled bool       `db:"paywalled"`
	DeletedAt *time.Time `db:"deleted_at"` // nil = live
	// attention_dismissed_at is when a person dismissed this failure from Needs
	// attention (phase 14). NULL = it shows; a retry or a new failure clears it.
	AttentionDismissedAt *time.Time `db:"attention_dismissed_at"`

	// Three clocks: made, last saved (home sorts on it), last edited.
	CreatedAt time.Time `db:"created_at"`
	SavedAt   time.Time `db:"saved_at"`
	UpdatedAt time.Time `db:"updated_at"`
}

// The markers written to prompt_version by a row that was filed without its
// page. They are not prompts — no model ran — which is the point: the API badges
// a row by them and a manual retry clears them (design §6, issues #76, #79).
const (
	// Queue modes for an explicit fetch or summarize (plans/17).
	QueueModeFetch     = "fetch"
	QueueModeSummarize = "summarize"
	// ImageVersion marks a local image item: no model call happened, and the
	// background backlog must not treat it as a note (phase 17).
	ImageVersion = "image.v1"
)

const (
	WallVersion          = "wall.v1"      // the site refused this client (401/403/451)
	DeadVersion          = "dead.v1"      // the page is gone (404/410, or the host no longer resolves)
	NoTextVersion        = "no-text.v1"   // a document was read and had no text layer, or would not open (issue #74)
	TooLargeVersion      = "too-large.v1" // the body was over its cap, which no retry changes (issue #74)
	VideoMetadataVersion = "oembed.v1"    // a video whose page could not be read (design §6, issue #53)
)

// Link statuses: what can be said about a URL's existence, and nothing about its
// contents (design §7).
const (
	LinkOK    = "ok"
	LinkDead  = "dead"
	LinkError = "error"
)

// Walled reports a row filed because the site would not serve it the page —
// refused this client, sent no readable text, or (a video whose page could not
// be read) was filed from its public listing instead. It is the card's amber
// badge and the item page's explanation, and a manual retry clears it.
func (i Item) Walled() bool {
	return i.PromptVersion == WallVersion || i.PromptVersion == VideoMetadataVersion
}

// NoText reports a document that was read and gave up nothing: a scan with no
// text layer, or a file that would not open. It is a badge, not a failure
// (issue #74) — the save is hers and the row is ready.
func (i Item) NoText() bool { return i.PromptVersion == NoTextVersion }

// TooLarge reports a body over its cap — a document past 40 MB, or a page past
// 5 MB. Deterministic, so it is filed rather than retried, and the reason names
// both numbers (issue #74).
func (i Item) TooLarge() bool { return i.PromptVersion == TooLargeVersion }

// Dead reports a link known to be gone. Phase 11's checker owns the verdict
// after enrichment records it, so it can also come back to `ok`.
func (i Item) Dead() bool { return i.LinkStatus == LinkDead }

// Tag is a canonical tag name. Aliases and item links are separate tables.
type Tag struct {
	ID   int64  `db:"id"`
	Name string `db:"name"`
}

// Media is one attachment of an item; the file is shared by sha256.
type Media struct {
	ID           string     `db:"id"`
	ItemID       string     `db:"item_id"`
	Kind         MediaKind  `db:"kind"`
	Filename     string     `db:"filename"`
	ContentType  string     `db:"content_type"`
	Bytes        int64      `db:"bytes"`
	SHA256       string     `db:"sha256"`
	Width        *int       `db:"width"`
	Height       *int       `db:"height"`
	LocalPath    string     `db:"local_path"` // relative to data/media
	R2Key        string     `db:"r2_key"`
	PDFTextState string     `db:"pdf_text_state"`
	DerivedAt    *time.Time `db:"derived_at"`
	CreatedAt    time.Time  `db:"created_at"`
}

// Highlight is a reader highlight anchored by text position, not CSS path.
type Highlight struct {
	ID         string         `db:"id"`
	ItemID     string         `db:"item_id"`
	Quote      string         `db:"quote"`
	Note       string         `db:"note"`
	Color      HighlightColor `db:"color"`
	AnchorJSON string         `db:"anchor_json"`
	Detached   bool           `db:"detached"` // true: could not be re-anchored
	CreatedAt  time.Time      `db:"created_at"`
}

// ImportRun is one import's progress. The canonical URL is the idempotence key,
// so the checkpoint is where the file was read to, not which rows landed: a
// resume skips that many records and lets the merge rule do the rest.
type ImportRun struct {
	ID         string     `db:"id"`
	FileSHA256 string     `db:"file_sha256"`
	State      string     `db:"state"` // running|cancelled|done
	Checkpoint int        `db:"checkpoint"`
	CountsJSON string     `db:"counts_json"`
	StartedAt  time.Time  `db:"started_at"`
	FinishedAt *time.Time `db:"finished_at"`
}

// Space is a Smart Space: auto (rule-driven), saved (explicit query) or
// manual (hand-curated, including Read later).
type Space struct {
	ID        string    `db:"id"`
	Slug      *string   `db:"slug"` // non-nil only for system spaces such as read-later
	Name      string    `db:"name"`
	Kind      SpaceKind `db:"kind"`
	RuleJSON  string    `db:"rule_json"`
	Icon      string    `db:"icon"`     // curated key; '' = folder (phase 14)
	GroupID   *string   `db:"group_id"` // the shelf heading; nil = ungrouped (phase 14)
	CreatedAt time.Time `db:"created_at"`
}

// SpaceGroup is a user-named heading on the Spaces list and the desktop drawer
// (phase 14). The order is Position, then creation.
type SpaceGroup struct {
	ID        string    `db:"id"`
	Name      string    `db:"name"`
	Position  int       `db:"position"`
	CreatedAt time.Time `db:"created_at"`
}

package store

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
)

// A transcript outcome lives on the row: its text is searchable through FTS5,
// its state and language are recorded, and a later fetch replaces the old
// outcome (and removes the old text from the index).
func TestSetTranscriptStoresTheOutcomeAndIndexesTheText(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	item := mustCreate(t, s, ItemInput{ID: "v", URL: ptr("https://www.youtube.com/watch?v=HDKUEXBF3B4"), Title: "A video"})
	at := time.Date(2026, 12, 18, 12, 0, 0, 0, time.UTC)

	got, err := s.SetTranscript(ctx, item.ID, Transcript{
		Text:      "the metric system was a revolution",
		State:     TranscriptOK,
		Lang:      "en",
		FetchedAt: at,
	})
	if err != nil {
		t.Fatalf("SetTranscript: %v", err)
	}
	if got.TranscriptState != TranscriptOK || got.TranscriptLang != "en" || got.TranscriptText != "the metric system was a revolution" {
		t.Errorf("transcript fields = %q %q %q", got.TranscriptState, got.TranscriptLang, got.TranscriptText)
	}
	if got.TranscriptFetchedAt == nil || !got.TranscriptFetchedAt.Equal(at) {
		t.Errorf("transcript_fetched_at = %v, want %v", got.TranscriptFetchedAt, at)
	}
	if hits := ftsHits(t, s, "metric"); len(hits) != 1 {
		t.Errorf("FTS hits for a transcript word = %v, want the video", hits)
	}

	// A later outcome replaces it; the old text leaves the index.
	later := at.Add(31 * 24 * time.Hour)
	got, err = s.SetTranscript(ctx, item.ID, Transcript{State: TranscriptUnavailable, FetchedAt: later})
	if err != nil {
		t.Fatalf("SetTranscript(unavailable): %v", err)
	}
	if got.TranscriptState != TranscriptUnavailable || got.TranscriptText != "" {
		t.Errorf("after unavailable: state=%q text=%q", got.TranscriptState, got.TranscriptText)
	}
	if got.TranscriptFetchedAt == nil || !got.TranscriptFetchedAt.Equal(later) {
		t.Errorf("transcript_fetched_at = %v, want %v", got.TranscriptFetchedAt, later)
	}
	if hits := ftsHits(t, s, "revolution"); len(hits) != 0 {
		t.Errorf("stale transcript text still indexed: %v", hits)
	}
}

func TestSetTranscriptRejectsNonsense(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	item := mustCreate(t, s, ItemInput{ID: "v", URL: ptr("https://youtu.be/HDKUEXBF3B4")})

	if _, err := s.SetTranscript(ctx, item.ID, Transcript{Text: "x", State: "done"}); err == nil {
		t.Error("state \"done\" was accepted")
	}
	if _, err := s.SetTranscript(ctx, item.ID, Transcript{State: TranscriptOK}); err == nil {
		t.Error("ok with no text was accepted")
	}
	after, err := s.GetItem(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.TranscriptState != "" || after.TranscriptText != "" {
		t.Errorf("a rejected write changed the row: %q %q", after.TranscriptState, after.TranscriptText)
	}
}

// The oEmbed rows phase 3 filed without a model pass are the backlog phase 7's
// transcript step re-reads: ready, prompt_version='oembed.v1', oldest first.
// A row the model already read, a parked one and a deleted one are not queued.
func TestQueueVideoTranscriptsRequeuesOnlyFinishedOEmbedVideos(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	base := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	older := mustCreate(t, s, ItemInput{ID: "older", URL: ptr("https://youtu.be/HDKUEXBF3B4"), SavedAt: base.Add(-time.Hour)})
	newer := mustCreate(t, s, ItemInput{ID: "newer", URL: ptr("https://youtu.be/94TqE7ynYWs"), SavedAt: base})
	read := mustCreate(t, s, ItemInput{ID: "read", URL: ptr("https://youtu.be/j0ZZfIz9R1I"), SavedAt: base})
	parked := mustCreate(t, s, ItemInput{ID: "parked", URL: ptr("https://youtu.be/wSwBy9v3eOg"), SavedAt: base})
	deleted := mustCreate(t, s, ItemInput{ID: "deleted", URL: ptr("https://youtu.be/49U3f7eV1AI"), SavedAt: base})

	oembed := func(id string) {
		t.Helper()
		if _, err := s.ApplyVideoMetadata(ctx, id, VideoMetadata{Title: "A video", PromptVersion: "oembed.v1"}); err != nil {
			t.Fatalf("ApplyVideoMetadata(%s): %v", id, err)
		}
	}
	for _, id := range []string{older.ID, newer.ID, deleted.ID} {
		oembed(id)
	}
	if _, _, err := s.ApplyEnrichment(ctx, read.ID, Enrichment{Summary: "done", Kind: "video", PromptVersion: "tag.v1"}); err != nil {
		t.Fatalf("ApplyEnrichment: %v", err)
	}
	if _, err := s.RecordEnrichmentFailure(ctx, parked.ID, "boom", nil); err != nil {
		t.Fatalf("RecordEnrichmentFailure: %v", err)
	}
	if err := s.SoftDeleteItem(ctx, deleted.ID); err != nil {
		t.Fatalf("SoftDeleteItem: %v", err)
	}

	if n, err := s.VideoTranscriptsCount(ctx); err != nil || n != 2 {
		t.Fatalf("VideoTranscriptsCount = %d, %v; want 2", n, err)
	}
	queued, remaining, err := s.QueueVideoTranscripts(ctx, -1, 1)
	if err != nil {
		t.Fatalf("QueueVideoTranscripts: %v", err)
	}
	if queued != 1 || remaining != 1 {
		t.Fatalf("queued %d, remaining %d; want 1 and 1 (oldest first)", queued, remaining)
	}
	got, _ := s.GetItem(ctx, older.ID)
	if got.State != model.StateQueued {
		t.Errorf("older state = %q, want queued", got.State)
	}
	untouched, _ := s.GetItem(ctx, newer.ID)
	if untouched.State != model.StateReady {
		t.Errorf("newer state = %q, want still ready (limited to the oldest)", untouched.State)
	}
	readAfter, _ := s.GetItem(ctx, read.ID)
	if readAfter.State != model.StateReady || readAfter.PromptVersion != "tag.v1" {
		t.Errorf("a model-read row was re-queued: state %q prompt %q", readAfter.State, readAfter.PromptVersion)
	}

	queued2, remaining2, err := s.QueueVideoTranscripts(ctx, -1, 0)
	if err != nil || queued2 != 1 || remaining2 != 0 {
		t.Errorf("second batch = %d queued, %d remaining, %v; want 1 and 0", queued2, remaining2, err)
	}
}

// plans/07 test 5: a phrase in a video's transcript is findable, but it ranks
// below the same phrase in an item's own page text (weight, not exclusion).
func TestTranscriptMatchesRankBelowBodyText(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	body := mustCreate(t, s, ItemInput{
		ID: "body", URL: ptr("https://example.test/zanzibar"), Title: "The protocol",
		ContentText: "the zanzibar protocol is described here at length: " + strings.Repeat("padding words ", 40),
	})
	spoken := mustCreate(t, s, ItemInput{
		ID: "spoken", URL: ptr("https://www.youtube.com/watch?v=HDKUEXBF3B4"), Title: "A talk",
	})
	if _, err := s.SetTranscript(ctx, spoken.ID, Transcript{
		Text: "zanzibar", State: TranscriptOK, Lang: "en", FetchedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	_ = body

	hits, err := s.SearchFTS(ctx, `"zanzibar"`, SearchFilter{}, 10)
	if err != nil {
		t.Fatalf("SearchFTS: %v", err)
	}
	if len(hits) != 2 {
		t.Fatalf("hits = %+v, want both items (the transcript one must be findable)", hits)
	}
	if hits[0].ID != "body" {
		t.Errorf("order = %s, %s; want the body-text match first", hits[0].ID, hits[1].ID)
	}
}

package store

import (
	"context"
	"testing"
	"time"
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

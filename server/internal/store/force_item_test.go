package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
)

func readyFixture(t *testing.T, s *Store, id string) model.Item {
	t.Helper()
	url := "https://example.test/" + id
	item := mustCreate(t, s, ItemInput{ID: id, URL: &url, Title: id})
	if _, _, err := s.ApplyEnrichment(context.Background(), item.ID, Enrichment{
		Kind: model.KindArticle, KindSource: model.KindSourceAI, Summary: "read once",
	}); err != nil {
		t.Fatalf("ApplyEnrichment: %v", err)
	}
	return item
}

func TestForceItemQueuesAReadyRowWithItsMode(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	item := readyFixture(t, s, "a")

	got, changed, err := s.ForceItem(ctx, item.ID, model.QueueModeSummarize)
	if err != nil || !changed {
		t.Fatalf("ForceItem(summarize) = changed %v, err %v", changed, err)
	}
	if got.State != model.StateQueued || got.QueueMode != model.QueueModeSummarize {
		t.Errorf("state/mode = %q/%q, want queued/summarize", got.State, got.QueueMode)
	}
	if got.Priority != 0 || got.Attempts != 0 || got.NextAttemptAt != nil || got.LastError != "" {
		t.Errorf("queue columns = priority %d attempts %d next %v error %q", got.Priority, got.Attempts, got.NextAttemptAt, got.LastError)
	}
	if got.PromptVersion != "" || got.ExtractError != "" {
		t.Errorf("versions kept: prompt %q extract_error %q", got.PromptVersion, got.ExtractError)
	}
	if got.LinkStatus != model.LinkOK || got.LastCheckedAt != nil || got.AttentionDismissedAt != nil {
		t.Errorf("link/attention kept: %q %v %v", got.LinkStatus, got.LastCheckedAt, got.AttentionDismissedAt)
	}
}

func TestForceItemClearsWalledAndDeadMarkers(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	item := readyFixture(t, s, "a")
	if _, err := s.ApplyUnreadable(ctx, item.ID, Unreadable{
		Reason: "the page is gone", Marker: model.DeadVersion, Dead: true,
	}); err != nil {
		t.Fatalf("ApplyUnreadable: %v", err)
	}
	if item, err := s.GetItem(ctx, item.ID); err != nil || item.LinkStatus != model.LinkDead || !item.Dead() {
		t.Fatalf("dead fixture = %+v, %v", item, err)
	}

	got, changed, err := s.ForceItem(ctx, item.ID, model.QueueModeFetch)
	if err != nil || !changed {
		t.Fatalf("ForceItem(fetch) = changed %v, err %v", changed, err)
	}
	if got.State != model.StateQueued || got.QueueMode != model.QueueModeFetch {
		t.Errorf("state/mode = %q/%q", got.State, got.QueueMode)
	}
	if got.PromptVersion != "" || got.LinkStatus != model.LinkOK || got.LastCheckedAt != nil || got.ExtractError != "" {
		t.Errorf("markers survived: prompt %q link %q checked %v error %q", got.PromptVersion, got.LinkStatus, got.LastCheckedAt, got.ExtractError)
	}
}

func TestForceItemRequeuesAFailedRowAndClearsDismissal(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	url := "https://example.test/failed"
	item := mustCreate(t, s, ItemInput{ID: "failed", URL: &url, Title: "failed"})
	if _, err := s.RecordEnrichmentFailure(ctx, item.ID, "the site answered 503", nil); err != nil {
		t.Fatal(err)
	}
	if item, _ := s.GetItem(ctx, item.ID); item.State != model.StateFailed {
		t.Fatalf("fixture state = %q, want failed", item.State)
	}
	got, changed, err := s.ForceItem(ctx, item.ID, model.QueueModeFetch)
	if err != nil || !changed {
		t.Fatalf("ForceItem = changed %v err %v", changed, err)
	}
	if got.State != model.StateQueued || got.Attempts != 0 || got.LastError != "" {
		t.Errorf("failed row after force = %q attempts %d error %q", got.State, got.Attempts, got.LastError)
	}
}

func TestForceItemLeavesQueuedWorkAloneAndRefusesDeleted(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	url := "https://example.test/queued"
	queued := mustCreate(t, s, ItemInput{ID: "queued", URL: &url, Title: "queued"})
	if _, err := s.db.ExecContext(ctx, `UPDATE items SET attempts = 2, priority = -1 WHERE id = ?`, queued.ID); err != nil {
		t.Fatal(err)
	}
	got, changed, err := s.ForceItem(ctx, queued.ID, model.QueueModeFetch)
	if err != nil || changed {
		t.Fatalf("ForceItem(queued) = changed %v err %v, want no-op", changed, err)
	}
	if got.State != model.StateQueued || got.Attempts != 2 || got.Priority != -1 || got.QueueMode != "" {
		t.Errorf("queued row changed: state %q attempts %d priority %d mode %q", got.State, got.Attempts, got.Priority, got.QueueMode)
	}

	ready := readyFixture(t, s, "deleted")
	if err := s.SoftDeleteItem(ctx, ready.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.ForceItem(ctx, ready.ID, model.QueueModeFetch); !errors.Is(err, ErrDeletedItem) {
		t.Errorf("ForceItem(deleted) err = %v, want ErrDeletedItem", err)
	}
	if _, _, err := s.ForceItem(ctx, "missing", model.QueueModeFetch); !errors.Is(err, ErrNotFound) {
		t.Errorf("ForceItem(missing) err = %v, want ErrNotFound", err)
	}
	if _, _, err := s.ForceItem(ctx, ready.ID, "sideways"); err == nil {
		t.Error("ForceItem accepted an unknown mode")
	}
}

func TestQueueModeIsClearedWhenWorkEnds(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	item := readyFixture(t, s, "a")

	if _, _, err := s.ForceItem(ctx, item.ID, model.QueueModeFetch); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordEnrichmentFailure(ctx, item.ID, "retry later", nil); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetItem(ctx, item.ID)
	if got.QueueMode != "" {
		t.Errorf("failure left queue_mode = %q", got.QueueMode)
	}

	if _, _, err := s.ForceItem(ctx, item.ID, model.QueueModeSummarize); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.ApplyEnrichment(ctx, item.ID, Enrichment{Kind: model.KindArticle, Summary: "fresh"}); err != nil {
		t.Fatal(err)
	}
	got, _ = s.GetItem(ctx, item.ID)
	if got.QueueMode != "" {
		t.Errorf("enrichment left queue_mode = %q", got.QueueMode)
	}

	if _, _, err := s.ForceItem(ctx, item.ID, model.QueueModeFetch); err != nil {
		t.Fatal(err)
	}
	next := time.Now().UTC().Add(time.Minute)
	if _, err := s.ApplyUnreadable(ctx, item.ID, Unreadable{Reason: "walled", Marker: model.WallVersion}); err != nil {
		t.Fatal(err)
	}
	_ = next
	got, _ = s.GetItem(ctx, item.ID)
	if got.QueueMode != "" {
		t.Errorf("unreadable left queue_mode = %q", got.QueueMode)
	}
}

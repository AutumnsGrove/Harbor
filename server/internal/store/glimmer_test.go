package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestAGlimmerLinkRoundTripsAndCanBeReplaced(t *testing.T) {
	s := openTestStore(t)
	item := highlightedItem(t, s, highlightMD)
	ctx := context.Background()

	if _, err := s.GlimmerLinkForItem(ctx, item.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("link before saving = %v, want ErrNotFound", err)
	}

	at := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	if err := s.SaveGlimmerLink(ctx, item.ID, "doc-1", "hash-1", at); err != nil {
		t.Fatalf("SaveGlimmerLink: %v", err)
	}
	link, err := s.GlimmerLinkForItem(ctx, item.ID)
	if err != nil {
		t.Fatalf("GlimmerLinkForItem: %v", err)
	}
	if link.ItemID != item.ID || link.DocID != "doc-1" || link.TextHash != "hash-1" || !link.UpdatedAt.Equal(at) {
		t.Errorf("link = %+v", link)
	}

	// A changed extraction gets a new text hash and document; the row follows it.
	later := at.Add(time.Hour)
	if err := s.SaveGlimmerLink(ctx, item.ID, "doc-2", "hash-2", later); err != nil {
		t.Fatalf("SaveGlimmerLink (replace): %v", err)
	}
	link, err = s.GlimmerLinkForItem(ctx, item.ID)
	if err != nil {
		t.Fatalf("GlimmerLinkForItem after replace: %v", err)
	}
	if link.DocID != "doc-2" || link.TextHash != "hash-2" || !link.UpdatedAt.Equal(later) {
		t.Errorf("replaced link = %+v", link)
	}
}

func TestAGlimmerLinkRefusesAnEmptyFieldOrAMissingItem(t *testing.T) {
	s := openTestStore(t)
	item := highlightedItem(t, s, highlightMD)
	ctx := context.Background()
	at := time.Now().UTC()

	for name, err := range map[string]error{
		"no item":     s.SaveGlimmerLink(ctx, "", "doc-1", "hash-1", at),
		"no document": s.SaveGlimmerLink(ctx, item.ID, "  ", "hash-1", at),
		"no hash":     s.SaveGlimmerLink(ctx, item.ID, "doc-1", "", at),
	} {
		if err == nil {
			t.Errorf("%s: SaveGlimmerLink error = nil, want a refusal", name)
		}
	}
	// The foreign key stops a link to an item that is not there.
	if err := s.SaveGlimmerLink(ctx, "no-such-item", "doc-1", "hash-1", at); err == nil {
		t.Error("SaveGlimmerLink for a missing item succeeded, want a foreign-key error")
	}
	if _, err := s.GlimmerLinkForItem(ctx, "no-such-item"); !errors.Is(err, ErrNotFound) {
		t.Errorf("GlimmerLinkForItem(missing) = %v, want ErrNotFound", err)
	}
}

func TestDeletingAnItemRemovesItsGlimmerLink(t *testing.T) {
	s := openTestStore(t)
	item := highlightedItem(t, s, highlightMD)
	ctx := context.Background()
	if err := s.SaveGlimmerLink(ctx, item.ID, "doc-1", "hash-1", time.Now().UTC()); err != nil {
		t.Fatalf("SaveGlimmerLink: %v", err)
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM items WHERE id = ?`, item.ID); err != nil {
		t.Fatalf("delete item: %v", err)
	}
	if _, err := s.GlimmerLinkForItem(ctx, item.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("link after deleting the item = %v, want ErrNotFound", err)
	}
}

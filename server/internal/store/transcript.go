package store

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
)

// Transcript is one caption fetch's stored outcome for a video (phase 7,
// plans/07). State is one of TranscriptOK, TranscriptUnavailable,
// TranscriptError or TranscriptTooLarge; Text is only kept when State is ok.
type Transcript struct {
	Text      string
	State     string
	Lang      string
	FetchedAt time.Time
}

// The values items.transcript_state may hold (design §7); ” means the video
// has never been looked at.
const (
	TranscriptOK          = "ok"
	TranscriptUnavailable = "unavailable"
	TranscriptError       = "error"
	TranscriptTooLarge    = "too_large"
)

// SetTranscript stores a fetch's outcome in one transaction with the row's FTS
// entry: transcript_text is indexed (design §8), so changing it means
// re-inserting the document. FetchedAt defaults to now.
func (s *Store) SetTranscript(ctx context.Context, id string, t Transcript) (model.Item, error) {
	switch t.State {
	case TranscriptOK, TranscriptUnavailable, TranscriptError, TranscriptTooLarge:
	default:
		return model.Item{}, fmt.Errorf("store: %q is not a transcript state", t.State)
	}
	if t.State == TranscriptOK && t.Text == "" {
		// An ok outcome with no text would index nothing and read as a
		// transcript the item does not have.
		return model.Item{}, fmt.Errorf("store: an ok transcript for %s has no text", id)
	}
	fetched := t.FetchedAt.UTC()
	if fetched.IsZero() {
		fetched = time.Now().UTC()
	}

	var out model.Item
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		item, err := getItemTx(ctx, tx, id)
		if err != nil {
			return err
		}
		before := item

		item.TranscriptText = t.Text
		item.TranscriptState = t.State
		item.TranscriptLang = t.Lang
		item.TranscriptFetchedAt = &fetched

		if err := updateItemRow(ctx, tx, item); err != nil {
			return err
		}
		fresh, err := getItemTx(ctx, tx, id)
		if err != nil {
			return err
		}
		if before.DeletedAt == nil {
			if err := ftsDelete(ctx, tx, before); err != nil {
				return err
			}
			if err := ftsInsert(ctx, tx, fresh); err != nil {
				return err
			}
		}
		out = fresh
		return nil
	})
	if err != nil {
		return model.Item{}, err
	}
	return out, nil
}

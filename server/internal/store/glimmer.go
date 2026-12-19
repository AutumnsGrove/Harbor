// Glimmer links: which Glimmer document holds an item's reader text.
//
// The reader's Listen control sends the reader's normalised text to Glimmer,
// which is content-addressed and idempotent, so the link is a memory rather
// than a source of truth: losing it costs one request that resolves the same
// document again. It is keyed by item and carries the text hash it was made
// from, so a re-extraction that changes the text is visible rather than
// silently pointed at the old narration.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// GlimmerLink is one item's remembered Glimmer document.
type GlimmerLink struct {
	ItemID    string
	DocID     string
	TextHash  string
	UpdatedAt time.Time
}

// GlimmerLinkForItem returns the item's link, or ErrNotFound when it has none
// (or the item itself is not there).
func (s *Store) GlimmerLinkForItem(ctx context.Context, itemID string) (GlimmerLink, error) {
	var link GlimmerLink
	var updated string
	err := s.db.QueryRowContext(ctx, `
		SELECT item_id, doc_id, text_hash, updated_at
		FROM glimmer_links WHERE item_id = ?`, itemID).
		Scan(&link.ItemID, &link.DocID, &link.TextHash, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return GlimmerLink{}, ErrNotFound
	}
	if err != nil {
		return GlimmerLink{}, fmt.Errorf("glimmer link for %s: %w", itemID, err)
	}
	at, err := parseStamp(updated)
	if err != nil {
		return GlimmerLink{}, fmt.Errorf("glimmer link for %s: %w", itemID, err)
	}
	link.UpdatedAt = at
	return link, nil
}

// SaveGlimmerLink remembers that docID holds the item's text at textHash,
// replacing an older link for the same item.
func (s *Store) SaveGlimmerLink(ctx context.Context, itemID, docID, textHash string, at time.Time) error {
	itemID, docID, textHash = strings.TrimSpace(itemID), strings.TrimSpace(docID), strings.TrimSpace(textHash)
	if itemID == "" || docID == "" || textHash == "" {
		return errors.New("store: a Glimmer link needs an item, a document and a text hash")
	}
	if _, err := s.db.ExecContext(ctx, `
		INSERT INTO glimmer_links (item_id, doc_id, text_hash, updated_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(item_id) DO UPDATE SET
			doc_id = excluded.doc_id,
			text_hash = excluded.text_hash,
			updated_at = excluded.updated_at`,
		itemID, docID, textHash, Stamp(at)); err != nil {
		return fmt.Errorf("saving glimmer link for %s: %w", itemID, err)
	}
	return nil
}

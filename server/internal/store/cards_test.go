package store

import (
	"context"
	"reflect"
	"strings"
	"testing"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
)

func seedCard(t *testing.T, s *Store, id string) {
	t.Helper()
	url := "https://example.test/" + id
	if _, err := s.CreateItem(context.Background(), ItemInput{
		ID: id, URL: &url, Title: "Title " + id, Note: "note", Summary: "summary",
		ContentText: "the article", ContentMD: "# the article", OGJSON: `{"image":"https://example.test/a.png"}`,
		Tags: []string{"rust"},
	}); err != nil {
		t.Fatal(err)
	}
}

// A card is the whole item apart from its three texts, whichever door reads it.
func TestCardIsTheItemWithoutItsTexts(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	seedCard(t, s, "a")
	exec(t, s, `UPDATE items SET transcript_text = 'spoken', paywalled = 1, cover_key = 'k', queue_mode = 'fetch'`)

	want, err := s.GetItem(ctx, "a")
	if err != nil {
		t.Fatal(err)
	}
	if want.ContentText == "" || want.ContentMD == "" || want.TranscriptText == "" {
		t.Fatal("the fixture needs all three texts")
	}
	want.ContentText, want.ContentMD, want.TranscriptText = "", "", ""

	card, err := s.GetCard(ctx, "a")
	if err != nil || !reflect.DeepEqual(card, want) {
		t.Errorf("GetCard = %+v (%v)\nwant %+v", card, err, want)
	}
	list, err := s.ListItems(ctx, ListOptions{})
	if err != nil || !reflect.DeepEqual(list, []model.Item{want}) {
		t.Errorf("ListItems = %+v (%v)", list, err)
	}
	found, err := s.ItemsByIDs(ctx, []string{"a", "missing"})
	if err != nil || !reflect.DeepEqual(found, map[string]model.Item{"a": want}) {
		t.Errorf("ItemsByIDs = %+v (%v)", found, err)
	}
	if _, err := s.GetCard(ctx, "missing"); err != ErrNotFound {
		t.Errorf("GetCard(missing) = %v, want ErrNotFound", err)
	}
}

// The point of items_card is that a card never reads the row, whose late columns
// sit behind the whole article. A column added to itemColumns but not to the
// index still gives right answers, slowly; this is what notices.
func TestCardReadsStayInTheIndex(t *testing.T) {
	s := openTestStore(t)
	rows, err := s.db.Query(`EXPLAIN QUERY PLAN SELECT ` + cardColumns + fromCards + `WHERE seq IN (1, 2)`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan strings.Builder
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan.WriteString(detail + "\n")
	}
	if !strings.Contains(plan.String(), "USING COVERING INDEX items_card") {
		t.Errorf("a card reads the items table; add the new column to items_card in a migration:\n%s", plan.String())
	}
}

func TestSpaceMemberCountsLeavesOutDeletedItems(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)
	for _, id := range []string{"a", "b", "c"} {
		seedCard(t, s, id)
	}
	var ids []string
	for name, members := range map[string][]string{"two": {"a", "b"}, "gone": {"c"}, "none": nil} {
		space, err := s.CreateSpace(ctx, name, model.SpaceManual, "")
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, space.ID)
		for _, id := range members {
			if err := s.AddSpaceMember(ctx, space.ID, id); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := s.SoftDeleteItem(ctx, "b"); err != nil {
		t.Fatal(err)
	}
	if err := s.SoftDeleteItem(ctx, "c"); err != nil {
		t.Fatal(err)
	}
	counts, err := s.SpaceMemberCounts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	total := 0
	for _, id := range ids {
		one, err := s.SpaceMemberCount(ctx, id)
		if err != nil || one != counts[id] {
			t.Errorf("Space %s: grouped count %d, single count %d (%v)", id, counts[id], one, err)
		}
		total += counts[id]
	}
	if total != 1 {
		t.Errorf("live memberships = %d, want 1", total)
	}
}

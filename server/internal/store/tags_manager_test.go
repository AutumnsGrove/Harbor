package store

import (
	"context"
	"errors"
	"testing"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
)

func tagIdByName(t *testing.T, s *Store, name string) int64 {
	t.Helper()
	var id int64
	if err := s.db.QueryRow(`SELECT id FROM tags WHERE name = ?`, name).Scan(&id); err != nil {
		t.Fatalf("tag %q: %v", name, err)
	}
	return id
}

func ftsMatches(t *testing.T, s *Store, term string) int {
	t.Helper()
	var n int
	if err := s.db.QueryRow(`SELECT count(*) FROM items_fts WHERE items_fts MATCH ?`, term).Scan(&n); err != nil {
		t.Fatalf("fts query %q: %v", term, err)
	}
	return n
}

func seedTagged(t *testing.T, s *Store) {
	t.Helper()
	ctx := context.Background()
	for i, tags := range [][]string{{"js", "web"}, {"js", "systems"}, {"go"}} {
		url := "https://example.test/tag-" + string(rune('a'+i))
		if _, err := s.CreateItem(ctx, ItemInput{
			ID:    "item-" + string(rune('a'+i)),
			URL:   &url,
			Title: "Item",
			Kind:  model.KindArticle,
			Tags:  tags,
		}); err != nil {
			t.Fatalf("CreateItem: %v", err)
		}
	}
}

func TestRenameTagRefreshesTextAndIndex(t *testing.T) {
	s := openTestStore(t)
	seedTagged(t, s)
	ctx := context.Background()

	js := tagIdByName(t, s, "js")
	if _, err := s.RenameTag(ctx, js, "JavaScript "); err != nil {
		t.Fatalf("RenameTag: %v", err)
	}
	if n := ftsMatches(t, s, "javascript"); n != 2 {
		t.Errorf("fts javascript matches = %d, want 2", n)
	}
	if n := ftsMatches(t, s, "js"); n != 0 {
		t.Errorf("fts js still matches %d rows", n)
	}
	item, err := s.GetItem(ctx, "item-a")
	if err != nil {
		t.Fatalf("GetItem: %v", err)
	}
	if item.TagsText != "javascript, web" {
		t.Errorf("tags_text = %q, want javascript, web", item.TagsText)
	}

	// A rename onto a name another tag already holds is refused.
	if _, err := s.RenameTag(ctx, tagIdByName(t, s, "web"), "go"); !errors.Is(err, ErrTagExists) {
		t.Errorf("rename onto existing tag = %v, want ErrTagExists", err)
	}
}

func TestMergeTagMovesItemsAndLeavesAlias(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	for _, in := range []ItemInput{
		{ID: "a", URL: ptr("https://example.test/a"), Title: "A", Kind: model.KindArticle, Tags: []string{"js"}},
		{ID: "b", URL: ptr("https://example.test/b"), Title: "B", Kind: model.KindArticle, Tags: []string{"js", "javascript"}},
		{ID: "c", URL: ptr("https://example.test/c"), Title: "C", Kind: model.KindArticle, Tags: []string{"javascript"}},
	} {
		if _, err := s.CreateItem(ctx, in); err != nil {
			t.Fatalf("CreateItem: %v", err)
		}
	}
	if err := s.MergeTag(ctx, tagIdByName(t, s, "js"), tagIdByName(t, s, "javascript")); err != nil {
		t.Fatalf("MergeTag: %v", err)
	}

	for _, id := range []string{"a", "b", "c"} {
		tags, err := s.TagsForItem(ctx, id)
		if err != nil {
			t.Fatalf("TagsForItem %s: %v", id, err)
		}
		if len(tags) != 1 || tags[0] != "javascript" {
			t.Errorf("%s tags = %v, want [javascript]", id, tags)
		}
	}
	if n := ftsMatches(t, s, "javascript"); n != 3 {
		t.Errorf("fts javascript matches = %d, want 3", n)
	}
	if n := ftsMatches(t, s, "js"); n != 0 {
		t.Errorf("fts js matches = %d, want 0", n)
	}

	// The old spelling resolves to the canonical tag on the next write.
	if _, err := s.SetItemTags(ctx, "a", []string{"js"}, model.TagSourceAI); err != nil {
		t.Fatalf("SetItemTags through alias: %v", err)
	}
	tags, _ := s.TagsForItem(ctx, "a")
	if len(tags) != 1 || tags[0] != "javascript" {
		t.Errorf("after alias write tags = %v, want [javascript]", tags)
	}
	// Merging a tag into itself is refused as a client mistake, not a server one.
	if err := s.MergeTag(ctx, tagIdByName(t, s, "javascript"), tagIdByName(t, s, "javascript")); !errors.Is(err, ErrTagSelfMerge) {
		t.Errorf("self merge = %v, want ErrTagSelfMerge", err)
	}
	// A retried merge (source already gone, target still there) is a successful
	// no-op, so a client retry does not see a 404.
	if err := s.MergeTag(ctx, 999999, tagIdByName(t, s, "javascript")); err != nil {
		t.Errorf("retried merge = %v, want nil no-op", err)
	}
	var alias int64
	if err := s.db.QueryRow(`SELECT tag_id FROM tag_aliases WHERE alias = 'js'`).Scan(&alias); err != nil {
		t.Fatalf("alias js missing: %v", err)
	}
	if alias != tagIdByName(t, s, "javascript") {
		t.Errorf("alias js -> %d, want the javascript id", alias)
	}
}

func TestDeleteTagKeepsItems(t *testing.T) {
	s := openTestStore(t)
	seedTagged(t, s)
	ctx := context.Background()

	js := tagIdByName(t, s, "js")
	if err := s.DeleteTag(ctx, js); err != nil {
		t.Fatalf("DeleteTag: %v", err)
	}
	item, err := s.GetItem(ctx, "item-b")
	if err != nil {
		t.Fatalf("GetItem after tag delete: %v", err)
	}
	if item.TagsText != "systems" {
		t.Errorf("tags_text = %q, want systems", item.TagsText)
	}
	if n := ftsMatches(t, s, "js"); n != 0 {
		t.Errorf("fts js matches = %d, want 0", n)
	}
	if err := s.DeleteTag(ctx, js); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete = %v, want ErrNotFound", err)
	}
}

func TestTagCountsOnlyLiveItems(t *testing.T) {
	s := openTestStore(t)
	seedTagged(t, s)
	ctx := context.Background()
	if err := s.SoftDeleteItem(ctx, "item-a"); err != nil {
		t.Fatalf("SoftDeleteItem: %v", err)
	}
	counts, err := s.TagCounts(ctx)
	if err != nil {
		t.Fatalf("TagCounts: %v", err)
	}
	got := map[string]int{}
	for _, tc := range counts {
		got[tc.Name] = tc.Count
	}
	if got["js"] != 1 || got["go"] != 1 || got["web"] != 0 {
		t.Errorf("counts = %v, want js 1, go 1, web 0", got)
	}
}

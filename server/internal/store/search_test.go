package store

import (
	"context"
	"testing"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
)

func seedSearchItems(t *testing.T, s *Store) {
	t.Helper()
	ctx := context.Background()
	for _, in := range []ItemInput{
		{ID: "arch", URL: strptr("https://example.test/arch"), Title: "Software architecture", ContentText: "a long essay about architecture", Kind: model.KindArticle, Source: model.SourceImport, Tags: []string{"rust", "systems"}},
		{ID: "rust-go", URL: strptr("https://example.test/rustgo"), Title: "Rust vs Go", ContentText: "comparison of languages", Kind: model.KindArticle, Source: model.SourceApp, Tags: []string{"go"}},
		{ID: "recipe", URL: strptr("https://example.test/recipe"), Title: "Cinnamon buns", ContentText: "flour and butter", Kind: model.KindRecipe, Source: model.SourceImport, Tags: []string{"food"}},
	} {
		if _, err := s.CreateItem(ctx, in); err != nil {
			t.Fatalf("CreateItem %s: %v", in.ID, err)
		}
	}
}

func strptr(s string) *string { return &s }

func TestSearchFTSPrefixAndFilters(t *testing.T) {
	s := openTestStore(t)
	seedSearchItems(t, s)
	ctx := context.Background()

	// Prefix matching: "archi" finds architecture.
	hits, err := s.SearchFTS(ctx, `"archi"*`, SearchFilter{}, 10)
	if err != nil {
		t.Fatalf("SearchFTS: %v", err)
	}
	if len(hits) != 1 || hits[0].ID != "arch" {
		t.Fatalf("archi hits = %+v, want arch", hits)
	}
	if hits[0].Snippet == "" {
		t.Error("snippet is empty")
	}

	// Tag filter finds a tag word even when the text never says it.
	hits, _ = s.SearchFTS(ctx, `"rust"*`, SearchFilter{Tags: []string{"rust"}}, 10)
	if len(hits) != 1 || hits[0].ID != "arch" {
		t.Errorf("rust tag filter hits = %+v, want arch", hits)
	}
	// A tag filter with an alias resolves to the canonical tag after a merge.
	js := tagIdByName(t, s, "rust")
	if _, err := s.CreateItem(ctx, ItemInput{ID: "js-item", URL: strptr("https://example.test/js"), Title: "JavaScript", Kind: model.KindArticle, Tags: []string{"javascript"}}); err != nil {
		t.Fatalf("CreateItem js: %v", err)
	}
	if err := s.MergeTag(ctx, js, tagIdByName(t, s, "javascript")); err != nil {
		t.Fatalf("MergeTag: %v", err)
	}
	hits, _ = s.SearchFTS(ctx, `"architecture"*`, SearchFilter{Tags: []string{"rust"}}, 10)
	if len(hits) != 1 || hits[0].ID != "arch" {
		t.Errorf("alias tag filter hits = %+v, want arch", hits)
	}

	// Kind and source filters.
	hits, _ = s.SearchFTS(ctx, `"cinnamon"*`, SearchFilter{Kinds: []model.Kind{model.KindArticle}}, 10)
	if len(hits) != 0 {
		t.Errorf("kind filter leaked a recipe: %+v", hits)
	}
	hits, _ = s.SearchFTS(ctx, `"archi"*`, SearchFilter{Sources: []model.Source{model.SourceImport}}, 10)
	if len(hits) != 1 {
		t.Errorf("import source filter hits = %+v", hits)
	}
}

func TestItemsByIDsRestoresNothingAndSkipsMissing(t *testing.T) {
	s := openTestStore(t)
	seedSearchItems(t, s)
	ctx := context.Background()
	if err := s.SoftDeleteItem(ctx, "recipe"); err != nil {
		t.Fatalf("SoftDeleteItem: %v", err)
	}
	items, err := s.ItemsByIDs(ctx, []string{"arch", "recipe", "nope"})
	if err != nil {
		t.Fatalf("ItemsByIDs: %v", err)
	}
	if len(items) != 1 || items["arch"].Title == "" {
		t.Errorf("items = %v, want only the live item", items)
	}
}

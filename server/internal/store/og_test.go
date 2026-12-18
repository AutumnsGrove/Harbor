package store

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
)

func TestPreserveCoverJSONKeepsAPictureWhenThePageHasNone(t *testing.T) {
	cases := []struct {
		name, old, fresh string
		wantContains     []string
		wantAbsent       []string
	}{
		{
			name:         "an imported cover survives an empty read",
			old:          `{"cover":"https://imported.example/pic.png"}`,
			fresh:        `{}`,
			wantContains: []string{"https://imported.example/pic.png"},
		},
		{
			name:         "an old image survives while new metadata lands",
			old:          `{"image":"https://old.example/pic.png"}`,
			fresh:        `{"title":"A new title","description":"new"}`,
			wantContains: []string{"https://old.example/pic.png", "A new title"},
		},
		{
			name:         "a new image replaces the old picture",
			old:          `{"cover":"https://imported.example/pic.png"}`,
			fresh:        `{"image":"https://new.example/pic.jpg"}`,
			wantContains: []string{"https://new.example/pic.jpg"},
			wantAbsent:   []string{"imported.example"},
		},
		{
			name:         "nothing to keep stays empty",
			old:          `{}`,
			fresh:        `not json`,
			wantContains: []string{},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := preserveCoverJSON(tc.old, tc.fresh)
			for _, want := range tc.wantContains {
				if !strings.Contains(got, want) {
					t.Errorf("got %s, want %q", got, want)
				}
			}
			for _, absent := range tc.wantAbsent {
				if strings.Contains(got, absent) {
					t.Errorf("got %s, did not want %q", got, absent)
				}
			}
			if tc.fresh != "not json" && !json.Valid([]byte(got)) {
				t.Errorf("result is not JSON: %s", got)
			}
		})
	}
}

func TestApplyEnrichmentKeepsTheImportedCover(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	url := "https://example.test/making-friends"
	item := mustCreate(t, s, ItemInput{
		ID: "a", URL: &url, Title: "Making friends",
		OGJSON: `{"cover":"https://thienantran.com/_astro/30-gym-reddit.png"}`,
	})
	got, _, err := s.ApplyEnrichment(ctx, item.ID, Enrichment{
		Kind: model.KindArticle, KindSource: model.KindSourceAI, Summary: "read",
		OGJSON: "{}",
	})
	if err != nil {
		t.Fatalf("ApplyEnrichment: %v", err)
	}
	if !strings.Contains(got.OGJSON, "30-gym-reddit.png") {
		t.Errorf("og_json = %s, want the imported cover kept", got.OGJSON)
	}
}

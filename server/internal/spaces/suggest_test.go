package spaces

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
)

func TestDetectSuggestionsSkipsCoveredRules(t *testing.T) {
	dir := t.TempDir()
	library, err := store.Open(dir)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer library.Close()
	ctx := context.Background()
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)

	// Five recent rust-tagged items; one old rust item outside the window.
	for i := 0; i < 5; i++ {
		u := "https://example.test/rust-" + string(rune('a'+i))
		if _, err := library.CreateItem(ctx, store.ItemInput{
			ID: "rust-" + string(rune('a'+i)), URL: &u, Title: "Rust", Kind: model.KindArticle,
			Tags: []string{"rust"}, SavedAt: now.Add(-24 * time.Hour),
		}); err != nil {
			t.Fatalf("CreateItem: %v", err)
		}
	}
	u := "https://example.test/rust-old"
	if _, err := library.CreateItem(ctx, store.ItemInput{
		ID: "rust-old", URL: &u, Title: "Old", Kind: model.KindArticle,
		Tags: []string{"rust"}, SavedAt: now.AddDate(0, 0, -60),
	}); err != nil {
		t.Fatalf("CreateItem old: %v", err)
	}
	// An existing Space already covers the tag "rust".
	if _, err := library.CreateSpace(ctx, "Rust stuff", model.SpaceAuto, `{"tags_any":["rust"]}`); err != nil {
		t.Fatalf("CreateSpace: %v", err)
	}

	got, err := DetectSuggestions(ctx, library, now)
	if err != nil {
		t.Fatalf("DetectSuggestions: %v", err)
	}
	for _, sg := range got {
		for _, tag := range sg.Rule.TagsAll {
			if tag == "rust" {
				t.Errorf("covered tag rust was suggested: %+v", sg)
			}
		}
	}
	// The article kind is not covered by any Space rule, so it is suggested.
	foundKind := false
	for _, sg := range got {
		if len(sg.Rule.Kinds) == 1 && sg.Rule.Kinds[0] == model.KindArticle {
			foundKind = true
		}
	}
	if !foundKind {
		t.Errorf("expected an article-kind suggestion, got %+v", got)
	}
}

func TestSuggestionLoopDedupeDismissAndAccept(t *testing.T) {
	dir := t.TempDir()
	library, err := store.Open(dir)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer library.Close()
	ctx := context.Background()
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	for i := 0; i < 5; i++ {
		u := "https://example.test/go-" + string(rune('a'+i))
		if _, err := library.CreateItem(ctx, store.ItemInput{
			ID: "go-" + string(rune('a'+i)), URL: &u, Title: "Go", Kind: model.KindArticle,
			Tags: []string{"go"}, SavedAt: now.Add(-2 * time.Hour),
		}); err != nil {
			t.Fatalf("CreateItem: %v", err)
		}
	}
	loop := &Loop{Store: library, Now: func() time.Time { return now }}
	first, err := loop.Pass(ctx)
	if err != nil || first == 0 {
		t.Fatalf("first Pass = %d, %v, want > 0", first, err)
	}
	second, err := loop.Pass(ctx)
	if err != nil || second != 0 {
		t.Errorf("second Pass = %d, %v, want 0 (deduped)", second, err)
	}
	pending, err := library.PendingSuggestions(ctx)
	if err != nil || len(pending) == 0 {
		t.Fatalf("PendingSuggestions = %v, %v", pending, err)
	}
	// Dismiss one: it stays gone on the next pass.
	if err := library.DismissSuggestion(ctx, pending[0].ID); err != nil {
		t.Fatalf("DismissSuggestion: %v", err)
	}
	if again, _ := loop.Pass(ctx); again != 0 {
		t.Errorf("dismissed suggestion reappeared: %d inserted", again)
	}
	// Accept another under the user's name: it becomes an auto Space.
	if len(pending) < 2 {
		t.Fatalf("want at least two suggestions, got %d", len(pending))
	}
	space, err := library.AcceptSuggestion(ctx, pending[1].ID, "My Go Space")
	if err != nil {
		t.Fatalf("AcceptSuggestion: %v", err)
	}
	if space.Name != "My Go Space" || space.Kind != model.SpaceAuto {
		t.Errorf("accepted space = %+v, want an auto Space named My Go Space", space)
	}
	if err := library.DismissSuggestion(ctx, pending[1].ID); err != store.ErrNotFound {
		t.Errorf("dismiss after accept = %v, want ErrNotFound", err)
	}
}

func TestUncoveredPatternBehindCoveredOnesIsStillSuggested(t *testing.T) {
	dir := t.TempDir()
	library, err := store.Open(dir)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer library.Close()
	ctx := context.Background()
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)

	// 11 qualifying tags; the first 10 in count order are covered by Spaces and
	// the 11th must still be suggested.
	for tagIdx := 0; tagIdx < 11; tagIdx++ {
		tag := "tag" + string(rune('a'+tagIdx))
		// Earlier tags get more items so they rank first: 11-i... simply give
		// every tag five items and rely on name order (taa < ...), covering taa..tja.
		for i := 0; i < 5; i++ {
			id := tag + "-" + string(rune('0'+i))
			u := "https://example.test/" + id
			if _, err := library.CreateItem(ctx, store.ItemInput{
				ID: id, URL: &u, Title: id, Kind: model.KindArticle,
				Tags: []string{tag}, SavedAt: now.Add(-time.Hour),
			}); err != nil {
				t.Fatalf("CreateItem %s: %v", id, err)
			}
		}
		if tagIdx < 10 {
			if _, err := library.CreateSpace(ctx, "cover "+tag, model.SpaceAuto,
				`{"tags_any":["`+tag+`"],"kinds":["article"]}`); err != nil {
				t.Fatalf("CreateSpace %s: %v", tag, err)
			}
		}
	}
	got, err := DetectSuggestions(ctx, library, now)
	if err != nil {
		t.Fatalf("DetectSuggestions: %v", err)
	}
	found := false
	for _, sg := range got {
		for _, tag := range sg.Rule.TagsAll {
			if tag == "tagk" {
				found = true
			}
		}
	}
	if !found {
		t.Errorf("uncovered tag tagk was missed behind 10 covered ones: %+v", got)
	}
}

func TestDismissedSuggestionsDoNotConsumeTheCap(t *testing.T) {
	dir := t.TempDir()
	library, err := store.Open(dir)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	defer library.Close()
	ctx := context.Background()
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	for tagIdx := 0; tagIdx < 11; tagIdx++ {
		tag := "tag" + string(rune('a'+tagIdx))
		for i := 0; i < 5; i++ {
			id := tag + "-" + string(rune('0'+i))
			u := "https://example.test/" + id
			if _, err := library.CreateItem(ctx, store.ItemInput{
				ID: id, URL: &u, Title: id, Kind: model.KindArticle,
				Tags: []string{tag}, SavedAt: now.Add(-time.Hour),
			}); err != nil {
				t.Fatalf("CreateItem %s: %v", id, err)
			}
		}
	}
	loop := &Loop{Store: library, Now: func() time.Time { return now }}
	if inserted, err := loop.Pass(ctx); err != nil || inserted != 10 {
		t.Fatalf("first Pass = %d, %v, want 10 (capped)", inserted, err)
	}
	pending, _ := library.PendingSuggestions(ctx)
	for _, sg := range pending {
		if err := library.DismissSuggestion(ctx, sg.ID); err != nil {
			t.Fatalf("DismissSuggestion: %v", err)
		}
	}
	// With the ten dismissed patterns excluded before the cap, the 11th tag (and
	// the previously capped-out article kind) are now suggested instead of being
	// permanently hidden behind the dismissed ones.
	if inserted, err := loop.Pass(ctx); err != nil || inserted != 2 {
		t.Fatalf("second Pass = %d, %v, want 2 (the eleventh tag and the kind)", inserted, err)
	}
	pending, _ = library.PendingSuggestions(ctx)
	foundTag := false
	for _, sg := range pending {
		if strings.Contains(sg.RuleJSON, `"tagk"`) {
			foundTag = true
		}
	}
	if !foundTag {
		t.Errorf("tagk still missing after dismissing the first ten: %+v", pending)
	}
}

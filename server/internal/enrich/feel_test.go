package enrich

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
)

// plans/15-something-to-look-at.md tests first 2: the feel is its own call,
// gated on saves that will draw one, and a failure is never a failed save.

type fakeFeeler struct {
	feel  model.Feel
	err   error
	calls int
	last  FeelInput
}

func (f *fakeFeeler) Feel(_ context.Context, input FeelInput) (model.Feel, error) {
	f.calls++
	f.last = input
	return f.feel, f.err
}

const pageWithImage = `<html><head><title>Pancakes</title>
<meta property="og:site_name" content="Kitchen">
<meta property="og:image" content="https://kitchen.example/cover.jpg">
</head><body><article><h1>Pancakes</h1>
<p>Whisk the starter, egg and milk. Rest, then cook in a hot pan.</p>
</article></body></html>`

func TestProcessAsksForAFeelAndStoresThePick(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	item := createItem(t, s, store.ItemInput{ID: "a", URL: ptr("https://kitchen.example/pancakes"), Title: "Pancakes"})
	f, d, w, em := happyFakes()
	en := newTestEnricher(t, s, f, d, w, em)
	feeler := &fakeFeeler{feel: model.FeelTide}
	en.Feeler = feeler

	if err := en.Process(ctx, item); err != nil {
		t.Fatalf("Process: %v", err)
	}
	if feeler.calls != 1 {
		t.Fatalf("feel calls = %d, want 1 for an imageless save", feeler.calls)
	}
	if !strings.Contains(feeler.last.Text, "Whisk") || feeler.last.Title == "" {
		t.Errorf("feel input = %+v, want the classified page's text", feeler.last)
	}
	enriched, _ := s.GetItem(ctx, item.ID)
	if enriched.CoverFeel != model.FeelTide {
		t.Errorf("cover_feel = %q, want tide", enriched.CoverFeel)
	}
	if enriched.State != model.StateReady {
		t.Errorf("state = %q, want ready", enriched.State)
	}
}

func TestProcessSkipsTheFeelForCoveredTextAndImageSaves(t *testing.T) {
	cases := []struct {
		name     string
		body     string
		kind     model.Kind
		makeItem func(t *testing.T, s *store.Store) model.Item
	}{
		{
			name: "covered article",
			body: pageWithImage,
			kind: model.KindArticle,
		},
		{
			name: "tweet is a text card",
			body: page,
			kind: model.KindTweet,
		},
		{
			name: "image is its own picture",
			body: page,
			kind: model.KindImage,
		},
		{
			name: "note has no page",
			body: page,
			kind: model.KindNote,
			makeItem: func(t *testing.T, s *store.Store) model.Item {
				return createItem(t, s, store.ItemInput{ID: "a", Note: "A thought."})
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := openStore(t)
			var item model.Item
			if tc.makeItem != nil {
				item = tc.makeItem(t, s)
			} else {
				item = createItem(t, s, store.ItemInput{ID: "a", URL: ptr("https://kitchen.example/pancakes"), Title: "Pancakes"})
			}
			f, d, w, em := happyFakes()
			f.body = tc.body
			d.result = Classification{Kind: tc.kind}
			en := newTestEnricher(t, s, f, d, w, em)
			feeler := &fakeFeeler{feel: model.FeelTide}
			en.Feeler = feeler
			if err := en.Process(context.Background(), item); err != nil {
				t.Fatalf("Process: %v", err)
			}
			if feeler.calls != 0 {
				t.Errorf("feel calls = %d, want 0 (nothing to draw a cover for)", feeler.calls)
			}
			after, _ := s.GetItem(context.Background(), item.ID)
			if after.CoverFeel != "" {
				t.Errorf("cover_feel = %q, want empty", after.CoverFeel)
			}
		})
	}
}

func TestProcessSwallowsAFeelFailureAndAStrayAnswer(t *testing.T) {
	for name, feeler := range map[string]*fakeFeeler{
		"error":   {err: errors.New("nova feel: answer chose \"purple\", which is not one of its criteria")},
		"invalid": {feel: model.Feel("purple")},
	} {
		t.Run(name, func(t *testing.T) {
			s := openStore(t)
			ctx := context.Background()
			item := createItem(t, s, store.ItemInput{ID: "a", URL: ptr("https://kitchen.example/pancakes"), Title: "Pancakes"})
			f, d, w, em := happyFakes()
			en := newTestEnricher(t, s, f, d, w, em)
			en.Feeler = feeler
			if err := en.Process(ctx, item); err != nil {
				t.Fatalf("Process returned %v, want nil (a colour must never fail a save)", err)
			}
			after, _ := s.GetItem(ctx, item.ID)
			if after.State != model.StateReady || after.Summary == "" {
				t.Errorf("item not enriched: state %q summary %q", after.State, after.Summary)
			}
			if after.CoverFeel != "" {
				t.Errorf("cover_feel = %q, want empty so the fallback draws", after.CoverFeel)
			}
			if after.Attempts != 0 {
				t.Errorf("attempts = %d, want 0 (no retry spent on a colour)", after.Attempts)
			}
		})
	}
}

func TestProcessNeverOverwritesAPickedFeel(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	item := createItem(t, s, store.ItemInput{ID: "a", URL: ptr("https://kitchen.example/pancakes"), Title: "Pancakes"})
	picked := model.FeelClay
	if _, err := s.UpdateItem(ctx, item.ID, store.ItemPatch{CoverFeel: &picked}); err != nil {
		t.Fatalf("picking a feel: %v", err)
	}
	f, d, w, em := happyFakes()
	en := newTestEnricher(t, s, f, d, w, em)
	en.Feeler = &fakeFeeler{feel: model.FeelTide}
	if err := en.Process(ctx, item); err != nil {
		t.Fatalf("Process: %v", err)
	}
	after, _ := s.GetItem(ctx, item.ID)
	if after.CoverFeel != model.FeelClay {
		t.Errorf("cover_feel = %q, want the hand pick clay preserved", after.CoverFeel)
	}
}

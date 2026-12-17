package main

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/AutumnsGrove/Harbor/server/internal/enrich"
	"github.com/AutumnsGrove/Harbor/server/internal/model"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
)

// plans/15-something-to-look-at.md tests first 6: --dry-run reports the count
// and estimate, writes nothing and calls nothing; the real run writes only the
// selection, stops and reports on a model error.

type fakeFeeler struct {
	feel  model.Feel
	err   error
	calls int
	last  enrich.FeelInput
	fail  func(call int) error
}

func (f *fakeFeeler) Feel(_ context.Context, input enrich.FeelInput) (model.Feel, error) {
	f.calls++
	f.last = input
	if f.fail != nil {
		if err := f.fail(f.calls); err != nil {
			return "", err
		}
	}
	return f.feel, f.err
}

func feelTestStore(t *testing.T) *store.Store {
	t.Helper()
	library, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = library.Close() })
	ctx := context.Background()
	ready := func(in store.ItemInput, og string) {
		t.Helper()
		if _, err := library.CreateItem(ctx, in); err != nil {
			t.Fatalf("CreateItem(%s): %v", in.ID, err)
		}
		if _, _, err := library.ApplyEnrichment(ctx, in.ID, store.Enrichment{
			Kind: model.KindArticle, KindSource: model.KindSourceAI, Summary: "read",
			PromptVersion: "tag.v1", ExtractVersion: "extract.v1", OGJSON: og,
		}); err != nil {
			t.Fatalf("ApplyEnrichment(%s): %v", in.ID, err)
		}
	}
	one, two := "https://example.test/one", "https://example.test/two"
	ready(store.ItemInput{ID: "one", URL: &one, Title: "One", ContentText: "first body"}, "")
	ready(store.ItemInput{ID: "two", URL: &two, Title: "Two", ContentText: "second body"}, "")
	ready(store.ItemInput{ID: "covered", URL: strPtr("https://example.test/c"), Title: "Covered"}, `{"image":"https://cdn.example/c.jpg"}`)
	if err := library.RecordUsage(ctx, store.Usage{
		At: time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC), Surface: "classify",
		RequestedModel: "typesafe/jev-1.16", CostUSD: 0.001,
	}); err != nil {
		t.Fatal(err)
	}
	return library
}

func strPtr(s string) *string { return &s }

func TestFeelDryRunReportsCountAndEstimateAndDoesNothing(t *testing.T) {
	library := feelTestStore(t)
	var out bytes.Buffer
	if err := runFeel(context.Background(), library, nil, feelOptions{DryRun: true}, &out); err != nil {
		t.Fatalf("dry run: %v", err)
	}
	text := out.String()
	for _, want := range []string{
		"would ask which cover 2 item(s) feel like",
		"mean cost per classify call: $0.00100 (1 call(s) recorded)",
		"estimated total for 2: $0.0020",
		"nothing was written and no model was called",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("dry-run output missing %q:\n%s", want, text)
		}
	}
	if n, _ := library.CountNeedingFeel(context.Background()); n != 2 {
		t.Errorf("dry run changed the selection: %d waiting", n)
	}
	// --limit is honoured by the estimate too.
	out.Reset()
	if err := runFeel(context.Background(), library, nil, feelOptions{DryRun: true, Limit: 1}, &out); err != nil {
		t.Fatalf("dry run with limit: %v", err)
	}
	if !strings.Contains(out.String(), "would ask which cover 1 item(s) feel like") || !strings.Contains(out.String(), "estimated total for 1") {
		t.Errorf("limited dry-run output = %s", out.String())
	}
}

func TestFeelRunsOnlyOnTheSelectionAndStopsOnAnError(t *testing.T) {
	library := feelTestStore(t)
	ctx := context.Background()
	feeler := &fakeFeeler{feel: model.FeelTide}
	var out bytes.Buffer
	if err := runFeel(ctx, library, feeler, feelOptions{}, &out); err != nil {
		t.Fatalf("runFeel: %v", err)
	}
	if feeler.calls != 2 {
		t.Errorf("feel calls = %d, want 2 (the covered row is skipped)", feeler.calls)
	}
	if !strings.Contains(out.String(), "asked 2 item(s); wrote 2 cover feel(s)") {
		t.Errorf("output = %s", out.String())
	}
	for _, id := range []string{"one", "two"} {
		item, _ := library.GetItem(ctx, id)
		if item.CoverFeel != model.FeelTide {
			t.Errorf("%s cover_feel = %q, want tide", id, item.CoverFeel)
		}
	}
	if covered, _ := library.GetItem(ctx, "covered"); covered.CoverFeel != "" {
		t.Errorf("covered row got a feel: %q", covered.CoverFeel)
	}
	// A second run has nothing left to ask.
	out.Reset()
	if err := runFeel(ctx, library, feeler, feelOptions{}, &out); err != nil {
		t.Fatalf("second run: %v", err)
	}
	if feeler.calls != 2 || !strings.Contains(out.String(), "no finished item without a picture") {
		t.Errorf("second run output = %s, calls = %d", out.String(), feeler.calls)
	}

	// Error on the second item: the first keeps its pick, the run stops and
	// reports which item failed.
	fresh := feelTestStore(t)
	out.Reset()
	boom := errors.New("nova feel: answer chose \"purple\", which is not one of its criteria")
	failing := &fakeFeeler{feel: model.FeelMoss, fail: func(call int) error {
		if call == 2 {
			return boom
		}
		return nil
	}}
	err := runFeel(ctx, fresh, failing, feelOptions{}, &out)
	if err == nil || !strings.Contains(err.Error(), "stopped at item") || !errors.Is(err, boom) {
		t.Fatalf("runFeel error = %v, want a stopped-at-item wrap of the model error", err)
	}
	if failing.calls != 2 {
		t.Errorf("feel calls = %d, want 2 (stopped after the error)", failing.calls)
	}
	if !strings.Contains(out.String(), "asked 2 item(s); wrote 1 cover feel(s)") {
		t.Errorf("error summary = %s", out.String())
	}
	if n, _ := fresh.CountNeedingFeel(ctx); n != 1 {
		t.Errorf("count after stopped run = %d, want 1 left", n)
	}
}

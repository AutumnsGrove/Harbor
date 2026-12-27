package enrich

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/AutumnsGrove/Harbor/server/internal/anchor"
	"github.com/AutumnsGrove/Harbor/server/internal/extract"
	"github.com/AutumnsGrove/Harbor/server/internal/fetch"
	"github.com/AutumnsGrove/Harbor/server/internal/model"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
	"github.com/AutumnsGrove/Harbor/server/internal/youtube"
)

// plans/03 tests 6–10 and 14–18 at the pipeline level. The fetch, decide,
// chat and embed calls are hand-written fakes with recorded answers; the store
// is real SQLite, because the transaction is part of what is under test.

const page = `<html><head><title>Pancakes</title>
<meta property="og:site_name" content="Kitchen">
<meta property="og:description" content="A use for the discard.">
</head><body><article><h1>Pancakes</h1>
<p>Whisk the starter, egg and milk. Rest, then cook in a hot pan.</p>
</article></body></html>`

var fixedNow = time.Date(2026, 11, 21, 12, 0, 0, 0, time.UTC)

type fakeFetcher struct {
	body        string
	contentType string
	final       *url.URL
	err         error
	calls       int
	lastURL     string
}

func (f *fakeFetcher) Fetch(_ context.Context, rawURL string) (*FetchedPage, error) {
	f.calls++
	f.lastURL = rawURL
	if f.err != nil {
		return nil, f.err
	}
	contentType := f.contentType
	if contentType == "" {
		contentType = "text/html; charset=utf-8"
	}
	return &FetchedPage{Body: strings.NewReader(f.body), URL: f.final, ContentType: contentType}, nil
}

type fakeDecider struct {
	result Classification
	err    error
	calls  int
	last   ClassifyInput
}

func (f *fakeDecider) Decide(_ context.Context, input ClassifyInput) (Classification, error) {
	f.calls++
	f.last = input
	return f.result, f.err
}

type fakeWriter struct {
	result Content
	err    error
	calls  int
	last   ContentInput
}

func (f *fakeWriter) Write(_ context.Context, input ContentInput) (Content, error) {
	f.calls++
	f.last = input
	return f.result, f.err
}

type fakeEmbedder struct {
	vec   []float32
	err   error
	calls int
	last  string
}

func (f *fakeEmbedder) Embed(_ context.Context, text string) ([]float32, error) {
	f.calls++
	f.last = text
	if f.err != nil {
		return nil, f.err
	}
	if f.vec != nil {
		return f.vec, nil
	}
	vec := make([]float32, EmbeddingDims)
	vec[0] = 0.5
	return vec, nil
}

func openStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func ptr(s string) *string { return &s }

func createItem(t *testing.T, s *store.Store, in store.ItemInput) model.Item {
	t.Helper()
	item, err := s.CreateItem(context.Background(), in)
	if err != nil {
		t.Fatalf("CreateItem: %v", err)
	}
	return item
}

func newTestEnricher(t *testing.T, s Store, f *fakeFetcher, d *fakeDecider, w *fakeWriter, em *fakeEmbedder) *Enricher {
	t.Helper()
	en := New(f, d, w, em, s, nil)
	// Production sets these from the adapter's constants; tests use the
	// pipeline's own current versions.
	en.PromptVersion = DefaultPromptVersion
	en.EmbeddingModel = "perplexity/pplx-embed-v1-0.6b"
	en.Now = func() time.Time { return fixedNow }
	return en
}

func happyFakes() (*fakeFetcher, *fakeDecider, *fakeWriter, *fakeEmbedder) {
	final, _ := url.Parse("https://kitchen.example/pancakes")
	return &fakeFetcher{body: page, final: final},
		&fakeDecider{result: Classification{Kind: model.KindRecipe}},
		&fakeWriter{result: Content{
			Title:   "Sourdough pancakes",
			Summary: "Thin, tangy pancakes made from starter discard.",
			Tags:    []string{"Baking", "bread", "bread", " Breakfast "},
		}},
		&fakeEmbedder{}
}

func TestProcessEnrichesALink(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	// A vocabulary to hand the prompt.
	seed := createItem(t, s, store.ItemInput{ID: "seed", Note: "x", Tags: []string{"rust"}})
	if _, err := s.SetItemTags(ctx, seed.ID, []string{"rust"}, model.TagSourceAI); err != nil {
		t.Fatal(err)
	}
	item := createItem(t, s, store.ItemInput{
		ID: "a", URL: ptr("https://kitchen.example/pancakes"), Title: "https://kitchen.example/pancakes",
	})

	f, d, w, em := happyFakes()
	if err := newTestEnricher(t, s, f, d, w, em).Process(ctx, item); err != nil {
		t.Fatalf("Process: %v", err)
	}

	if f.calls != 1 || f.lastURL != "https://kitchen.example/pancakes" {
		t.Errorf("fetch calls = %d, last = %q", f.calls, f.lastURL)
	}
	if d.calls != 1 || !strings.Contains(d.last.Text, "Whisk") {
		t.Errorf("decide input = %+v", d.last)
	}
	if w.calls != 1 || !strings.Contains(strings.Join(w.last.Vocabulary, ","), "rust") {
		t.Errorf("writer input vocabulary = %v", w.last.Vocabulary)
	}

	enriched, err := s.GetItem(ctx, item.ID)
	if err != nil {
		t.Fatalf("GetItem: %v", err)
	}
	if enriched.Kind != model.KindRecipe || enriched.KindSource != model.KindSourceAI {
		t.Errorf("kind = %q/%q, want recipe/ai", enriched.Kind, enriched.KindSource)
	}
	if enriched.Title != "Sourdough pancakes" {
		t.Errorf("title = %q, want the cleaned title", enriched.Title)
	}
	if enriched.Summary != "Thin, tangy pancakes made from starter discard." {
		t.Errorf("summary = %q", enriched.Summary)
	}
	if !strings.Contains(enriched.ContentText, "Whisk") || !strings.Contains(enriched.ContentMD, "Whisk") {
		t.Errorf("text/markdown not written: %q / %q", enriched.ContentText, enriched.ContentMD)
	}
	if enriched.DetailsJSON != "{}" {
		t.Errorf("details_json = %q, want empty for a page with no JSON-LD", enriched.DetailsJSON)
	}
	if !strings.Contains(enriched.OGJSON, "Kitchen") {
		t.Errorf("og_json = %q, want the page's OG metadata", enriched.OGJSON)
	}
	if enriched.State != model.StateReady || enriched.EnrichedAt == nil || enriched.Attempts != 0 {
		t.Errorf("state = %q, enrichedAt = %v, attempts = %d", enriched.State, enriched.EnrichedAt, enriched.Attempts)
	}
	if enriched.PromptVersion != DefaultPromptVersion || enriched.ExtractVersion != DefaultExtractVersion {
		t.Errorf("versions = %q/%q", enriched.PromptVersion, enriched.ExtractVersion)
	}

	tags, err := s.TagsForItem(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(tags) != 3 || tags[0] != "baking" || tags[1] != "bread" || tags[2] != "breakfast" {
		t.Errorf("tags = %v, want normalised and deduplicated", tags)
	}

	modelName, vec, hash, err := s.GetEmbedding(ctx, item.ID)
	if err != nil {
		t.Fatalf("GetEmbedding: %v", err)
	}
	if modelName != "perplexity/pplx-embed-v1-0.6b" || len(vec) != EmbeddingDims {
		t.Errorf("embedding = %q, %d dims", modelName, len(vec))
	}
	if hash != hashOf(em.last) {
		t.Errorf("stored hash does not match the embedding input")
	}
	if !strings.Contains(em.last, "Sourdough pancakes") || !strings.Contains(em.last, "Thin, tangy") {
		t.Errorf("embedding input = %q, want title and summary", em.last)
	}
}

// Issue #154: an imported save's picture is Raindrop's `cover` in og_json, not
// an og:image on the page. A re-read of a page that carries no image keeps that
// cover — and because the row still wears a picture, it buys no painted feel
// and asks the model nothing for one.
func TestProcessKeepsTheImportedPictureWhenThePageHasNone(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	const imported = "https://cdn.example/imported.png"
	item := createItem(t, s, store.ItemInput{
		ID: "a", URL: ptr("https://kitchen.example/gym"), Title: "Making friends at the gym",
		OGJSON: `{"cover":"` + imported + `"}`,
	})

	f, d, w, em := happyFakes()
	en := newTestEnricher(t, s, f, d, w, em)
	feeler := &fakeFeeler{feel: model.FeelTide}
	en.Feeler = feeler
	if err := en.Process(ctx, item); err != nil {
		t.Fatalf("Process: %v", err)
	}

	enriched, err := s.GetItem(ctx, item.ID)
	if err != nil {
		t.Fatalf("GetItem: %v", err)
	}
	if !strings.Contains(enriched.OGJSON, imported) {
		t.Errorf("og_json = %q, want the imported cover kept", enriched.OGJSON)
	}
	if feeler.calls != 0 {
		t.Errorf("feel calls = %d, want 0: the row still wears a picture", feeler.calls)
	}
	if enriched.CoverFeel != "" {
		t.Errorf("cover_feel = %q, want empty", enriched.CoverFeel)
	}
}

// plans/03 test 18: a typed note makes no fetch and no decide call.
func TestProcessANoteSkipsFetchAndClassify(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	item := createItem(t, s, store.ItemInput{ID: "a", Note: "A thought about sourdough."})
	f, d, w, em := happyFakes()
	w.result = Content{Summary: "A note about bread.", Tags: []string{"baking"}}

	if err := newTestEnricher(t, s, f, d, w, em).Process(ctx, item); err != nil {
		t.Fatalf("Process: %v", err)
	}
	if f.calls != 0 {
		t.Errorf("fetch calls = %d for a note, want 0", f.calls)
	}
	if d.calls != 0 {
		t.Errorf("decide calls = %d for a note, want 0", d.calls)
	}
	if w.calls != 1 || em.calls != 1 {
		t.Errorf("writer/embed calls = %d/%d, want 1/1", w.calls, em.calls)
	}
	enriched, _ := s.GetItem(ctx, item.ID)
	if enriched.Kind != model.KindNote {
		t.Errorf("kind = %q, want note", enriched.Kind)
	}
	if enriched.ContentText != "A thought about sourdough." {
		t.Errorf("content_text = %q, want the note", enriched.ContentText)
	}
}

func TestProcessCoercesAnUnknownKind(t *testing.T) {
	s := openStore(t)
	item := createItem(t, s, store.ItemInput{ID: "a", URL: ptr("https://example.com/a")})
	f, d, w, em := happyFakes()
	d.result = Classification{Kind: model.Kind("listicle")}

	if err := newTestEnricher(t, s, f, d, w, em).Process(context.Background(), item); err != nil {
		t.Fatalf("Process: %v", err)
	}
	enriched, _ := s.GetItem(context.Background(), item.ID)
	if enriched.Kind != model.KindArticle {
		t.Errorf("kind = %q, want article for a kind outside the twelve", enriched.Kind)
	}
}

func TestProcessNeverCallsDecideForAManualKind(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	item := createItem(t, s, store.ItemInput{ID: "a", URL: ptr("https://example.com/a")})
	video := model.KindVideo
	if _, err := s.UpdateItem(ctx, item.ID, store.ItemPatch{Kind: &video}); err != nil {
		t.Fatal(err)
	}
	item, _ = s.GetItem(ctx, item.ID)

	f, d, w, em := happyFakes()
	if err := newTestEnricher(t, s, f, d, w, em).Process(ctx, item); err != nil {
		t.Fatalf("Process: %v", err)
	}
	if d.calls != 0 {
		t.Errorf("decide calls = %d for a manual kind, want 0", d.calls)
	}
	enriched, _ := s.GetItem(ctx, item.ID)
	if enriched.Kind != model.KindVideo || enriched.KindSource != model.KindSourceManual {
		t.Errorf("kind = %q/%q, want video/manual", enriched.Kind, enriched.KindSource)
	}
}

// plans/03 test 15: a permanent fetch error makes no model call and is not
// retried. The 404 used to be the example here; #76 files it instead (see
// TestA404FilesTheSaveAsADeadLink), so the example is a 400 from the page.
func TestProcessFailsFastOnAPermanentFetchError(t *testing.T) {
	s := openStore(t)
	item := createItem(t, s, store.ItemInput{ID: "a", URL: ptr("https://example.com/bad")})
	f, d, w, em := happyFakes()
	f.err = &fetch.HTTPError{URL: "https://example.com/bad", Status: 400}

	if err := newTestEnricher(t, s, f, d, w, em).Process(context.Background(), item); err == nil {
		t.Fatal("Process accepted a 400")
	}
	enriched, _ := s.GetItem(context.Background(), item.ID)
	if enriched.State != model.StateFailed || enriched.Attempts != 1 || enriched.NextAttemptAt != nil {
		t.Errorf("after a 400 = state %q, attempts %d, next %v; want terminal", enriched.State, enriched.Attempts, enriched.NextAttemptAt)
	}
	if !strings.Contains(enriched.LastError, "400") {
		t.Errorf("last_error = %q", enriched.LastError)
	}
	if w.calls != 0 || em.calls != 0 {
		t.Errorf("a terminal fetch still wrote: writer %d, embed %d", w.calls, em.calls)
	}
}

func TestProcessSchedulesARetryForA503(t *testing.T) {
	s := openStore(t)
	item := createItem(t, s, store.ItemInput{ID: "a", URL: ptr("https://example.com/a")})
	f, d, w, em := happyFakes()
	f.err = &fetch.HTTPError{URL: "https://example.com/a", Status: 503}

	if err := newTestEnricher(t, s, f, d, w, em).Process(context.Background(), item); err == nil {
		t.Fatal("Process accepted a 503")
	}
	enriched, _ := s.GetItem(context.Background(), item.ID)
	if enriched.State != model.StateQueued || enriched.Attempts != 1 || enriched.NextAttemptAt == nil {
		t.Fatalf("after a 503 = state %q, attempts %d, next %v", enriched.State, enriched.Attempts, enriched.NextAttemptAt)
	}
	if want := fixedNow.Add(15 * time.Minute); !enriched.NextAttemptAt.Equal(want) {
		t.Errorf("next attempt = %v, want %v", enriched.NextAttemptAt, want)
	}
}

func TestTheThirdFailureParksTheItem(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	item := createItem(t, s, store.ItemInput{ID: "a", URL: ptr("https://example.com/a")})
	if _, err := s.RecordEnrichmentFailure(ctx, item.ID, "first", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordEnrichmentFailure(ctx, item.ID, "second", nil); err != nil {
		t.Fatal(err)
	}
	item, _ = s.GetItem(ctx, item.ID)
	if item.Attempts != 2 {
		t.Fatalf("attempts = %d, want 2", item.Attempts)
	}

	f, d, w, em := happyFakes()
	f.err = &fetch.HTTPError{URL: "https://example.com/a", Status: 503}
	if err := newTestEnricher(t, s, f, d, w, em).Process(ctx, item); err == nil {
		t.Fatal("Process accepted a third failure")
	}
	enriched, _ := s.GetItem(ctx, item.ID)
	if enriched.Attempts != MaxAttempts || enriched.State != model.StateFailed || enriched.NextAttemptAt != nil {
		t.Errorf("third failure = attempts %d, state %q, next %v; want terminal", enriched.Attempts, enriched.State, enriched.NextAttemptAt)
	}
}

func TestTooManyTagsIsARetryNotAPartialWrite(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	item := createItem(t, s, store.ItemInput{ID: "a", URL: ptr("https://example.com/a")})
	f, d, w, em := happyFakes()
	w.result.Tags = make([]string, 31)
	for i := range w.result.Tags {
		w.result.Tags[i] = "tag" + string(rune('a'+i))
	}

	if err := newTestEnricher(t, s, f, d, w, em).Process(ctx, item); err == nil {
		t.Fatal("31 tags were accepted")
	}
	enriched, _ := s.GetItem(ctx, item.ID)
	if enriched.Summary != "" || enriched.ContentText != "" {
		t.Errorf("a failed pass wrote a partial row: %+v", enriched)
	}
	if enriched.Attempts != 1 || enriched.State != model.StateQueued {
		t.Errorf("state = %q, attempts = %d; want a queued retry", enriched.State, enriched.Attempts)
	}
}

func TestAWrongSizedEmbeddingFailsTheJob(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	item := createItem(t, s, store.ItemInput{ID: "a", URL: ptr("https://example.com/a")})
	f, d, w, em := happyFakes()
	em.vec = make([]float32, 100)

	if err := newTestEnricher(t, s, f, d, w, em).Process(ctx, item); err == nil {
		t.Fatal("a 100-dimension vector was accepted")
	}
	if _, _, _, err := s.GetEmbedding(ctx, item.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("a bad vector was stored: %v", err)
	}
	enriched, _ := s.GetItem(ctx, item.ID)
	if enriched.State != model.StateFailed || enriched.Attempts != 1 {
		t.Errorf("state = %q, attempts = %d; want a terminal failure", enriched.State, enriched.Attempts)
	}
}

func TestProcessSkipsAnUnchangedReadyItem(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	item := createItem(t, s, store.ItemInput{ID: "a", Note: "x"})
	enriched, _, err := s.ApplyEnrichment(ctx, item.ID, store.Enrichment{
		Kind: model.KindNote, KindSource: model.KindSourceAI,
		Summary: "done", PromptVersion: DefaultPromptVersion, ExtractVersion: DefaultExtractVersion,
	})
	if err != nil {
		t.Fatal(err)
	}

	f, d, w, em := happyFakes()
	if err := newTestEnricher(t, s, f, d, w, em).Process(ctx, enriched); err != nil {
		t.Fatalf("Process: %v", err)
	}
	if f.calls+d.calls+w.calls+em.calls != 0 {
		t.Errorf("an unchanged ready item made calls: fetch %d, decide %d, write %d, embed %d",
			f.calls, d.calls, w.calls, em.calls)
	}
}

func TestPromptDriftReenriches(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	item := createItem(t, s, store.ItemInput{ID: "a", Note: "x"})
	enriched, _, err := s.ApplyEnrichment(ctx, item.ID, store.Enrichment{
		Kind: model.KindNote, KindSource: model.KindSourceAI,
		Summary: "old prompt", PromptVersion: "tag.v0", ExtractVersion: DefaultExtractVersion,
	})
	if err != nil {
		t.Fatal(err)
	}
	f, d, w, em := happyFakes()
	w.result = Content{Summary: "new prompt", Tags: []string{"go"}}
	if err := newTestEnricher(t, s, f, d, w, em).Process(ctx, enriched); err != nil {
		t.Fatalf("Process: %v", err)
	}
	if w.calls != 1 {
		t.Errorf("writer calls = %d, want the item re-enriched", w.calls)
	}
	after, _ := s.GetItem(ctx, item.ID)
	if after.Summary != "new prompt" || after.PromptVersion != DefaultPromptVersion {
		t.Errorf("after re-enrichment = %q / %q", after.Summary, after.PromptVersion)
	}
}

func TestRetryDelayAddsUpToAboutAnHour(t *testing.T) {
	if got := RetryDelay(1); got != 15*time.Minute {
		t.Errorf("RetryDelay(1) = %v", got)
	}
	if got := RetryDelay(2); got != 45*time.Minute {
		t.Errorf("RetryDelay(2) = %v", got)
	}
	if total := RetryDelay(1) + RetryDelay(2); total != time.Hour {
		t.Errorf("the retry budget is %v, want about an hour", total)
	}
}

func TestNonHTMLIsTerminal(t *testing.T) {
	s := openStore(t)
	item := createItem(t, s, store.ItemInput{ID: "a", URL: ptr("https://example.com/a.pdf")})
	f, d, w, em := happyFakes()
	f.contentType = "application/pdf"

	if err := newTestEnricher(t, s, f, d, w, em).Process(context.Background(), item); err == nil {
		t.Fatal("a PDF was accepted by the HTML extractor")
	}
	enriched, _ := s.GetItem(context.Background(), item.ID)
	if enriched.State != model.StateFailed || enriched.NextAttemptAt != nil {
		t.Errorf("PDF failure = state %q, next %v; want terminal until phase 6", enriched.State, enriched.NextAttemptAt)
	}
}

// A pipeline built without the adapter's constants must fail visibly rather
// than store a vector under a guessed model name.
func TestAnUnconfiguredPipelineFailsLoudly(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	item := createItem(t, s, store.ItemInput{ID: "a", Note: "x"})
	f, d, w, em := happyFakes()
	unconfigured := New(f, d, w, em, s, nil)

	if err := unconfigured.Process(ctx, item); err == nil {
		t.Fatal("an unconfigured pipeline accepted an item")
	}
	after, _ := s.GetItem(ctx, item.ID)
	if after.State != model.StateFailed || !strings.Contains(after.LastError, "configured") {
		t.Errorf("state = %q, last_error = %q; want a visible configuration failure", after.State, after.LastError)
	}
	if w.calls != 0 || em.calls != 0 {
		t.Errorf("an unconfigured pipeline made calls: write %d, embed %d", w.calls, em.calls)
	}
}

// --- the video fallback -----------------------------------------------------
//
// Spike S8 and the potato's first real drain: 371 of 421 YouTube saves failed
// with Google's /sorry/ wall. A video whose page cannot be read is still a video
// with a title, a channel and a still, and the item should be filed from those
// rather than parked as a failure.

type fakeVideos struct {
	meta  youtube.Metadata
	err   error
	calls int
	last  string
}

func (f *fakeVideos) Metadata(_ context.Context, rawURL string) (youtube.Metadata, error) {
	f.calls++
	f.last = rawURL
	if f.err != nil {
		return youtube.Metadata{}, f.err
	}
	return f.meta, nil
}

func blockedFetcher() *fakeFetcher {
	return &fakeFetcher{err: fmt.Errorf("%w: https://www.google.com/sorry/index", fetch.ErrBlocked)}
}

// The wall costs the title nothing, and it must not cost a model call: there is
// no text to summarise and phase 7 will redo the item with a transcript.
func TestProcessFilesAWalledVideoFromPublicMetadata(t *testing.T) {
	s := openStore(t)
	f, d, w, em := blockedFetcher(), &fakeDecider{}, &fakeWriter{}, &fakeEmbedder{}
	en := newTestEnricher(t, s, f, d, w, em)
	videos := &fakeVideos{meta: youtube.Metadata{
		VideoID:   "dQw4w9WgXcQ",
		Title:     "Never Gonna Give You Up",
		Author:    "Rick Astley",
		Thumbnail: "https://i.ytimg.com/vi/dQw4w9WgXcQ/hqdefault.jpg",
	}}
	en.Videos = videos

	item := createItem(t, s, store.ItemInput{
		ID: "video", URL: ptr("https://www.youtube.com/watch?v=dQw4w9WgXcQ"),
		Title: "https://www.youtube.com/watch?v=dQw4w9WgXcQ", Source: model.SourceImport,
	})
	if err := en.Process(context.Background(), item); err != nil {
		t.Fatalf("Process: %v", err)
	}

	after, err := s.GetItem(context.Background(), item.ID)
	if err != nil {
		t.Fatalf("GetItem: %v", err)
	}
	if after.State != model.StateReady {
		t.Errorf("state = %q, want ready: the item is usable", after.State)
	}
	if after.Kind != model.KindVideo || after.KindSource != model.KindSourceDefault {
		t.Errorf("kind = %q/%q, want video from the URL", after.Kind, after.KindSource)
	}
	if after.Title != "Never Gonna Give You Up" {
		t.Errorf("title = %q, want the video's own", after.Title)
	}
	if after.PromptVersion != VideoMetadataVersion {
		t.Errorf("prompt version = %q, want %q: no prompt ran", after.PromptVersion, VideoMetadataVersion)
	}
	if !strings.Contains(after.ExtractError, "could not be read") {
		t.Errorf("extract_error = %q, want the page's failure kept", after.ExtractError)
	}
	if !strings.Contains(after.DetailsJSON, `"author":["Rick Astley"]`) ||
		!strings.Contains(after.DetailsJSON, "hqdefault.jpg") ||
		!strings.Contains(after.DetailsJSON, `"type":"VideoObject"`) {
		t.Errorf("details = %s, want the channel, the still and the type", after.DetailsJSON)
	}
	if after.Summary != "" {
		t.Errorf("summary = %q, want none: no model read this item", after.Summary)
	}

	// The point of the fallback: it costs nothing.
	if d.calls+w.calls+em.calls != 0 {
		t.Errorf("model calls = decide %d, write %d, embed %d; want none", d.calls, w.calls, em.calls)
	}
	if tags, err := s.TagsForItem(context.Background(), item.ID); err != nil || len(tags) != 0 {
		t.Errorf("tags = %v, %v; want none invented", tags, err)
	}
}

// A walled page that still parses to nothing is the same outcome as a walled
// page: there is nothing to summarise.
func TestProcessFilesAVideoWhosePageHasNoText(t *testing.T) {
	s := openStore(t)
	f := &fakeFetcher{body: `<html><head><title>YouTube</title></head><body></body></html>`}
	en := newTestEnricher(t, s, f, &fakeDecider{}, &fakeWriter{}, &fakeEmbedder{})
	en.Videos = &fakeVideos{meta: youtube.Metadata{VideoID: "dQw4w9WgXcQ", Title: "A video"}}

	item := createItem(t, s, store.ItemInput{
		ID: "empty", URL: ptr("https://youtu.be/dQw4w9WgXcQ"), Source: model.SourceImport,
	})
	if err := en.Process(context.Background(), item); err != nil {
		t.Fatalf("Process: %v", err)
	}
	after, err := s.GetItem(context.Background(), item.ID)
	if err != nil {
		t.Fatalf("GetItem: %v", err)
	}
	if after.State != model.StateReady || after.Title != "A video" {
		t.Errorf("item = %q %q, want it ready with the video's title", after.State, after.Title)
	}
}

// A video with no page text and no metadata has nothing to read: it must not be
// handed to the model as an empty string, and the row keeps the page's reason.
func TestProcessDoesNotSendAnEmptyVideoToTheModel(t *testing.T) {
	s := openStore(t)
	f := &fakeFetcher{body: `<html><body></body></html>`}
	d, w, em := &fakeDecider{}, &fakeWriter{}, &fakeEmbedder{}
	en := newTestEnricher(t, s, f, d, w, em)
	en.Videos = &fakeVideos{err: errors.New("oEmbed answered 404")}

	item := createItem(t, s, store.ItemInput{
		ID: "empty-video", URL: ptr("https://www.youtube.com/watch?v=dQw4w9WgXcQ"), Source: model.SourceImport,
	})
	if err := en.Process(context.Background(), item); err == nil {
		t.Fatal("a video with nothing to read was reported as enriched")
	}
	if d.calls+w.calls+em.calls != 0 {
		t.Errorf("model calls = decide %d, write %d, embed %d; want none", d.calls, w.calls, em.calls)
	}
	after, err := s.GetItem(context.Background(), item.ID)
	if err != nil {
		t.Fatalf("GetItem: %v", err)
	}
	// Which of the two reasons is kept depends on the endpoint: its own when it
	// answered, the page's when it did not (see the two tests above). What must
	// never happen is a model call on an empty string.
	if after.State == model.StateReady {
		t.Errorf("state = %q, want the item left for a retry", after.State)
	}
	if after.LastError == "" {
		t.Error("last_error is empty; the item does not say why it is not enriched")
	}
}

// Everything else behaves exactly as before: a non-video failure is a failure,
// and the video endpoint is not even asked.
func TestProcessKeepsTheFailureForANonVideo(t *testing.T) {
	s := openStore(t)
	en := newTestEnricher(t, s, blockedFetcher(), &fakeDecider{}, &fakeWriter{}, &fakeEmbedder{})
	videos := &fakeVideos{}
	en.Videos = videos

	item := createItem(t, s, store.ItemInput{
		ID: "article", URL: ptr("https://example.com/walled"), Source: model.SourceImport,
	})
	if err := en.Process(context.Background(), item); err == nil {
		t.Fatal("a walled article was reported as enriched")
	}
	if videos.calls != 0 {
		t.Errorf("the video endpoint was asked %d times for an article", videos.calls)
	}
}

// A definitive answer from the endpoint — this id has nothing — parks the item:
// no retry will change a deleted video.
func TestProcessFailsAVideoTheEndpointHasNoMetadataFor(t *testing.T) {
	s := openStore(t)
	en := newTestEnricher(t, s, blockedFetcher(), &fakeDecider{}, &fakeWriter{}, &fakeEmbedder{})
	en.Videos = &fakeVideos{err: fmt.Errorf("%w: oEmbed answered 404", youtube.ErrNoMetadata)}

	item := createItem(t, s, store.ItemInput{
		ID: "gone", URL: ptr("https://www.youtube.com/watch?v=dQw4w9WgXcQ"), Source: model.SourceImport,
	})
	if err := en.Process(context.Background(), item); err == nil {
		t.Fatal("a video with no metadata was reported as enriched")
	}
	after, err := s.GetItem(context.Background(), item.ID)
	if err != nil {
		t.Fatalf("GetItem: %v", err)
	}
	if after.State != model.StateFailed {
		t.Errorf("state = %q, want failed: the endpoint answered definitively", after.State)
	}
	if after.NextAttemptAt != nil {
		t.Errorf("next attempt = %v, want none", after.NextAttemptAt)
	}
	if !strings.Contains(after.LastError, "404") {
		t.Errorf("last_error = %q, want the reason", after.LastError)
	}
}

// A transport error or a rate limit is the endpoint being busy, not the video
// being gone — that keeps the retry schedule, on every hook. A burst of 371
// retries against a keyless endpoint is exactly when a 429 happens.
func TestProcessRetriesWhenTheMetadataEndpointIsBusy(t *testing.T) {
	tests := []struct {
		name string
		body string // page the fetcher returns; "" means the fetch itself fails
	}{
		{"the page was blocked", ""},
		{"the page carried no text", `<html><body></body></html>`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := openStore(t)
			fetcher := blockedFetcher()
			if tc.body != "" {
				fetcher = &fakeFetcher{body: tc.body}
			}
			en := newTestEnricher(t, s, fetcher, &fakeDecider{}, &fakeWriter{}, &fakeEmbedder{})
			en.Videos = &fakeVideos{err: errors.New("youtube: oEmbed: context deadline exceeded")}

			item := createItem(t, s, store.ItemInput{
				ID: "busy", URL: ptr("https://www.youtube.com/watch?v=dQw4w9WgXcQ"), Source: model.SourceImport,
			})
			if err := en.Process(context.Background(), item); err == nil {
				t.Fatal("a busy endpoint was reported as enriched")
			}
			after, err := s.GetItem(context.Background(), item.ID)
			if err != nil {
				t.Fatalf("GetItem: %v", err)
			}
			if after.State != model.StateQueued {
				t.Errorf("state = %q, want queued: the endpoint was busy, not definitive", after.State)
			}
			if after.NextAttemptAt == nil {
				t.Error("next_attempt_at is nil; the row will never be tried again")
			}
		})
	}
}

// A Markdown page is read as a document rather than refused: the body becomes
// text and Markdown, its front matter becomes the cover and the date, and the
// item reaches ready (issue #73).
func TestProcessEnrichesAMarkdownPage(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	item := createItem(t, s, store.ItemInput{
		ID: "a", URL: ptr("https://gwern.net/blog/2026/make-me-care"), Title: "First, Make Me Care",
	})

	f, d, w, em := happyFakes()
	final, _ := url.Parse("https://gwern.net/blog/2026/make-me-care")
	f.final = final
	f.contentType = "text/markdown; charset=utf-8"
	f.body = "---\ntitle: 'First, Make Me Care'\ndescription: \"Writing advice about hooks.\"\nthumbnail: /img/thinkingface.jpg\ncreated: 2026-01-14\n---\n\nVenice built a maritime empire from a city that could not feed itself.\n"

	if err := newTestEnricher(t, s, f, d, w, em).Process(ctx, item); err != nil {
		t.Fatalf("Process: %v", err)
	}

	enriched, err := s.GetItem(ctx, item.ID)
	if err != nil {
		t.Fatalf("GetItem: %v", err)
	}
	if enriched.State != model.StateReady {
		t.Fatalf("state = %q (%s), want ready", enriched.State, enriched.LastError)
	}
	if !strings.Contains(enriched.ContentText, "maritime empire") {
		t.Errorf("content_text = %q, want the document body", enriched.ContentText)
	}
	if !strings.Contains(enriched.OGJSON, "https://gwern.net/img/thinkingface.jpg") {
		t.Errorf("og_json = %q, want the cover resolved against the page", enriched.OGJSON)
	}
	if d.calls != 1 || !strings.Contains(d.last.Text, "maritime empire") {
		t.Errorf("decide input = %+v, want the document body", d.last)
	}
	if w.calls != 1 || !strings.Contains(w.last.Text, "maritime empire") {
		t.Errorf("writer input = %+v", w.last)
	}
	if len(enriched.ContentText) == 0 {
		t.Error("no text was stored for a readable document")
	}
}

// A plain text file is a document too; it used to be handed to the HTML parser.
func TestProcessEnrichesAPlainTextPage(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	item := createItem(t, s, store.ItemInput{
		ID: "a", URL: ptr("https://example.test/notes.txt"), Title: "notes.txt",
	})

	f, d, w, em := happyFakes()
	f.contentType = "text/plain; charset=utf-8"
	f.body = "A plain text file, not Markdown.\n\nIt has paragraphs and no metadata.\n"

	if err := newTestEnricher(t, s, f, d, w, em).Process(ctx, item); err != nil {
		t.Fatalf("Process: %v", err)
	}
	enriched, _ := s.GetItem(ctx, item.ID)
	if enriched.State != model.StateReady {
		t.Fatalf("state = %q (%s), want ready", enriched.State, enriched.LastError)
	}
	if !strings.Contains(enriched.ContentText, "It has paragraphs") {
		t.Errorf("content_text = %q", enriched.ContentText)
	}
	if enriched.OGJSON != "" && strings.Contains(enriched.OGJSON, "image") {
		t.Errorf("og_json invented a cover for a text file: %q", enriched.OGJSON)
	}
}

// A video whose owner disabled embedding answers 401 or 403 — the video plays
// fine, the endpoint just will not describe it. Retiring the item for that loses
// a real save with a real URL, so it is filed ready from the title it already has
// (issue #79).
func TestProcessFilesARefusedVideoFromItsSavedTitle(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	const savedTitle = "Medieval Cat Laws - Laws for your Medieval Cat - YouTube"

	en := newTestEnricher(t, s, blockedFetcher(), &fakeDecider{}, &fakeWriter{}, &fakeEmbedder{})
	en.Videos = &fakeVideos{err: fmt.Errorf("%w: oEmbed answered 401 for jD3b1s-s9bk", youtube.ErrRefused)}

	item := createItem(t, s, store.ItemInput{
		ID: "refused", URL: ptr("https://m.youtube.com/watch?v=jD3b1s-s9bk&ra=m"),
		Title: savedTitle, Source: model.SourceImport,
	})
	if err := en.Process(ctx, item); err != nil {
		t.Fatalf("Process: %v", err)
	}

	after, err := s.GetItem(ctx, item.ID)
	if err != nil {
		t.Fatalf("GetItem: %v", err)
	}
	if after.State != model.StateReady {
		t.Fatalf("state = %q (%s), want ready: the video exists", after.State, after.LastError)
	}
	if after.Kind != model.KindVideo {
		t.Errorf("kind = %q, want video", after.Kind)
	}
	if after.Title != savedTitle {
		t.Errorf("title = %q, want the saved one kept", after.Title)
	}
	if !strings.Contains(after.ExtractError, "refuses") {
		t.Errorf("extract_error = %q, want the refusal and what is missing", after.ExtractError)
	}
	if !strings.Contains(after.ExtractError, "no summary or tags") {
		t.Errorf("extract_error = %q, want it to say what the item does not have", after.ExtractError)
	}
	if after.LastError != "" || after.Attempts != 0 || after.NextAttemptAt != nil {
		t.Errorf("failure columns not cleared: last=%q attempts=%d next=%v", after.LastError, after.Attempts, after.NextAttemptAt)
	}
	if after.PromptVersion != VideoMetadataVersion {
		t.Errorf("prompt version = %q, want %q: no prompt ran", after.PromptVersion, VideoMetadataVersion)
	}
}

// The page can be readable enough to carry an og:title and still have no article.
// A refusal then prefers the page's own title over the saved one, and keeps its
// cover.
func TestProcessFilesARefusedVideoFromItsPageTitle(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	f := &fakeFetcher{body: `<html><head>
		<meta property="og:title" content="Medieval Cat Laws">
		<meta property="og:image" content="https://i.ytimg.com/vi/jD3b1s-s9bk/hqdefault.jpg">
	</head><body></body></html>`}

	en := newTestEnricher(t, s, f, &fakeDecider{}, &fakeWriter{}, &fakeEmbedder{})
	en.Videos = &fakeVideos{err: fmt.Errorf("%w: oEmbed answered 403 for jD3b1s-s9bk", youtube.ErrRefused)}

	item := createItem(t, s, store.ItemInput{
		ID: "page", URL: ptr("https://www.youtube.com/watch?v=jD3b1s-s9bk"),
		Title: "https://www.youtube.com/watch?v=jD3b1s-s9bk",
	})
	if err := en.Process(ctx, item); err != nil {
		t.Fatalf("Process: %v", err)
	}
	after, err := s.GetItem(ctx, item.ID)
	if err != nil {
		t.Fatalf("GetItem: %v", err)
	}
	if after.State != model.StateReady {
		t.Fatalf("state = %q (%s), want ready", after.State, after.LastError)
	}
	if after.Title != "Medieval Cat Laws" {
		t.Errorf("title = %q, want the page's own", after.Title)
	}
	if !strings.Contains(after.DetailsJSON, "hqdefault.jpg") {
		t.Errorf("details = %s, want the page's cover kept", after.DetailsJSON)
	}
}

// A refusal with nothing to file it under is an honest failure: no title from the
// page, no metadata, and a saved title that is only the URL.
func TestProcessFailsARefusedVideoWithNoTitleToFileItUnder(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	const rawURL = "https://www.youtube.com/watch?v=jD3b1s-s9bk"

	en := newTestEnricher(t, s, blockedFetcher(), &fakeDecider{}, &fakeWriter{}, &fakeEmbedder{})
	en.Videos = &fakeVideos{err: fmt.Errorf("%w: oEmbed answered 401 for jD3b1s-s9bk", youtube.ErrRefused)}

	item := createItem(t, s, store.ItemInput{ID: "bare", URL: ptr(rawURL), Title: rawURL})
	if err := en.Process(ctx, item); err == nil {
		t.Fatal("a refused video with no title was accepted")
	}
	after, err := s.GetItem(ctx, item.ID)
	if err != nil {
		t.Fatalf("GetItem: %v", err)
	}
	if after.State != model.StateFailed || after.NextAttemptAt != nil {
		t.Errorf("state = %q next = %v, want a terminal failure", after.State, after.NextAttemptAt)
	}
	if !strings.Contains(after.LastError, "refused") || !strings.Contains(after.LastError, "no title") {
		t.Errorf("last_error = %q, want it to say why nothing was filed", after.LastError)
	}
}

// The reason fields are shown in the UI and stored in extract_error, so the bound
// has to be the bound — ellipsis included — and the cut has to land on a rune.
// Review on #89 found this: detail[:max-1] + "…" is three bytes of ellipsis, so
// the result was max+2, and a byte cut can split a multi-byte rune.
func TestShortenIsBoundedAndValidUTF8(t *testing.T) {
	if got := shorten(nil, 120); got != "" {
		t.Errorf("shorten(nil) = %q, want empty", got)
	}
	if got := shorten(errors.New("  short  "), 120); got != "short" {
		t.Errorf("shorten(short) = %q, want it trimmed and unchanged", got)
	}
	// Exactly at the bound is left alone: no ellipsis for a string that fits.
	exact := strings.Repeat("a", 120)
	if got := shorten(errors.New(exact), 120); got != exact {
		t.Errorf("shorten(exact) changed a string that fits: %d bytes", len(got))
	}

	for _, tc := range []struct {
		name string
		body string
		max  int
	}{
		{"ascii over the bound", strings.Repeat("a", 200), 120},
		{"two-byte runes", strings.Repeat("é", 100), 120},
		{"three-byte runes", strings.Repeat("→", 100), 120},
		{"four-byte runes", strings.Repeat("😀", 100), 120},
		{"a tiny bound", strings.Repeat("é", 10), 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := shorten(errors.New(tc.body), tc.max)
			if len(got) > tc.max {
				t.Errorf("length = %d, want at most %d: %q", len(got), tc.max, got)
			}
			if !utf8.ValidString(got) {
				t.Errorf("not valid UTF-8: %q", got)
			}
			// A bound too small for the ellipsis cannot say it was cut; it still
			// respects the bound.
			if tc.max > len("…") && !strings.HasSuffix(got, "…") {
				t.Errorf("%q does not say it was cut", got)
			}
		})
	}
}

// A failure is one log line, and the level is the outcome. Before #80 a single
// failed item wrote three lines at two levels — "video metadata unavailable",
// "enrichment failed", then "enrichment item failed" — so eleven parked rows read
// as an error storm in `docker logs`.
func TestOneFailureWritesOneLine(t *testing.T) {
	cases := []struct {
		name  string
		err   error
		level string
	}{
		// A dead link no longer parks (issue #76), so the parked case is a page
		// that answered with something retrying cannot fix and that is not a
		// refusal: a 400 from the page itself.
		{"parked", &fetch.HTTPError{URL: "https://example.com/bad", Status: 400}, "INFO"},
		{"retrying", &fetch.HTTPError{URL: "https://example.com/a", Status: 503}, "WARN"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := openStore(t)
			var logged bytes.Buffer
			f, d, w, em := happyFakes()
			f.err = tc.err
			en := newTestEnricher(t, s, f, d, w, em)
			en.Log = slog.New(slog.NewJSONHandler(&logged, nil))

			item := createItem(t, s, store.ItemInput{ID: "one", URL: ptr("https://example.com/x")})
			if err := en.Process(context.Background(), item); err == nil {
				t.Fatal("Process accepted a failing fetch")
			}

			lines := nonEmptyLines(logged.String())
			if len(lines) != 1 {
				t.Fatalf("logged %d lines for one failure, want 1:\n%s", len(lines), logged.String())
			}
			if !strings.Contains(lines[0], `"level":"`+tc.level+`"`) {
				t.Errorf("level = %s, want %s: %s", lineLevel(lines[0]), tc.level, lines[0])
			}
			if !strings.Contains(lines[0], item.ID) {
				t.Errorf("the line does not say which item: %s", lines[0])
			}
			if strings.Contains(lines[0], "enrichment item failed") {
				t.Errorf("the loop still logs its own copy: %s", lines[0])
			}
		})
	}
}

func nonEmptyLines(s string) []string {
	lines := []string{}
	for _, line := range strings.Split(s, "\n") {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, line)
		}
	}
	return lines
}

func lineLevel(line string) string {
	const key = `"level":"`
	start := strings.Index(line, key)
	if start < 0 {
		return ""
	}
	rest := line[start+len(key):]
	if end := strings.IndexByte(rest, '"'); end >= 0 {
		return rest[:end]
	}
	return ""
}

// A cancelled run is not the item's failure. Review on #91 found that a dead
// context still scheduled a retry, claimed it in the log, and counted as failed —
// and the store write it needed failed for the same reason, so the row was
// unchanged while the log said otherwise (CLAUDE.md's class).
func TestProcessDoesNotRecordACancelledRun(t *testing.T) {
	s := openStore(t)
	ctx, cancel := context.WithCancel(context.Background())
	var logged bytes.Buffer

	f, d, w, em := happyFakes()
	f.err = context.Canceled
	en := newTestEnricher(t, s, f, d, w, em)
	en.Log = slog.New(slog.NewJSONHandler(&logged, nil))

	item := createItem(t, s, store.ItemInput{ID: "one", URL: ptr("https://example.com/x")})
	cancel()

	if err := en.Process(ctx, item); err == nil {
		t.Fatal("Process accepted a cancelled run")
	}

	after, err := s.GetItem(context.Background(), item.ID)
	if err != nil {
		t.Fatalf("GetItem: %v", err)
	}
	if after.Attempts != item.Attempts {
		t.Errorf("attempts = %d, want %d: an interrupted item is not charged a try", after.Attempts, item.Attempts)
	}
	if after.NextAttemptAt != nil {
		t.Errorf("next attempt = %v, want none: nothing was scheduled", after.NextAttemptAt)
	}
	if after.LastError != "" {
		t.Errorf("last_error = %q, want nothing recorded", after.LastError)
	}
	if after.State != item.State {
		t.Errorf("state = %q, want %q unchanged", after.State, item.State)
	}

	for _, line := range nonEmptyLines(logged.String()) {
		if strings.Contains(line, "a retry is scheduled") || strings.Contains(line, "parked the item") {
			t.Errorf("a cancelled run claimed an outcome: %s", line)
		}
		if lineLevel(line) == "ERROR" {
			t.Errorf("a cancelled run logged an error: %s", line)
		}
	}
}

// A page that refuses this client is not a failed save (issue #76, design §6):
// the row is filed from what the save already carried, badged by its marker,
// and no model is asked to invent a summary from a title alone.
func TestA403FilesTheSaveInsteadOfFailingIt(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	item := createItem(t, s, store.ItemInput{
		ID: "a", URL: ptr("https://www.nytimes.com/2026/11/01/thing.html"),
		Title: "The Thing", Note: "from the train",
	})
	f, d, w, em := happyFakes()
	f.err = &fetch.HTTPError{URL: "https://www.nytimes.com/2026/11/01/thing.html", Status: 403}

	if err := newTestEnricher(t, s, f, d, w, em).Process(ctx, item); err != nil {
		t.Fatalf("Process: %v", err)
	}
	if d.calls+w.calls+em.calls != 0 {
		t.Errorf("a walled save cost model calls: decide %d, write %d, embed %d", d.calls, w.calls, em.calls)
	}

	after, err := s.GetItem(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.State != model.StateReady {
		t.Errorf("state = %q, want ready: a wall is not a failure", after.State)
	}
	if after.PromptVersion != WallVersion {
		t.Errorf("prompt_version = %q, want %q (the marker the badge reads)", after.PromptVersion, WallVersion)
	}
	if !strings.Contains(after.ExtractError, "403") {
		t.Errorf("extract_error = %q, want the reason it is thin", after.ExtractError)
	}
	if after.Title != "The Thing" || after.Note != "from the train" {
		t.Errorf("row = %q / %q, want the save's own title and note kept", after.Title, after.Note)
	}
	if after.LinkStatus != "ok" {
		t.Errorf("link_status = %q; a wall is not a dead link", after.LinkStatus)
	}
	if after.Summary != "" {
		t.Errorf("summary = %q, want none: no text was read", after.Summary)
	}

	failed, err := s.FailedItems(ctx, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(failed) != 0 {
		t.Errorf("FailedItems = %v, want the walled save out of Needs attention", failed)
	}
}

// The page being gone is the other no that is not a failure: the link is dead,
// and `link_status` is where phase 11 checks that verdict later.
func TestA404FilesTheSaveAsADeadLink(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	item := createItem(t, s, store.ItemInput{
		ID: "a", URL: ptr("https://example.com/gone"), Title: "Something I saved",
	})
	f, d, w, em := happyFakes()
	f.err = &fetch.HTTPError{URL: "https://example.com/gone", Status: 404}

	if err := newTestEnricher(t, s, f, d, w, em).Process(ctx, item); err != nil {
		t.Fatalf("Process: %v", err)
	}
	after, err := s.GetItem(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.State != model.StateReady || after.LinkStatus != "dead" {
		t.Errorf("state/link = %q/%q, want ready/dead", after.State, after.LinkStatus)
	}
	if after.PromptVersion != DeadVersion {
		t.Errorf("prompt_version = %q, want %q", after.PromptVersion, DeadVersion)
	}
	if after.LastCheckedAt == nil {
		t.Error("last_checked_at is nil, want when we found out")
	}
	if after.Title != "Something I saved" {
		t.Errorf("title = %q, want the saved title kept", after.Title)
	}
}

// A host that no longer resolves is the page being gone, not a bad URL.
func TestAHostThatDoesNotResolveIsADeadLink(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	item := createItem(t, s, store.ItemInput{ID: "a", URL: ptr("https://gone.example/a"), Title: "Gone"})
	f, d, w, em := happyFakes()
	f.err = fmt.Errorf("%w: gone.example", fetch.ErrDeadLink)

	if err := newTestEnricher(t, s, f, d, w, em).Process(ctx, item); err != nil {
		t.Fatalf("Process: %v", err)
	}
	after, _ := s.GetItem(ctx, item.ID)
	if after.State != model.StateReady || after.LinkStatus != "dead" {
		t.Errorf("state/link = %q/%q, want ready/dead", after.State, after.LinkStatus)
	}
}

// A 429 is a promise about later, so it gets the long budget: 15 m, 45 m, 3 h,
// 12 h, and only then parked. Verified against a fake clock, not a comment
// (issue #76).
func Test429GetsItsOwnLongerRetryBudget(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	item := createItem(t, s, store.ItemInput{ID: "a", URL: ptr("https://example.com/a")})

	now := fixedNow
	f, d, w, em := happyFakes()
	f.err = &fetch.HTTPError{URL: "https://example.com/a", Status: 429}
	en := newTestEnricher(t, s, f, d, w, em)
	en.Now = func() time.Time { return now }

	for i, want := range []time.Duration{15 * time.Minute, 45 * time.Minute, 3 * time.Hour, 12 * time.Hour} {
		if err := en.Process(ctx, item); err == nil {
			t.Fatalf("attempt %d: a 429 was reported as success", i+1)
		}
		current, err := s.GetItem(ctx, item.ID)
		if err != nil {
			t.Fatal(err)
		}
		if current.State != model.StateQueued || current.NextAttemptAt == nil {
			t.Fatalf("after attempt %d = state %q, next %v; want a scheduled retry",
				i+1, current.State, current.NextAttemptAt)
		}
		if got := current.NextAttemptAt.Sub(now); got != want {
			t.Errorf("attempt %d scheduled %v ahead, want %v", i+1, got, want)
		}
		now = now.Add(want)
		item = current
	}

	if err := en.Process(ctx, item); err == nil {
		t.Fatal("the fifth 429 was reported as success")
	}
	parked, err := s.GetItem(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if parked.State != model.StateFailed || parked.NextAttemptAt != nil {
		t.Errorf("after five tries = state %q, next %v; want parked with the reason kept",
			parked.State, parked.NextAttemptAt)
	}
	if !strings.Contains(parked.LastError, "429") {
		t.Errorf("last_error = %q, want the 429 kept", parked.LastError)
	}
}

// The same longer budget must not leak to a broken answer: a 503 is still three
// tries over about an hour.
func Test503KeepsTheThreeTryBudget(t *testing.T) {
	if got := RetryDelay(1) + RetryDelay(2); got != time.Hour {
		t.Errorf("broken budget = %v, want an hour", got)
	}
	if retriesRateLimited(&fetch.HTTPError{Status: 503}) {
		t.Error("a 503 was given the rate-limit budget")
	}
	if !retriesRateLimited(&fetch.HTTPError{Status: 429}) {
		t.Error("a 429 lost its rate-limit budget")
	}
}

// --- documents (issue #74) ------------------------------------------------

// pdfFetcher serves a real PDF from the extractor's own testdata, so the
// pipeline meets bytes a PDF parser accepts rather than a shape invented here.
func pdfFetcher(t *testing.T, fixture, contentType, rawURL string) *fakeFetcher {
	t.Helper()
	body, err := os.ReadFile(filepath.Join("..", "extract", "testdata", fixture))
	if err != nil {
		t.Fatalf("fixture %s: %v", fixture, err)
	}
	final, _ := url.Parse(rawURL)
	return &fakeFetcher{body: string(body), contentType: contentType, final: final}
}

// A PDF with a text layer is an ordinary document now: the text reaches the
// model and the item is enriched, rather than parked in Needs attention with
// "content type application/pdf is not HTML".
func TestAPDFWithATextLayerIsReadAndEnriched(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	it := createItem(t, s, store.ItemInput{ID: "a", URL: ptr("https://arxiv.org/pdf/1706.03762")})

	// The content type is deliberately wrong: a CDN that labels a paper
	// application/octet-stream still hands over a document, and the bytes decide.
	f := pdfFetcher(t, "text-page.pdf", "application/octet-stream", "https://arxiv.org/pdf/1706.03762")
	d, w, em := &fakeDecider{result: Classification{Kind: model.KindPaper}},
		&fakeWriter{result: Content{Title: "Attention Is All You Need", Summary: "A paper.", Tags: []string{"ml"}}},
		&fakeEmbedder{}

	if err := newTestEnricher(t, s, f, d, w, em).Process(ctx, it); err != nil {
		t.Fatalf("Process: %v", err)
	}
	if d.calls != 1 || w.calls != 1 {
		t.Fatalf("model calls: decide %d, write %d; a readable document should reach both", d.calls, w.calls)
	}
	if !strings.Contains(d.last.Text, "Attention is") && !strings.Contains(d.last.Text, "Attention is All") {
		t.Errorf("the classifier did not see the document's text: %q", d.last.Text)
	}

	after, err := s.GetItem(ctx, it.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.State != model.StateReady {
		t.Errorf("state = %q, want ready", after.State)
	}
	if after.PromptVersion == NoTextVersion {
		t.Error("a readable document was badged as having no text")
	}
	if after.ContentText == "" {
		t.Error("the document's text was not stored, so it can never be searched")
	}
}

// A scan is the case issue #74 splits out: it is not a failure and it is not
// worth a model call — the model would write a summary of a title. The row is
// filed ready, titled, badged, and left for the OCR path (#99).
func TestAScannedPDFIsFiledNotFailedAndCostsNothing(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	it := createItem(t, s, store.ItemInput{ID: "a", URL: ptr("https://example.com/scanned-report.pdf")})

	f := pdfFetcher(t, "scan-page.pdf", "application/pdf", "https://example.com/scanned-report.pdf")
	_, d, w, em := happyFakes()

	if err := newTestEnricher(t, s, f, d, w, em).Process(ctx, it); err != nil {
		t.Fatalf("Process: %v", err)
	}
	if d.calls+w.calls+em.calls != 0 {
		t.Errorf("a scan cost model calls: decide %d, write %d, embed %d", d.calls, w.calls, em.calls)
	}

	after, err := s.GetItem(ctx, it.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.State != model.StateReady {
		t.Errorf("state = %q, want ready: a scan is not a failed save", after.State)
	}
	if after.PromptVersion != NoTextVersion {
		t.Errorf("prompt_version = %q, want %q (the marker the badge reads)", after.PromptVersion, NoTextVersion)
	}
	if !strings.Contains(after.ExtractError, "no text layer") {
		t.Errorf("extract_error = %q, want the reason it is thin", after.ExtractError)
	}
	if after.ExtractError != "" && strings.Contains(after.ExtractError, "issue #99") == false {
		t.Error("the row should say where OCR will pick it up")
	}
	if after.Title == "" || after.Title == *after.URL {
		t.Errorf("title = %q, want the document's own name", after.Title)
	}
	failed, err := s.FailedItems(ctx, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(failed) != 0 {
		t.Errorf("FailedItems = %v, want the scan out of Needs attention", failed)
	}
}

// A PDF that will not open is the same shape as a scan: her save, nothing to
// read in it, and a reason that names what happened.
func TestAnUnreadablePDFIsFiledWithItsReason(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	it := createItem(t, s, store.ItemInput{ID: "a", URL: ptr("https://example.com/broken.pdf")})

	final, _ := url.Parse("https://example.com/broken.pdf")
	f := &fakeFetcher{body: "%PDF-1.5\n1 0 obj\n<< /Type /Catalog", contentType: "application/pdf", final: final}
	_, d, w, em := happyFakes()

	if err := newTestEnricher(t, s, f, d, w, em).Process(ctx, it); err != nil {
		t.Fatalf("Process: %v", err)
	}
	after, err := s.GetItem(ctx, it.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.State != model.StateReady || after.PromptVersion != NoTextVersion {
		t.Errorf("state/marker = %q/%q, want ready/%s", after.State, after.PromptVersion, NoTextVersion)
	}
	if !strings.Contains(after.ExtractError, "could not be read") {
		t.Errorf("extract_error = %q, want the parse failure named", after.ExtractError)
	}
	if d.calls != 0 {
		t.Error("an unreadable document was sent to the model anyway")
	}
}

// A document past its cap is the last shape that used to park in Needs
// attention forever: no retry makes a 52 MB file smaller, so the row is filed
// with the numbers that refused it (issue #74).
func TestADocumentOverTheCapIsFiledWithTheNumbers(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	it := createItem(t, s, store.ItemInput{ID: "a", URL: ptr("https://cdn.example/big-report.pdf")})

	f, d, w, em := happyFakes()
	f.err = fmt.Errorf("%w: %d bytes declared, cap %d", fetch.ErrTooLarge, 52<<20, 40<<20)

	if err := newTestEnricher(t, s, f, d, w, em).Process(ctx, it); err != nil {
		t.Fatalf("Process: %v", err)
	}
	if d.calls+w.calls+em.calls != 0 {
		t.Errorf("an over-cap fetch cost model calls: decide %d, write %d, embed %d", d.calls, w.calls, em.calls)
	}
	after, err := s.GetItem(ctx, it.ID)
	if err != nil {
		t.Fatal(err)
	}
	if after.State != model.StateReady || after.PromptVersion != TooLargeVersion {
		t.Errorf("state/marker = %q/%q, want ready/%s", after.State, after.PromptVersion, TooLargeVersion)
	}
	// Both numbers, so the next reader does not have to guess which cap applied.
	if !strings.Contains(after.ExtractError, "54525952") || !strings.Contains(after.ExtractError, "41943040") {
		t.Errorf("extract_error = %q, want the size and the cap", after.ExtractError)
	}
	failed, err := s.FailedItems(ctx, 50)
	if err != nil {
		t.Fatal(err)
	}
	if len(failed) != 0 {
		t.Errorf("FailedItems = %v, want the over-cap row out of Needs attention", failed)
	}
}

// plans/08 — the re-extraction hook. When a re-enrichment writes new reader
// text, the item's highlights are re-placed against it in the same pass: one
// whose sentence survives keeps its place under the new version hash, and one
// whose sentence changed is marked detached.
func TestReenrichmentReanchorsHighlights(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	item := createItem(t, s, store.ItemInput{
		ID: "a", URL: ptr("https://kitchen.example/pancakes"), Title: "https://kitchen.example/pancakes",
	})
	f, d, w, em := happyFakes()
	en := newTestEnricher(t, s, f, d, w, em)
	if err := en.Process(ctx, item); err != nil {
		t.Fatalf("Process: %v", err)
	}
	first, err := s.GetItem(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if first.ContentMD == "" {
		t.Fatal("the first enrichment wrote no markdown")
	}

	const quote = "Rest, then cook in a hot pan."
	if !strings.Contains(extract.RenderReader(first.ContentMD).Text, quote) {
		t.Fatalf("fixture quote is not in the extracted text %q", extract.RenderReader(first.ContentMD).Text)
	}
	h, err := s.CreateHighlight(ctx, item.ID, store.HighlightInput{Quote: quote, Color: model.ColorAmber, Lang: "en"})
	if err != nil {
		t.Fatalf("CreateHighlight: %v", err)
	}
	if h.Detached {
		t.Fatal("fixture highlight was born detached")
	}

	// Age the prompt version so the next Process re-enriches, and give the
	// page a new opening paragraph above the sentence.
	aged := agePrompt(t, s, first)
	f.body = `<html><head><title>Pancakes</title></head><body><article><h1>Pancakes</h1>
<p>Every Saturday morning the whole house woke to the smell of batter and coffee, and nobody stayed in bed for long once the pan was hot on the stove.</p>
<p>Whisk the starter, egg and milk. Rest, then cook in a hot pan.</p>
</article></body></html>`
	if err := en.Process(ctx, aged); err != nil {
		t.Fatalf("re-Process: %v", err)
	}

	second, err := s.GetItem(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if second.ContentMD == first.ContentMD {
		t.Fatalf("the re-enrichment wrote the same markdown; fixture did not change the page\n%s", second.ContentMD)
	}
	reader := extract.RenderReader(second.ContentMD)
	got, err := s.Highlight(ctx, h.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Detached {
		t.Fatal("a highlight whose sentence survived an insert above was detached")
	}
	a, err := anchor.Parse([]byte(got.AnchorJSON))
	if err != nil {
		t.Fatal(err)
	}
	if a.TextHash != reader.Hash {
		t.Fatalf("anchor version = %q, want the new extraction's %q", a.TextHash, reader.Hash)
	}
	view := store.ResolveHighlights(reader.Text, []model.Highlight{got})[0]
	if !view.Matched || string([]rune(reader.Text)[view.Start:view.End]) != quote {
		t.Fatalf("the highlight no longer sits on its sentence after re-enrichment: %+v", view)
	}

	// Now the sentence itself changes: the highlight detaches rather than
	// landing on some other sentence.
	agedAgain := agePrompt(t, s, second)
	f.body = `<html><head><title>Pancakes</title></head><body><article><h1>Pancakes</h1>
<p>Every Saturday morning the whole house woke to the smell of batter and coffee, and nobody stayed in bed for long once the pan was hot on the stove.</p>
<p>Whisk the starter, egg and milk. Serve them straight away with butter.</p>
</article></body></html>`
	if err := en.Process(ctx, agedAgain); err != nil {
		t.Fatalf("third Process: %v", err)
	}
	got, err = s.Highlight(ctx, h.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.Detached {
		t.Fatal("a highlight whose sentence changed stayed attached")
	}
}

// agePrompt rewrites the item as ready under an older prompt version, and
// returns the row as the queue would read it, so the next Process re-enriches
// it without losing what the extraction wrote.
func agePrompt(t *testing.T, s *store.Store, item model.Item) model.Item {
	t.Helper()
	if _, _, err := s.ApplyEnrichment(context.Background(), item.ID, store.Enrichment{
		Kind:           item.Kind,
		KindSource:     item.KindSource,
		Title:          item.Title,
		Summary:        item.Summary,
		ContentText:    item.ContentText,
		ContentMD:      item.ContentMD,
		DetailsJSON:    item.DetailsJSON,
		OGJSON:         item.OGJSON,
		PromptVersion:  "tag.v0",
		ExtractVersion: item.ExtractVersion,
	}); err != nil {
		t.Fatalf("ageing the prompt version: %v", err)
	}
	aged, err := s.GetItem(context.Background(), item.ID)
	if err != nil {
		t.Fatalf("reading the aged item: %v", err)
	}
	return aged
}

func TestProcessStoresTheClassifierPaywalledFlag(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	item := createItem(t, s, store.ItemInput{
		ID: "pay", URL: ptr("https://kitchen.example/pancakes"), Title: "https://kitchen.example/pancakes",
	})
	f, d, w, em := happyFakes()
	d.result.Paywalled = true
	if err := newTestEnricher(t, s, f, d, w, em).Process(ctx, item); err != nil {
		t.Fatalf("Process: %v", err)
	}
	got, err := s.GetItem(ctx, item.ID)
	if err != nil || !got.Paywalled {
		t.Fatalf("paywalled = %v, err %v; want true from the classify answer", got.Paywalled, err)
	}
}

func TestReReadOfManualKindKeepsTheStoredPaywalledFlag(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	item := createItem(t, s, store.ItemInput{
		ID: "manual-pay", URL: ptr("https://kitchen.example/pancakes"), Title: "https://kitchen.example/pancakes",
	})
	f, d, w, em := happyFakes()
	d.result.Paywalled = true
	if err := newTestEnricher(t, s, f, d, w, em).Process(ctx, item); err != nil {
		t.Fatalf("first Process: %v", err)
	}
	manual := model.KindArticle
	if _, err := s.UpdateItem(ctx, item.ID, store.ItemPatch{Kind: &manual}); err != nil {
		t.Fatalf("UpdateItem(manual kind): %v", err)
	}
	stored, _ := s.GetItem(ctx, item.ID)
	if stored.KindSource != model.KindSourceManual || !stored.Paywalled {
		t.Fatalf("setup = kindSource %q paywalled %v, want manual/true", stored.KindSource, stored.Paywalled)
	}

	// A re-read with a new prompt version skips classify (manual kind), so the
	// classifier's old answer must survive.
	d.calls = 0
	d.result = Classification{Kind: model.KindRecipe, Paywalled: false}
	en := newTestEnricher(t, s, f, d, w, em)
	en.PromptVersion = "test.v2"
	if err := en.Process(ctx, stored); err != nil {
		t.Fatalf("re-read Process: %v", err)
	}
	if d.calls != 0 {
		t.Errorf("classify ran %d times for a manually-kinded item, want 0", d.calls)
	}
	after, _ := s.GetItem(ctx, item.ID)
	if !after.Paywalled {
		t.Error("re-read of a manually-kinded item cleared the stored paywalled flag")
	}
}

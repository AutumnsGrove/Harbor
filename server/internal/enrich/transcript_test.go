package enrich

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/AutumnsGrove/Harbor/server/internal/fetch"
	"github.com/AutumnsGrove/Harbor/server/internal/model"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
	"github.com/AutumnsGrove/Harbor/server/internal/transcripts"
	"github.com/AutumnsGrove/Harbor/server/internal/youtube"
)

// plans/07 tests 4 and 6: a video's captions are stored on the row and become
// the text the model and the embedding read; every outcome leaves the item
// ready and never fails the pass.

type fakeTranscripts struct {
	result        transcripts.Result
	calls         int
	lastID        string
	podcastResult transcripts.Result
	podcastCalls  int
	lastPage      string
}

func (f *fakeTranscripts) FetchYouTube(_ context.Context, videoID string) transcripts.Result {
	f.calls++
	f.lastID = videoID
	return f.result
}

func (f *fakeTranscripts) FetchPodcast(_ context.Context, pageURL string) transcripts.Result {
	f.podcastCalls++
	f.lastPage = pageURL
	return f.podcastResult
}

const videoURL = "https://www.youtube.com/watch?v=HDKUEXBF3B4"

// oembedVideo builds the row phase 3 filed from public metadata: ready,
// prompt_version oembed.v1, kind video, no summary and no model text.
func oembedVideo(t *testing.T, s *store.Store) model.Item {
	t.Helper()
	created := createItem(t, s, store.ItemInput{
		ID: "v", URL: ptr(videoURL), Title: "A video",
	})
	item, err := s.ApplyVideoMetadata(context.Background(), created.ID, store.VideoMetadata{
		Title: "Ruby on Rails: The Documentary", Channel: "Rails",
		Thumbnail: "https://i.ytimg.com/vi/HDKUEXBF3B4/hqdefault.jpg",
		PageURL:   videoURL, Reason: "the page refused this client",
		PromptVersion: VideoMetadataVersion,
	})
	if err != nil {
		t.Fatalf("ApplyVideoMetadata: %v", err)
	}
	return item
}

func TestProcessReadsTheTranscriptAndSkipsTheWalledPage(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	item := oembedVideo(t, s)

	f, d, w, em := happyFakes()
	d.result = Classification{Kind: model.KindVideo}
	w.result = Content{Title: "Ruby on Rails: The Documentary", Summary: "A documentary about Rails.", Tags: []string{"rails", "history"}}
	en := newTestEnricher(t, s, f, d, w, em)
	tr := &fakeTranscripts{result: transcripts.Result{
		State: transcripts.OK, Lang: "en",
		Text: "The metric system was a revolution in how people measured the world.",
	}}
	en.Transcripts = tr

	if err := en.Process(ctx, item); err != nil {
		t.Fatalf("Process: %v", err)
	}

	if tr.calls != 1 || tr.lastID != "HDKUEXBF3B4" {
		t.Errorf("transcript calls = %d for %q, want 1 for the video id", tr.calls, tr.lastID)
	}
	if f.calls != 0 {
		t.Errorf("page fetched %d time(s) although the transcript was ok", f.calls)
	}
	if d.calls != 1 || !strings.Contains(d.last.Text, "metric system") {
		t.Errorf("decide input = %+v, want the transcript text", d.last)
	}
	if w.calls != 1 || !strings.Contains(w.last.Text, "metric system") {
		t.Errorf("writer input = %+v, want the transcript text", w.last)
	}
	if !strings.Contains(em.last, "metric system") {
		t.Errorf("embedding input = %q, want the transcript in it", em.last)
	}

	got, err := s.GetItem(ctx, item.ID)
	if err != nil {
		t.Fatalf("GetItem: %v", err)
	}
	if got.TranscriptState != store.TranscriptOK || got.TranscriptLang != "en" {
		t.Errorf("transcript state/lang = %q/%q, want ok/en", got.TranscriptState, got.TranscriptLang)
	}
	if !strings.Contains(got.TranscriptText, "metric system") {
		t.Errorf("transcript_text = %q", got.TranscriptText)
	}
	if got.TranscriptFetchedAt == nil || !got.TranscriptFetchedAt.Equal(fixedNow) {
		t.Errorf("transcript_fetched_at = %v, want %v", got.TranscriptFetchedAt, fixedNow)
	}
	if got.ContentText != "" || got.ContentMD != "" {
		t.Errorf("transcript was written into content_text/content_md: %q / %q", got.ContentText, got.ContentMD)
	}
	if got.State != model.StateReady || got.Summary == "" || got.PromptVersion != DefaultPromptVersion {
		t.Errorf("row = state %q, summary %q, prompt %q; want a full model pass", got.State, got.Summary, got.PromptVersion)
	}
	if !strings.Contains(got.DetailsJSON, "Rails") || !strings.Contains(got.DetailsJSON, "i.ytimg.com") {
		t.Errorf("details_json = %q, want the video metadata kept", got.DetailsJSON)
	}
}

// A new YouTube save (not an oEmbed row) whose transcript is ok never reaches
// tryVideoMetadata, so the pass asks oEmbed itself for the channel, still and
// canonical URL, and keeps them in details_json.
// A podcast episode classified as podcast asks the feed for a published
// transcript once the page is read; the transcript becomes the summary and
// embedding text, and a missing transcript never fails the pass.
func TestProcessUsesAPodcastsPublishedTranscript(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	const episodeURL = "https://pod.example/episodes/12"
	item := createItem(t, s, store.ItemInput{ID: "p", URL: ptr(episodeURL), Title: "Episode 12"})

	f, d, w, em := happyFakes()
	d.result = Classification{Kind: model.KindPodcast}
	en := newTestEnricher(t, s, f, d, w, em)
	tr := &fakeTranscripts{
		podcastResult: transcripts.Result{State: transcripts.OK, Text: "[0:01] Welcome to the metric show."},
	}
	en.Transcripts = tr

	if err := en.Process(ctx, item); err != nil {
		t.Fatalf("Process: %v", err)
	}
	if tr.podcastCalls != 1 || tr.lastPage != episodeURL {
		t.Errorf("podcast fetches = %d for %q, want 1", tr.podcastCalls, tr.lastPage)
	}
	if tr.calls != 0 {
		t.Errorf("YouTube fetch called %d time(s) for a podcast", tr.calls)
	}
	if !strings.Contains(w.last.Text, "metric") || !strings.Contains(em.last, "metric") {
		t.Errorf("writer/embedding text missing the transcript: %q / %q", w.last.Text, em.last)
	}
	got, _ := s.GetItem(ctx, item.ID)
	if got.TranscriptState != store.TranscriptOK || !strings.Contains(got.TranscriptText, "Welcome") {
		t.Errorf("transcript = %q %q", got.TranscriptState, got.TranscriptText)
	}
	if got.ContentText == "" {
		t.Error("the page's own text should still be stored for a podcast")
	}

	// No published transcript: recorded, and the pass still succeeds.
	second := createItem(t, s, store.ItemInput{ID: "p2", URL: ptr("https://pod.example/episodes/13"), Title: "Episode 13"})
	tr.podcastResult = transcripts.Result{State: transcripts.Unavailable, Reason: "no transcript in the feed"}
	if err := en.Process(ctx, second); err != nil {
		t.Fatalf("Process(p2): %v", err)
	}
	got2, _ := s.GetItem(ctx, second.ID)
	if got2.TranscriptState != store.TranscriptUnavailable || got2.State != model.StateReady {
		t.Errorf("p2 = transcript %q, state %q", got2.TranscriptState, got2.State)
	}
}

func TestProcessKeepsVideoDetailsOnANewSaveWithATranscript(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	item := createItem(t, s, store.ItemInput{ID: "v", URL: ptr(videoURL), Title: "A new video"})

	f, d, w, em := happyFakes()
	en := newTestEnricher(t, s, f, d, w, em)
	d.result = Classification{Kind: model.KindVideo}
	videos := &fakeVideos{meta: youtube.Metadata{
		VideoID: "HDKUEXBF3B4", Title: "A new video", Author: "Rails",
		Thumbnail: "https://i.ytimg.com/vi/HDKUEXBF3B4/hqdefault.jpg",
	}}
	en.Videos = videos
	en.Transcripts = &fakeTranscripts{result: transcripts.Result{State: transcripts.OK, Lang: "en", Text: "words spoken in the video"}}

	if err := en.Process(ctx, item); err != nil {
		t.Fatalf("Process: %v", err)
	}
	if videos.calls != 1 {
		t.Errorf("oEmbed metadata calls = %d, want 1 on the transcript path", videos.calls)
	}
	got, _ := s.GetItem(ctx, item.ID)
	for _, want := range []string{"VideoObject", "Rails", "i.ytimg.com", videoURL} {
		if !strings.Contains(got.DetailsJSON, want) {
			t.Errorf("details_json = %q, want %q kept", got.DetailsJSON, want)
		}
	}
	if got.State != model.StateReady || got.Summary == "" {
		t.Errorf("row = state %q summary %q", got.State, got.Summary)
	}
}

// Re-enriching a row that already had page body with an ok transcript must not
// wipe content_text/content_md (highlights are anchored to it).
func TestProcessKeepsAnExistingPageBodyOnTheTranscriptPath(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	item := createItem(t, s, store.ItemInput{
		ID: "v", URL: ptr(videoURL), Title: "A video",
		ContentText: "the page body that was read before",
		ContentMD:   "## the page body\n\nthat was read before",
	})

	f, d, w, em := happyFakes()
	en := newTestEnricher(t, s, f, d, w, em)
	d.result = Classification{Kind: model.KindVideo}
	en.Transcripts = &fakeTranscripts{result: transcripts.Result{State: transcripts.OK, Lang: "en", Text: "words spoken in the video"}}

	if err := en.Process(ctx, item); err != nil {
		t.Fatalf("Process: %v", err)
	}
	got, _ := s.GetItem(ctx, item.ID)
	if got.ContentText != item.ContentText || got.ContentMD != item.ContentMD {
		t.Errorf("page body wiped: content_text=%q content_md=%q", got.ContentText, got.ContentMD)
	}
	if got.TranscriptText == "" {
		t.Error("transcript was not stored")
	}
}

func TestProcessRecordsANoCaptionTranscriptAndFilesFromMetadata(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	item := createItem(t, s, store.ItemInput{ID: "v", URL: ptr(videoURL), Title: "A video"})

	f, d, w, em := happyFakes()
	f.err = &fetch.HTTPError{URL: videoURL, Status: 403}
	en := newTestEnricher(t, s, f, d, w, em)
	en.Videos = &fakeVideos{meta: youtube.Metadata{VideoID: "HDKUEXBF3B4", Title: "A video", Author: "Rails"}}
	tr := &fakeTranscripts{result: transcripts.Result{State: transcripts.Unavailable, Reason: "captions disabled"}}
	en.Transcripts = tr

	if err := en.Process(ctx, item); err != nil {
		t.Fatalf("Process: %v", err)
	}
	got, _ := s.GetItem(ctx, item.ID)
	if got.TranscriptState != store.TranscriptUnavailable || got.TranscriptText != "" {
		t.Errorf("transcript = %q %q, want unavailable with no text", got.TranscriptState, got.TranscriptText)
	}
	if got.TranscriptFetchedAt == nil {
		t.Error("transcript_fetched_at is nil after an unavailable answer")
	}
	if got.State != model.StateReady || got.PromptVersion != VideoMetadataVersion {
		t.Errorf("row = state %q prompt %q, want ready/oembed.v1", got.State, got.PromptVersion)
	}
	if d.calls != 0 || w.calls != 0 {
		t.Errorf("model calls = decide %d write %d, want 0 for a no-caption video", d.calls, w.calls)
	}
}

func TestProcessRecordsATranscriptErrorAndStillEnrichesThePage(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	item := createItem(t, s, store.ItemInput{ID: "v", URL: ptr(videoURL), Title: "A video"})

	f, d, w, em := happyFakes()
	en := newTestEnricher(t, s, f, d, w, em)
	d.result = Classification{Kind: model.KindVideo}
	en.Transcripts = &fakeTranscripts{result: transcripts.Result{State: transcripts.Error, Reason: "HTTP 429"}}

	if err := en.Process(ctx, item); err != nil {
		t.Fatalf("Process: %v", err)
	}
	got, _ := s.GetItem(ctx, item.ID)
	if got.TranscriptState != store.TranscriptError {
		t.Errorf("transcript_state = %q, want error", got.TranscriptState)
	}
	if got.State != model.StateReady || got.Summary == "" {
		t.Errorf("a transcript error failed the pass: state %q summary %q", got.State, got.Summary)
	}
	if f.calls != 1 {
		t.Errorf("page fetched %d time(s), want 1 when the transcript failed", f.calls)
	}
}

func TestProcessReusesAStoredTranscriptAndRefetchesOnlyWhenStale(t *testing.T) {
	s := openStore(t)
	ctx := context.Background()
	item := createItem(t, s, store.ItemInput{ID: "v", URL: ptr(videoURL), Title: "A video"})
	fetched := fixedNow.Add(-10 * 24 * time.Hour)
	if _, err := s.SetTranscript(ctx, item.ID, store.Transcript{
		Text: "the stored words from a previous pass", State: store.TranscriptOK, Lang: "en", FetchedAt: fetched,
	}); err != nil {
		t.Fatal(err)
	}
	stored, _ := s.GetItem(ctx, item.ID)

	f, d, w, em := happyFakes()
	en := newTestEnricher(t, s, f, d, w, em)
	d.result = Classification{Kind: model.KindVideo}
	tr := &fakeTranscripts{result: transcripts.Result{State: transcripts.OK, Text: "fresh words", Lang: "en"}}
	en.Transcripts = tr

	if err := en.Process(ctx, stored); err != nil {
		t.Fatalf("Process: %v", err)
	}
	if tr.calls != 0 {
		t.Errorf("transcript fetched %d time(s) within the fresh window, want 0", tr.calls)
	}
	if !strings.Contains(d.last.Text, "stored words") {
		t.Errorf("decide input = %+v, want the stored transcript", d.last)
	}

	// Past the window another row is due again, and a failed refetch keeps the
	// text already stored.
	staleAt := fixedNow.Add(-31 * 24 * time.Hour)
	staleItem := createItem(t, s, store.ItemInput{ID: "v2", URL: ptr("https://www.youtube.com/watch?v=94TqE7ynYWs"), Title: "A video"})
	if _, err := s.SetTranscript(ctx, staleItem.ID, store.Transcript{
		Text: "the stored words from a previous pass", State: store.TranscriptOK, Lang: "en", FetchedAt: staleAt,
	}); err != nil {
		t.Fatal(err)
	}
	stale, _ := s.GetItem(ctx, staleItem.ID)

	tr.result = transcripts.Result{State: transcripts.Error, Reason: "429"}
	if err := en.Process(ctx, stale); err != nil {
		t.Fatalf("Process(stale): %v", err)
	}
	if tr.calls != 1 {
		t.Errorf("transcript fetched %d time(s) past the fresh window, want 1", tr.calls)
	}
	got, _ := s.GetItem(ctx, staleItem.ID)
	if got.TranscriptState != store.TranscriptOK || !strings.Contains(got.TranscriptText, "stored words") {
		t.Errorf("a failed refetch lost the stored transcript: %q %q", got.TranscriptState, got.TranscriptText)
	}
	if !transcriptDue(got, fixedNow) {
		t.Errorf("a failed (error) refetch should stay due on the next pass")
	}

	// A definitive "still no captions" answer keeps the text and the ok state
	// but advances the clock, so the next pass reuses it for 30 days.
	thirdURL := "https://www.youtube.com/watch?v=j0ZZfIz9R1I"
	thirdItem := createItem(t, s, store.ItemInput{ID: "v3", URL: ptr(thirdURL), Title: "A video"})
	if _, err := s.SetTranscript(ctx, thirdItem.ID, store.Transcript{
		Text: "the stored words from a previous pass", State: store.TranscriptOK, Lang: "en", FetchedAt: staleAt,
	}); err != nil {
		t.Fatal(err)
	}
	third, _ := s.GetItem(ctx, thirdItem.ID)
	tr.result = transcripts.Result{State: transcripts.Unavailable, Reason: "captions disabled"}
	if err := en.Process(ctx, third); err != nil {
		t.Fatalf("Process(third): %v", err)
	}
	got3, _ := s.GetItem(ctx, thirdItem.ID)
	if got3.TranscriptState != store.TranscriptOK || !strings.Contains(got3.TranscriptText, "stored words") {
		t.Errorf("unavailable refetch lost the stored transcript: %q %q", got3.TranscriptState, got3.TranscriptText)
	}
	if got3.TranscriptFetchedAt == nil || !got3.TranscriptFetchedAt.Equal(fixedNow) {
		t.Errorf("transcript_fetched_at = %v, want advanced to %v", got3.TranscriptFetchedAt, fixedNow)
	}
	if transcriptDue(got3, fixedNow) {
		t.Error("an unavailable refetch left the row due again on the very next pass")
	}
}

func TestTranscriptDue(t *testing.T) {
	now := fixedNow
	ago := func(d time.Duration) *time.Time { t := now.Add(-d); return &t }
	cases := []struct {
		name  string
		state string
		at    *time.Time
		want  bool
	}{
		{"never looked", "", nil, true},
		{"ok fresh", store.TranscriptOK, ago(10 * 24 * time.Hour), false},
		{"ok stale", store.TranscriptOK, ago(31 * 24 * time.Hour), true},
		{"unavailable fresh", store.TranscriptUnavailable, ago(10 * 24 * time.Hour), false},
		{"unavailable stale", store.TranscriptUnavailable, ago(31 * 24 * time.Hour), true},
		{"error always", store.TranscriptError, ago(time.Minute), true},
		{"too_large fresh", store.TranscriptTooLarge, ago(time.Hour), false},
		{"too_large stale", store.TranscriptTooLarge, ago(31 * 24 * time.Hour), true},
		{"stamped never", store.TranscriptOK, nil, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			item := model.Item{TranscriptState: tc.state, TranscriptFetchedAt: tc.at}
			if got := transcriptDue(item, now); got != tc.want {
				t.Errorf("transcriptDue = %v, want %v", got, tc.want)
			}
		})
	}
}

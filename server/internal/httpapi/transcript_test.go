package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/AutumnsGrove/Harbor/server/internal/store"
)

// The item page's transcript panel: the item carries the outcome so the page
// knows whether to offer it, and the text itself comes from its own endpoint so
// the item payload stays lean (plans/07).
func TestItemTranscriptEndpointAndItemState(t *testing.T) {
	h, library := itemsHandler(t)
	ctx := context.Background()
	item, err := library.CreateItem(ctx, store.ItemInput{
		ID: "v", URL: ptr("https://www.youtube.com/watch?v=HDKUEXBF3B4"), Title: "A video",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Never looked: empty state, no text, and the item does not advertise one.
	rec := itemsRequest(h, http.MethodGet, "/api/items/v/transcript", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	var got struct {
		State string `json:"state"`
		Lang  string `json:"lang"`
		Text  string `json:"text"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.State != "" || got.Text != "" {
		t.Errorf("never-looked transcript = %+v, want empty", got)
	}
	var detail struct {
		Item struct {
			TranscriptState string `json:"transcriptState"`
			TranscriptLang  string `json:"transcriptLang"`
		} `json:"item"`
	}
	rec = itemsRequest(h, http.MethodGet, "/api/items/v", nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.Item.TranscriptState != "" {
		t.Errorf("item transcriptState = %q, want absent", detail.Item.TranscriptState)
	}

	// An ok transcript: the item says ok/en and the text comes from the endpoint.
	if _, err := library.SetTranscript(ctx, item.ID, store.Transcript{
		Text: "[0:00] the metric system was a revolution", State: store.TranscriptOK,
		Lang: "en", FetchedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	rec = itemsRequest(h, http.MethodGet, "/api/items/v/transcript", nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.State != "ok" || got.Lang != "en" || !strings.Contains(got.Text, "metric system") {
		t.Errorf("transcript = %+v", got)
	}
	rec = itemsRequest(h, http.MethodGet, "/api/items/v", nil)
	if err := json.Unmarshal(rec.Body.Bytes(), &detail); err != nil {
		t.Fatal(err)
	}
	if detail.Item.TranscriptState != "ok" || detail.Item.TranscriptLang != "en" {
		t.Errorf("item transcript state/lang = %q/%q", detail.Item.TranscriptState, detail.Item.TranscriptLang)
	}

	// An unavailable transcript: the state is reported but no text is sent.
	if _, err := library.SetTranscript(ctx, item.ID, store.Transcript{
		State: store.TranscriptUnavailable, FetchedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	rec = itemsRequest(h, http.MethodGet, "/api/items/v/transcript", nil)
	var un struct {
		State string `json:"state"`
		Text  string `json:"text"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &un); err != nil {
		t.Fatal(err)
	}
	if un.State != "unavailable" || un.Text != "" {
		t.Errorf("unavailable transcript = %+v, want state with no text", un)
	}

	if rec := itemsRequest(h, http.MethodGet, "/api/items/nope/transcript", nil); rec.Code != http.StatusNotFound {
		t.Errorf("unknown item transcript status = %d, want 404", rec.Code)
	}
	if rec := itemsRequest(h, http.MethodPost, "/api/items/v/transcript", nil); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST transcript status = %d, want 405", rec.Code)
	}
}

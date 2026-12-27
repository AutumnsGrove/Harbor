package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
)

func TestForceFetchAndSummarizeRequeueTheItem(t *testing.T) {
	h, library := itemsHandler(t)
	ctx := context.Background()
	saved := saveItem(t, h, map[string]any{"url": "https://example.com/force"})
	if _, _, err := library.ApplyEnrichment(ctx, saved.Item.ID, store.Enrichment{
		Kind: model.KindArticle, KindSource: model.KindSourceAI, Summary: "read once",
	}); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct{ action, mode string }{
		{"fetch", model.QueueModeFetch},
		{"summarize", model.QueueModeSummarize},
	} {
		// Put it back to ready between actions so each one is the forcing click.
		if tc.action == "summarize" {
			if _, _, err := library.ApplyEnrichment(ctx, saved.Item.ID, store.Enrichment{
				Kind: model.KindArticle, KindSource: model.KindSourceAI, Summary: "read again",
			}); err != nil {
				t.Fatal(err)
			}
		}
		rec := itemsRequest(h, http.MethodPost, "/api/items/"+saved.Item.ID+"/"+tc.action, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("POST %s = %d (%s), want 200", tc.action, rec.Code, rec.Body.String())
		}
		got := decodeEdited(t, rec)
		if got.Item.State != "queued" {
			t.Errorf("%s response state = %q, want queued", tc.action, got.Item.State)
		}
		row, err := library.GetItem(ctx, saved.Item.ID)
		if err != nil {
			t.Fatal(err)
		}
		if row.QueueMode != tc.mode {
			t.Errorf("%s queue_mode = %q, want %q", tc.action, row.QueueMode, tc.mode)
		}
	}

	// Missing, deleted and wrong-method answers.
	if rec := itemsRequest(h, http.MethodPost, "/api/items/missing/fetch", nil); rec.Code != http.StatusNotFound {
		t.Errorf("fetch of missing = %d, want 404", rec.Code)
	}
	if rec := itemsRequest(h, http.MethodGet, "/api/items/"+saved.Item.ID+"/fetch", nil); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET fetch = %d, want 405", rec.Code)
	}
	if _, _, err := library.ApplyEnrichment(ctx, saved.Item.ID, store.Enrichment{
		Kind: model.KindArticle, KindSource: model.KindSourceAI, Summary: "read once more",
	}); err != nil {
		t.Fatal(err)
	}
	if err := library.SoftDeleteItem(ctx, saved.Item.ID); err != nil {
		t.Fatal(err)
	}
	if rec := itemsRequest(h, http.MethodPost, "/api/items/"+saved.Item.ID+"/summarize", nil); rec.Code != http.StatusConflict {
		t.Errorf("summarize of deleted = %d, want 409", rec.Code)
	}
}

func TestForceRefusesLocalImageItems(t *testing.T) {
	h, library := itemsHandler(t)
	ctx := context.Background()
	if _, err := library.CreateItem(ctx, store.ItemInput{
		ID: "pic", Title: "shot", Kind: model.KindImage, KindSource: model.KindSourceManual,
		State: model.StateReady, PromptVersion: model.ImageVersion,
	}); err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"fetch", "summarize"} {
		rec := itemsRequest(h, http.MethodPost, "/api/items/pic/"+action, nil)
		if rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("POST %s on a local image = %d (%s), want 422", action, rec.Code, rec.Body.String())
		}
	}
}

func TestDetailMarksLocalImageItems(t *testing.T) {
	h, library := itemsHandler(t)
	ctx := context.Background()
	if _, err := library.CreateItem(ctx, store.ItemInput{
		ID: "pic-detail", Title: "shot", Kind: model.KindImage, KindSource: model.KindSourceManual,
		State: model.StateReady, PromptVersion: model.ImageVersion,
	}); err != nil {
		t.Fatal(err)
	}
	rec := itemsRequest(h, http.MethodGet, "/api/items/pic-detail", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET item = %d (%s), want 200", rec.Code, rec.Body.String())
	}
	var out struct {
		Item struct {
			LocalImage bool `json:"localImage"`
		} `json:"item"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("response is not JSON: %v", err)
	}
	if !out.Item.LocalImage {
		t.Errorf("local image item detail had localImage=false, want true")
	}
}

package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
)

func TestSuggestionsAPI(t *testing.T) {
	h, library := itemsHandler(t)
	ctx := context.Background()
	for i, rule := range []string{
		`{"tags_all":["rust"],"within_days":30}`,
		`{"kinds":["recipe"],"within_days":30}`,
	} {
		if _, err := library.AddSpaceSuggestion(ctx, "fingerprint-"+string(rune('a'+i)), "Suggestion", rule); err != nil {
			t.Fatalf("AddSpaceSuggestion: %v", err)
		}
	}
	rec := itemsRequest(h, http.MethodGet, "/api/suggestions", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET suggestions = %d (%s)", rec.Code, rec.Body.String())
	}
	var listed struct {
		Suggestions []suggestionDTO `json:"suggestions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil || len(listed.Suggestions) != 2 {
		t.Fatalf("listed = %+v, %v", listed, err)
	}
	acceptID := listed.Suggestions[0].ID
	dismissID := listed.Suggestions[1].ID

	// Accepting needs a name and creates a Space.
	if rec := itemsRequest(h, http.MethodPost, "/api/suggestions/"+acceptID+"/accept", map[string]any{"name": ""}); rec.Code != http.StatusBadRequest {
		t.Errorf("accept without name = %d, want 400", rec.Code)
	}
	rec = itemsRequest(h, http.MethodPost, "/api/suggestions/"+acceptID+"/accept", map[string]any{"name": "Rust reading"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("accept = %d (%s)", rec.Code, rec.Body.String())
	}
	var created spacePayload
	_ = json.Unmarshal(rec.Body.Bytes(), &created)
	if created.Space.Name != "Rust reading" || created.Space.Kind != "auto" {
		t.Errorf("accepted space = %+v", created.Space)
	}
	// Dismissing removes it from the pending list and a second dismiss is 404.
	if rec := itemsRequest(h, http.MethodPost, "/api/suggestions/"+dismissID+"/dismiss", nil); rec.Code != http.StatusNoContent {
		t.Errorf("dismiss = %d (%s), want 204", rec.Code, rec.Body.String())
	}
	if rec := itemsRequest(h, http.MethodPost, "/api/suggestions/"+dismissID+"/dismiss", nil); rec.Code != http.StatusNotFound {
		t.Errorf("second dismiss = %d, want 404", rec.Code)
	}
	rec = itemsRequest(h, http.MethodGet, "/api/suggestions", nil)
	_ = json.Unmarshal(rec.Body.Bytes(), &listed)
	if len(listed.Suggestions) != 0 {
		t.Errorf("pending after accept+dismiss = %+v, want none", listed.Suggestions)
	}
}

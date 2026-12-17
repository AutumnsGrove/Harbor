package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
)

func TestBulkActions(t *testing.T) {
	h, library := itemsHandler(t)
	ctx := context.Background()
	for _, id := range []string{"bulk-a", "bulk-b", "bulk-c"} {
		url := "https://example.test/" + id
		if _, err := library.CreateItem(ctx, store.ItemInput{
			ID: id, URL: &url, Title: id, Kind: model.KindArticle,
		}); err != nil {
			t.Fatalf("CreateItem %s: %v", id, err)
		}
	}

	// Tag all three.
	rec := itemsRequest(h, http.MethodPost, "/api/bulk", map[string]any{
		"action": "tag", "ids": []string{"bulk-a", "bulk-b", "bulk-c"}, "tags": []string{"bulk-tag"},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("bulk tag = %d (%s)", rec.Code, rec.Body.String())
	}
	var res bulkResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &res)
	if res.Changed != 3 {
		t.Errorf("tag changed = %d, want 3", res.Changed)
	}
	if tags, _ := library.TagsForItem(ctx, "bulk-a"); len(tags) != 1 || tags[0] != "bulk-tag" {
		t.Errorf("bulk-a tags = %v, want [bulk-tag]", tags)
	}

	// Refresh: a ready item is queued once, and a second click is a no-op.
	for _, id := range []string{"bulk-a", "bulk-b"} {
		if err := library.MarkReady(ctx, id); err != nil {
			t.Fatalf("MarkReady %s: %v", id, err)
		}
	}
	rec = itemsRequest(h, http.MethodPost, "/api/bulk", map[string]any{"action": "refresh", "ids": []string{"bulk-a", "bulk-b"}})
	_ = json.Unmarshal(rec.Body.Bytes(), &res)
	if rec.Code != http.StatusOK || res.Changed != 2 {
		t.Fatalf("bulk refresh = %d changed %d (%s), want 2", rec.Code, res.Changed, rec.Body.String())
	}
	rec = itemsRequest(h, http.MethodPost, "/api/bulk", map[string]any{"action": "refresh", "ids": []string{"bulk-a"}})
	_ = json.Unmarshal(rec.Body.Bytes(), &res)
	if res.Changed != 0 {
		t.Errorf("second refresh changed = %d, want 0", res.Changed)
	}

	// Add to a manual Space works; a rule-driven Space refuses.
	rec = itemsRequest(h, http.MethodPost, "/api/spaces", map[string]any{"name": "Bulk manual", "kind": "manual"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create manual space = %d (%s)", rec.Code, rec.Body.String())
	}
	var manual spacePayload
	_ = json.Unmarshal(rec.Body.Bytes(), &manual)
	rec = itemsRequest(h, http.MethodPost, "/api/bulk", map[string]any{
		"action": "add-to-space", "ids": []string{"bulk-a", "bulk-b"}, "spaceId": manual.Space.ID,
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("bulk add-to-space = %d (%s)", rec.Code, rec.Body.String())
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &res)
	if res.Changed != 2 {
		t.Errorf("add-to-space changed = %d, want 2", res.Changed)
	}
	rec = itemsRequest(h, http.MethodPost, "/api/spaces", map[string]any{"name": "Bulk auto", "rule": map[string]any{}})
	_ = json.Unmarshal(rec.Body.Bytes(), &manual)
	rec = itemsRequest(h, http.MethodPost, "/api/bulk", map[string]any{
		"action": "add-to-space", "ids": []string{"bulk-a"}, "spaceId": manual.Space.ID,
	})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("add-to-space rule Space = %d, want 400", rec.Code)
	}

	// Delete soft-deletes; the rows are in Recently deleted and restore brings one back.
	rec = itemsRequest(h, http.MethodPost, "/api/bulk", map[string]any{"action": "delete", "ids": []string{"bulk-b", "bulk-c"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("bulk delete = %d (%s)", rec.Code, rec.Body.String())
	}
	rec = itemsRequest(h, http.MethodGet, "/api/items?deleted=true", nil)
	var deleted struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &deleted)
	if len(deleted.Items) != 2 {
		t.Errorf("recently deleted = %+v, want 2 items", deleted.Items)
	}
	rec = itemsRequest(h, http.MethodPost, "/api/items/bulk-b/restore", nil)
	if rec.Code != http.StatusOK {
		t.Errorf("restore = %d (%s), want 200", rec.Code, rec.Body.String())
	}

	// Bad requests.
	if rec = itemsRequest(h, http.MethodPost, "/api/bulk", map[string]any{"action": "explode", "ids": []string{"bulk-a"}}); rec.Code != http.StatusBadRequest {
		t.Errorf("unknown action = %d, want 400", rec.Code)
	}
	if rec = itemsRequest(h, http.MethodPost, "/api/bulk", map[string]any{"action": "delete", "ids": []string{}}); rec.Code != http.StatusBadRequest {
		t.Errorf("empty batch = %d, want 400", rec.Code)
	}
	if rec = itemsRequest(h, http.MethodPost, "/api/bulk", map[string]any{"action": "delete", "ids": []string{"missing"}}); rec.Code != http.StatusNotFound {
		t.Errorf("missing id = %d, want 404", rec.Code)
	}
}

package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"testing"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
)

func itoa(id int64) string { return strconv.FormatInt(id, 10) }

func createTaggedItem(t *testing.T, library *store.Store, id, url string, tags []string) {
	t.Helper()
	if _, err := library.CreateItem(context.Background(), store.ItemInput{
		ID:    id,
		URL:   &url,
		Title: "Tagged",
		Kind:  model.KindArticle,
		Tags:  tags,
	}); err != nil {
		t.Fatalf("CreateItem %s: %v", id, err)
	}
}

func TestTagManagerAPI(t *testing.T) {
	h, library := itemsHandler(t)
	ctx := context.Background()
	createTaggedItem(t, library, "tagged-id", "https://example.test/tagged", []string{"js", "web"})

	rec := itemsRequest(h, http.MethodGet, "/api/tags", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/tags = %d (%s)", rec.Code, rec.Body.String())
	}
	var listed struct {
		Tags []tagDTO `json:"tags"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
		t.Fatalf("list response: %v", err)
	}
	if len(listed.Tags) != 2 {
		t.Fatalf("tags = %+v, want 2", listed.Tags)
	}
	ids := map[string]int64{}
	for _, tag := range listed.Tags {
		ids[tag.Name] = tag.ID
	}

	// Rename one onto the other's name: 409.
	rec = itemsRequest(h, http.MethodPatch, "/api/tags/"+itoa(ids["js"]), map[string]any{"name": "web"})
	if rec.Code != http.StatusConflict {
		t.Errorf("rename onto existing = %d, want 409", rec.Code)
	}
	// A real rename answers with the live count, not a zero-value tag.
	rec = itemsRequest(h, http.MethodPatch, "/api/tags/"+itoa(ids["js"]), map[string]any{"name": "javascript"})
	if rec.Code != http.StatusOK {
		t.Fatalf("rename = %d (%s)", rec.Code, rec.Body.String())
	}
	var renamed tagResponse
	_ = json.Unmarshal(rec.Body.Bytes(), &renamed)
	if renamed.Tag.Name != "javascript" || renamed.Tag.Count != 1 {
		t.Errorf("renamed tag = %+v, want javascript count 1", renamed.Tag)
	}
	// Merge js into web.
	rec = itemsRequest(h, http.MethodPost, "/api/tags/"+itoa(ids["js"])+"/merge", map[string]any{"into": ids["web"]})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("merge = %d (%s), want 204", rec.Code, rec.Body.String())
	}
	tags, err := library.TagsForItem(ctx, "tagged-id")
	if err != nil || len(tags) != 1 || tags[0] != "web" {
		t.Errorf("tags after merge = %v, %v, want [web]", tags, err)
	}

	// Delete the remaining tag; the item stays.
	rec = itemsRequest(h, http.MethodDelete, "/api/tags/"+itoa(ids["web"]), nil)
	if rec.Code != http.StatusNoContent {
		t.Errorf("delete = %d, want 204", rec.Code)
	}
	if _, err := library.GetItem(ctx, "tagged-id"); err != nil {
		t.Errorf("item after tag delete: %v", err)
	}
}

func TestItemTagsPatchIsManual(t *testing.T) {
	h, library := itemsHandler(t)
	ctx := context.Background()
	createTaggedItem(t, library, "tags-patch", "https://example.test/tags-patch", nil)
	if _, err := library.SetItemTags(ctx, "tags-patch", []string{"ai-tag"}, model.TagSourceAI); err != nil {
		t.Fatalf("SetItemTags: %v", err)
	}

	rec := itemsRequest(h, http.MethodPatch, "/api/items/tags-patch", map[string]any{"tags": []string{"manual-one", "manual-two"}})
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH tags = %d (%s)", rec.Code, rec.Body.String())
	}
	tags, err := library.TagsForItem(ctx, "tags-patch")
	if err != nil {
		t.Fatalf("TagsForItem: %v", err)
	}
	if len(tags) != 3 {
		t.Errorf("tags = %v, want the AI tag plus the two manual ones", tags)
	}
}

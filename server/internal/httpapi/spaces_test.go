package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
)

func seedSpaceItems(t *testing.T, library *store.Store) {
	t.Helper()
	ctx := context.Background()
	for _, in := range []store.ItemInput{
		{ID: "rust-one", Title: "Rust one", Kind: model.KindArticle, Source: model.SourceApp, Tags: []string{"rust", "systems"}},
		{ID: "go-two", Title: "Go two", Kind: model.KindArticle, Source: model.SourceImport, Tags: []string{"go", "systems"}},
		{ID: "video-three", Title: "Video three", Kind: model.KindVideo, Source: model.SourceApp, Tags: []string{"rust"}},
	} {
		url := "https://example.test/" + in.ID
		in.URL = &url
		if _, err := library.CreateItem(ctx, in); err != nil {
			t.Fatalf("CreateItem %s: %v", in.ID, err)
		}
	}
}

type spacePayload struct {
	Space struct {
		ID    string          `json:"id"`
		Slug  string          `json:"slug"`
		Name  string          `json:"name"`
		Kind  string          `json:"kind"`
		Rule  json.RawMessage `json:"rule"`
		Count int             `json:"count"`
	} `json:"space"`
}

func TestSpacesListCountsRulesAndPreview(t *testing.T) {
	h, library := itemsHandler(t)
	seedSpaceItems(t, library)

	// An auto Space over the seeded items.
	rec := itemsRequest(h, http.MethodPost, "/api/spaces", map[string]any{
		"name": "Systems",
		"rule": map[string]any{"tags_all": []string{"systems"}, "kinds": []string{"article"}},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/spaces = %d (%s), want 201", rec.Code, rec.Body.String())
	}
	var created spacePayload
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("create response: %v", err)
	}
	if created.Space.Count != 2 {
		t.Errorf("count = %d, want 2", created.Space.Count)
	}
	if created.Space.Kind != "auto" {
		t.Errorf("kind = %q, want auto", created.Space.Kind)
	}

	// The seeded Read later Space is in the list with its own count.
	rec = itemsRequest(h, http.MethodGet, "/api/spaces", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /api/spaces = %d", rec.Code)
	}
	var list struct {
		Spaces []struct {
			ID    string `json:"id"`
			Slug  string `json:"slug"`
			Count int    `json:"count"`
		} `json:"spaces"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("list response: %v", err)
	}
	foundReadLater := false
	for _, sp := range list.Spaces {
		if sp.Slug == "read-later" {
			foundReadLater = true
		}
	}
	if !foundReadLater {
		t.Errorf("the list has no read-later Space: %+v", list.Spaces)
	}
	if len(list.Spaces) < 2 {
		t.Fatalf("list = %+v, want the new Space and read-later", list.Spaces)
	}
	// Ordered by count desc: Systems (2) comes before read-later (0).
	if list.Spaces[0].ID != created.Space.ID {
		t.Errorf("first Space = %+v, want the most-used one", list.Spaces[0])
	}

	// Live preview runs the real evaluator.
	rec = itemsRequest(h, http.MethodPost, "/api/spaces/preview", map[string]any{
		"rule": map[string]any{"tags_any": []string{"rust", "go"}},
	})
	if rec.Code != http.StatusOK {
		t.Fatalf("preview = %d (%s)", rec.Code, rec.Body.String())
	}
	var preview struct {
		Count int `json:"count"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &preview)
	if preview.Count != 3 {
		t.Errorf("preview count = %d, want 3", preview.Count)
	}

	// An unknown rule field is refused at write time, not ignored.
	rec = itemsRequest(h, http.MethodPost, "/api/spaces", map[string]any{
		"name": "Stale client",
		"rule": map[string]any{"within": 30},
	})
	if rec.Code != http.StatusUnprocessableEntity {
		t.Errorf("stale rule = %d, want 422 (%s)", rec.Code, rec.Body.String())
	}
}

func TestSpaceItemsAndMembership(t *testing.T) {
	h, library := itemsHandler(t)
	seedSpaceItems(t, library)

	rec := itemsRequest(h, http.MethodPost, "/api/spaces", map[string]any{
		"name": "Rust or Go",
		"rule": map[string]any{"tags_any": []string{"rust", "go"}, "kinds": []string{"video"}},
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create = %d (%s)", rec.Code, rec.Body.String())
	}
	var created spacePayload
	_ = json.Unmarshal(rec.Body.Bytes(), &created)

	rec = itemsRequest(h, http.MethodGet, "/api/spaces/"+created.Space.ID+"/items", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("space items = %d (%s)", rec.Code, rec.Body.String())
	}
	var page struct {
		Items []struct {
			ID string `json:"id"`
		} `json:"items"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &page)
	if len(page.Items) != 1 || page.Items[0].ID != "video-three" {
		t.Errorf("space items = %+v, want only video-three", page.Items)
	}

	// A rule-driven Space refuses manual membership.
	rec = itemsRequest(h, http.MethodPost, "/api/spaces/"+created.Space.ID+"/items", map[string]any{"itemId": "video-three"})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("pin into auto Space = %d, want 400", rec.Code)
	}

	// A manual Space takes membership, and removing it is a no-op on a clean one.
	rec = itemsRequest(h, http.MethodPost, "/api/spaces", map[string]any{"name": "Curated", "kind": "manual"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create manual = %d (%s)", rec.Code, rec.Body.String())
	}
	var manual spacePayload
	_ = json.Unmarshal(rec.Body.Bytes(), &manual)
	rec = itemsRequest(h, http.MethodPost, "/api/spaces/"+manual.Space.ID+"/items", map[string]any{"itemId": "rust-one"})
	if rec.Code != http.StatusNoContent {
		t.Errorf("pin into manual Space = %d (%s), want 204", rec.Code, rec.Body.String())
	}
	rec = itemsRequest(h, http.MethodGet, "/api/spaces/"+manual.Space.ID, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("get manual = %d", rec.Code)
	}
	var got spacePayload
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if got.Space.Count != 1 {
		t.Errorf("manual count = %d, want 1", got.Space.Count)
	}
	rec = itemsRequest(h, http.MethodDelete, "/api/spaces/"+manual.Space.ID+"/items/rust-one", nil)
	if rec.Code != http.StatusNoContent {
		t.Errorf("unpin = %d, want 204", rec.Code)
	}
	rec = itemsRequest(h, http.MethodGet, "/api/spaces/"+manual.Space.ID, nil)
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if got.Space.Count != 0 {
		t.Errorf("manual count after unpin = %d, want 0", got.Space.Count)
	}

	// Deleting the manual Space deletes no items.
	rec = itemsRequest(h, http.MethodDelete, "/api/spaces/"+manual.Space.ID, nil)
	if rec.Code != http.StatusNoContent {
		t.Errorf("delete manual = %d, want 204", rec.Code)
	}
	count, err := library.CountMatching(context.Background(), "", nil)
	if err != nil || count != 3 {
		t.Errorf("items after deleting a Space = %d, %v, want 3", count, err)
	}

	// The seeded system Space cannot be deleted.
	readLater, err := library.SpaceBySlug(context.Background(), "read-later")
	if err != nil {
		t.Fatalf("SpaceBySlug: %v", err)
	}
	rec = itemsRequest(h, http.MethodDelete, "/api/spaces/"+readLater.ID, nil)
	if rec.Code != http.StatusBadRequest {
		t.Errorf("delete read-later = %d, want 400", rec.Code)
	}
	// A refused PATCH writes one JSON body, not the error followed by the
	// zero-value Space from falling through.
	rec = itemsRequest(h, http.MethodPatch, "/api/spaces/"+readLater.ID, map[string]any{"name": "Reading"})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("rename read-later = %d, want 400", rec.Code)
	}
	var one map[string]any
	if err := json.NewDecoder(rec.Body).Decode(&one); err != nil {
		t.Fatalf("rename error body: %v (%s)", err, rec.Body.String())
	}
	if _, err := rec.Body.Read(make([]byte, 1)); err == nil {
		t.Errorf("rename error body has trailing data: %s", rec.Body.String())
	}
}

func TestReadLaterToggleEditsMembership(t *testing.T) {
	h, library := itemsHandler(t)
	seedSpaceItems(t, library)

	rec := itemsRequest(h, http.MethodPatch, "/api/items/rust-one", map[string]any{"readLater": true})
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH readLater = %d (%s)", rec.Code, rec.Body.String())
	}
	readLater, err := library.SpaceBySlug(context.Background(), "read-later")
	if err != nil {
		t.Fatalf("SpaceBySlug: %v", err)
	}
	if n, err := library.SpaceMemberCount(context.Background(), readLater.ID); err != nil || n != 1 {
		t.Errorf("read-later count = %d, %v, want 1", n, err)
	}
	rec = itemsRequest(h, http.MethodPatch, "/api/items/rust-one", map[string]any{"readLater": false})
	if rec.Code != http.StatusOK {
		t.Fatalf("PATCH readLater false = %d (%s)", rec.Code, rec.Body.String())
	}
	if n, err := library.SpaceMemberCount(context.Background(), readLater.ID); err != nil || n != 0 {
		t.Errorf("read-later count after toggle off = %d, %v, want 0", n, err)
	}
}

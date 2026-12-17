package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// plans/14-quiet-chrome.md: the Spaces list is served with its groups in one
// answer, groups are editable, and the attention list has a total, a dismiss
// and bulk actions.
func TestSpaceGroupsAndIconThroughTheAPI(t *testing.T) {
	h, library := itemsHandler(t)
	_ = library

	rec := itemsRequest(h, http.MethodPost, "/api/space-groups", map[string]any{"name": "Inbox"})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/space-groups = %d (%s), want 201", rec.Code, rec.Body.String())
	}
	var created struct {
		Group struct {
			ID       string `json:"id"`
			Name     string `json:"name"`
			Position int    `json:"position"`
		} `json:"group"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if created.Group.Name != "Inbox" {
		t.Fatalf("created group = %+v", created.Group)
	}

	// A Space created into the group answers with its icon and group.
	rec = itemsRequest(h, http.MethodPost, "/api/spaces", map[string]any{
		"name": "Read later 2", "kind": "manual", "icon": "clock", "groupId": created.Group.ID,
	})
	if rec.Code != http.StatusCreated {
		t.Fatalf("POST /api/spaces = %d (%s)", rec.Code, rec.Body.String())
	}
	var createdSpace spacePayload
	_ = json.Unmarshal(rec.Body.Bytes(), &createdSpace)
	if !strings.Contains(rec.Body.String(), `"icon":"clock"`) || !strings.Contains(rec.Body.String(), `"groupId":"`+created.Group.ID+`"`) {
		t.Errorf("space DTO missing icon/group: %s", rec.Body.String())
	}

	// The list carries both collections.
	rec = itemsRequest(h, http.MethodGet, "/api/spaces", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"groups":[`) {
		t.Fatalf("GET /api/spaces = %d (%s), want groups in the answer", rec.Code, rec.Body.String())
	}

	// PATCH moves the Space between groups and changes its icon.
	rec = itemsRequest(h, http.MethodPatch, "/api/space-groups/"+created.Group.ID, map[string]any{"name": "Inbox & later"})
	if rec.Code != http.StatusOK {
		t.Errorf("PATCH group = %d %s", rec.Code, rec.Body.String())
	} else if group, err := library.GetSpaceGroup(context.Background(), created.Group.ID); err != nil || group.Name != "Inbox & later" {
		t.Errorf("group after rename = %q, %v; want Inbox & later", group.Name, err)
	}
	rec = itemsRequest(h, http.MethodPatch, "/api/spaces/"+createdSpace.Space.ID, map[string]any{"icon": "book-open", "groupId": nil})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"icon":"book-open"`) || strings.Contains(rec.Body.String(), `"groupId"`) {
		t.Errorf("PATCH space ungroup = %d %s", rec.Code, rec.Body.String())
	}
	// Put it back in the group so the delete below has a member to move.
	rec = itemsRequest(h, http.MethodPatch, "/api/spaces/"+createdSpace.Space.ID, map[string]any{"groupId": created.Group.ID})
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"groupId":"`+created.Group.ID+`"`) {
		t.Fatalf("PATCH space regroup = %d %s", rec.Code, rec.Body.String())
	}

	// Validation: a bad icon is a 4xx, an unknown group is a 404 and changes nothing.
	rec = itemsRequest(h, http.MethodPatch, "/api/spaces/"+createdSpace.Space.ID, map[string]any{"icon": "Bad Key!"})
	if rec.Code != http.StatusBadRequest {
		t.Errorf("bad icon = %d, want 400", rec.Code)
	}
	rec = itemsRequest(h, http.MethodPatch, "/api/spaces/"+createdSpace.Space.ID, map[string]any{"groupId": "no-such-group"})
	if rec.Code != http.StatusNotFound {
		t.Errorf("unknown group = %d, want 404", rec.Code)
	}
	if after, err := library.GetSpace(context.Background(), createdSpace.Space.ID); err != nil || after.Icon != "book-open" {
		t.Errorf("failed patches changed the Space: icon %q err %v", after.Icon, err)
	}

	// DELETE a group moves its Spaces to the first remaining group.
	rec = itemsRequest(h, http.MethodDelete, "/api/space-groups/"+created.Group.ID, nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE group = %d (%s)", rec.Code, rec.Body.String())
	}
	spaces, err := library.ListSpaces(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, sp := range spaces {
		if sp.GroupID == nil || *sp.GroupID != "spaces" {
			t.Errorf("space %q group after delete = %v, want the default group", sp.Name, sp.GroupID)
		}
	}
}

func TestAttentionTotalDismissAndBulkActions(t *testing.T) {
	h, library := itemsHandler(t)
	ctx := context.Background()
	one := saveItem(t, h, map[string]any{"note": "fails one"})
	two := saveItem(t, h, map[string]any{"note": "fails two"})
	for _, id := range []string{one.Item.ID, two.Item.ID} {
		if _, err := library.RecordEnrichmentFailure(ctx, id, "page too large", nil); err != nil {
			t.Fatalf("RecordEnrichmentFailure: %v", err)
		}
	}

	rec := itemsRequest(h, http.MethodGet, "/api/attention", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"total":2`) {
		t.Fatalf("GET /api/attention = %d %s, want total 2", rec.Code, rec.Body.String())
	}
	// limit caps the page but not the total.
	rec = itemsRequest(h, http.MethodGet, "/api/attention?limit=1", nil)
	if !strings.Contains(rec.Body.String(), `"total":2`) {
		t.Errorf("capped page lost the total: %s", rec.Body.String())
	}

	rec = itemsRequest(h, http.MethodPost, "/api/items/"+one.Item.ID+"/attention/dismiss", nil)
	if rec.Code != http.StatusNoContent {
		t.Fatalf("dismiss = %d (%s), want 204", rec.Code, rec.Body.String())
	}
	rec = itemsRequest(h, http.MethodGet, "/api/attention", nil)
	body := rec.Body.String()
	if !strings.Contains(body, `"total":1`) || strings.Contains(body, one.Item.ID) {
		t.Errorf("after dismiss = %s, want total 1 and only the other item", body)
	}
	if rec := itemsRequest(h, http.MethodPost, "/api/items/missing/attention/dismiss", nil); rec.Code != http.StatusNotFound {
		t.Errorf("dismiss missing = %d, want 404", rec.Code)
	}

	// Dismiss all: nothing left, total 0, hazard gone.
	rec = itemsRequest(h, http.MethodPost, "/api/attention/dismiss-all", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"dismissed":1`) {
		t.Fatalf("dismiss-all = %d %s", rec.Code, rec.Body.String())
	}
	rec = itemsRequest(h, http.MethodGet, "/api/attention", nil)
	if !strings.Contains(rec.Body.String(), `"total":0`) || !strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Errorf("after dismiss-all = %s, want empty", rec.Body.String())
	}

	// Retry all re-queues the undismissed ones.
	if _, err := library.RecordEnrichmentFailure(ctx, two.Item.ID, "failed again", nil); err != nil {
		t.Fatal(err)
	}
	rec = itemsRequest(h, http.MethodPost, "/api/attention/retry-all", nil)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"retried":1`) || !strings.Contains(rec.Body.String(), `"remaining":0`) {
		t.Errorf("retry-all = %d %s, want retried 1 remaining 0", rec.Code, rec.Body.String())
	}
	if after, _ := library.GetItem(ctx, two.Item.ID); after.State != "queued" {
		t.Errorf("retry-all left state = %q, want queued", after.State)
	}
}

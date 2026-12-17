package store

import (
	"context"
	"errors"
	"testing"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
)

// plans/14-quiet-chrome.md tests first 1–2: the migration seeds one default
// group holding every existing Space, and the group store never loses a Space.
func TestMigrationSeedsOneDefaultGroupWithEverySpace(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()

	groups, err := s.ListSpaceGroups(ctx)
	if err != nil {
		t.Fatalf("ListSpaceGroups: %v", err)
	}
	if len(groups) != 1 || groups[0].ID != DefaultSpaceGroupID || groups[0].Name != "Spaces" || groups[0].Position != 0 {
		t.Fatalf("groups = %+v, want the one seeded Spaces group", groups)
	}
	spaces, err := s.ListSpaces(ctx)
	if err != nil {
		t.Fatalf("ListSpaces: %v", err)
	}
	if len(spaces) == 0 {
		t.Fatal("no seeded spaces")
	}
	for _, space := range spaces {
		if space.GroupID == nil || *space.GroupID != DefaultSpaceGroupID {
			t.Errorf("space %s group = %v, want %s", space.Name, space.GroupID, DefaultSpaceGroupID)
		}
		if space.Icon != "" {
			t.Errorf("space %s icon = %q, want empty", space.Name, space.Icon)
		}
	}
}

func TestSpaceGroupLifecycleNeverLosesASpace(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	mustCreate(t, s, ItemInput{ID: "a", Note: "note"})

	inbox, err := s.CreateSpaceGroup(ctx, "  Inbox  ")
	if err != nil {
		t.Fatalf("CreateSpaceGroup(Inbox): %v", err)
	}
	if inbox.Name != "Inbox" || inbox.Position != 1 {
		t.Fatalf("created = %+v, want Inbox at position 1", inbox)
	}
	content, err := s.CreateSpaceGroup(ctx, "Content")
	if err != nil {
		t.Fatalf("CreateSpaceGroup(Content): %v", err)
	}

	// A Space created into a group lands there and keeps it through edits.
	space, err := s.CreateSpaceWith(ctx, "Reading", model.SpaceManual, "{}", "book-open", &inbox.ID)
	if err != nil {
		t.Fatalf("CreateSpaceWith: %v", err)
	}
	if space.GroupID == nil || *space.GroupID != inbox.ID || space.Icon != "book-open" {
		t.Fatalf("created space = %+v", space)
	}

	// Rename: whitespace collapses, empty is refused, 60-char cap applies.
	if _, err := s.UpdateSpaceGroup(ctx, inbox.ID, SpaceGroupPatch{Name: ptrSpace("Inbox   &   later")}); err != nil {
		t.Fatalf("rename: %v", err)
	}
	if _, err := s.UpdateSpaceGroup(ctx, inbox.ID, SpaceGroupPatch{Name: ptrSpace("   ")}); err == nil {
		t.Error("renaming a group to blank succeeded, want an error")
	}
	long := "0123456789012345678901234567890123456789012345678901234567890123456789"
	renamed, err := s.UpdateSpaceGroup(ctx, inbox.ID, SpaceGroupPatch{Name: &long})
	if err != nil {
		t.Fatalf("long rename: %v", err)
	}
	if len([]rune(renamed.Name)) != 60 {
		t.Errorf("capped name length = %d, want 60", len([]rune(renamed.Name)))
	}
	if _, err := s.UpdateSpaceGroup(ctx, inbox.ID, SpaceGroupPatch{Name: ptrSpace("Inbox")}); err != nil {
		t.Fatalf("rename back: %v", err)
	}

	// Reorder: moving Inbox after Content is dense and reversible.
	if _, err := s.UpdateSpaceGroup(ctx, inbox.ID, SpaceGroupPatch{Position: ptrSpaceInt(2)}); err != nil {
		t.Fatalf("move: %v", err)
	}
	groups, _ := s.ListSpaceGroups(ctx)
	if len(groups) != 3 || groups[0].ID != DefaultSpaceGroupID || groups[1].ID != content.ID || groups[2].ID != inbox.ID {
		t.Fatalf("order after move = %+v", groupIDs(groups))
	}
	for i, g := range groups {
		if g.Position != i {
			t.Errorf("group %s position = %d, want %d (dense order)", g.Name, g.Position, i)
		}
	}

	// Delete the middle group: its Spaces move to the first remaining group.
	middle := content.ID
	if _, err := s.UpdateSpace(ctx, space.ID, SpacePatch{SetGroup: true, GroupID: &middle}); err != nil {
		t.Fatalf("moving the space into Content: %v", err)
	}
	before, _ := s.ListSpaces(ctx)
	if err := s.DeleteSpaceGroup(ctx, content.ID); err != nil {
		t.Fatalf("DeleteSpaceGroup(Content): %v", err)
	}
	after, _ := s.ListSpaces(ctx)
	if len(after) != len(before) {
		t.Fatalf("deleting a group changed the Space count: %d -> %d", len(before), len(after))
	}
	moved, _ := s.GetSpace(ctx, space.ID)
	if moved.GroupID == nil || *moved.GroupID != DefaultSpaceGroupID {
		t.Errorf("space group after its group was deleted = %v, want the first remaining group", moved.GroupID)
	}

	// Delete the remaining groups one by one: the last delete leaves its Spaces
	// ungrouped, none lost.
	if err := s.DeleteSpaceGroup(ctx, DefaultSpaceGroupID); err != nil {
		t.Fatalf("DeleteSpaceGroup(second-to-last): %v", err)
	}
	if err := s.DeleteSpaceGroup(ctx, inbox.ID); err != nil {
		t.Fatalf("DeleteSpaceGroup(last): %v", err)
	}
	groups, _ = s.ListSpaceGroups(ctx)
	if len(groups) != 0 {
		t.Fatalf("groups after deleting them all = %+v, want none", groupIDs(groups))
	}
	ungrouped, _ := s.ListSpaces(ctx)
	if len(ungrouped) != len(before) {
		t.Fatalf("deleting the last group lost Spaces: %d -> %d", len(before), len(ungrouped))
	}
	for _, sp := range ungrouped {
		if sp.GroupID != nil {
			t.Errorf("space %s still in group %v after the last group was deleted", sp.Name, *sp.GroupID)
		}
	}
	if err := s.DeleteSpaceGroup(ctx, "missing"); !errors.Is(err, ErrSpaceGroupNotFound) {
		t.Errorf("deleting a missing group = %v, want ErrSpaceGroupNotFound", err)
	}
}

func TestSpacePatchIconAndGroupValidation(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	groups, _ := s.ListSpaceGroups(ctx)
	groupID := groups[0].ID
	space, err := s.CreateSpace(ctx, "Homelab", model.SpaceAuto, "{}")
	if err != nil {
		t.Fatal(err)
	}
	icon := "server"
	if _, err := s.UpdateSpace(ctx, space.ID, SpacePatch{Icon: &icon, SetGroup: true, GroupID: &groupID}); err != nil {
		t.Fatalf("set icon + group: %v", err)
	}
	got, _ := s.GetSpace(ctx, space.ID)
	if got.Icon != "server" || got.GroupID == nil || *got.GroupID != groupID {
		t.Errorf("after patch = icon %q group %v", got.Icon, got.GroupID)
	}
	bad := "Not An Icon!"
	if _, err := s.UpdateSpace(ctx, space.ID, SpacePatch{Icon: &bad}); err == nil {
		t.Error("invalid icon key accepted, want an error")
	}
	longKey := "abcdefghijklmnopqrstuvwxyz0123456789"
	if _, err := s.UpdateSpace(ctx, space.ID, SpacePatch{Icon: &longKey}); err == nil {
		t.Error("33-character icon key accepted, want an error")
	}
	// Unknown keys with a valid charset are accepted; the client falls back.
	unknown := "definitely-not-an-icon"
	if _, err := s.UpdateSpace(ctx, space.ID, SpacePatch{Icon: &unknown}); err != nil {
		t.Errorf("valid-shaped unknown icon = %v, want accepted", err)
	}
	missing := "no-such-group"
	if _, err := s.UpdateSpace(ctx, space.ID, SpacePatch{SetGroup: true, GroupID: &missing}); !errors.Is(err, ErrSpaceGroupNotFound) {
		t.Errorf("unknown group = %v, want ErrSpaceGroupNotFound", err)
	}
	// SetGroup with a nil id ungroups, and leaves alone without SetGroup.
	if _, err := s.UpdateSpace(ctx, space.ID, SpacePatch{SetGroup: true, GroupID: nil}); err != nil {
		t.Fatalf("ungroup: %v", err)
	}
	if got, _ := s.GetSpace(ctx, space.ID); got.GroupID != nil {
		t.Errorf("group after ungroup = %v, want nil", got.GroupID)
	}
	// System spaces can take an icon and a group without being renamed.
	later, err := s.SpaceBySlug(ctx, "read-later")
	if err != nil {
		t.Fatal(err)
	}
	clock := "clock"
	if _, err := s.UpdateSpace(ctx, later.ID, SpacePatch{Icon: &clock, SetGroup: true, GroupID: &groupID}); err != nil {
		t.Errorf("system space icon/group = %v, want allowed", err)
	}
}

func TestAttentionDismissRules(t *testing.T) {
	s := openTestStore(t)
	ctx := context.Background()
	mustCreate(t, s, ItemInput{ID: "a", Note: "fails"})
	mustCreate(t, s, ItemInput{ID: "b", Note: "also fails"})
	for _, id := range []string{"a", "b"} {
		if _, err := s.RecordEnrichmentFailure(ctx, id, "could not read it", nil); err != nil {
			t.Fatalf("RecordEnrichmentFailure(%s): %v", id, err)
		}
	}
	if n, _ := s.UndismissedFailedCount(ctx); n != 2 {
		t.Fatalf("count = %d, want 2", n)
	}

	// Dismiss one: it leaves the list and the count, the row stays failed.
	if err := s.DismissAttention(ctx, "a"); err != nil {
		t.Fatalf("DismissAttention: %v", err)
	}
	items, _ := s.FailedItems(ctx, 10)
	if len(items) != 1 || items[0].ID != "b" {
		t.Fatalf("FailedItems after dismiss = %v, want only b", ids(items))
	}
	if n, _ := s.UndismissedFailedCount(ctx); n != 1 {
		t.Errorf("count after dismiss = %d, want 1", n)
	}
	raw, _ := s.GetItem(ctx, "a")
	if raw.State != model.StateFailed || raw.LastError != "could not read it" || raw.AttentionDismissedAt == nil {
		t.Errorf("dismissed row = state %q error %q dismissed %v; want untouched except the timestamp", raw.State, raw.LastError, raw.AttentionDismissedAt)
	}
	// Dismissing twice is idempotent and a non-failed row is a no-op.
	if err := s.DismissAttention(ctx, "a"); err != nil {
		t.Errorf("second dismiss = %v", err)
	}
	mustCreate(t, s, ItemInput{ID: "queued", Note: "waiting"})
	if err := s.DismissAttention(ctx, "queued"); err != nil {
		t.Errorf("dismissing a non-failed item = %v", err)
	}
	if err := s.DismissAttention(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Errorf("dismissing a missing item = %v, want ErrNotFound", err)
	}

	// A new failure of a dismissed row clears the dismissal.
	if _, err := s.RecordEnrichmentFailure(ctx, "a", "failed again", nil); err != nil {
		t.Fatalf("RecordEnrichmentFailure again: %v", err)
	}
	if n, _ := s.UndismissedFailedCount(ctx); n != 2 {
		t.Errorf("count after a new failure = %d, want 2 (dismissal cleared)", n)
	}

	// Retrying clears the dismissal too.
	if err := s.RetryItem(ctx, "b"); err != nil {
		t.Fatalf("RetryItem: %v", err)
	}
	if n, _ := s.UndismissedFailedCount(ctx); n != 1 {
		t.Errorf("count after retry = %d, want 1", n)
	}
	if b, _ := s.GetItem(ctx, "b"); b.AttentionDismissedAt != nil {
		t.Errorf("retry left attention_dismissed_at set: %v", b.AttentionDismissedAt)
	}

	// Dismiss-all clears every undismissed failure and reports the number.
	if _, err := s.RecordEnrichmentFailure(ctx, "b", "failed again", nil); err != nil {
		t.Fatal(err)
	}
	dismissed, err := s.DismissAllAttention(ctx)
	if err != nil || dismissed != 2 {
		t.Fatalf("DismissAllAttention = %d, %v; want 2", dismissed, err)
	}
	if n, _ := s.UndismissedFailedCount(ctx); n != 0 {
		t.Errorf("count after dismiss-all = %d, want 0", n)
	}

	// Retry-all re-queues undismissed failures, honours the limit and reports
	// the full remainder, not just what a limit+1 probe saw (pi-review on #148).
	for _, id := range []string{"a", "b"} {
		if _, err := s.RecordEnrichmentFailure(ctx, id, "still failing", nil); err != nil {
			t.Fatal(err)
		}
	}
	mustCreate(t, s, ItemInput{ID: "c", Note: "also fails"})
	if _, err := s.RecordEnrichmentFailure(ctx, "c", "still failing", nil); err != nil {
		t.Fatal(err)
	}
	// Three waiting: retrying one leaves two, even though limit+1 only sees one
	// past the slice.
	retried, remaining, err := s.RetryFailed(ctx, 1)
	if err != nil {
		t.Fatalf("RetryFailed(1): %v", err)
	}
	if retried != 1 || remaining != 2 {
		t.Errorf("RetryFailed(1) = retried %d, remaining %d; want 1, 2", retried, remaining)
	}
	retried, remaining, err = s.RetryFailed(ctx, 1)
	if err != nil || retried != 1 || remaining != 1 {
		t.Errorf("RetryFailed(1) again = %d, %d, %v; want 1, 1", retried, remaining, err)
	}
	retried, remaining, err = s.RetryFailed(ctx, 200)
	if err != nil || retried != 1 || remaining != 0 {
		t.Errorf("RetryFailed(rest) = %d, %d, %v; want 1, 0", retried, remaining, err)
	}
	if n, _ := s.UndismissedFailedCount(ctx); n != 0 {
		t.Errorf("count after retry-all = %d, want 0", n)
	}
}

func ptrSpace(s string) *string { return &s }
func ptrSpaceInt(n int) *int    { return &n }

func groupIDs(groups []model.SpaceGroup) []string {
	out := make([]string, 0, len(groups))
	for _, g := range groups {
		out = append(out, g.ID)
	}
	return out
}

package workerclient

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
)

// plans/04 test 5 — rotation and revocation go through the Worker's /admin/tokens
// with the potato credential, and the listing never carries a secret.

func TestTokensListsWithThePotatoCredential(t *testing.T) {
	w := newFakeWorker(t, func(rw http.ResponseWriter, _ *http.Request) {
		_, _ = rw.Write([]byte(`{"tokens":[
			{"id":"shortcut","scope":"door","label":"shortcut","last_seen_at":1795113823,"created_at":1,"revoked_at":null},
			{"id":"telegram","scope":"door","label":"telegram","last_seen_at":null,"created_at":2,"revoked_at":5}]}`))
	})
	tokens, err := newTestClient(t, w.server.URL).Tokens(context.Background())
	if err != nil {
		t.Fatalf("Tokens: %v", err)
	}
	if len(tokens) != 2 || tokens[0].ID != "shortcut" || *tokens[0].LastSeenAt != 1795113823 {
		t.Fatalf("tokens = %+v", tokens)
	}
	if tokens[0].RevokedAt != nil || tokens[1].RevokedAt == nil || tokens[1].LastSeenAt != nil {
		t.Errorf("nullable times were not preserved: %+v", tokens)
	}
	got := w.calls()[0]
	if got.Method != "GET" || got.Path != "/admin/tokens" || got.Header.Get("Authorization") != "Bearer potato-token" {
		t.Errorf("request = %+v", got)
	}
}

func TestTokensRejectsAnAnswerWithoutATokensArray(t *testing.T) {
	w := newFakeWorker(t, func(rw http.ResponseWriter, _ *http.Request) { _, _ = rw.Write([]byte(`{}`)) })
	if _, err := newTestClient(t, w.server.URL).Tokens(context.Background()); err == nil {
		t.Fatal("an answer with no tokens array was accepted")
	}
}

func TestRotateTokenReturnsThePlaintext(t *testing.T) {
	w := newFakeWorker(t, func(rw http.ResponseWriter, _ *http.Request) {
		_, _ = rw.Write([]byte(`{"id":"telegram","token":"new-secret","webhook":"set"}`))
	})
	got, err := newTestClient(t, w.server.URL).RotateToken(context.Background(), "telegram")
	if err != nil {
		t.Fatalf("RotateToken: %v", err)
	}
	if got != (Rotated{ID: "telegram", Token: "new-secret", Webhook: "set"}) {
		t.Errorf("rotated = %+v", got)
	}
	if c := w.calls()[0]; c.Method != "POST" || c.Path != "/admin/tokens/telegram/rotate" {
		t.Errorf("request = %+v", c)
	}
}

func TestRotateTokenRefusesAnAnswerWithoutAToken(t *testing.T) {
	w := newFakeWorker(t, func(rw http.ResponseWriter, _ *http.Request) { _, _ = rw.Write([]byte(`{"id":"shortcut"}`)) })
	if _, err := newTestClient(t, w.server.URL).RotateToken(context.Background(), "shortcut"); err == nil {
		t.Fatal("a rotation with no token was accepted")
	}
}

func TestRevokeTokenPostsAndSurfacesWorkerErrors(t *testing.T) {
	w := newFakeWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "nope") {
			rw.WriteHeader(http.StatusNotFound)
			_, _ = rw.Write([]byte(`{"error":"no such door"}`))
			return
		}
		_, _ = rw.Write([]byte(`{"id":"shortcut","revoked":true}`))
	})
	c := newTestClient(t, w.server.URL)
	if err := c.RevokeToken(context.Background(), "shortcut"); err != nil {
		t.Fatalf("RevokeToken: %v", err)
	}
	if got := w.calls()[0]; got.Method != "POST" || got.Path != "/admin/tokens/shortcut/revoke" {
		t.Errorf("request = %+v", got)
	}
	var apiErr *Error
	if err := c.RevokeToken(context.Background(), "nope"); !errors.As(err, &apiErr) || apiErr.Status != 404 {
		t.Errorf("err = %v, want a typed 404", err)
	}
}

func TestADoorNameThatIsNotOneNeverBecomesARequest(t *testing.T) {
	w := newFakeWorker(t, func(rw http.ResponseWriter, _ *http.Request) { _, _ = rw.Write([]byte(`{}`)) })
	c := newTestClient(t, w.server.URL)
	for _, name := range []string{"../jobs", "a/b", "", "Telegram", "x?y"} {
		if err := c.RevokeToken(context.Background(), name); err == nil {
			t.Errorf("RevokeToken(%q) was accepted", name)
		}
		if _, err := c.RotateToken(context.Background(), name); err == nil {
			t.Errorf("RotateToken(%q) was accepted", name)
		}
	}
	if n := len(w.calls()); n != 0 {
		t.Errorf("%d requests were sent", n)
	}
}

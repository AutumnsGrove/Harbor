package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/AutumnsGrove/Harbor/server/internal/workerclient"
)

// plans/04 test 5 — GET /api/doors never returns a secret, rotation hands the new
// plaintext back once, and the potato's own credential is not manageable here.

type fakeDoors struct {
	tokens  []workerclient.Token
	rotated workerclient.Rotated
	err     error
	calls   []string
}

func (f *fakeDoors) Tokens(context.Context) ([]workerclient.Token, error) { return f.tokens, f.err }
func (f *fakeDoors) RotateToken(_ context.Context, d string) (workerclient.Rotated, error) {
	f.calls = append(f.calls, "rotate:"+d)
	return f.rotated, f.err
}
func (f *fakeDoors) RevokeToken(_ context.Context, d string) error {
	f.calls = append(f.calls, "revoke:"+d)
	return f.err
}

func doorsHandler(t *testing.T, source DoorSource, logs *bytes.Buffer) http.Handler {
	t.Helper()
	var log *slog.Logger
	if logs != nil {
		log = slog.New(slog.NewTextHandler(logs, nil))
	}
	return New(testConfig(t), log, testAssets(), WithDoors(source)).Handler()
}

func i64(n int64) *int64 { return &n }

func TestDoorsListsBothPublicDoorsWithoutTheCredential(t *testing.T) {
	src := &fakeDoors{tokens: []workerclient.Token{
		{ID: "potato", Scope: "potato", LastSeenAt: i64(5)},
		{ID: "shortcut", Scope: "door", LastSeenAt: i64(1795113823)},
		{ID: "telegram", Scope: "door", RevokedAt: i64(9)},
	}}
	rec := authed(doorsHandler(t, src, nil), http.MethodGet, "/api/doors")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	var body doorsResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !body.Configured || len(body.Doors) != 2 {
		t.Fatalf("body = %+v", body)
	}
	tg, sc := body.Doors[0], body.Doors[1]
	if tg.ID != "telegram" || tg.State != "revoked" || tg.LastSeenAt != nil {
		t.Errorf("telegram = %+v", tg)
	}
	if sc.ID != "shortcut" || sc.State != "active" || sc.LastSeenAt == nil || sc.LastSeenAt.Unix() != 1795113823 {
		t.Errorf("shortcut = %+v", sc)
	}
	if strings.Contains(rec.Body.String(), "potato") {
		t.Errorf("the potato credential is listed: %s", rec.Body)
	}
}

func TestDoorsJSONShapeCarriesNoSecret(t *testing.T) {
	src := &fakeDoors{tokens: []workerclient.Token{{ID: "shortcut", Scope: "door"}}}
	rec := authed(doorsHandler(t, src, nil), http.MethodGet, "/api/doors")
	var raw struct {
		Doors []map[string]any `json:"doors"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	for _, d := range raw.Doors {
		for key := range d {
			switch key {
			case "id", "label", "state", "lastSeenAt":
			default:
				t.Errorf("unexpected door field %q", key)
			}
		}
	}
	if raw.Doors[1]["state"] != "unset" && raw.Doors[0]["state"] != "unset" {
		t.Errorf("a door the Worker does not know should be unset: %+v", raw.Doors)
	}
}

func TestDoorsWithoutAWorkerSaysNotConfigured(t *testing.T) {
	h := New(testConfig(t), nil, testAssets()).Handler()
	rec := authed(h, http.MethodGet, "/api/doors")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"configured":false`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if rec := authed(h, http.MethodPost, "/api/doors/shortcut/rotate"); rec.Code != http.StatusConflict {
		t.Errorf("rotate with no Worker = %d, want 409", rec.Code)
	}
}

func TestRotateReturnsThePlaintextOnceAndNeverLogsIt(t *testing.T) {
	const secret = "plaintext-secret-value-1234567890"
	src := &fakeDoors{rotated: workerclient.Rotated{ID: "telegram", Token: secret, Webhook: "set"}}
	var logs bytes.Buffer
	rec := authed(doorsHandler(t, src, &logs), http.MethodPost, "/api/doors/telegram/rotate")
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	got := decode(t, rec)
	if got["token"] != secret || got["webhook"] != "set" {
		t.Errorf("body = %v", got)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", rec.Header().Get("Cache-Control"))
	}
	if strings.Contains(logs.String(), secret) {
		t.Errorf("the secret reached the log: %s", logs.String())
	}
	// A later listing must not be able to return it.
	src.tokens = []workerclient.Token{{ID: "telegram", Scope: "door"}}
	if list := authed(doorsHandler(t, src, nil), http.MethodGet, "/api/doors"); strings.Contains(list.Body.String(), secret) {
		t.Errorf("the listing carries the secret")
	}
}

func TestRevokeCallsTheWorkerForThatDoorOnly(t *testing.T) {
	src := &fakeDoors{}
	rec := authed(doorsHandler(t, src, nil), http.MethodPost, "/api/doors/shortcut/revoke")
	if rec.Code != http.StatusOK || strings.Join(src.calls, ",") != "revoke:shortcut" {
		t.Fatalf("%d calls=%v", rec.Code, src.calls)
	}
}

func TestOnlyThePublicDoorsAreManageable(t *testing.T) {
	src := &fakeDoors{}
	h := doorsHandler(t, src, nil)
	for _, path := range []string{
		"/api/doors/potato/rotate", "/api/doors/potato/revoke", "/api/doors/quick/rotate",
		"/api/doors/shortcut", "/api/doors/shortcut/delete",
	} {
		if rec := authed(h, http.MethodPost, path); rec.Code != http.StatusNotFound {
			t.Errorf("POST %s = %d, want 404", path, rec.Code)
		}
	}
	// The mux cleans these paths with a redirect before any handler runs.
	for _, path := range []string{"/api/doors//rotate", "/api/doors/../x/rotate"} {
		if rec := authed(h, http.MethodPost, path); rec.Code != http.StatusTemporaryRedirect && rec.Code != http.StatusNotFound {
			t.Errorf("POST %s = %d, want a redirect or 404", path, rec.Code)
		}
	}
	if len(src.calls) != 0 {
		t.Errorf("the Worker was called: %v", src.calls)
	}
	if rec := authed(h, http.MethodGet, "/api/doors/shortcut/rotate"); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET rotate = %d, want 405", rec.Code)
	}
}

func TestWorkerFailuresBecomeABadGatewayWithoutDetail(t *testing.T) {
	src := &fakeDoors{err: errors.New("worker said: secret-detail")}
	h := doorsHandler(t, src, nil)
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/doors"},
		{http.MethodPost, "/api/doors/shortcut/rotate"},
		{http.MethodPost, "/api/doors/shortcut/revoke"},
	} {
		rec := authed(h, tc.method, tc.path)
		if rec.Code != http.StatusBadGateway || strings.Contains(rec.Body.String(), "secret-detail") {
			t.Errorf("%s %s = %d %s", tc.method, tc.path, rec.Code, rec.Body)
		}
	}
}

func TestDoorsNeedTheTailnetIdentity(t *testing.T) {
	h := doorsHandler(t, &fakeDoors{}, nil)
	for _, tc := range []struct{ method, path string }{
		{http.MethodGet, "/api/doors"}, {http.MethodPost, "/api/doors/shortcut/rotate"},
	} {
		if rec := request(h, tc.method, tc.path, nil); rec.Code != http.StatusForbidden {
			t.Errorf("%s %s without identity = %d, want 403", tc.method, tc.path, rec.Code)
		}
	}
}

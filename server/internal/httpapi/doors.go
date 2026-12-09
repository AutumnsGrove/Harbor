// The public doors' tokens (Settings → Doors). The Worker holds them hashed; the
// potato only asks the Worker to list, rotate or revoke, and a rotated token's
// plaintext passes through here once on its way to the person. It is never
// logged, never stored, and the response that carries it is marked no-store.
package httpapi

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/AutumnsGrove/Harbor/server/internal/workerclient"
)

// DoorSource is the Worker's token administration. An interface, like
// PendingSource, so the handler can do nothing else with the Worker.
type DoorSource interface {
	Tokens(ctx context.Context) ([]workerclient.Token, error)
	RotateToken(ctx context.Context, door string) (workerclient.Rotated, error)
	RevokeToken(ctx context.Context, door string) error
}

// WithDoors lets Settings manage the public doors' tokens. Without it the page
// says there is no Worker to manage.
func WithDoors(source DoorSource) Option {
	return func(s *Server) { s.doors = source }
}

// doorList is every door the person can manage, in the order Settings shows them.
// The potato's own credential is deliberately absent: it cannot be rotated here.
var doorList = []struct{ id, label string }{
	{"telegram", "Telegram"},
	{"shortcut", "iOS Shortcut"},
}

type doorDTO struct {
	ID         string     `json:"id"`
	Label      string     `json:"label"`
	State      string     `json:"state"` // active | revoked | unset
	LastSeenAt *time.Time `json:"lastSeenAt"`
}

type doorsResponse struct {
	Configured bool      `json:"configured"`
	Doors      []doorDTO `json:"doors"`
}

func isDoor(id string) bool {
	for _, d := range doorList {
		if d.id == id {
			return true
		}
	}
	return false
}

func (s *Server) listDoors(w http.ResponseWriter, r *http.Request) {
	if s.doors == nil {
		writeJSON(w, http.StatusOK, doorsResponse{Doors: []doorDTO{}})
		return
	}
	tokens, err := s.doors.Tokens(r.Context())
	if err != nil {
		s.log.Warn("the door list is unavailable", "error", err)
		writeError(w, http.StatusBadGateway, "the Worker's door list is unavailable")
		return
	}
	byID := make(map[string]workerclient.Token, len(tokens))
	for _, t := range tokens {
		byID[t.ID] = t
	}
	out := doorsResponse{Configured: true, Doors: make([]doorDTO, 0, len(doorList))}
	for _, d := range doorList {
		dto := doorDTO{ID: d.id, Label: d.label, State: "unset"}
		if t, ok := byID[d.id]; ok {
			dto.State = "active"
			if t.RevokedAt != nil {
				dto.State = "revoked"
			}
			if t.LastSeenAt != nil {
				seen := time.Unix(*t.LastSeenAt, 0).UTC()
				dto.LastSeenAt = &seen
			}
		}
		out.Doors = append(out.Doors, dto)
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) doorByPath(w http.ResponseWriter, r *http.Request) {
	id, action, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/api/doors/"), "/")
	if !isDoor(id) || (action != "rotate" && action != "revoke") {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.doors == nil {
		writeError(w, http.StatusConflict, "no Worker is configured, so there are no public doors to manage")
		return
	}

	if action == "revoke" {
		if err := s.doors.RevokeToken(r.Context(), id); err != nil {
			s.log.Warn("revoking a door failed", "door", id, "error", err)
			writeError(w, http.StatusBadGateway, "the Worker did not revoke that door")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"id": id, "revoked": true})
		return
	}

	rotated, err := s.doors.RotateToken(r.Context(), id)
	if err != nil {
		s.log.Warn("rotating a door failed", "door", id, "error", err)
		writeError(w, http.StatusBadGateway, "the Worker did not rotate that door")
		return
	}
	// The one place a secret crosses this process. No caching, and nothing above
	// logs the value: only the door and the error are named.
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, rotated)
}

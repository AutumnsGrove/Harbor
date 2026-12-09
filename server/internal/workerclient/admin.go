package workerclient

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
)

// doorName is the only shape a door id takes. Checking it here means a bad name
// never becomes a request, rather than relying on escaping alone.
var doorName = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

// The Worker's door-token administration (design.md §4, `/admin/tokens`). The
// potato never keeps a door token's plaintext: Rotate hands it back once, and the
// caller shows it to the person and drops it.

// Token is one row of the Worker's token table as it is reported: never the
// secret and never the hash. Times are unix seconds, nil when unset.
type Token struct {
	ID         string `json:"id"`
	Scope      string `json:"scope"`
	Label      string `json:"label"`
	LastSeenAt *int64 `json:"last_seen_at"`
	CreatedAt  int64  `json:"created_at"`
	RevokedAt  *int64 `json:"revoked_at"`
}

// Rotated is the answer to a rotation. Token is shown exactly once. Webhook is
// only set for the telegram door: "set", "failed" or "skipped".
type Rotated struct {
	ID      string `json:"id"`
	Token   string `json:"token"`
	Webhook string `json:"webhook,omitempty"`
}

// Tokens lists every token the Worker knows, the potato's own included.
func (c *Client) Tokens(ctx context.Context) ([]Token, error) {
	data, err := c.do(ctx, "GET", "/admin/tokens", nil, nil)
	if err != nil {
		return nil, err
	}
	var body struct {
		Tokens *[]Token `json:"tokens"`
	}
	if err := json.Unmarshal(data, &body); err != nil || body.Tokens == nil {
		return nil, fmt.Errorf("workerclient: /admin/tokens did not answer with a tokens array")
	}
	return *body.Tokens, nil
}

// RotateToken replaces a door's token and returns the new plaintext.
func (c *Client) RotateToken(ctx context.Context, door string) (Rotated, error) {
	if !doorName.MatchString(door) {
		return Rotated{}, fmt.Errorf("workerclient: %q is not a door name", door)
	}
	data, err := c.do(ctx, "POST", "/admin/tokens/"+url.PathEscape(door)+"/rotate", nil, nil)
	if err != nil {
		return Rotated{}, err
	}
	var out Rotated
	if err := json.Unmarshal(data, &out); err != nil || out.Token == "" {
		return Rotated{}, fmt.Errorf("workerclient: rotating %q did not return a token", door)
	}
	return out, nil
}

// RevokeToken disables a door. It is idempotent at the Worker.
func (c *Client) RevokeToken(ctx context.Context, door string) error {
	if !doorName.MatchString(door) {
		return fmt.Errorf("workerclient: %q is not a door name", door)
	}
	_, err := c.do(ctx, "POST", "/admin/tokens/"+url.PathEscape(door)+"/revoke", nil, nil)
	return err
}

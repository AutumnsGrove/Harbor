package workerclient

import (
	"context"
	"encoding/json"
	"fmt"
)

// DeleteObjects asks the Worker to delete R2 keys under incoming/, media/ or
// archives/. The potato holds no R2 credential, so a purge goes through here;
// the Worker refuses backup keys and anything outside the three prefixes.
func (c *Client) DeleteObjects(ctx context.Context, keys []string) (int, error) {
	if len(keys) == 0 {
		return 0, nil
	}
	raw, err := c.do(ctx, "DELETE", "/objects", nil, map[string]any{"keys": keys})
	if err != nil {
		return 0, err
	}
	var response struct {
		Deleted int `json:"deleted"`
	}
	if err := json.Unmarshal(raw, &response); err != nil {
		return 0, fmt.Errorf("workerclient: /objects answered something that is not a count: %w", err)
	}
	return response.Deleted, nil
}

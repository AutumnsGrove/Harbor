package workerclient

import (
	"context"
	"encoding/json"
	"fmt"
)

// maxObjectKeys is the Worker's per-call cap on DELETE /objects. A purge batch
// can hold more keys than this (200 items, several media rows each), so the
// client chunks rather than letting the Worker refuse the whole call.
const maxObjectKeys = 100

// DeleteObjects asks the Worker to delete R2 keys under incoming/, media/ or
// archives/. The potato holds no R2 credential, so a purge goes through here;
// the Worker refuses backup keys and anything outside the three prefixes.
func (c *Client) DeleteObjects(ctx context.Context, keys []string) (int, error) {
	total := 0
	for start := 0; start < len(keys); start += maxObjectKeys {
		end := start + maxObjectKeys
		if end > len(keys) {
			end = len(keys)
		}
		raw, err := c.do(ctx, "DELETE", "/objects", nil, map[string]any{"keys": keys[start:end]})
		if err != nil {
			return total, err
		}
		var response struct {
			Deleted int `json:"deleted"`
		}
		if err := json.Unmarshal(raw, &response); err != nil {
			return total, fmt.Errorf("workerclient: /objects answered something that is not a count: %w", err)
		}
		total += response.Deleted
	}
	return total, nil
}

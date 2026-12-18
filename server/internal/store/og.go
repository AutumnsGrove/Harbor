package store

import (
	"encoding/json"
	"strings"
)

// preserveCoverJSON keeps the picture a row already had when a fresh read found
// none. A Raindrop import stores its cover in og_json; a later re-read of a page
// with no og:image must not erase it (issue #154). A new image always wins.
func preserveCoverJSON(oldJSON, newJSON string) string {
	freshText := jsonOr(newJSON, "{}")
	var fresh, old map[string]any
	if err := json.Unmarshal([]byte(freshText), &fresh); err != nil {
		fresh = nil
	}
	if err := json.Unmarshal([]byte(oldJSON), &old); err != nil {
		old = nil
	}
	if fresh != nil && !hasImage(fresh) && old != nil {
		for _, key := range []string{"image", "cover"} {
			if value, ok := old[key].(string); ok && strings.TrimSpace(value) != "" {
				if current, ok := fresh[key].(string); !ok || strings.TrimSpace(current) == "" {
					fresh[key] = value
				}
			}
		}
		if out, err := json.Marshal(fresh); err == nil {
			return string(out)
		}
	}
	return freshText
}

func hasImage(og map[string]any) bool {
	for _, key := range []string{"image", "cover"} {
		if value, ok := og[key].(string); ok && strings.TrimSpace(value) != "" {
			return true
		}
	}
	return false
}

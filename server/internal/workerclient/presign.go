package workerclient

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
)

// PresignResult is the Worker's short-lived GET for one known R2 key.
type PresignResult struct {
	URL       string `json:"url"`
	ExpiresAt int64  `json:"expires_at"`
}

// Presign asks the Worker for a short-lived read URL for one known key. The
// potato holds no R2 credential, so archive HTML/screenshots/PDFs reach the
// browser through this signed redirect and never through the potato. download
// adds an attachment disposition (archives only).
func (c *Client) Presign(ctx context.Context, key string, download bool) (PresignResult, error) {
	if key == "" {
		return PresignResult{}, fmt.Errorf("workerclient: a key is required")
	}
	q := url.Values{"key": {key}}
	if download {
		q.Set("download", "1")
	}
	raw, err := c.do(ctx, http.MethodGet, "/presign", q, nil)
	if err != nil {
		return PresignResult{}, err
	}
	var result PresignResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return PresignResult{}, fmt.Errorf("workerclient: /presign answered something that is not a presign: %w", err)
	}
	if result.URL == "" {
		return PresignResult{}, fmt.Errorf("workerclient: /presign answered without a url")
	}
	return result, nil
}

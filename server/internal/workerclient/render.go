package workerclient

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/AutumnsGrove/Harbor/contracts"
)

// RenderRequest is one archive render ask: contracts/render.schema.json.
// Kinds defaults to html+screenshot at the Worker; Scheduled marks link-checker
// and backfill work (the 450 s/day budget), never a new save.
type RenderRequest struct {
	ItemID    string   `json:"item_id"`
	URL       string   `json:"url"`
	Kinds     []string `json:"kinds,omitempty"`
	Scheduled bool     `json:"scheduled,omitempty"`
}

// RenderArtifact is one stage's outcome from the Worker. Failed stages carry
// Error and MS; successful ones carry Key, Bytes and SHA256.
type RenderArtifact struct {
	OK     bool   `json:"ok"`
	Key    string `json:"key,omitempty"`
	Bytes  int64  `json:"bytes,omitempty"`
	SHA256 string `json:"sha256,omitempty"`
	Error  string `json:"error,omitempty"`
	MS     int64  `json:"ms"`
}

// RenderResult is one session's answer: contracts/render-result.schema.json.
type RenderResult struct {
	ItemID      string                    `json:"item_id"`
	URL         string                    `json:"url"`
	ContentHash string                    `json:"content_hash"`
	BrowserMS   int64                     `json:"browser_ms"`
	Results     map[string]RenderArtifact `json:"results"`
}

// renderTimeout covers the Worker's worst-case synchronous session: launch,
// new page, viewport, navigation (20 s), the 1.5 s wait, each artifact stage
// (30 s) and close. DefaultTimeout (30 s) would cancel slow-but-working pages
// and burn archive attempts while the Worker still finishes.
const renderTimeout = 4 * time.Minute

// Render asks the Worker to render an item's page into R2. The request is
// validated against the shared schema before it goes out, and the answer
// against the result schema before the caller sees it — a partial answer with
// one failed stage is a normal, valid result.
func (c *Client) Render(ctx context.Context, req RenderRequest) (RenderResult, error) {
	rawReq, err := json.Marshal(req)
	if err != nil {
		return RenderResult{}, fmt.Errorf("workerclient: encode render request: %w", err)
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(rawReq))
	if err != nil {
		return RenderResult{}, fmt.Errorf("workerclient: render request is not JSON: %w", err)
	}
	if err := contracts.Validate(contracts.Render, doc); err != nil {
		return RenderResult{}, fmt.Errorf("workerclient: render request does not match contracts/render.schema.json: %w", err)
	}

	// Send the map form so unknown fields stay absent exactly as validated.
	var body map[string]any
	if err := json.Unmarshal(rawReq, &body); err != nil {
		return RenderResult{}, fmt.Errorf("workerclient: encode render request: %w", err)
	}
	raw, err := c.doWithClient(ctx, &http.Client{Transport: c.http.Transport, Timeout: renderTimeout}, http.MethodPost, "/render", nil, body)
	if err != nil {
		return RenderResult{}, err
	}
	doc, err = jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return RenderResult{}, fmt.Errorf("workerclient: /render answer is not JSON: %w", err)
	}
	if err := contracts.Validate(contracts.RenderResult, doc); err != nil {
		return RenderResult{}, fmt.Errorf("workerclient: /render answer does not match contracts/render-result.schema.json: %w", err)
	}
	var result RenderResult
	if err := json.Unmarshal(raw, &result); err != nil {
		return RenderResult{}, fmt.Errorf("workerclient: decode /render answer: %w", err)
	}
	return result, nil
}

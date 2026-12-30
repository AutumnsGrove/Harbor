package notebook

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// The two names `harbor export --push` reads. HARBOR_INGEST_TOKEN is the token minted for harbor in the
// notebook (`ink ingest-token mint harbor`, ink docs/INGEST.md) and lives in ~/Harbor/.env; it is never
// printed, logged or put in an error. Names only in docs.
const (
	TokenEnv = "HARBOR_INGEST_TOKEN"
	URLEnv   = "HARBOR_INGEST_URL"
)

// DefaultIngestURL is the notebook on the same box: the push runs as a one-off `docker compose run
// --network host`, which shares the potato's loopback, so Harbor reaches the notebook's listener directly.
const DefaultIngestURL = "http://127.0.0.1:8902"

// PushResult is one item's outcome at the ingest door. Result is created, updated or unchanged on
// success; Failed carries Message (a short reason, never note words) otherwise.
type PushResult struct {
	Path    string
	Result  string
	Message string
	Failed  bool
}

// Push sends every note to the notebook's ingest door, one request per note, in the given order. It
// stops early on 401: a refused token will refuse every remaining item too. The token is only ever placed
// in the Authorization header — never printed, logged or put in an error.
func Push(ctx context.Context, client *http.Client, baseURL, token string, notes []Note) ([]PushResult, error) {
	if strings.TrimSpace(token) == "" {
		return nil, errors.New("notebook: no ingest token; set " + TokenEnv + " to the token minted for harbor")
	}
	endpoint, err := ingestEndpoint(baseURL)
	if err != nil {
		return nil, err
	}
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	results := make([]PushResult, 0, len(notes))
	for i, note := range notes {
		// an interrupted run is an interruption, not a batch of per-item failures: stop before the next
		// note and hand the caller the context's error so the CLI exits non-zero without pretending
		// the rest were tried
		if err := ctx.Err(); err != nil {
			return results, err
		}
		out := pushOne(ctx, client, endpoint, strings.TrimSpace(token), note)
		if out.canceled {
			return results, ctx.Err()
		}
		results = append(results, out.PushResult)
		if out.unauthorized {
			for _, rest := range notes[i+1:] {
				results = append(results, PushResult{
					Path: rest.Path, Failed: true, Message: "not attempted: unauthorized (check " + TokenEnv + ")",
				})
			}
			break
		}
	}
	return results, nil
}

type pushOutcome struct {
	PushResult
	unauthorized bool
	canceled     bool
}

func pushOne(ctx context.Context, client *http.Client, endpoint, token string, note Note) pushOutcome {
	payload := struct {
		Path     string         `json:"path"`
		Title    string         `json:"title"`
		Body     string         `json:"body"`
		Metadata map[string]any `json:"metadata"`
	}{Path: note.Path, Title: note.Title, Body: note.Body, Metadata: note.Metadata}
	body, err := json.Marshal(payload)
	if err != nil {
		return pushOutcome{PushResult: PushResult{Path: note.Path, Failed: true, Message: "could not encode the request"}}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return pushOutcome{PushResult: PushResult{Path: note.Path, Failed: true, Message: "could not build the request"}}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := client.Do(req)
	if err != nil {
		// an interrupted run is not this note's failure; the caller stops and reports the interruption
		if ctx.Err() != nil {
			return pushOutcome{PushResult: PushResult{Path: note.Path}, canceled: true}
		}
		// a transport error text can name the URL but never the Authorization header
		return pushOutcome{PushResult: PushResult{Path: note.Path, Failed: true, Message: "the notebook did not answer"}}
	}
	defer func() { _ = resp.Body.Close() }()
	respBody, readErr := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
	// a cancel that lands while the answer is being read is still the interruption, not this note's
	// outcome; an answer that stops early without one is a failure to report per item
	if ctx.Err() != nil {
		return pushOutcome{PushResult: PushResult{Path: note.Path}, canceled: true}
	}
	if readErr != nil {
		return pushOutcome{PushResult: PushResult{Path: note.Path, Failed: true, Message: "the notebook's answer did not arrive whole"}}
	}
	switch resp.StatusCode {
	case http.StatusOK:
		var ok struct {
			Result string `json:"result"`
		}
		if decErr := json.Unmarshal(respBody, &ok); decErr != nil || ok.Result == "" {
			return pushOutcome{PushResult: PushResult{Path: note.Path, Failed: true, Message: "the notebook answered in an unexpected shape"}}
		}
		return pushOutcome{PushResult: PushResult{Path: note.Path, Result: ok.Result}}
	case http.StatusUnauthorized:
		return pushOutcome{
			PushResult:   PushResult{Path: note.Path, Failed: true, Message: "unauthorized (check " + TokenEnv + ")"},
			unauthorized: true,
		}
	case http.StatusConflict:
		return pushOutcome{PushResult: PushResult{
			Path: note.Path, Failed: true, Message: "conflict: " + reasonOf(respBody, "the marked section was edited in the notebook"),
		}}
	default:
		return pushOutcome{PushResult: PushResult{
			Path: note.Path, Failed: true,
			Message: fmt.Sprintf("status %d: %s", resp.StatusCode, reasonOf(respBody, "refused")),
		}}
	}
}

// reasonOf extracts the ingest door's short reason token from {"error":{"code","message"}} and nothing
// else: a safe token only, so an unexpected body can never leak words into Harbor's output.
func reasonOf(body []byte, fallback string) string {
	var e struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &e); err != nil {
		return fallback
	}
	for _, candidate := range []string{e.Error.Message, e.Error.Code} {
		if safeToken(candidate) {
			return candidate
		}
	}
	return fallback
}

func safeToken(s string) bool {
	if s == "" || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '_' || c == '-' {
			continue
		}
		return false
	}
	return true
}

// ingestEndpoint turns the configured base URL into the door's URL: scheme and host must be http(s) on a
// real host, and the /api/ingest path is appended unless the configured URL already ends with it.
func ingestEndpoint(baseURL string) (string, error) {
	raw := strings.TrimSpace(baseURL)
	if raw == "" {
		raw = DefaultIngestURL
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return "", fmt.Errorf("notebook: %s %q is not an http(s) URL", URLEnv, raw)
	}
	path := strings.TrimRight(u.Path, "/")
	if !strings.HasSuffix(path, "/api/ingest") {
		path += "/api/ingest"
	}
	u.Path = path
	u.RawQuery, u.Fragment = "", ""
	return u.String(), nil
}

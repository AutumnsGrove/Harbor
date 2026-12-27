// Package glimmer is Harbor's client for the Glimmer narration API.
//
// Glimmer narrates saved articles and hands back a timeline of word offsets
// and timings plus an audio file served with ranges. Harbor talks to it from
// the server, never the browser: the bearer token stays on this side and the
// browser only ever sees Harbor's own /api routes. The contract is Glimmer's
// docs/API.md; this package is deliberately small — create the document, ask
// for narration, read the job and the timeline, and stream the audio.
package glimmer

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

const (
	// apiTimeout bounds the JSON calls. The timeline is a small answer even
	// for a long chapter, and a Glimmer that cannot answer in this long is not
	// going to make the reader feel responsive.
	apiTimeout = 15 * time.Second

	// audioHeaderTimeout bounds how long the audio proxy waits for Glimmer to
	// start answering. The body itself is streamed with no overall timeout: a
	// long chapter on a slow connection is a stream, not a stalled request.
	audioHeaderTimeout = 15 * time.Second

	// maxErrorBytes is how much of a failed response is read for the message.
	// A proxy error page or a stack trace is not worth holding in memory.
	maxErrorBytes = 4 << 10
)

// Config is what the client needs to reach one Glimmer instance.
type Config struct {
	// BaseURL is the scheme, host and port, with no trailing slash:
	// https://lepotato.taild95077.ts.net:8900.
	BaseURL string

	// Token is the value of Glimmer's GLIMMER_TOKEN_HARBOR. It is sent as the
	// bearer credential and must never be logged or returned in an error.
	Token string
}

// Client is a configured Glimmer connection. It is safe for concurrent use.
type Client struct {
	base   string
	token  string
	api    *http.Client
	stream *http.Client
}

// Document is the part of a Glimmer document Harbor needs. ID is the content
// hash of the text, so submitting the same article again returns the same one.
type Document struct {
	ID     string `json:"id"`
	Text   string `json:"text"`
	Chunks int    `json:"chunks"`
}

// Job is Glimmer's narration progress. State is queued, running, done, failed
// or cancelled; Done and Total count speakable sentences.
type Job struct {
	ID        string `json:"id"`
	Document  string `json:"document"`
	State     string `json:"state"`
	Done      int    `json:"done"`
	Total     int    `json:"total"`
	LastError string `json:"last_error"`
}

// Part is one audio file of a chapter the paid fallback recorded in pieces.
type Part struct {
	Audio      string `json:"audio"`
	Bytes      int    `json:"bytes"`
	DurationMS int    `json:"duration_ms"`
}

// Timeline is one chapter's narration as Glimmer sees it. Words are
// [startByte, endByte, startMS, endMS, chunk, index] arrays: the offsets are
// UTF-8 byte offsets into the document's canonical text, which is the reader's
// normalised text as Harbor sent it.
type Timeline struct {
	Chapter    Chapter  `json:"chapter"`
	Model      string   `json:"model"`
	Voice      string   `json:"voice"`
	Chunks     int      `json:"chunks"`
	Narrated   int      `json:"narrated"`
	FirstChunk int      `json:"first_chunk"`
	Ready      bool     `json:"ready"`
	DurationMS int      `json:"duration_ms"`
	Audio      string   `json:"audio"`
	AudioBytes int      `json:"audio_bytes"`
	Parts      []Part   `json:"parts"`
	Words      [][6]int `json:"words"`
}

// Chapter is the chapter timeline's own identity, as Glimmer reports it.
type Chapter struct {
	Idx   int    `json:"idx"`
	Title string `json:"title"`
	Level int    `json:"level"`
	Start int    `json:"start"`
	End   int    `json:"end"`
}

// New builds a client for one Glimmer instance.
func New(cfg Config) (*Client, error) {
	base := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	token := strings.TrimSpace(cfg.Token)
	if base == "" {
		return nil, errors.New("glimmer: no base address")
	}
	if token == "" {
		return nil, errors.New("glimmer: no bearer token")
	}
	parsed, err := url.Parse(base)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil {
		return nil, fmt.Errorf("glimmer: %q is not an http or https address", base)
	}

	noRedirect := func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }
	transport := http.DefaultTransport.(*http.Transport).Clone()
	api := &http.Client{Timeout: apiTimeout, Transport: transport, CheckRedirect: noRedirect}
	streamTransport := transport.Clone()
	streamTransport.ResponseHeaderTimeout = audioHeaderTimeout
	stream := &http.Client{
		Timeout:       0,
		Transport:     streamTransport,
		CheckRedirect: noRedirect,
	}
	return &Client{base: base, token: token, api: api, stream: stream}, nil
}

// EnsureDocument saves text in Glimmer and returns the document. Glimmer is
// idempotent on the normalised text: the same text returns the existing
// document with 200, a new one with 201.
func (c *Client) EnsureDocument(ctx context.Context, text, title string) (Document, error) {
	body, err := json.Marshal(map[string]string{"text": text, "title": title})
	if err != nil {
		return Document{}, fmt.Errorf("glimmer: encode document: %w", err)
	}
	req, err := c.newRequest(ctx, http.MethodPost, "/api/v1/documents", bytes.NewReader(body))
	if err != nil {
		return Document{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.api.Do(req)
	if err != nil {
		return Document{}, fmt.Errorf("glimmer: save document: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
		return Document{}, responseError("save document", resp)
	}
	var doc Document
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&doc); err != nil {
		return Document{}, fmt.Errorf("glimmer: read document: %w", err)
	}
	if doc.ID == "" {
		return Document{}, errors.New("glimmer: the saved document has no id")
	}
	return doc, nil
}

// Timeline reads chapter 0's timeline for a document.
func (c *Client) Timeline(ctx context.Context, docID string) (Timeline, error) {
	req, err := c.newRequest(ctx, http.MethodGet, "/api/v1/documents/"+url.PathEscape(docID)+"/timeline?chapter=0", nil)
	if err != nil {
		return Timeline{}, err
	}
	resp, err := c.api.Do(req)
	if err != nil {
		return Timeline{}, fmt.Errorf("glimmer: read timeline: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Timeline{}, responseError("read timeline", resp)
	}
	var tl Timeline
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&tl); err != nil {
		return Timeline{}, fmt.Errorf("glimmer: decode timeline: %w", err)
	}
	return tl, nil
}

// Narrate queues narration for the whole document in Glimmer's default voice
// and returns the job. Asking again while the same job waits or runs returns
// the existing one, and asking for something already recorded returns a job
// that finishes at once without spending anything.
func (c *Client) Narrate(ctx context.Context, docID string) (Job, error) {
	req, err := c.newRequest(ctx, http.MethodPost, "/api/v1/documents/"+url.PathEscape(docID)+"/narrate", bytes.NewReader([]byte("{}")))
	if err != nil {
		return Job{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.api.Do(req)
	if err != nil {
		return Job{}, fmt.Errorf("glimmer: ask for narration: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted && resp.StatusCode != http.StatusOK {
		return Job{}, responseError("ask for narration", resp)
	}
	var out struct {
		Job Job `json:"job"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return Job{}, fmt.Errorf("glimmer: read narration job: %w", err)
	}
	if out.Job.ID == "" {
		return Job{}, errors.New("glimmer: the narration job has no id")
	}
	return out.Job, nil
}

// Job reads a narration job's state.
func (c *Client) Job(ctx context.Context, jobID string) (Job, error) {
	req, err := c.newRequest(ctx, http.MethodGet, "/api/v1/jobs/"+url.PathEscape(jobID), nil)
	if err != nil {
		return Job{}, err
	}
	resp, err := c.api.Do(req)
	if err != nil {
		return Job{}, fmt.Errorf("glimmer: read narration job: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Job{}, responseError("read narration job", resp)
	}
	var job Job
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&job); err != nil {
		return Job{}, fmt.Errorf("glimmer: decode narration job: %w", err)
	}
	return job, nil
}

// OpenAudio asks Glimmer for one audio file, forwarding the browser's Range
// header so a seek is a byte offset. The caller must close the response body.
// path is the timeline's audio path (for example /audio/assembly/<hash>); it
// must be one of Glimmer's audio paths, never an arbitrary URL, so the bearer
// token cannot be sent anywhere else.
func (c *Client) OpenAudio(ctx context.Context, path, rangeHeader string) (*http.Response, error) {
	if !strings.HasPrefix(path, "/audio/") || strings.ContainsAny(path, "?#") || strings.Contains(path, "..") || strings.HasPrefix(path, "//") {
		return nil, fmt.Errorf("glimmer: %q is not an audio path", path)
	}
	req, err := c.newRequest(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, err
	}
	if rangeHeader != "" {
		req.Header.Set("Range", rangeHeader)
	}
	resp, err := c.stream.Do(req)
	if err != nil {
		return nil, fmt.Errorf("glimmer: fetch audio: %w", err)
	}
	return resp, nil
}

// newRequest builds a request against the configured base URL with the bearer
// credentials. Every request goes through here so there is one place the token
// is attached, and no code path can forget it or log it.
func (c *Client) newRequest(ctx context.Context, method, path string, body io.Reader) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return nil, fmt.Errorf("glimmer: build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	return req, nil
}

// responseError turns Glimmer's {"error": "..."} answer into an error that says
// what failed, without ever including the request's credentials.
func responseError(operation string, resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBytes))
	var payload struct {
		Error string `json:"error"`
	}
	message := strings.TrimSpace(string(body))
	if json.Unmarshal(body, &payload) == nil && strings.TrimSpace(payload.Error) != "" {
		message = strings.TrimSpace(payload.Error)
	}
	if message == "" {
		message = http.StatusText(resp.StatusCode)
	}
	return fmt.Errorf("glimmer: %s: %s: %s", operation, resp.Status, message)
}

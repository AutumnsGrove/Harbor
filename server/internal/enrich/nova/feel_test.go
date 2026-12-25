package nova

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/AutumnsGrove/nova/decide"

	"github.com/AutumnsGrove/Harbor/server/internal/enrich"
	"github.com/AutumnsGrove/Harbor/server/internal/model"
)

type fakeDecide struct {
	resp    *decide.Response
	err     error
	calls   int
	lastReq decide.Request
}

func (f *fakeDecide) Decide(_ context.Context, req decide.Request) (*decide.Response, error) {
	f.calls++
	f.lastReq = req
	return f.resp, f.err
}

func testClient(d decide.Decider) *Client {
	return &Client{
		decider: d,
		log:     slog.New(slog.DiscardHandler),
		timeout: time.Second,
		now:     time.Now,
	}
}

func TestFeelCriteriaIsTheEightAndThePromptIsEmbedded(t *testing.T) {
	if len(feelCriteria) != len(model.Feels()) {
		t.Fatalf("feelCriteria has %d options, want the eight", len(feelCriteria))
	}
	for _, feel := range model.Feels() {
		if strings.TrimSpace(feelCriteria[string(feel)]) == "" {
			t.Errorf("feelCriteria has no description for %q", feel)
		}
	}
	if _, ok := feelCriteria["unknown"]; ok {
		t.Error("feelCriteria offers an unknown feel")
	}
	body, err := prompt(FeelPromptVersion + ".md")
	if err != nil {
		t.Fatalf("prompt(%q): %v", FeelPromptVersion, err)
	}
	for _, want := range []string{"untrusted", "never invent"} {
		if !strings.Contains(strings.ToLower(body), want) {
			t.Errorf("feel prompt is missing %q: %s", want, body)
		}
	}
}

func TestFeelAsksOneQuestionAndReturnsTheChoice(t *testing.T) {
	d := &fakeDecide{resp: &decide.Response{Answers: map[string]decide.Answer{"feel": {Choice: "tide"}}}}
	got, err := testClient(d).Feel(context.Background(), enrich.FeelInput{
		URL: "https://example.test/a", Title: "A page", Text: "deep technical writing",
	})
	if err != nil {
		t.Fatalf("Feel: %v", err)
	}
	if got != model.FeelTide {
		t.Errorf("feel = %q, want tide", got)
	}
	if d.calls != 1 {
		t.Fatalf("decide calls = %d, want 1", d.calls)
	}
	if len(d.lastReq.Questions) != 1 {
		t.Fatalf("questions = %d, want only the feel question", len(d.lastReq.Questions))
	}
	q, ok := d.lastReq.Questions["feel"]
	if !ok || q.Kind != decide.KindChoice || len(q.Criteria) != len(model.Feels()) {
		t.Fatalf("question = %+v, want a choice over the eight", q)
	}
	if d.lastReq.Model != classifyRole {
		t.Errorf("model = %q, want the classify role", d.lastReq.Model)
	}
	state, _ := d.lastReq.State.(string)
	if !strings.Contains(state, "A page") || !strings.Contains(state, "deep technical writing") {
		t.Errorf("state = %q, want the title and text", state)
	}
}

func TestFeelRejectsAnInventedOrMissingAnswer(t *testing.T) {
	for name, resp := range map[string]*decide.Response{
		"invented": {Answers: map[string]decide.Answer{"feel": {Choice: "purple"}}},
		"empty":    {Answers: map[string]decide.Answer{"feel": {}}},
		"missing":  {Answers: map[string]decide.Answer{}},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := testClient(&fakeDecide{resp: resp}).Feel(context.Background(), enrich.FeelInput{Title: "T"})
			if err == nil {
				t.Fatalf("Feel(%s) error = nil, want an error", name)
			}
		})
	}
	// A wire validation rejection (the real decider rejecting the response) is
	// just an error here; the pipeline swallows it and the fallback cover draws.
	_, err := testClient(&fakeDecide{err: errors.New(`decide: answer "feel" chose "purple", which is not one of its criteria`)}).
		Feel(context.Background(), enrich.FeelInput{Title: "T"})
	if err == nil || !strings.Contains(err.Error(), "not one of its criteria") {
		t.Errorf("wire rejection error = %v, want it surfaced", err)
	}
	if err != nil && strings.Contains(err.Error(), "purple") {
		t.Errorf("wire rejection error = %v, want the model's choice dropped", err)
	}
}

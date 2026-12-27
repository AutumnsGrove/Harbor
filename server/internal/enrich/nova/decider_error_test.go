package nova

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/AutumnsGrove/Harbor/server/internal/enrich"
)

// Nova's decider validates the model's answer and reports an out-of-criteria
// choice by quoting it. That quoted text is whatever the model wrote — it can
// be the page's title or summary — and the error is logged by the pipeline, so
// the client drops quoted model values before wrapping it (plans/12).
func TestDeciderErrorsDropTheModelsWords(t *testing.T) {
	const seed = "PRIVATE-TITLE-9f2a"
	cases := []struct{ name, shape string }{
		{"invalid choice", `decide: answer "feel" chose "` + seed + `", which is not one of its criteria`},
		{"invalid probability key", `decide: answer "feel" gives a probability for "` + seed + `", which is not one of its criteria`},
		{"wrong answer kind", `decide: answer "kind" is a "` + seed + `" answer for a "choice" question`},
		{"unasked question", `decide: response answers question "` + seed + `", which was not asked`},
	}
	calls := []struct {
		name string
		run  func(*Client) error
	}{
		{"classify", func(c *Client) error {
			_, err := c.Decide(context.Background(), enrich.ClassifyInput{})
			return err
		}},
		{"feel", func(c *Client) error {
			_, err := c.Feel(context.Background(), enrich.FeelInput{})
			return err
		}},
	}
	for _, tc := range cases {
		for _, call := range calls {
			t.Run(tc.name+"/"+call.name, func(t *testing.T) {
				err := call.run(testClient(&fakeDecide{err: errors.New(tc.shape)}))
				if err == nil {
					t.Fatal("the decider error was swallowed")
				}
				if strings.Contains(err.Error(), seed) {
					t.Errorf("error repeated the model's text: %v", err)
				}
				if !strings.Contains(err.Error(), "criteria") && !strings.Contains(err.Error(), "question") && !strings.Contains(err.Error(), "answer") {
					t.Errorf("error lost the diagnosis: %v", err)
				}
			})
		}
	}
}

// Replacing the message must not break the error chain: a caller still has to
// be able to match a cancelled call with errors.Is.
func TestSanitisedDeciderErrorKeepsItsCause(t *testing.T) {
	err := deciderError("classify", fmt.Errorf(`decide: answer "kind" chose "PRIVATE-9f2a", which is not one of its criteria: %w`, context.Canceled))
	if !errors.Is(err, context.Canceled) {
		t.Errorf("errors.Is(err, context.Canceled) = false: %v", err)
	}
	if strings.Contains(err.Error(), "PRIVATE-9f2a") {
		t.Errorf("error repeated the model's text: %v", err)
	}
}

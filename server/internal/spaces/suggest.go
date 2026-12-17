// Pattern detection for Space suggestions and the nightly loop that records
// them. A suggestion is never a Space until the user accepts it and names it;
// a dismissed rule's fingerprint is kept so it is not offered again.
package spaces

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
)

const (
	SuggestWindowDays = 30
	SuggestMinItems   = 5
)

// Suggestion is one idea for a Space, ready to store.
type Suggestion struct {
	Fingerprint string
	Label       string
	Rule        Rule
}

var kindPlurals = map[model.Kind]string{
	model.KindArticle: "articles",
	model.KindProduct: "products",
	model.KindBook:    "books",
	model.KindRecipe:  "recipes",
	model.KindVideo:   "videos",
	model.KindTweet:   "posts",
	model.KindNote:    "notes",
	model.KindImage:   "images",
	model.KindPaper:   "papers",
	model.KindPodcast: "podcasts",
	model.KindPlace:   "places",
	model.KindMovie:   "movies",
}

func plural(kind model.Kind) string {
	if p, ok := kindPlurals[kind]; ok {
		return p
	}
	return string(kind) + "s"
}

// DetectSuggestions finds a tag or a kind carried by at least SuggestMinItems
// live items saved in the last SuggestWindowDays, skipping anything a current
// Space already covers by rule.
func DetectSuggestions(ctx context.Context, library *store.Store, now time.Time) ([]Suggestion, error) {
	existing, err := library.ListSpaces(ctx)
	if err != nil {
		return nil, err
	}
	coveredTags := map[string]bool{}
	coveredKinds := map[model.Kind]bool{}
	for _, space := range existing {
		rule, err := Parse([]byte(space.RuleJSON))
		if err != nil {
			continue // an unreadable stored rule covers nothing
		}
		for _, tag := range append(append([]string{}, rule.TagsAll...), rule.TagsAny...) {
			coveredTags[tag] = true
		}
		for _, kind := range rule.Kinds {
			coveredKinds[kind] = true
		}
	}

	seen, err := library.SuggestionFingerprints(ctx)
	if err != nil {
		return nil, err
	}

	since := now.AddDate(0, 0, -SuggestWindowDays)
	days := SuggestWindowDays
	var out []Suggestion

	tags, err := library.RecentTagCounts(ctx, since, SuggestMinItems)
	if err != nil {
		return nil, err
	}
	for _, tag := range tags {
		if coveredTags[tag.Name] {
			continue
		}
		rule := Rule{TagsAll: []string{tag.Name}, WithinDays: &days}
		if err := rule.Validate(); err != nil {
			continue
		}
		if fp, err := fingerprint(rule); err == nil && !seen[fp] {
			out = append(out, Suggestion{Fingerprint: fp, Label: fmt.Sprintf("Everything tagged “%s”", tag.Name), Rule: rule})
		}
	}

	kinds, err := library.RecentKindCounts(ctx, since, SuggestMinItems)
	if err != nil {
		return nil, err
	}
	for _, kc := range kinds {
		if coveredKinds[kc.Kind] {
			continue
		}
		rule := Rule{Kinds: []model.Kind{kc.Kind}, WithinDays: &days}
		if err := rule.Validate(); err != nil {
			continue
		}
		if fp, err := fingerprint(rule); err == nil && !seen[fp] {
			out = append(out, Suggestion{Fingerprint: fp, Label: fmt.Sprintf("Recent %s", plural(kc.Kind)), Rule: rule})
		}
	}
	// Cap after filtering: the store returns every qualifying pattern so a
	// covered tag high in the ranking cannot hide an uncovered one below it.
	if len(out) > 10 {
		out = out[:10]
	}
	return out, nil
}

func fingerprint(rule Rule) (string, error) {
	raw, err := rule.Marshal()
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

// Loop runs the detector once on start and then once per Cadence (daily by
// default), recording pending suggestions. Failures are logged and retried on
// the next tick.
type Loop struct {
	Store   *store.Store
	Log     *slog.Logger
	Cadence time.Duration
	Now     func() time.Time
}

// Pass detects and stores suggestions, returning how many new rows landed.
func (l *Loop) Pass(ctx context.Context) (int, error) {
	if l.Store == nil {
		return 0, errors.New("spaces: suggestion loop has no store")
	}
	now := time.Now
	if l.Now != nil {
		now = l.Now
	}
	suggestions, err := DetectSuggestions(ctx, l.Store, now())
	if err != nil {
		return 0, err
	}
	inserted := 0
	for _, sg := range suggestions {
		raw, err := sg.Rule.Marshal()
		if err != nil {
			continue
		}
		added, err := l.Store.AddSpaceSuggestion(ctx, sg.Fingerprint, sg.Label, string(raw))
		if err != nil {
			return inserted, err
		}
		if added {
			inserted++
		}
	}
	return inserted, nil
}

// Run is the goroutine.
func (l *Loop) Run(ctx context.Context) {
	log := l.Log
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	cadence := l.Cadence
	if cadence <= 0 {
		cadence = 24 * time.Hour
	}
	log.Info("space suggestion loop started", "cadence", cadence.String())
	defer log.Info("space suggestion loop stopped")
	ticker := time.NewTicker(cadence)
	defer ticker.Stop()
	for {
		inserted, err := l.Pass(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			log.Error("space suggestion pass failed", "error", err)
		} else if inserted > 0 {
			log.Info("space suggestion pass finished", "inserted", inserted)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

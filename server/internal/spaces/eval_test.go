package spaces

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
	"unicode"

	"pgregory.net/rapid"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
	"github.com/AutumnsGrove/Harbor/server/internal/search"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
)

// vocab is small on purpose: rules and items draw from the same few words, so
// generated cases collide and actually exercise AND/OR rather than matching
// everything or nothing by accident.
var vocab = []string{"rust", "go", "systems", "ai", "books", "long", "read", "quick"}

type fixtureItem struct {
	id      string
	kind    model.Kind
	source  model.Source
	tags    []string
	savedAt time.Time
	title   string
	summary string
	content string
	note    string
}

func wordsGen() *rapid.Generator[string] {
	return rapid.Custom(func(t *rapid.T) string {
		n := rapid.IntRange(1, 3).Draw(t, "wordCount")
		out := make([]string, n)
		for i := range out {
			out[i] = rapid.SampledFrom(vocab).Draw(t, "word")
		}
		return strings.Join(out, " ")
	})
}

func itemsGen() *rapid.Generator[[]fixtureItem] {
	base := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	return rapid.Custom(func(t *rapid.T) []fixtureItem {
		n := rapid.IntRange(0, 6).Draw(t, "itemCount")
		items := make([]fixtureItem, n)
		for i := range items {
			items[i] = fixtureItem{
				id:      "item-" + rapid.SampledFrom([]string{"a", "b", "c", "d", "e", "f", "g", "h"}).Draw(t, "suffix") + string(rune('0'+i)),
				kind:    rapid.SampledFrom(model.Kinds()).Draw(t, "kind"),
				source:  rapid.SampledFrom(model.Sources()).Draw(t, "source"),
				tags:    rapid.SliceOfN(rapid.SampledFrom(vocab), 0, 3).Draw(t, "tags"),
				savedAt: base.AddDate(0, 0, rapid.IntRange(0, 364).Draw(t, "day")).Add(time.Duration(rapid.IntRange(0, 23).Draw(t, "hour")) * time.Hour),
				title:   wordsGen().Draw(t, "title"),
				summary: wordsGen().Draw(t, "summary"),
				content: wordsGen().Draw(t, "content"),
				note:    wordsGen().Draw(t, "note"),
			}
		}
		return items
	})
}

func ruleGen(itemIDs []string) *rapid.Generator[Rule] {
	day := func(t *rapid.T, label string) string {
		base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		return base.AddDate(0, 0, rapid.IntRange(0, 364).Draw(t, label)).Format(dateLayout)
	}
	return rapid.Custom(func(t *rapid.T) Rule {
		var r Rule
		if rapid.Bool().Draw(t, "hasTagsAll") {
			r.TagsAll = rapid.SliceOfN(rapid.SampledFrom(vocab), 1, 2).Draw(t, "tagsAll")
		}
		if rapid.Bool().Draw(t, "hasTagsAny") {
			r.TagsAny = rapid.SliceOfN(rapid.SampledFrom(vocab), 1, 2).Draw(t, "tagsAny")
		}
		if rapid.Bool().Draw(t, "hasKinds") {
			r.Kinds = rapid.SliceOfN(rapid.SampledFrom(model.Kinds()), 1, 2).Draw(t, "kinds")
		}
		if rapid.Bool().Draw(t, "hasSources") {
			r.Sources = rapid.SliceOfN(rapid.SampledFrom(model.Sources()), 1, 2).Draw(t, "sources")
		}
		if rapid.Bool().Draw(t, "hasWithin") {
			days := rapid.IntRange(1, 120).Draw(t, "withinDays")
			r.WithinDays = &days
		}
		if rapid.Bool().Draw(t, "hasAfter") {
			r.After = day(t, "after")
		}
		if rapid.Bool().Draw(t, "hasBefore") {
			r.Before = day(t, "before")
		}
		if r.After != "" && r.Before != "" && r.Before <= r.After {
			r.Before = ""
		}
		if rapid.Bool().Draw(t, "hasText") {
			r.Text = voicesDraw(t, rapid.IntRange(1, 2).Draw(t, "textTerms"))
		}
		if len(itemIDs) > 0 && rapid.Bool().Draw(t, "hasSimilar") {
			r.SimilarToItem = rapid.SampledFrom(itemIDs).Draw(t, "similarTo")
		}
		return r
	})
}

func voicesDraw(t *rapid.T, n int) string {
	terms := make([]string, n)
	for i := range terms {
		terms[i] = rapid.SampledFrom(vocab).Draw(t, "term")
	}
	return strings.Join(terms, " ")
}

// mappedSimilarity answers from a fixed neighbour set; the reference evaluator
// uses the same set, so the property is about the SQL not about cosine.
type mappedSimilarity struct{ neighbours map[string][]string }

func (f mappedSimilarity) Neighbours(_ context.Context, itemID string) ([]string, error) {
	return f.neighbours[itemID], nil
}

// referenceMatches is the pure in-memory reading of the H3 vocabulary, written
// from the plan's rules rather than from the SQL so the two can disagree.
func referenceMatches(rule Rule, item fixtureItem, now time.Time, sim map[string][]string) bool {
	has := func(name string) bool {
		for _, tag := range item.tags {
			if tag == name {
				return true
			}
		}
		return false
	}
	for _, name := range rule.TagsAll {
		if !has(name) {
			return false
		}
	}
	if len(rule.TagsAny) > 0 {
		any := false
		for _, name := range rule.TagsAny {
			if has(name) {
				any = true
				break
			}
		}
		if !any {
			return false
		}
	}
	if len(rule.Kinds) > 0 {
		found := false
		for _, kind := range rule.Kinds {
			if kind == item.kind {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	if len(rule.Sources) > 0 {
		found := false
		for _, source := range rule.Sources {
			if source == item.source {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	if rule.WithinDays != nil {
		from := now.AddDate(0, 0, -*rule.WithinDays)
		if item.savedAt.Before(from) {
			return false
		}
	}
	if rule.After != "" {
		at, _ := time.Parse(dateLayout, rule.After)
		if item.savedAt.Before(at) {
			return false
		}
	}
	if rule.Before != "" {
		at, _ := time.Parse(dateLayout, rule.Before)
		if !item.savedAt.Before(at) {
			return false
		}
	}
	if rule.Text != "" {
		hay := strings.FieldsFunc(strings.ToLower(strings.Join([]string{
			item.title, item.summary, item.content, item.note, strings.Join(item.tags, " "),
		}, " ")), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
		for _, term := range strings.Fields(strings.ToLower(rule.Text)) {
			found := false
			for _, word := range hay {
				if word == term {
					found = true
					break
				}
			}
			if !found {
				return false
			}
		}
	}
	if rule.SimilarToItem != "" {
		found := false
		for _, id := range sim[rule.SimilarToItem] {
			if id == item.id {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func TestRuleSQLAgreesWithTheReference(t *testing.T) {
	now := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)
	rapid.Check(t, func(t *rapid.T) {
		items := itemsGen().Draw(t, "items")
		ids := make([]string, len(items))
		for i, item := range items {
			ids[i] = item.id
		}
		rule := ruleGen(ids).Draw(t, "rule")
		if err := rule.Validate(); err != nil {
			t.Fatalf("generated rule is invalid: %v", err)
		}

		sim := map[string][]string{}
		if rule.SimilarToItem != "" {
			n := rapid.IntRange(0, len(ids)).Draw(t, "neighbourCount")
			picked := rapid.SliceOfN(rapid.SampledFrom(ids), n, n).Draw(t, "neighbours")
			sim[rule.SimilarToItem] = picked
		}

		dir, err := os.MkdirTemp("", "harbor-spaces-*")
		if err != nil {
			t.Fatalf("MkdirTemp: %v", err)
		}
		defer os.RemoveAll(dir)
		st, err := store.Open(dir)
		if err != nil {
			t.Fatalf("Open: %v", err)
		}
		defer st.Close()

		ctx := context.Background()
		for _, item := range items {
			url := "https://example.test/" + item.id
			_, err := st.CreateItem(ctx, store.ItemInput{
				ID:          item.id,
				URL:         &url,
				Title:       item.title,
				Note:        item.note,
				Summary:     item.summary,
				ContentText: item.content,
				Kind:        item.kind,
				Source:      item.source,
				Tags:        item.tags,
				SavedAt:     item.savedAt,
			})
			if err != nil {
				t.Fatalf("CreateItem %s: %v", item.id, err)
			}
		}

		want := map[string]bool{}
		for _, item := range items {
			if referenceMatches(rule, item, now, sim) {
				want[item.id] = true
			}
		}

		clause, err := rule.Where(ctx, now, mappedSimilarity{neighbours: sim})
		if err != nil {
			t.Fatalf("Where: %v", err)
		}
		count, err := st.CountMatching(ctx, clause.SQL, clause.Args)
		if err != nil {
			t.Fatalf("CountMatching: %v", err)
		}
		if count != len(want) {
			t.Fatalf("count = %d, reference wants %d (rule %+v, items %+v)", count, len(want), rule, items)
		}
		got, err := st.ListMatching(ctx, clause.SQL, clause.Args, store.ListOptions{Limit: 100})
		if err != nil {
			t.Fatalf("ListMatching: %v", err)
		}
		if len(got) != len(want) {
			t.Fatalf("ListMatching returned %d, reference wants %d (rule %+v)", len(got), len(want), rule)
		}
		for _, item := range got {
			if !want[item.ID] {
				t.Fatalf("SQL matched %s but the reference did not (rule %+v)", item.ID, rule)
			}
		}
	})
}

func TestScanSimilarityFindsNeighbours(t *testing.T) {
	dir := t.TempDir()
	st, err := store.Open(dir)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer st.Close()
	ctx := context.Background()

	mk := func(id, model string, vec []float32) {
		url := "https://example.test/" + id
		if _, err := st.CreateItem(ctx, store.ItemInput{ID: id, URL: &url, Title: id}); err != nil {
			t.Fatalf("CreateItem %s: %v", id, err)
		}
		if err := st.SaveEmbedding(ctx, id, model, vec, "hash-"+id); err != nil {
			t.Fatalf("SaveEmbedding %s: %v", id, err)
		}
	}
	mk("seed", "test-model", []float32{1, 0, 0})
	mk("near", "test-model", []float32{0.9, 0.1, 0})
	mk("far", "test-model", []float32{0, 0, 1})
	// Same dimensions, different model: the vectors are not comparable.
	mk("other-model", "other-model", []float32{1, 0, 0})

	sim := ScanSimilarity{Store: st, Threshold: 0.75}
	ids, err := sim.Neighbours(ctx, "seed")
	if err != nil {
		t.Fatalf("Neighbours: %v", err)
	}
	if len(ids) != 1 || ids[0] != "near" {
		t.Fatalf("neighbours = %v, want [near]", ids)
	}
	if ids, err := sim.Neighbours(ctx, "missing"); err != nil || len(ids) != 0 {
		t.Fatalf("unknown seed = %v, %v, want no neighbours", ids, err)
	}
}

func TestCacheSimilarityAgreesWithTheScan(t *testing.T) {
	cache := search.NewCache()
	if err := cache.Load([]search.Embedding{
		{ItemID: "seed", Model: "m", Vec: []float32{1, 0}},
		{ItemID: "near", Model: "m", Vec: []float32{0.9, 0.1}},
		{ItemID: "far", Model: "m", Vec: []float32{0, 1}},
	}); err != nil {
		t.Fatalf("Load: %v", err)
	}
	ids, err := CacheSimilarity{Cache: cache, Threshold: 0.75}.Neighbours(context.Background(), "seed")
	if err != nil {
		t.Fatalf("Neighbours: %v", err)
	}
	if len(ids) != 1 || ids[0] != "near" {
		t.Errorf("cache neighbours = %v, want [near]", ids)
	}
	if ids, err := (CacheSimilarity{Cache: search.NewCache()}).Neighbours(context.Background(), "seed"); err != nil || len(ids) != 0 {
		t.Errorf("empty cache neighbours = %v, %v, want none", ids, err)
	}
}

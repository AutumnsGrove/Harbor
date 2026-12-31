// Evaluating a stored Space against the library: a manual Space counts its
// pinned members, and the two rule-driven kinds compile their rule to SQL with
// Where and run it through the store.
package spaces

import (
	"context"
	"time"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
)

// Resolver evaluates Spaces. Now is injectable so a test can pin the clock the
// way the rule table does.
type Resolver struct {
	Store *store.Store
	Sim   Similarity
	Now   func() time.Time
}

func (r Resolver) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r Resolver) clause(ctx context.Context, space model.Space) (Rule, Clause, error) {
	rule, err := Parse([]byte(space.RuleJSON))
	if err != nil {
		return Rule{}, Clause{}, err
	}
	clause, err := rule.Where(ctx, r.now(), r.Sim)
	if err != nil {
		return Rule{}, Clause{}, err
	}
	return rule, clause, nil
}

// Count is the Space's member count as the UI shows it.
func (r Resolver) Count(ctx context.Context, space model.Space) (int, error) {
	if space.Kind == model.SpaceManual {
		return r.Store.SpaceMemberCount(ctx, space.ID)
	}
	_, clause, err := r.clause(ctx, space)
	if err != nil {
		return 0, err
	}
	return r.Store.CountMatching(ctx, clause.SQL, clause.Args)
}

// Counts is Count for a whole shelf: manual Spaces are answered by one grouped
// read, rule-driven ones each run their rule. A Space that cannot be counted is
// reported through failed and left out, so one bad rule does not hide the rest.
func (r Resolver) Counts(ctx context.Context, all []model.Space, failed func(model.Space, error)) (map[string]int, error) {
	manual, err := r.Store.SpaceMemberCounts(ctx)
	if err != nil {
		return nil, err
	}
	counts := make(map[string]int, len(all))
	for _, space := range all {
		if space.Kind == model.SpaceManual {
			counts[space.ID] = manual[space.ID]
			continue
		}
		n, err := r.Count(ctx, space)
		if err != nil {
			failed(space, err)
			continue
		}
		counts[space.ID] = n
	}
	return counts, nil
}

// Items pages the Space's members, newest saved first.
func (r Resolver) Items(ctx context.Context, space model.Space, opts store.ListOptions) ([]model.Item, error) {
	if space.Kind == model.SpaceManual {
		return r.Store.ListSpaceMembers(ctx, space.ID, opts)
	}
	_, clause, err := r.clause(ctx, space)
	if err != nil {
		return nil, err
	}
	return r.Store.ListMatching(ctx, clause.SQL, clause.Args, opts)
}

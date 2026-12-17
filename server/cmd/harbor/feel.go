package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"log/slog"

	"github.com/AutumnsGrove/Harbor/server/internal/build"
	"github.com/AutumnsGrove/Harbor/server/internal/enrich"
	enrichnova "github.com/AutumnsGrove/Harbor/server/internal/enrich/nova"
	"github.com/AutumnsGrove/Harbor/server/internal/model"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
)

const feelUsage = `harbor feel — give saves without a picture one of the eight painted covers.

A save with no og:image draws one of eight abstract covers (ember, tide, moss,
dusk, paper, lamp, storm, clay). New saves get their pick from the pipeline's
feel question; this command fills in the rows that were read before that
question existed. It asks only the feel question, from what is already stored:
no fetch, no extraction, no tags, no embedding, no summary.

Only rows that will actually draw a feel are selected: live and ready, no
stored pick yet, not note / tweet / image, no og:image or cover in og_json, and
no uploaded media. Covered items are never asked about.

Flags:
  --dry-run   print the item count, the mean cost of a call from usage_calls,
              and the estimate; write nothing and call nothing
  --limit N   ask about at most N items, newest saved first (default: all)

Run --dry-run first and read the number before spending: the backfill costs one
small Jev decide call per item. A model error stops the run and reports which
item failed; rows already written keep their pick.
`

// feeler is the one method this command needs from the Nova client, so tests
// can hand it a fake.
type feeler interface {
	Feel(ctx context.Context, input enrich.FeelInput) (model.Feel, error)
}

type feelOptions struct {
	DryRun bool
	Limit  int
}

func feelCommand(ctx context.Context, getenv func(string) string, args []string, stdout io.Writer) error {
	flags := flag.NewFlagSet("feel", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	dryRun := flags.Bool("dry-run", false, "print the count and estimate; write nothing and call nothing")
	limit := flags.Int("limit", 0, "ask about at most N items (0: all)")
	if err := flags.Parse(args); err != nil {
		return fmt.Errorf("%s\n\n%s", err, feelUsage)
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("feel takes no arguments (unexpected %q)\n\n%s", flags.Arg(0), feelUsage)
	}
	if *limit < 0 {
		return fmt.Errorf("--limit must be 0 or positive\n\n%s", feelUsage)
	}

	cfg, err := build.Load(getenv)
	if err != nil {
		return fmt.Errorf("configuration is not usable:\n%w", err)
	}
	library, err := store.Open(cfg.DataDir)
	if err != nil {
		return err
	}
	defer library.Close()

	if *dryRun {
		return runFeel(ctx, library, nil, feelOptions{DryRun: true, Limit: *limit}, stdout)
	}
	if cfg.OpenRouterAPIKey == "" {
		return fmt.Errorf("feel needs %s: the question is a model call", build.EnvOpenRouterAPIKey)
	}
	client := enrichnova.New(enrichnova.Config{
		APIKey: cfg.OpenRouterAPIKey,
		Log:    slog.New(slog.DiscardHandler),
		Usage:  library,
	})
	return runFeel(ctx, library, client, feelOptions{Limit: *limit}, stdout)
}

// runFeel is the command without the process: the dry run reads and reports;
// the real run asks one item at a time and stops on the first model error.
func runFeel(ctx context.Context, library *store.Store, f feeler, opts feelOptions, stdout io.Writer) error {
	count, err := library.CountNeedingFeel(ctx)
	if err != nil {
		return err
	}
	if count == 0 {
		fmt.Fprintln(stdout, "no finished item without a picture is waiting for a cover feel")
		return nil
	}
	target := count
	if opts.Limit > 0 && opts.Limit < target {
		target = opts.Limit
	}

	if opts.DryRun {
		fmt.Fprintf(stdout, "would ask which cover %d item(s) feel like\n", target)
		mean, calls, err := library.UsageMeanCost(ctx, "feel")
		if err != nil {
			return err
		}
		surface := "feel"
		if calls == 0 {
			mean, calls, err = library.UsageMeanCost(ctx, "classify")
			if err != nil {
				return err
			}
			surface = "classify"
		}
		switch {
		case calls == 0:
			fmt.Fprintln(stdout, "  no model calls recorded yet, so there is no measured cost to estimate from")
		default:
			fmt.Fprintf(stdout, "  mean cost per %s call: $%.5f (%d call(s) recorded)\n", surface, mean, calls)
			fmt.Fprintf(stdout, "  estimated total for %d: $%.4f\n", target, mean*float64(target))
		}
		if target < count {
			fmt.Fprintf(stdout, "  %d waiting in total; run again for the next batch\n", count)
		}
		fmt.Fprintln(stdout, "nothing was written and no model was called")
		return nil
	}

	if f == nil {
		return fmt.Errorf("feel needs a model client")
	}
	items, err := library.ItemsNeedingFeel(ctx, target)
	if err != nil {
		return err
	}
	asked, written := 0, 0
	for _, item := range items {
		asked++
		feel, err := f.Feel(ctx, feelInputFor(item))
		if err != nil {
			fmt.Fprintf(stdout, "asked %d item(s); wrote %d cover feel(s)\n", asked, written)
			return fmt.Errorf("stopped at item %s: %w", item.ID, err)
		}
		ok, err := library.SetCoverFeel(ctx, item.ID, feel)
		if err != nil {
			return err
		}
		if ok {
			written++
		}
	}
	fmt.Fprintf(stdout, "asked %d item(s); wrote %d cover feel(s)\n", asked, written)
	if left := count - asked; left > 0 {
		fmt.Fprintf(stdout, "  %d still waiting; run this again for the next batch\n", left)
	}
	return nil
}

// feelInputFor builds the feel question's state from the stored row: the same
// caps as classify, no fetch and no re-extraction.
func feelInputFor(item model.Item) enrich.FeelInput {
	page := enrich.PageText{Title: item.Title, Excerpt: item.Summary, Text: item.ContentText}
	if item.URL != nil {
		page.URL = *item.URL
	}
	input := enrich.ClassifyFor(page)
	input.IsNote = item.URL == nil
	return input
}

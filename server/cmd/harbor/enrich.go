package main

import (
	"context"
	"flag"
	"fmt"
	"io"

	"github.com/AutumnsGrove/Harbor/server/internal/build"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
)

const enrichUsage = `harbor enrich — queue the items a bulk import left unread by the model.

Usage: harbor enrich [flags]

Import writes items that are usable immediately (--no-enrich, the documented
default for a big file), which leaves them with no summary, no AI tags and the
default kind. This queues every one of those — state ready, never enriched — for
the enrichment loop the running server already owns. It does not run the model
itself: queueing is instant and safe, the drain is the thing to watch.

--refresh is a different selection for a different reason: it re-queues finished
rows whose stored page image is not an absolute URL (a root-relative or
protocol-relative og:image saved before the pipeline resolved it). Those rows
have already been read by the model, and no other path will ever touch them, so
this is the one deliberate re-read. Missing images are left alone: this fixes bad
values, not absent ones (issue #67).

Read the dry-run number as "stored values that are not absolute", which is not
the same as "covers that fail today": the API resolves a relative image against
the item's URL when it serves it, so most of these render. The ones that are
actually broken came from a page that redirected. Two consequences: the number
overstates the damage, and a row whose re-enrichment cannot change og_json — a
walled video filed from public metadata — keeps matching, so run this once per
deliberate pass rather than expecting the count to reach zero.

--transcripts is the fourth selection: it re-queues the finished videos that
were filed from public metadata without a model pass (prompt_version='oembed.v1').
Their transcript is what they were missing (phase 7), so a pass with captions
gives them a real summary and tags.

--refile-failed is the third selection, and it exists because a better rule
cannot help the rows an older one already parked: the 403s and 404s of issue #76
sit in the failed state until something re-reads them. It queues every parked row, and
most of them cost no model call at all — a site that refuses this client and a
page that is gone both file from what the save already carried, with a badge,
without asking the model anything. The rows that do read a page again are the
ones whose cause might genuinely be gone (a 5xx, a timeout).

Flags:
  --limit N        queue at most N items, oldest saved first (default: all)
  --refresh        re-queue finished items whose stored cover is not an absolute URL
  --refile-failed  re-queue every parked row so the current rules see it again
  --transcripts    re-queue finished videos filed from oEmbed so they get a transcript pass
  --dry-run        report what would be queued and write nothing

The queue is drained by ` + "`harbor serve`" + `, so the container must be running with
OPENROUTER_API_KEY set; without a key the loop only marks rows ready and nothing
is enriched. Imported items are queued at priority -1, so anything saved by hand
is still read first.
`

// enrichPriority is the bulk backlog's priority: below an interactive save, the
// same value the import itself writes (design.md §5).
const enrichPriority = -1

// refilePriority is the interactive one, because the rows `--refile-failed`
// brings back are her own saves rather than an import backlog, and the run is
// watched. The dry run prints this same number, so the two cannot drift.
const refilePriority = 0

func enrichCommand(ctx context.Context, getenv func(string) string, args []string, stdout io.Writer) error {
	flags := flag.NewFlagSet("enrich", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	limit := flags.Int("limit", 0, "queue at most N items (0: all)")
	dryRun := flags.Bool("dry-run", false, "report and write nothing")
	refresh := flags.Bool("refresh", false, "re-queue finished items whose stored cover is not an absolute URL")
	refileFailed := flags.Bool("refile-failed", false, "re-queue every parked row so the current rules see it again")
	transcripts := flags.Bool("transcripts", false, "re-queue finished oEmbed videos so phase 7 reads their transcripts")
	if err := flags.Parse(args); err != nil {
		return fmt.Errorf("%s\n\n%s", err, enrichUsage)
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("enrich takes no arguments (unexpected %q)\n\n%s", flags.Arg(0), enrichUsage)
	}
	selections := 0
	for _, on := range []bool{*refresh, *refileFailed, *transcripts} {
		if on {
			selections++
		}
	}
	if selections > 1 {
		return fmt.Errorf("--refresh, --refile-failed and --transcripts select different rows; pick one\n\n%s", enrichUsage)
	}

	cfg, err := build.Load(getenv)
	if err != nil {
		return fmt.Errorf("configuration is not usable:\n%w", err)
	}
	// Queueing without a key would be worse than useless: the loop would mark
	// every row ready in a second and the library would look enriched with
	// nothing in it. Say so instead of writing rows on a promise.
	if cfg.OpenRouterAPIKey == "" {
		return fmt.Errorf("enrichment needs %s: without it the loop only marks items ready and nothing is read by the model", build.EnvOpenRouterAPIKey)
	}

	library, err := store.Open(cfg.DataDir)
	if err != nil {
		return err
	}
	defer library.Close()

	waiting, err := library.UnenrichedCount(ctx)
	switch {
	case *refresh:
		waiting, err = library.RelativeCoverCount(ctx)
	case *refileFailed:
		waiting, err = library.FailedCount(ctx)
	case *transcripts:
		waiting, err = library.VideoTranscriptsCount(ctx)
	}
	if err != nil {
		return err
	}
	if waiting == 0 {
		switch {
		case *refresh:
			fmt.Fprintln(stdout, "no finished item holds a cover that is not an absolute URL")
		case *refileFailed:
			fmt.Fprintln(stdout, "nothing is parked in Needs attention")
		case *transcripts:
			fmt.Fprintln(stdout, "no finished video is waiting for a transcript pass")
		default:
			fmt.Fprintln(stdout, "no items are waiting for their first enrichment")
		}
		return nil
	}

	if *dryRun {
		// The dry run answers the same question the real run does, so it has to
		// honour --limit: `--dry-run --limit 50` is how a batch gets checked
		// before it is paid for.
		would := waiting
		if *limit > 0 && *limit < would {
			would = *limit
		}
		switch {
		case *refresh:
			fmt.Fprintf(stdout, "would re-queue %d item(s) with a relative cover at priority %d\n", would, enrichPriority)
		case *refileFailed:
			// The dry run must say what the real run writes: parked rows come
			// back at the interactive priority, not the import backlog's.
			fmt.Fprintf(stdout, "would re-queue %d parked item(s) at priority %d\n", would, refilePriority)
		case *transcripts:
			fmt.Fprintf(stdout, "would re-queue %d video(s) for a transcript pass at priority %d\n", would, enrichPriority)
		default:
			fmt.Fprintf(stdout, "would queue %d item(s) for enrichment at priority %d\n", would, enrichPriority)
		}
		if would < waiting {
			fmt.Fprintf(stdout, "  %d waiting in total; run again for the next batch\n", waiting)
		}
		fmt.Fprintln(stdout, "nothing was written")
		return nil
	}

	// Exactly one selection. Calling both would spend --limit twice and, with
	// --refresh, quietly queue the whole never-enriched backlog as well — the
	// bill the dry run was supposed to preview (pi-review on #68).
	var queued, remaining int
	switch {
	case *refresh:
		queued, remaining, err = library.QueueRelativeCovers(ctx, enrichPriority, *limit)
	case *refileFailed:
		queued, remaining, err = library.QueueFailed(ctx, refilePriority, *limit)
	case *transcripts:
		queued, remaining, err = library.QueueVideoTranscripts(ctx, enrichPriority, *limit)
	default:
		queued, remaining, err = library.QueueUnenriched(ctx, enrichPriority, *limit)
	}
	if err != nil {
		return err
	}
	switch {
	case *refresh:
		fmt.Fprintf(stdout, "re-queued %d item(s) with a relative cover\n", queued)
	case *refileFailed:
		fmt.Fprintf(stdout, "re-queued %d parked item(s); a wall or a dead link will file without a model call\n", queued)
	case *transcripts:
		fmt.Fprintf(stdout, "re-queued %d video(s) for a transcript pass\n", queued)
	default:
		fmt.Fprintf(stdout, "queued %d item(s) for enrichment\n", queued)
	}
	if remaining > 0 {
		fmt.Fprintf(stdout, "  %d still waiting; run this again for the next batch\n", remaining)
	}
	fmt.Fprintln(stdout, "the running server's loop drains them in the background, behind anything saved by hand")
	return nil
}

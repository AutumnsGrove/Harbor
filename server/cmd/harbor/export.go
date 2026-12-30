package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/AutumnsGrove/Harbor/server/internal/build"
	"github.com/AutumnsGrove/Harbor/server/internal/export"
	"github.com/AutumnsGrove/Harbor/server/internal/notebook"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
)

const exportUsage = `harbor export — write the library out as files you own.

Usage: harbor export --out DIR [flags]

Flags:
  --out DIR        the directory to write; it must be new or empty (required unless --push)
  --format NAME    all (default), json, markdown, netscape; or notebook on its own
  --include-media  copy media blobs into media/<sha256>
  --push           send the notebook export to the ingest door (--format notebook)

An export never needs the network: no Worker, no R2, no model. It reads the
database and, with --include-media, the media directory. --push is the one
explicit call out: it posts each note to the notebook at HARBOR_INGEST_URL
(default http://127.0.0.1:8902) with HARBOR_INGEST_TOKEN.
`

// exportCommand writes the library out (plans/12a). It is the invariant that
// outlives every phase: from any shipped version, with nothing else running.
// `--format notebook` writes Harbor's half of the shared export shape (ink
// docs/EXPORT.md, plans/18), and `--push` sends those same notes to the
// notebook's ingest door.
func exportCommand(ctx context.Context, getenv func(string) string, args []string, stdout io.Writer) error {
	flags := flag.NewFlagSet("export", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	out := flags.String("out", "", "the directory to write")
	includeMedia := flags.Bool("include-media", false, "copy media blobs")
	format := flags.String("format", "all", "all|json|markdown|netscape|notebook")
	push := flags.Bool("push", false, "send the notebook export to the ingest door")
	if err := flags.Parse(args); err != nil {
		return fmt.Errorf("%s\n%s", err, exportUsage)
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q\n\n%s", flags.Arg(0), exportUsage)
	}
	formats, notebookFormat, err := parseFormats(*format)
	if err != nil {
		return fmt.Errorf("%w\n\n%s", err, exportUsage)
	}
	if *push && !notebookFormat {
		return fmt.Errorf("export: --push sends the notebook export; add --format notebook\n\n%s", exportUsage)
	}
	if *out == "" && !*push {
		return fmt.Errorf("export needs --out DIR (or --push with --format notebook)\n\n%s", exportUsage)
	}
	if notebookFormat && *includeMedia {
		return fmt.Errorf("export: the notebook export is text only; --include-media does not apply\n\n%s", exportUsage)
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

	if notebookFormat {
		return exportNotebook(ctx, library, *out, *push, getenv, stdout)
	}

	schemaVersion, err := library.SchemaVersion(ctx)
	if err != nil {
		return err
	}

	result, err := export.Write(ctx, library, export.Options{
		Dir:           *out,
		Formats:       formats,
		IncludeMedia:  *includeMedia,
		MediaDir:      filepath.Join(cfg.DataDir, "media"),
		AppVersion:    build.Version(),
		SchemaVersion: schemaVersion,
	})
	if err != nil {
		return err
	}

	fmt.Fprintf(stdout, "exported the library into %s\n", result.Dir)
	fmt.Fprintf(stdout, "  %d files, schema version %d\n", len(result.Files), schemaVersion)
	fmt.Fprintf(stdout, "  formats: %s\n", strings.Join(names(formats), ", "))
	if *includeMedia {
		fmt.Fprintf(stdout, "  media included\n")
	} else {
		fmt.Fprintf(stdout, "  media not included (--include-media copies the blobs)\n")
	}
	return nil
}

// exportNotebook writes the shared-shape notes into out and/or sends them to the notebook. The file half
// is the same new-copy, all-or-nothing write as the rest of the export; the push half is one request per
// note, and the token stays in the Authorization header (never printed, logged or in an error).
func exportNotebook(ctx context.Context, library *store.Store, out string, push bool,
	getenv func(string) string, stdout io.Writer) error {
	lib, err := library.ExportLibrary(ctx)
	if err != nil {
		return err
	}
	notes := notebook.Notes(lib)

	if out != "" {
		manifest, writeErr := notebook.WriteDir(out, notes, build.Version(), time.Now())
		if writeErr != nil {
			return writeErr
		}
		fmt.Fprintf(stdout, "export: wrote %d note(s) and manifest.json to %s\n", len(manifest.Files), out)
	}

	if push {
		results, pushErr := notebook.Push(ctx, &http.Client{Timeout: 30 * time.Second},
			getenv(notebook.URLEnv), getenv(notebook.TokenEnv), notes)
		if pushErr != nil {
			return pushErr
		}
		failed := 0
		for _, r := range results {
			if r.Failed {
				failed++
				fmt.Fprintf(stdout, "failed    %s  (%s)\n", r.Path, r.Message)
				continue
			}
			fmt.Fprintf(stdout, "%-9s %s\n", r.Result, r.Path)
		}
		fmt.Fprintf(stdout, "export: pushed %d note(s): %d ok, %d failed\n", len(results), len(results)-failed, failed)
		if failed > 0 {
			return fmt.Errorf("export: %d note(s) failed; the notebook left those notes untouched, run again to retry", failed)
		}
	}
	return nil
}

// parseFormats turns --format into the set to write. "all" and an empty value
// mean every format: the readable ones and the restorable one describe the same
// library, and shipping half of them is a half answer. "notebook" is its own
// tree with its own manifest (plans/18), so it is written alone and is not part
// of "all".
func parseFormats(value string) ([]export.Format, bool, error) {
	if strings.TrimSpace(value) == "" || value == string(export.FormatAll) {
		return nil, false, nil
	}
	var formats []export.Format
	notebookFormat := false
	for _, part := range strings.Split(value, ",") {
		switch strings.TrimSpace(part) {
		case "":
			continue
		case string(export.FormatJSON):
			formats = append(formats, export.FormatJSON)
		case string(export.FormatMarkdown), "md":
			formats = append(formats, export.FormatMarkdown)
		case string(export.FormatNetscape), "html":
			formats = append(formats, export.FormatNetscape)
		case "notebook":
			notebookFormat = true
		default:
			return nil, false, fmt.Errorf("export: --format %s is not one of all, json, markdown, netscape, notebook", part)
		}
	}
	if notebookFormat && len(formats) > 0 {
		return nil, false, fmt.Errorf("export: --format notebook writes its own tree; give it alone")
	}
	if len(formats) == 0 && !notebookFormat {
		return nil, false, fmt.Errorf("export: --format names nothing")
	}
	return formats, notebookFormat, nil
}

func names(formats []export.Format) []string {
	if len(formats) == 0 {
		return []string{"json", "markdown", "netscape"}
	}
	out := make([]string, len(formats))
	for i, format := range formats {
		out[i] = string(format)
	}
	return out
}

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
	"github.com/AutumnsGrove/Harbor/server/internal/notebook"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
)

// The notebook export (plans/18): `harbor export --format notebook` writes the shared-shape files, and
// `--push` sends the same notes to the ingest door. Tested through the command a human runs.

func notebookEnv(t *testing.T, dataDir string, extra map[string]string) func(string) string {
	t.Helper()
	base := exportEnv(t, dataDir)
	return func(name string) string {
		if v, ok := extra[name]; ok {
			return v
		}
		return base(name)
	}
}

func seedNotebookLibrary(t *testing.T, dataDir string) {
	t.Helper()
	library, err := store.Open(dataDir)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	ctx := context.Background()
	t1 := time.Date(2026, 11, 18, 18, 0, 0, 0, time.UTC)
	url := "https://example.com/a-post"
	if _, err := library.CreateItem(ctx, store.ItemInput{
		ID: "nb-article", URL: &url, Title: "A Post About Tea", Kind: model.KindArticle,
		Summary: "A short summary of tea.", ContentMD: "# Tea\n\nWords.", CreatedAt: t1, SavedAt: t1,
	}); err != nil {
		t.Fatalf("CreateItem article: %v", err)
	}
	if _, err := library.CreateItem(ctx, store.ItemInput{
		ID: "nb-recipe", Title: "Sourdough pancakes", Kind: model.KindRecipe,
		Tags: []string{"baking"}, CreatedAt: t1, SavedAt: t1,
	}); err != nil {
		t.Fatalf("CreateItem recipe: %v", err)
	}
	if err := library.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestExportNotebookFormatWritesTheTree(t *testing.T) {
	dataDir := t.TempDir()
	seedNotebookLibrary(t, dataDir)
	out := filepath.Join(t.TempDir(), "nb")

	var stdout bytes.Buffer
	if err := run(context.Background(), []string{"export", "--out", out, "--format", "notebook"},
		notebookEnv(t, dataDir, nil), &stdout); err != nil {
		t.Fatalf("harbor export --format notebook: %v\n%s", err, stdout.String())
	}
	article, err := os.ReadFile(filepath.Join(out, "Literature", "Harbor", "a-post-about-tea.md"))
	if err != nil {
		t.Fatalf("article note: %v\n%s", err, stdout.String())
	}
	for _, want := range []string{
		"source_app: \"harbor\"", "kind: \"article\"", "<!-- app:harbor section=summary -->",
		"<!-- app:harbor section=content -->",
	} {
		if !strings.Contains(string(article), want) {
			t.Errorf("article note missing %q:\n%s", want, article)
		}
	}
	recipe, err := os.ReadFile(filepath.Join(out, "Saved", "recipe", "sourdough-pancakes.md"))
	if err != nil {
		t.Fatalf("recipe note: %v", err)
	}
	if !strings.Contains(string(recipe), `tags: ["baking"]`) {
		t.Errorf("recipe note missing its tag:\n%s", recipe)
	}
	raw, err := os.ReadFile(filepath.Join(out, "manifest.json"))
	if err != nil {
		t.Fatalf("manifest.json: %v", err)
	}
	var manifest struct {
		App   string `json:"app"`
		Files []struct {
			Path string `json:"path"`
		} `json:"files"`
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatalf("manifest.json: %v", err)
	}
	if manifest.App != notebook.App || len(manifest.Files) != 2 {
		t.Errorf("manifest = %+v", manifest)
	}
	if _, err := os.Stat(filepath.Join(out, "library.json")); !os.IsNotExist(err) {
		t.Errorf("--format notebook also wrote library.json")
	}
}

func TestExportNotebookPush(t *testing.T) {
	dataDir := t.TempDir()
	seedNotebookLibrary(t, dataDir)

	var (
		paths  []string
		auth   []string
		bodies []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/ingest" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		auth = append(auth, r.Header.Get("Authorization"))
		var p struct {
			Path string `json:"path"`
			Body string `json:"body"`
		}
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		paths = append(paths, p.Path)
		bodies = append(bodies, p.Body)
		_ = json.NewEncoder(w).Encode(map[string]any{"path": p.Path, "hash": "h", "size": len(p.Body), "result": "created"})
	}))
	defer srv.Close()

	env := notebookEnv(t, dataDir, map[string]string{
		notebook.TokenEnv: "sekret-token",
		notebook.URLEnv:   srv.URL,
	})
	var stdout bytes.Buffer
	if err := run(context.Background(), []string{"export", "--format", "notebook", "--push"}, env, &stdout); err != nil {
		t.Fatalf("harbor export --push: %v\n%s", err, stdout.String())
	}
	if len(paths) != 2 {
		t.Fatalf("ingest door saw %d notes, want 2 (%v)", len(paths), paths)
	}
	for _, a := range auth {
		if a != "Bearer sekret-token" {
			t.Errorf("Authorization = %q", a)
		}
	}
	if !strings.Contains(bodies[0]+bodies[1], "section=summary") {
		t.Errorf("pushed bodies carry no marked section")
	}
	if !strings.Contains(stdout.String(), "export: pushed 2 note(s): 2 ok, 0 failed") {
		t.Errorf("stdout = %q", stdout.String())
	}
	if strings.Contains(stdout.String(), "sekret-token") {
		t.Errorf("stdout carries the token: %q", stdout.String())
	}
}

func TestExportNotebookWriteAndPush(t *testing.T) {
	dataDir := t.TempDir()
	seedNotebookLibrary(t, dataDir)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p struct {
			Path string `json:"path"`
		}
		_ = json.NewDecoder(r.Body).Decode(&p)
		_ = json.NewEncoder(w).Encode(map[string]any{"path": p.Path, "result": "unchanged"})
	}))
	defer srv.Close()
	out := filepath.Join(t.TempDir(), "nb")
	env := notebookEnv(t, dataDir, map[string]string{
		notebook.TokenEnv: "tok",
		notebook.URLEnv:   srv.URL,
	})
	var stdout bytes.Buffer
	if err := run(context.Background(), []string{"export", "--out", out, "--format", "notebook", "--push"}, env, &stdout); err != nil {
		t.Fatalf("harbor export both: %v\n%s", err, stdout.String())
	}
	if _, err := os.Stat(filepath.Join(out, "manifest.json")); err != nil {
		t.Errorf("files were not written: %v", err)
	}
	if !strings.Contains(stdout.String(), "2 ok, 0 failed") {
		t.Errorf("stdout = %q", stdout.String())
	}
}

func TestExportNotebookBadFlags(t *testing.T) {
	dataDir := t.TempDir()
	env := notebookEnv(t, dataDir, nil)
	out := filepath.Join(t.TempDir(), "nb")

	cases := []struct {
		args []string
		want string
	}{
		{[]string{"export", "--push"}, "--format notebook"},
		{[]string{"export", "--out", out, "--format", "notebook,json"}, "give it alone"},
		{[]string{"export", "--out", out, "--format", "notebook", "--include-media"}, "--include-media"},
		{[]string{"export"}, "--out DIR"},
		{[]string{"export", "--format", "notebook"}, "--out DIR"},
	}
	for _, c := range cases {
		var stdout bytes.Buffer
		err := run(context.Background(), c.args, env, &stdout)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("harbor %v error = %v, want mention of %q", c.args, err, c.want)
		}
	}
}

func TestExportNotebookPushNeedsAToken(t *testing.T) {
	dataDir := t.TempDir()
	seedNotebookLibrary(t, dataDir)
	var stdout bytes.Buffer
	err := run(context.Background(), []string{"export", "--format", "notebook", "--push"},
		notebookEnv(t, dataDir, map[string]string{notebook.URLEnv: "http://127.0.0.1:1"}), &stdout)
	if err == nil || !strings.Contains(err.Error(), notebook.TokenEnv) {
		t.Errorf("missing-token error = %v, want mention of %s", err, notebook.TokenEnv)
	}
}

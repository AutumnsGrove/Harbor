package notebook

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// Manifest is the export's own manifest.json (EXPORT.md guarantee 4: every file's bytes and sha256).
type Manifest struct {
	App           string      `json:"app"`
	AppVersion    string      `json:"app_version"`
	ExportVersion int         `json:"export_version"`
	ExportedAt    string      `json:"exported_at"`
	Files         []FileEntry `json:"files"`
}

// FileEntry is one exported file as the manifest records it.
type FileEntry struct {
	Path   string `json:"path"`
	Bytes  int    `json:"bytes"`
	SHA256 string `json:"sha256"`
}

// WriteDir writes the notes and manifest.json into dir, which must not exist yet or be an empty directory
// (a new copy only, as phase 12a's export is). Everything is built in a staging directory beside dir and
// renamed into place only when every file is written, so a failure leaves nothing behind. Errors name a
// path or the OS error, never a note's words.
func WriteDir(dir string, notes []Note, appVersion string, now time.Time) (Manifest, error) {
	clean := filepath.Clean(dir)
	switch info, err := os.Stat(clean); {
	case err == nil:
		if !info.IsDir() {
			return Manifest{}, fmt.Errorf("export: %s exists and is not a directory", clean)
		}
		entries, readErr := os.ReadDir(clean)
		if readErr != nil {
			return Manifest{}, fmt.Errorf("export: read %s: %w", clean, readErr)
		}
		if len(entries) > 0 {
			return Manifest{}, fmt.Errorf("export: %s is not empty; give a new or empty directory", clean)
		}
	case os.IsNotExist(err):
	default:
		return Manifest{}, fmt.Errorf("export: %s: %w", clean, err)
	}
	parent := filepath.Dir(clean)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return Manifest{}, fmt.Errorf("export: create %s: %w", parent, err)
	}
	staging, err := os.MkdirTemp(parent, ".harbor-notebook-")
	if err != nil {
		return Manifest{}, fmt.Errorf("export: staging: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = os.RemoveAll(staging)
		}
	}()

	sorted := sortedByPath(notes)
	files := make([]FileEntry, 0, len(sorted))
	for _, n := range sorted {
		rel := filepath.FromSlash(n.Path)
		if !filepath.IsLocal(rel) {
			return Manifest{}, fmt.Errorf("export: path %q escapes the export directory", n.Path)
		}
		dest := filepath.Join(staging, rel)
		if mkErr := os.MkdirAll(filepath.Dir(dest), 0o700); mkErr != nil {
			return Manifest{}, fmt.Errorf("export: %w", mkErr)
		}
		if writeErr := os.WriteFile(dest, n.Bytes, 0o600); writeErr != nil {
			return Manifest{}, fmt.Errorf("export: %w", writeErr)
		}
		sum := sha256.Sum256(n.Bytes)
		files = append(files, FileEntry{Path: n.Path, Bytes: len(n.Bytes), SHA256: hex.EncodeToString(sum[:])})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	manifest := Manifest{
		App:           App,
		AppVersion:    appVersion,
		ExportVersion: ExportVersion,
		ExportedAt:    now.UTC().Format(time.RFC3339),
		Files:         files,
	}
	body, marshalErr := json.MarshalIndent(manifest, "", "  ")
	if marshalErr != nil {
		return Manifest{}, fmt.Errorf("export: manifest: %w", marshalErr)
	}
	if writeErr := os.WriteFile(filepath.Join(staging, "manifest.json"), append(body, '\n'), 0o600); writeErr != nil {
		return Manifest{}, fmt.Errorf("export: manifest: %w", writeErr)
	}
	// an existing empty directory is replaced by the staged one; os.Rename refuses a directory over a
	// non-empty one, so a racing write into it fails here rather than merging two exports
	if err := os.Remove(clean); err != nil && !os.IsNotExist(err) {
		return Manifest{}, fmt.Errorf("export: %w", err)
	}
	if renameErr := os.Rename(staging, clean); renameErr != nil {
		return Manifest{}, fmt.Errorf("export: %w", renameErr)
	}
	committed = true
	return manifest, nil
}

func sortedByPath(notes []Note) []Note {
	out := append([]Note(nil), notes...)
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

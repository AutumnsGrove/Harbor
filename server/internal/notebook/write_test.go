package notebook

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteDirHappyAndDeterministic(t *testing.T) {
	notes := Notes(sampleLibrary())
	now := at(2026, 12, 29)
	dir := filepath.Join(t.TempDir(), "harbor-notebook")

	manifest, err := WriteDir(dir, notes, "r156.abc1234", now)
	if err != nil {
		t.Fatalf("WriteDir: %v", err)
	}
	if manifest.App != App || manifest.AppVersion != "r156.abc1234" || manifest.ExportVersion != ExportVersion {
		t.Errorf("manifest header = %+v", manifest)
	}
	if manifest.ExportedAt != "2026-12-29T18:00:00Z" {
		t.Errorf("exported_at = %q", manifest.ExportedAt)
	}
	if len(manifest.Files) != len(notes) {
		t.Fatalf("manifest files = %+v", manifest.Files)
	}
	for _, n := range notes {
		got, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(n.Path)))
		if err != nil {
			t.Fatalf("read exported note %s: %v", n.Path, err)
		}
		if string(got) != string(n.Bytes) {
			t.Errorf("%s: exported bytes differ from the note", n.Path)
		}
		sum := sha256.Sum256(got)
		entry := manifest.Files[0]
		for _, f := range manifest.Files {
			if f.Path == n.Path {
				entry = f
			}
		}
		if entry.Path != n.Path || entry.Bytes != len(got) || entry.SHA256 != hex.EncodeToString(sum[:]) {
			t.Errorf("manifest entry = %+v, want %s, %d bytes and its sha256", entry, n.Path, len(got))
		}
	}

	onDisk, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		t.Fatalf("read manifest: %v", err)
	}
	var decoded Manifest
	if decErr := json.Unmarshal(onDisk, &decoded); decErr != nil {
		t.Fatalf("manifest is not JSON: %v", decErr)
	}
	if len(decoded.Files) != len(notes) {
		t.Errorf("manifest on disk = %+v", decoded)
	}
	for _, f := range decoded.Files {
		if f.Path == "manifest.json" {
			t.Errorf("the manifest lists itself")
		}
	}

	// a second export of the same library at the same time is byte-identical
	dir2 := filepath.Join(t.TempDir(), "harbor-notebook")
	if _, err = WriteDir(dir2, notes, "r156.abc1234", now); err != nil {
		t.Fatalf("second WriteDir: %v", err)
	}
	for _, rel := range []string{"manifest.json", filepath.FromSlash(notes[0].Path)} {
		a, _ := os.ReadFile(filepath.Join(dir, rel))
		b, _ := os.ReadFile(filepath.Join(dir2, rel))
		if string(a) != string(b) {
			t.Errorf("%s differs between two identical exports", rel)
		}
	}
}

func TestWriteDirAcceptsAnExistingEmptyDirectory(t *testing.T) {
	dir := t.TempDir()
	if _, err := WriteDir(dir, Notes(sampleLibrary()), "r1", at(2026, 12, 29)); err != nil {
		t.Fatalf("WriteDir into empty dir: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "manifest.json")); err != nil {
		t.Errorf("manifest missing: %v", err)
	}
}

func TestWriteDirBad(t *testing.T) {
	notes := Notes(sampleLibrary())
	now := at(2026, 12, 29)

	// non-empty destination: refused, and its content is untouched
	nonEmpty := t.TempDir()
	if err := os.WriteFile(filepath.Join(nonEmpty, "keep.txt"), []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteDir(nonEmpty, notes, "r1", now); err == nil || !strings.Contains(err.Error(), "not empty") {
		t.Errorf("non-empty dir error = %v", err)
	}
	if kept, _ := os.ReadFile(filepath.Join(nonEmpty, "keep.txt")); string(kept) != "mine" {
		t.Errorf("a refused export changed the directory")
	}

	// a file where the directory should be
	file := filepath.Join(t.TempDir(), "a-file")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteDir(file, notes, "r1", now); err == nil || !strings.Contains(err.Error(), "not a directory") {
		t.Errorf("file destination error = %v", err)
	}

	// a path that escapes the export directory: refused, and no staging directory is left behind
	parent := t.TempDir()
	dest := filepath.Join(parent, "out")
	bad := []Note{{Path: "../escape.md", Bytes: []byte("x")}}
	if _, err := WriteDir(dest, bad, "r1", now); err == nil {
		t.Fatal("an escaping note path was accepted")
	}
	entries, _ := os.ReadDir(parent)
	if len(entries) != 0 {
		t.Errorf("a failed export left files behind: %v", entries)
	}
}

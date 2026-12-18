package cover

import (
	"bytes"
	"context"
	"errors"
	"os"
	"testing"
)

var tinyPNG = append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0}, 32)...)

func TestPutKeepsAnImageAndGetServesIt(t *testing.T) {
	fetcher := &fakeFetcher{}
	store := newStore(t, fetcher)

	ref, err := store.Put(tinyPNG)
	if err != nil {
		t.Fatalf("Put: %v", err)
	}
	if !IsUpload(ref) {
		t.Errorf("ref %q should be an upload ref", ref)
	}
	stored, err := store.Get(context.Background(), ref)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if stored.ContentType != "image/png" {
		t.Errorf("content type = %q, want sniffed image/png", stored.ContentType)
	}
	if fetcher.calls.Load() != 0 {
		t.Errorf("an upload must never be fetched")
	}
	again, _ := store.Put(tinyPNG)
	if again != ref {
		t.Errorf("the same bytes got %q then %q; a picture is addressed by its content", ref, again)
	}
}

func TestPutRefusesWhatIsNotAPictureOrIsTooBig(t *testing.T) {
	store := newStore(t, &fakeFetcher{})
	for name, body := range map[string][]byte{
		"html":  []byte("<html><script>alert(1)</script></html>"),
		"svg":   []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>1</script></svg>`),
		"text":  []byte("hello"),
		"empty": nil,
	} {
		if _, err := store.Put(body); !errors.Is(err, ErrNoImage) {
			t.Errorf("%s: err = %v, want ErrNoImage", name, err)
		}
	}
	huge := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, MaxBytes)...)
	if _, err := store.Put(huge); !errors.Is(err, ErrTooLarge) {
		t.Errorf("oversize: err = %v, want ErrTooLarge", err)
	}
}

func TestRemoveDeletesTheFilesAndAMissingUploadIsNotFetched(t *testing.T) {
	fetcher := &fakeFetcher{body: tinyPNG, kind: "image/png"}
	dir := t.TempDir()
	store, err := Open(dir, fetcher, nil)
	if err != nil {
		t.Fatal(err)
	}
	ref, _ := store.Put(tinyPNG)
	store.Remove(ref)
	entries, _ := os.ReadDir(dir)
	if len(entries) != 0 {
		t.Errorf("files left behind: %v", entries)
	}
	if _, err := store.Get(context.Background(), ref); err == nil {
		t.Error("a removed upload must not be served")
	}
	if fetcher.calls.Load() != 0 {
		t.Error("a missing upload must not be fetched")
	}
	store.Remove("") // nothing to do, nothing to panic about
}

func TestPutAcceptsAVIF(t *testing.T) {
	store := newStore(t, &fakeFetcher{})
	avif := append([]byte("\x00\x00\x00\x1cftypavif\x00\x00\x00\x00"), make([]byte, 16)...)
	ref, err := store.Put(avif)
	if err != nil {
		t.Fatalf("Put(avif): %v", err)
	}
	stored, err := store.Get(context.Background(), ref)
	if err != nil || stored.ContentType != "image/avif" {
		t.Errorf("Get = %+v, %v", stored, err)
	}
}

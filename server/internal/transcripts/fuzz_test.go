package transcripts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

// plans/07 test 3 — FuzzTranscriptPayload. Caption bytes come from the public
// internet and get parsed, so arbitrary input may be rejected but must never
// panic, and a 1 KB input must never grow into a huge string.
func FuzzTranscriptPayload(f *testing.F) {
	for _, pattern := range []string{"testdata/*.json3", "testdata/*.vtt", "testdata/*.srt"} {
		paths, _ := filepath.Glob(pattern)
		for _, path := range paths {
			data, err := os.ReadFile(path)
			if err != nil {
				f.Fatal(err)
			}
			f.Add(data)
		}
	}
	for _, seed := range []string{
		"",
		"{",
		`{"events":[]}`,
		`{"events":[{"tStartMs":0,"segs":[{"utf8":"` + strings.Repeat("x", 512) + `"}]}]}`,
		"WEBVTT\n\n00:00:01.000 --> 00:00:02.000\nhi",
		"1\r\n00:00:01,000 --> 00:00:02,000\r\nhi\r\n",
		strings.Repeat("<!-- <b> ", 64),
	} {
		f.Add([]byte(seed))
	}

	f.Fuzz(func(t *testing.T, data []byte) {
		var outputs []string
		for _, plain := range []func([]Cue) string{Plain, PlainAuto} {
			if cues, err := ParseJSON3(data); err == nil {
				outputs = append(outputs, plain(cues))
			}
			if cues, err := ParseVTT(data); err == nil {
				outputs = append(outputs, plain(cues))
			}
			if cues, err := ParseSRT(data); err == nil {
				outputs = append(outputs, plain(cues))
			}
		}
		for _, out := range outputs {
			if !utf8.ValidString(out) {
				t.Fatalf("output is not valid UTF-8 for %q", data)
			}
			if len(data) <= 1024 && len(out) > 20*1024 {
				t.Fatalf("a %d-byte input produced a %d-byte transcript", len(data), len(out))
			}
		}
	})
}

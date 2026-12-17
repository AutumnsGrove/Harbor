package anchor

import (
	"testing"
)

// plans/08 test 2 — FuzzAnchor. Arbitrary anchor JSON against arbitrary
// extraction text: Resolve never panics, never reports a span outside the
// text, never reports a match that is not the normalised quote, always says
// why when detached, and a rewritten anchor resolves back to the same span.
func FuzzAnchor(f *testing.F) {
	seeds := []struct{ raw, text string }{
		{`{"quote":"the lamp is lit","prefix":"the pier and ","suffix":" it was","ordinal":0,"text_hash":"x","lang":"en"}`, "the pier and the lamp is lit it was"},
		{`{"quote":"the lamp is lit","ordinal":1,"text_hash":"x"}`, "the lamp is lit. ... the lamp is lit."},
		{`{"quote":"","ordinal":0,"text_hash":"x"}`, "the lamp is lit"},
		{`{"source":"imported","index":3}`, "the lamp is lit"},
		{`{"quote":"aa","ordinal":1,"text_hash":"x"}`, "aaa"},
		{`{"quote":"the lamp is lit","prefix":"","suffix":"","ordinal":99,"text_hash":"x"}`, "the lamp is lit"},
		{`{"quote":"\u201cthe harbor\u2019s lamp\u201d"}`, "\"the harbor's lamp\""},
		{`{"quote":"the lamp is lit","ordinal":-1,"prefix":"a","suffix":"b"}`, "a the lamp is lit b a the lamp is lit b"},
		{`not json`, "the lamp is lit"},
	}
	for _, seed := range seeds {
		f.Add(seed.raw, seed.text)
	}

	f.Fuzz(func(t *testing.T, raw, text string) {
		a, err := Parse([]byte(raw))
		if err != nil {
			return // unparsable JSON is rejected, never a panic
		}
		res := Resolve(text, a)
		norm := []rune(Normalise(text))
		quote := []rune(Normalise(a.Quote))

		if !res.Matched {
			if res.Reason == "" {
				t.Fatalf("detached without a reason for anchor %q in %q", raw, text)
			}
			if res.Start != 0 || res.End != 0 {
				t.Fatalf("detached result carries a span [%d,%d)", res.Start, res.End)
			}
			if res.Anchor != a {
				t.Fatalf("detached result rewrote the anchor: %+v", res.Anchor)
			}
			// A quote that appears exactly once must never be detached.
			if len(quote) > 0 && len(occurrences(norm, quote)) == 1 {
				t.Fatalf("quote %q appears once in %q but detached: %s", string(quote), text, res.Reason)
			}
			return
		}

		if len(quote) == 0 {
			t.Fatalf("matched an empty quote in %q", text)
		}
		if res.Start < 0 || res.End > len(norm) || res.Start > res.End {
			t.Fatalf("span [%d,%d) is outside the %d-rune text", res.Start, res.End, len(norm))
		}
		if got := norm[res.Start:res.End]; !equalRunes(got, quote) {
			t.Fatalf("span [%d,%d) holds %q, want the quote %q", res.Start, res.End, string(got), string(quote))
		}
		if res.End-res.Start != len(quote) {
			t.Fatalf("span is %d runes, the quote is %d", res.End-res.Start, len(quote))
		}
		if res.Anchor.TextHash != TextHash(text) {
			t.Fatalf("rewritten anchor carries version %q, want %q", res.Anchor.TextHash, TextHash(text))
		}

		// The rewritten anchor must be a fixed point: resolving it against the
		// same text lands on the same span and changes nothing.
		again := Resolve(text, res.Anchor)
		if !again.Matched {
			t.Fatalf("rewritten anchor %+v detached on the text it was rewritten for: %s", res.Anchor, again.Reason)
		}
		if again.Start != res.Start || again.End != res.End {
			t.Fatalf("rewritten anchor resolved to [%d,%d), want [%d,%d)", again.Start, again.End, res.Start, res.End)
		}
		if again.Changed {
			t.Fatalf("rewritten anchor changed again: %+v -> %+v", res.Anchor, again.Anchor)
		}
	})
}

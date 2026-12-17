package anchor

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

// tas is what anchorAt needs: both *testing.T and rapid's *T have it.
type tas interface {
	Helper()
	Fatalf(format string, args ...any)
}

// anchorAt builds the anchor a client would send for the ordinal-th occurrence
// of quote in text: the quote, the runes either side of it (cut to Context),
// and the occurrence index.
func anchorAt(t tas, text, quote string, ordinal int) Anchor {
	t.Helper()
	norm := []rune(Normalise(text))
	q := []rune(Normalise(quote))
	occ := occurrences(norm, q)
	if ordinal < 0 || ordinal >= len(occ) {
		t.Fatalf("text has %d occurrences of %q, cannot take ordinal %d", len(occ), quote, ordinal)
	}
	at := occ[ordinal]
	end := at + len(q)
	prefix := norm[:at]
	if len(prefix) > Context {
		prefix = prefix[len(prefix)-Context:]
	}
	suffix := norm[end:]
	if len(suffix) > Context {
		suffix = suffix[:Context]
	}
	a, err := Build(text, quote, string(prefix), string(suffix), ordinal, "en")
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return a
}

// assertSpan checks the result's span really is the quote in the normalised
// text: the one invariant a matcher may never break.
func assertSpan(t *testing.T, res Result, text, quote string) {
	t.Helper()
	norm := []rune(Normalise(text))
	q := []rune(Normalise(quote))
	if res.Start < 0 || res.End > len(norm) || res.Start > res.End {
		t.Fatalf("span [%d,%d) is outside the text of %d runes", res.Start, res.End, len(norm))
	}
	if got := string(norm[res.Start:res.End]); got != string(q) {
		t.Fatalf("span [%d,%d) holds %q, want the quote %q", res.Start, res.End, got, string(q))
	}
	if res.End-res.Start != len(q) {
		t.Fatalf("span is %d runes, the quote is %d", res.End-res.Start, len(q))
	}
}

// The duplicate paragraph used to test ordinal and context behaviour. It is
// longer than 2*Context around the quote, so both copies give the quote the
// same prefix and suffix.
const dupPara = "The lantern on the near dock burns low through the fog every morning before anyone wakes. The lamp is lit. Nobody comes down to the water after midnight in this little town."

func dupText() string {
	return "Intro paragraph that sets the scene for the morning.\n\n" + dupPara + "\n\nA paragraph between the two copies, different from both.\n\n" + dupPara + "\n\nA closing paragraph to finish the piece."
}

func TestNormalise(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want string
	}{
		{"collapses whitespace", "  the \t lamp\n\nis   lit  ", "the lamp is lit"},
		{"folds smart quotes and primes", "\u201cthe harbor\u2019s lamp\u201d", `"the harbor's lamp"`},
		{"folds single low quotes", "\u201aLit\u201b and \u2032prime\u2032", "'Lit' and 'prime'"},
		{"drops zero-width characters", "The\u200b lamp\u2060 is\ufeff lit", "The lamp is lit"},
		{"drops soft hyphen", "har\u00adbor", "harbor"},
		{"non-breaking space is whitespace", "the\u00a0lamp is lit", "the lamp is lit"},
		{"NFC composes", "e\u0301", "\u00e9"},
		{"NFC composes once a dropped rune is out of the way", "e\u200b\u0301", "\u00e9"},
		{"NFC composes around a dropped soft hyphen", "e\u00ad\u0301", "\u00e9"},
		{"already normal", "the lamp is lit", "the lamp is lit"},
		{"empty", " \n\t ", ""},
		{"punctuation stays", "the lamp is lit — quietly.", "the lamp is lit — quietly."},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := Normalise(tc.in); got != tc.want {
				t.Fatalf("Normalise(%q) = %q, want %q", tc.in, got, tc.want)
			}
			if again := Normalise(tc.want); again != tc.want {
				t.Fatalf("Normalise is not idempotent: %q became %q", tc.want, again)
			}
		})
	}
}

func TestBuild(t *testing.T) {
	t.Run("rejects an empty quote", func(t *testing.T) {
		if _, err := Build("the lamp is lit", " \n\t ", "", "", 0, "en"); !errors.Is(err, ErrEmptyQuote) {
			t.Fatalf("Build with a blank quote returned %v, want ErrEmptyQuote", err)
		}
	})

	t.Run("normalises the quote and cuts the context to the runes nearest it", func(t *testing.T) {
		text := "the lamp is lit"
		before := strings.Repeat("a", 100)
		after := strings.Repeat("b", 100)
		a, err := Build(text, "  the\u00a0lamp is lit ", before, after, 0, " en ")
		if err != nil {
			t.Fatal(err)
		}
		if a.Quote != "the lamp is lit" {
			t.Errorf("quote = %q", a.Quote)
		}
		if want := strings.Repeat("a", Context); a.Prefix != want {
			t.Errorf("prefix = %q, want the %d runes nearest the quote", a.Prefix, Context)
		}
		if want := strings.Repeat("b", Context); a.Suffix != want {
			t.Errorf("suffix = %q, want the %d runes nearest the quote", a.Suffix, Context)
		}
		if a.TextHash != TextHash(text) {
			t.Errorf("text_hash = %q, want %q", a.TextHash, TextHash(text))
		}
		if a.Lang != "en" {
			t.Errorf("lang = %q, want en", a.Lang)
		}
	})

	t.Run("negative ordinal is clamped to zero", func(t *testing.T) {
		a, err := Build("the lamp is lit", "the lamp is lit", "", "", -4, "")
		if err != nil {
			t.Fatal(err)
		}
		if a.Ordinal != 0 {
			t.Fatalf("ordinal = %d, want 0", a.Ordinal)
		}
	})
}

func TestResolve(t *testing.T) {
	const simple = "The harbor at dusk is quiet. The lamp is lit. The water is still."

	t.Run("exact unique match", func(t *testing.T) {
		a := anchorAt(t, simple, "The lamp is lit.", 0)
		res := Resolve(simple, a)
		if !res.Matched || res.Method != MethodExact {
			t.Fatalf("matched=%v method=%q reason=%q, want exact", res.Matched, res.Method, res.Reason)
		}
		assertSpan(t, res, simple, a.Quote)
		if res.Changed {
			t.Fatalf("the anchor was rewritten for an unchanged text: %+v", res.Anchor)
		}
		if res.Anchor != a {
			t.Fatalf("anchor = %+v, want it untouched %+v", res.Anchor, a)
		}
	})

	t.Run("rune offsets, not byte offsets", func(t *testing.T) {
		text := "Héllo wörld — the lamp is lit. 日本語のテキストが続きます。"
		a := anchorAt(t, text, "the lamp is lit", 0)
		res := Resolve(text, a)
		if !res.Matched {
			t.Fatalf("detached: %s", res.Reason)
		}
		before := strings.Split(Normalise(text), "the lamp is lit")[0]
		if want := utf8.RuneCountInString(before); res.Start != want {
			t.Fatalf("start = %d, want rune offset %d", res.Start, want)
		}
		assertSpan(t, res, text, a.Quote)
	})

	t.Run("repeated quote, identical context, ordinal picks the occurrence", func(t *testing.T) {
		text := dupText()
		norm := []rune(Normalise(text))
		occ := occurrences(norm, []rune("The lamp is lit."))
		if len(occ) != 2 {
			t.Fatalf("fixture has %d occurrences, want 2", len(occ))
		}
		for ordinal := 0; ordinal < 2; ordinal++ {
			a := anchorAt(t, text, "The lamp is lit.", ordinal)
			res := Resolve(text, a)
			if !res.Matched || res.Method != MethodOrdinal {
				t.Fatalf("ordinal %d: matched=%v method=%q reason=%q", ordinal, res.Matched, res.Method, res.Reason)
			}
			assertSpan(t, res, text, a.Quote)
			if res.Anchor.Ordinal != ordinal {
				t.Fatalf("ordinal %d resolved to ordinal %d", ordinal, res.Anchor.Ordinal)
			}
			if res.Start != occ[ordinal] {
				t.Fatalf("ordinal %d resolved to rune %d, want %d", ordinal, res.Start, occ[ordinal])
			}
		}
	})

	t.Run("ordinal 1 lands after ordinal 0", func(t *testing.T) {
		text := dupText()
		first := Resolve(text, anchorAt(t, text, "The lamp is lit.", 0))
		second := Resolve(text, anchorAt(t, text, "The lamp is lit.", 1))
		if !first.Matched || !second.Matched {
			t.Fatalf("first matched=%v (%s), second matched=%v (%s)", first.Matched, first.Reason, second.Matched, second.Reason)
		}
		if second.Start <= first.Start {
			t.Fatalf("ordinal 1 resolved to %d, not after ordinal 0 at %d", second.Start, first.Start)
		}
	})

	t.Run("repeated quote with a prefix that disambiguates", func(t *testing.T) {
		pA := "At dawn the keeper walks the pier and sees that the lamp is lit. He writes it down in the log."
		pB := "By noon the gulls sit on the railings and the lamp is lit. Nobody notices in the daylight."
		pC := "At night the boats come home past the breakwater and the lamp is lit. Every window glows."
		original := pA + "\n\n" + pB + "\n\n" + pC
		a := anchorAt(t, original, "the lamp is lit.", 2)

		// The middle paragraph goes; the highlight's ordinal (2) is now out of
		// range, but its context still fits exactly one occurrence.
		edited := pA + "\n\n" + pC
		res := Resolve(edited, a)
		if !res.Matched || res.Method != MethodContext {
			t.Fatalf("matched=%v method=%q reason=%q, want a unique context match", res.Matched, res.Method, res.Reason)
		}
		assertSpan(t, res, edited, a.Quote)
		// The match is in pC, the last paragraph, not in pA.
		if res.Start < utf8.RuneCountInString(Normalise(pA)) {
			t.Fatalf("resolved into the early part of the text at %d", res.Start)
		}
		if res.Anchor.Ordinal != 1 {
			t.Fatalf("the rewritten anchor should carry the new ordinal 1, got %d", res.Anchor.Ordinal)
		}
		if !strings.HasSuffix(res.Anchor.Prefix, "boats come home past the breakwater and ") {
			t.Fatalf("prefix = %q, want the context around pC's occurrence", res.Anchor.Prefix)
		}
		if res.Anchor.TextHash != TextHash(edited) || !res.Changed {
			t.Fatalf("the rewritten anchor must carry the new version and report the change: %+v changed=%v", res.Anchor, res.Changed)
		}
	})

	t.Run("quote with a changed word nearby detaches instead of moving", func(t *testing.T) {
		original := dupText()
		a := anchorAt(t, original, "The lamp is lit.", 0)
		// The first copy's surrounding words change; the second copy is
		// untouched and still fits the old context. The highlight must not
		// silently jump to the second copy.
		edited := strings.Replace(original, "every morning", "every evening", 1)
		if edited == original {
			t.Fatal("test fixture did not change")
		}
		res := Resolve(edited, a)
		if res.Matched {
			t.Fatalf("matched at [%d,%d) by %s; the context around its occurrence had changed", res.Start, res.End, res.Method)
		}
		if res.Reason == "" {
			t.Fatal("a detached result must carry a reason")
		}
		if res.Anchor != a {
			t.Fatalf("a detached result must leave the anchor alone: %+v", res.Anchor)
		}
	})

	t.Run("a decomposed quote left by a dropped zero-width character still round-trips", func(t *testing.T) {
		// pi-review #140: dropping a ZWSP between e and a combining acute must
		// still leave composed NFC, or the rewritten anchor detaches on the
		// next resolve against the same text.
		text := "The cafe\u200b\u0301 is open."
		a, err := Build(text, "cafe\u200b\u0301 is open", "", "", 0, "en")
		if err != nil {
			t.Fatal(err)
		}
		if a.Quote != "caf\u00e9 is open" {
			t.Fatalf("quote = %q, want the composed NFC quote", a.Quote)
		}
		res := Resolve(text, a)
		if !res.Matched {
			t.Fatalf("detached: %s", res.Reason)
		}
		assertSpan(t, res, text, a.Quote)
		again := Resolve(text, res.Anchor)
		if !again.Matched || again.Start != res.Start || again.End != res.End {
			t.Fatalf("rewritten anchor is not a fixed point: matched=%v start=%d end=%d reason=%q",
				again.Matched, again.Start, again.End, again.Reason)
		}
	})

	t.Run("a quote split across a paragraph boundary matches after normalisation", func(t *testing.T) {
		// Build-time decision: quote across blocks is normalised and allowed,
		// not rejected — the paragraph break is whitespace.
		text := "End of the first paragraph.\n\nThe second paragraph starts here."
		a := anchorAt(t, text, "first paragraph. The second", 0)
		res := Resolve(text, a)
		if !res.Matched || res.Method != MethodExact {
			t.Fatalf("matched=%v method=%q reason=%q", res.Matched, res.Method, res.Reason)
		}
		assertSpan(t, res, text, a.Quote)
	})

	t.Run("a quote with different whitespace matches", func(t *testing.T) {
		text := "The lamp is lit."
		a := Anchor{Quote: "The\n\n  lamp\tis lit.", TextHash: TextHash(text)}
		res := Resolve(text, a)
		if !res.Matched || res.Method != MethodExact {
			t.Fatalf("matched=%v method=%q reason=%q", res.Matched, res.Method, res.Reason)
		}
		assertSpan(t, res, text, a.Quote)
	})

	t.Run("smart quotes and zero-width characters are folded on both sides", func(t *testing.T) {
		text := "The harbor\u2019s \u201clamp\u201d is lit\u200b."
		a, err := Build(text, `The harbor's "lamp" is lit.`, "", "", 0, "en")
		if err != nil {
			t.Fatal(err)
		}
		res := Resolve(text, a)
		if !res.Matched {
			t.Fatalf("detached: %s", res.Reason)
		}
		assertSpan(t, res, text, a.Quote)
	})

	t.Run("a quote deleted entirely detaches", func(t *testing.T) {
		original := "The harbor at dusk is quiet. The lamp is lit. The water is still."
		a := anchorAt(t, original, "The lamp is lit.", 0)
		edited := "The harbor at dusk is quiet. The water is still."
		res := Resolve(edited, a)
		if res.Matched {
			t.Fatalf("matched at [%d,%d) in a text that no longer holds the quote", res.Start, res.End)
		}
		if res.Reason == "" {
			t.Fatal("a detached result must carry a reason")
		}
	})

	t.Run("an empty quote detaches with a reason and never matches at zero", func(t *testing.T) {
		text := "The lamp is lit."
		for _, quote := range []string{"", "   ", "\u200b"} {
			res := Resolve(text, Anchor{Quote: quote, TextHash: TextHash(text)})
			if res.Matched {
				t.Fatalf("empty quote %q matched at [%d,%d)", quote, res.Start, res.End)
			}
			if res.Reason == "" {
				t.Fatalf("empty quote %q detached without a reason", quote)
			}
		}
	})

	t.Run("a paragraph inserted above keeps an exact match", func(t *testing.T) {
		original := simple
		a := anchorAt(t, original, "The lamp is lit.", 0)
		edited := "A new opening paragraph appears here.\n\n" + original
		res := Resolve(edited, a)
		if !res.Matched || res.Method != MethodExact {
			t.Fatalf("matched=%v method=%q reason=%q", res.Matched, res.Method, res.Reason)
		}
		assertSpan(t, res, edited, a.Quote)
		if res.Anchor.TextHash != TextHash(edited) {
			t.Fatalf("rewritten anchor carries the old version %q", res.Anchor.TextHash)
		}
		if !strings.HasSuffix(res.Anchor.Prefix, "The harbor at dusk is quiet. ") {
			t.Fatalf("prefix = %q, want the context from the edited text", res.Anchor.Prefix)
		}
		if !res.Changed {
			t.Fatal("the rewritten anchor should report a change")
		}
	})

	t.Run("occurrences do not overlap", func(t *testing.T) {
		text := "aaa"
		a := Anchor{Quote: "aa", TextHash: TextHash(text)}
		res := Resolve(text, a)
		if !res.Matched || res.Start != 0 || res.End != 2 {
			t.Fatalf("matched=%v start=%d end=%d, want [0,2)", res.Matched, res.Start, res.End)
		}
		// "aa" occurs once in "aaa" (not twice), so an ordinal of 1 is out of
		// range and there is no context to fall back on.
		out := Resolve(text, Anchor{Quote: "aa", Ordinal: 1, TextHash: TextHash(text)})
		if !out.Matched || out.Method != MethodExact {
			t.Fatalf("one non-overlapping occurrence should be an exact match, got matched=%v method=%q", out.Matched, out.Method)
		}
	})

	t.Run("ordinal out of range with no fitting context detaches", func(t *testing.T) {
		pA := "At dawn the keeper walks the pier and sees that the lamp is lit. He writes it down in the log."
		pB := "By noon the gulls sit on the railings and the lamp is lit. Nobody notices in the daylight."
		pC := "At night the boats come home past the breakwater and the lamp is lit. Every window glows."
		original := pA + "\n\n" + pB + "\n\n" + pC
		a := anchorAt(t, original, "the lamp is lit.", 2)
		// pC is gone; pB's context does not match pC's context.
		edited := pA + "\n\n" + pB
		res := Resolve(edited, a)
		if res.Matched {
			t.Fatalf("matched at [%d,%d) with a context that no longer exists", res.Start, res.End)
		}
		if res.Reason == "" {
			t.Fatal("detached without a reason")
		}
	})

	t.Run("a negative ordinal falls through to context", func(t *testing.T) {
		pA := "At dawn the keeper walks the pier and sees that the lamp is lit. He writes it down in the log."
		pB := "By noon the gulls sit on the railings and the lamp is lit. Nobody notices in the daylight."
		pC := "At night the boats come home past the breakwater and the lamp is lit. Every window glows."
		original := pA + "\n\n" + pB + "\n\n" + pC
		a := anchorAt(t, original, "the lamp is lit.", 2)
		a.Ordinal = -1
		res := Resolve(original, a)
		if !res.Matched || res.Method != MethodContext {
			t.Fatalf("matched=%v method=%q reason=%q, want a context match", res.Matched, res.Method, res.Reason)
		}
		assertSpan(t, res, original, a.Quote)
	})

	t.Run("an ambiguous quote with no usable ordinal detaches", func(t *testing.T) {
		original := dupText()
		a := anchorAt(t, original, "The lamp is lit.", 1)
		a.Ordinal = -1
		res := Resolve(original, a)
		if res.Matched {
			t.Fatalf("matched at [%d,%d) with an ordinal that names no occurrence", res.Start, res.End)
		}
		if res.Reason == "" {
			t.Fatal("detached without a reason")
		}
	})

	t.Run("language is carried through the rewrite", func(t *testing.T) {
		a := anchorAt(t, simple, "The lamp is lit.", 0)
		res := Resolve("New lead.\n\n"+simple, a)
		if res.Anchor.Lang != "en" {
			t.Fatalf("lang = %q, want en", res.Anchor.Lang)
		}
	})
}

func TestParse(t *testing.T) {
	t.Run("reads the anchor JSON", func(t *testing.T) {
		raw := `{"quote":"the lamp is lit","prefix":"the pier and ","suffix":" it was","ordinal":1,"text_hash":"abc","lang":"en"}`
		a, err := Parse([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		want := Anchor{Quote: "the lamp is lit", Prefix: "the pier and ", Suffix: " it was", Ordinal: 1, TextHash: "abc", Lang: "en"}
		if a != want {
			t.Fatalf("anchor = %+v, want %+v", a, want)
		}
	})

	t.Run("ignores the fields of an imported anchor", func(t *testing.T) {
		a, err := Parse([]byte(`{"source":"imported","index":3}`))
		if err != nil {
			t.Fatalf("an imported anchor should parse: %v", err)
		}
		if a.Quote != "" {
			t.Fatalf("quote = %q, want empty", a.Quote)
		}
	})

	t.Run("rejects JSON that is not an anchor", func(t *testing.T) {
		if _, err := Parse([]byte(`{"quote":`)); err == nil {
			t.Fatal("truncated JSON parsed")
		}
		if _, err := Parse([]byte(`{"quote":7}`)); err == nil {
			t.Fatal("a numeric quote parsed")
		}
	})

	t.Run("a parsed anchor round-trips through JSON", func(t *testing.T) {
		a := anchorAt(t, dupText(), "The lamp is lit.", 1)
		raw, err := json.Marshal(a)
		if err != nil {
			t.Fatal(err)
		}
		back, err := Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if back != a {
			t.Fatalf("round trip = %+v, want %+v", back, a)
		}
	})
}

func TestTextHash(t *testing.T) {
	if TextHash("the  lamp\nis lit") != TextHash("the lamp is lit") {
		t.Fatal("two spellings of the same normalised text hash differently")
	}
	if TextHash("the lamp is lit") == TextHash("the lamp is dark") {
		t.Fatal("different texts hash the same")
	}
	if len(TextHash("the lamp is lit")) != 64 {
		t.Fatalf("hash is %d chars, want 64 hex chars", len(TextHash("the lamp is lit")))
	}
}

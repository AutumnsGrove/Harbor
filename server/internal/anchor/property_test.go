package anchor

import (
	"fmt"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

// plans/08 test 3 — the properties a highlight's anchor must hold for any
// text: a quote copied out of the text resolves exactly; inserting text before
// it still resolves; deleting it detaches; and a duplicated paragraph is
// disambiguated by ordinal.
func TestPropertyAnchor(t *testing.T) {
	// A text of distinct words, so a run of them appears exactly once.
	wordsGen := rapid.Custom(func(t *rapid.T) []string {
		n := rapid.IntRange(8, 40).Draw(t, "n")
		words := make([]string, n)
		for i := range words {
			words[i] = fmt.Sprintf("w%d%s", i, rapid.StringMatching(`[a-z]{2,6}`).Draw(t, fmt.Sprintf("tail%d", i)))
		}
		return words
	})

	t.Run("a quote copied out of the text resolves exactly", func(t *testing.T) {
		rapid.Check(t, func(t *rapid.T) {
			words := wordsGen.Draw(t, "words")
			text := strings.Join(words, " ")
			start := rapid.IntRange(0, len(words)-1).Draw(t, "start")
			length := rapid.IntRange(1, min(3, len(words)-start)).Draw(t, "length")
			quote := strings.Join(words[start:start+length], " ")

			res := Resolve(text, anchorAt(t, text, quote, 0))
			if !res.Matched {
				t.Fatalf("quote %q detached: %s", quote, res.Reason)
			}
			if res.Method != MethodExact {
				t.Fatalf("unique quote resolved by %q, want exact", res.Method)
			}
			norm := []rune(Normalise(text))
			if got := string(norm[res.Start:res.End]); got != quote {
				t.Fatalf("span holds %q, want %q", got, quote)
			}
		})
	})

	t.Run("inserting text before the quote keeps it", func(t *testing.T) {
		rapid.Check(t, func(t *rapid.T) {
			words := wordsGen.Draw(t, "words")
			text := strings.Join(words, " ")
			middle := len(words) / 2
			quote := words[middle]
			a := anchorAt(t, text, quote, 0)

			lead := rapid.StringMatching(`[A-Z][a-z]{2,12}(\s[a-z]{2,9}){0,6}\.\s`).Draw(t, "lead")
			edited := lead + text
			res := Resolve(edited, a)
			if !res.Matched {
				t.Fatalf("quote %q detached after text was inserted above: %s", quote, res.Reason)
			}
			norm := []rune(Normalise(edited))
			if got := string(norm[res.Start:res.End]); got != quote {
				t.Fatalf("span holds %q, want %q", got, quote)
			}
			if res.Start <= 0 {
				t.Fatalf("the match did not move with the inserted text")
			}
			if res.Anchor.TextHash != TextHash(edited) {
				t.Fatalf("the anchor was not rewritten to the new version")
			}
		})
	})

	t.Run("deleting the quote detaches", func(t *testing.T) {
		rapid.Check(t, func(t *rapid.T) {
			words := wordsGen.Draw(t, "words")
			text := strings.Join(words, " ")
			middle := len(words) / 2
			quote := words[middle]
			a := anchorAt(t, text, quote, 0)

			kept := append(append([]string{}, words[:middle]...), words[middle+1:]...)
			edited := strings.Join(kept, " ")
			res := Resolve(edited, a)
			if res.Matched {
				t.Fatalf("deleted quote %q matched at [%d,%d)", quote, res.Start, res.End)
			}
			if res.Reason == "" {
				t.Fatal("detached without a reason")
			}
		})
	})

	t.Run("a duplicated paragraph is disambiguated by ordinal", func(t *testing.T) {
		rapid.Check(t, func(t *rapid.T) {
			tag := rapid.StringMatching(`[a-z]{4}`).Draw(t, "tag")
			// Long enough on both sides that the 40-rune context is identical
			// in both copies.
			lead := strings.Repeat("the keeper walks the long pier at dawn and ", 2)
			trail := strings.Repeat(" and nobody comes down to the water after midnight", 2)
			quote := "the " + tag + " lamp is lit"
			para := lead + quote + trail
			text := para + "\n\n" + para

			norm := []rune(Normalise(text))
			occ := occurrences(norm, []rune(quote))
			if len(occ) != 2 {
				t.Fatalf("fixture has %d occurrences of %q, want 2", len(occ), quote)
			}
			for ordinal, wantAt := range occ {
				a := anchorAt(t, text, quote, ordinal)
				res := Resolve(text, a)
				if !res.Matched {
					t.Fatalf("ordinal %d detached: %s", ordinal, res.Reason)
				}
				if res.Start != wantAt {
					t.Fatalf("ordinal %d resolved to rune %d, want %d", ordinal, res.Start, wantAt)
				}
			}
		})
	})
}

// plans/08 test 1's fixture rule — Normalise is the contract both the server
// and the browser implement, so it must be idempotent for arbitrary text and
// never leave a smart quote or a run of whitespace behind.
func TestPropertyNormalise(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		in := rapid.String().Draw(t, "in")
		once := Normalise(in)
		if twice := Normalise(once); twice != once {
			t.Fatalf("Normalise is not idempotent: %q -> %q -> %q", in, once, twice)
		}
		if strings.HasPrefix(once, " ") || strings.HasSuffix(once, " ") {
			t.Fatalf("Normalise left an edge space: %q", once)
		}
		if strings.Contains(once, "  ") {
			t.Fatalf("Normalise left a double space: %q", once)
		}
		for _, folded := range []string{"\u2018", "\u2019", "\u201c", "\u201d", "\u200b", "\ufeff", "\u00ad"} {
			if strings.Contains(once, folded) {
				t.Fatalf("Normalise left %q in %q", folded, once)
			}
		}
	})
}

// Package anchor keeps a highlight attached to the words it was made on.
//
// A reader highlight is anchored to the text, never to the page: the quote,
// forty characters either side of it, which occurrence of the quote it was, and
// the hash of the extraction it was made against (design.md §7, open-questions
// H2). No DOM path and no character offset is ever stored as the anchor — both
// drift silently when a page is re-extracted, and a highlight that lands on the
// wrong sentence is worse than one that says it could not be placed.
//
// Everything here works on one normalised plain text (see Normalise) that both
// the extraction and the browser selection are cut from. A highlight that can
// no longer be placed is Detached with a reason, never guessed.
package anchor

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Context is how many runes of the text either side of the quote are kept as
// the disambiguating context.
const Context = 40

// ErrEmptyQuote is what Build refuses: there is nothing to anchor to.
var ErrEmptyQuote = errors.New("anchor: empty quote")

// Anchor is what a reader highlight's anchor_json holds. The JSON field names
// are the contract in docs/plans/08-reader.md.
type Anchor struct {
	Quote    string `json:"quote"`
	Prefix   string `json:"prefix"`
	Suffix   string `json:"suffix"`
	Ordinal  int    `json:"ordinal"`
	TextHash string `json:"text_hash"`
	Lang     string `json:"lang,omitempty"`
}

// Normalise is the plain text a highlight is anchored in. It is applied to the
// extraction and to the browser's selection alike, so that the same sentence
// reads the same on both sides:
//
//   - Unicode NFC
//   - smart quotes and primes folded to ASCII ' and "
//   - zero-width characters (ZWSP, ZWNJ, ZWJ, word joiner, BOM) and soft
//     hyphens dropped
//   - every run of Unicode whitespace collapsed to one ASCII space, trimmed
//
// It is idempotent: Normalise(Normalise(s)) == Normalise(s).
func Normalise(s string) string {
	s = norm.NFC.String(s)
	var b strings.Builder
	b.Grow(len(s))
	pendingSpace := false
	wrote := false
	for _, r := range s {
		r = foldRune(r)
		if r == dropped {
			continue
		}
		if unicode.IsSpace(r) {
			pendingSpace = wrote
			continue
		}
		if pendingSpace {
			b.WriteByte(' ')
			pendingSpace = false
		}
		b.WriteRune(r)
		wrote = true
	}
	// NFC again, because dropping a zero-width character can leave a base rune
	// and a combining mark that the first pass could not compose ("e\u200b\u0301"
	// only becomes "é" once the ZWSP is gone). Without this the output is not
	// NFC and not idempotent, and a resolved anchor would not resolve again.
	return norm.NFC.String(b.String())
}

// dropped is what foldRune returns for a rune Normalise removes entirely
// (zero-width characters and the soft hyphen). It is not a rune text can hold,
// so a real NUL in the input is left alone.
const dropped = rune(-1)

// foldRune maps smart quotes and primes to their ASCII forms and marks
// zero-width characters and soft hyphens as dropped. Everything else comes
// back unchanged.
func foldRune(r rune) rune {
	switch r {
	case '\u2018', '\u2019', '\u201a', '\u201b', '\u2032', '\u2035':
		return '\''
	case '\u201c', '\u201d', '\u201e', '\u201f', '\u2033', '\u2036':
		return '"'
	case '\u200b', '\u200c', '\u200d', '\u2060', '\ufeff', '\u00ad':
		return dropped
	}
	return r
}

// normaliseContext is Normalise for the characters either side of a quote. It
// folds and collapses the same way, but keeps one leading or trailing space
// when there was one: "the pier and " only sits directly before a quote if the
// space before the quote is still there. Without that, a context would have to
// be compared trimmed, and a trimmed context fits the wrong rune boundary.
func normaliseContext(s string) string {
	core := Normalise(s)
	if core == "" {
		return ""
	}
	lead, trail := false, false
	runes := []rune(s)
	for _, r := range runes {
		if r = foldRune(r); r == dropped {
			continue
		}
		lead = unicode.IsSpace(r)
		break
	}
	for i := len(runes) - 1; i >= 0; i-- {
		r := foldRune(runes[i])
		if r == dropped {
			continue
		}
		trail = unicode.IsSpace(r)
		break
	}
	if lead {
		core = " " + core
	}
	if trail {
		core += " "
	}
	return core
}

// TextHash identifies the extraction version a highlight belongs to: the
// SHA-256 of the normalised text, hex. Two extractions with the same text are
// the same version, whatever else about the page changed.
func TextHash(text string) string {
	return hashNormalised(Normalise(text))
}

// Build makes the anchor for a selection. The client sends what it read from
// the page — quote, up to forty characters either side, and which occurrence of
// the quote it was — and Build normalises it and pins it to text's version.
//
// Build does not judge whether the quote is actually in the text. A selection
// whose quote is no longer there is still the owner's, so it is stored and
// marked detached by Resolve rather than refused here (plans/08 test 6).
func Build(text, quote, prefix, suffix string, ordinal int, lang string) (Anchor, error) {
	quote = Normalise(quote)
	if quote == "" {
		return Anchor{}, ErrEmptyQuote
	}
	if ordinal < 0 {
		ordinal = 0
	}
	prefix = normaliseContext(prefix)
	suffix = normaliseContext(suffix)
	return Anchor{
		Quote:    quote,
		Prefix:   tailRunes(prefix, Context),
		Suffix:   headRunes(suffix, Context),
		Ordinal:  ordinal,
		TextHash: TextHash(text),
		Lang:     strings.TrimSpace(lang),
	}, nil
}

// Parse reads a stored anchor_json. Unknown fields are ignored, because the
// column is shared with imported highlights, whose JSON is a different shape.
func Parse(raw []byte) (Anchor, error) {
	var a Anchor
	if err := json.Unmarshal(raw, &a); err != nil {
		return Anchor{}, fmt.Errorf("anchor: %w", err)
	}
	return a, nil
}

// Method is how Resolve placed a highlight.
type Method string

const (
	// MethodExact: the quote appears once in the text.
	MethodExact Method = "exact"
	// MethodContext: the quote repeats, and the prefix and suffix around it
	// picked out exactly one occurrence.
	MethodContext Method = "context"
	// MethodOrdinal: the quote repeats with identical context, and the stored
	// ordinal picked out one occurrence — and its position, which is a
	// separate thing from the occurrence count, is still where it was.
	MethodOrdinal Method = "ordinal"
)

// Result is what Resolve decided.
type Result struct {
	// Matched is false when the highlight is detached.
	Matched bool
	Method  Method
	// Start and End are rune offsets into Normalise(text): Start is the first
	// rune of the quote and End is one past its last. Zero when not Matched.
	Start int
	End   int
	// Anchor is the anchor to store. When Matched it is rewritten to this
	// text's context, occurrence index and version, so the next load does not
	// re-place the highlight. When detached it is the anchor as it came in.
	Anchor Anchor
	// Changed is true when Anchor differs from the anchor passed in.
	Changed bool
	// Reason is a one-line explanation, always set when Matched is false.
	Reason string
}

// Resolve places a highlight in text.
//
// The order (docs/plans/08-reader.md, open-questions H2):
//
//  1. The quote appears once -> accept. An exact, unique match is the whole
//     point of anchoring to a quote.
//  2. The quote appears more than once and the stored ordinal still points at
//     an occurrence -> accept it, but only if the stored prefix and suffix
//     still fit there. An ordinal on its own is not trusted: deleting a
//     paragraph above shifts every later ordinal by one, and accepting it
//     there would quietly move the highlight to the wrong sentence. When the
//     context has changed at that occurrence the highlight is detached, even
//     if some other occurrence happens to fit the old context — that would be
//     guessing.
//  3. The quote appears more than once and the ordinal is out of range (the
//     text has fewer occurrences than it did) -> accept the one occurrence the
//     prefix and suffix fit, if exactly one fits, and rewrite the anchor.
//  4. Otherwise -> detached, with a reason.
//
// Occurrences are counted left to right and do not overlap: "aa" appears once
// in "aaa", not twice. The client counts them the same way.
func Resolve(text string, a Anchor) Result {
	normText := []rune(Normalise(text))
	quote := []rune(Normalise(a.Quote))
	prefix := normaliseContext(a.Prefix)
	suffix := normaliseContext(a.Suffix)
	version := hashNormalised(string(normText))

	detach := func(reason string) Result {
		return Result{Anchor: a, Reason: reason}
	}
	if len(quote) == 0 {
		return detach("the highlight has no quote")
	}

	occ := occurrences(normText, quote)
	if len(occ) == 0 {
		return detach("the original text is gone")
	}
	if len(occ) == 1 {
		return accept(normText, quote, occ, 0, MethodExact, version, a)
	}

	if a.Ordinal >= 0 && a.Ordinal < len(occ) {
		at := occ[a.Ordinal]
		if contextFits(normText, at, quote, prefix, suffix) {
			return accept(normText, quote, occ, a.Ordinal, MethodOrdinal, version, a)
		}
		return detach(fmt.Sprintf("the quote now appears %d times and the text around it has changed", len(occ)))
	}

	fitCount := 0
	fitIdx := -1
	for i, at := range occ {
		if contextFits(normText, at, quote, prefix, suffix) {
			fitCount++
			fitIdx = i
		}
	}
	if fitCount == 1 {
		return accept(normText, quote, occ, fitIdx, MethodContext, version, a)
	}
	return detach(fmt.Sprintf("the quote now appears %d times and its place among them is no longer clear", len(occ)))
}

// occurrences finds the non-overlapping occurrences of quote in text, in rune
// offsets, left to right.
func occurrences(text, quote []rune) []int {
	var at []int
	n := len(quote)
	for i := 0; i+n <= len(text); {
		if matchAt(text, quote, i) {
			at = append(at, i)
			i += n
			continue
		}
		i++
	}
	return at
}

func matchAt(text, quote []rune, i int) bool {
	for j, r := range quote {
		if text[i+j] != r {
			return false
		}
	}
	return true
}

// contextFits reports whether the stored prefix and suffix sit immediately
// either side of the occurrence at `at`. An empty prefix or suffix is "no
// constraint": the quote was at the very start or end of the text.
func contextFits(text []rune, at int, quote []rune, prefix, suffix string) bool {
	p := []rune(prefix)
	if len(p) > 0 {
		if at < len(p) || !equalRunes(text[at-len(p):at], p) {
			return false
		}
	}
	s := []rune(suffix)
	if len(s) > 0 {
		from := at + len(quote)
		if from+len(s) > len(text) || !equalRunes(text[from:from+len(s)], s) {
			return false
		}
	}
	return true
}

func equalRunes(a, b []rune) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// accept builds the matched result for occurrence idx, rewriting the anchor to
// this text's context and version.
func accept(text, quote []rune, occ []int, idx int, method Method, version string, in Anchor) Result {
	if idx < 0 || idx >= len(occ) {
		// Not reachable from Resolve; a guard so a future caller cannot panic.
		return Result{Anchor: in, Reason: "the original text is gone"}
	}
	at := occ[idx]
	end := at + len(quote)
	prefix := text[:at]
	if len(prefix) > Context {
		prefix = prefix[len(prefix)-Context:]
	}
	suffix := text[end:]
	if len(suffix) > Context {
		suffix = suffix[:Context]
	}
	out := Anchor{
		Quote:    string(quote),
		Prefix:   string(prefix),
		Suffix:   string(suffix),
		Ordinal:  idx,
		TextHash: version,
		Lang:     in.Lang,
	}
	return Result{
		Matched: true,
		Method:  method,
		Start:   at,
		End:     end,
		Anchor:  out,
		Changed: out != in,
	}
}

func hashNormalised(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func tailRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[len(r)-n:])
}

func headRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

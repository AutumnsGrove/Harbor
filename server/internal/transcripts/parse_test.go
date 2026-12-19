package transcripts

import (
	"os"
	"strings"
	"testing"
	"time"
)

// plans/07 test 2: VTT with cue ids and styling, SRT with CRLF, and json3 with
// events and segs all become the same cue list; plain text gets paragraph
// breaks at ~30 s gaps and no duplicated rolling captions.
func TestParseTracksToCues(t *testing.T) {
	vtt := "WEBVTT\n\nSTYLE\n::cue { color: white }\n\ncue-1\n00:00:01.000 --> 00:00:04.500 align:start\nHello there,\n\ncue-2\n00:00:05.000 --> 00:00:09.000\n<v Speaker>general Kenobi</v> &amp; friends\n"
	cues, err := ParseVTT([]byte(vtt))
	if err != nil {
		t.Fatalf("ParseVTT: %v", err)
	}
	if len(cues) != 2 {
		t.Fatalf("cues = %d, want 2: %+v", len(cues), cues)
	}
	if cues[0].Start != time.Second || cues[0].End != 4500*time.Millisecond {
		t.Errorf("cue 0 timing = %v-%v", cues[0].Start, cues[0].End)
	}
	if got := Plain(cues); got != "Hello there, general Kenobi & friends" {
		t.Errorf("Plain(VTT) = %q, want tags stripped and entities decoded", got)
	}

	srt := "1\r\n00:00:01,000 --> 00:00:03,000\r\nFirst line\r\nsecond line\r\n\r\n2\r\n00:01:00,250 --> 00:01:02,000\r\nLater\r\n"
	cues, err = ParseSRT([]byte(srt))
	if err != nil {
		t.Fatalf("ParseSRT: %v", err)
	}
	if len(cues) != 2 || cues[0].Text != "First line second line" || cues[1].Start != time.Minute+250*time.Millisecond {
		t.Errorf("SRT cues = %+v", cues)
	}
	if got := Plain(cues); got != "First line second line\n\nLater" {
		t.Errorf("Plain(SRT) = %q, want a paragraph break at the minute gap", got)
	}

	json3 := `{"events":[{"tStartMs":0,"dDurationMs":1000,"segs":[{"utf8":"Hello there,"}]},{"tStartMs":2000,"dDurationMs":1000,"segs":[{"utf8":"general"},{"utf8":" Kenobi"}]},{"tStartMs":3000}]}`
	cues, err = ParseJSON3([]byte(json3))
	if err != nil {
		t.Fatalf("ParseJSON3: %v", err)
	}
	if len(cues) != 2 {
		t.Errorf("json3 cues = %d, want 2 (the segment-less event is not a cue): %+v", len(cues), cues)
	}
	if cues[1].Text != "general Kenobi" {
		t.Errorf("json3 cue text = %q", cues[1].Text)
	}
}

// A fixture-shaped auto-caption payload repeats its rolling line in every cue;
// the plain text must not say it twice, and text more than ~30 s apart is a new
// paragraph.
func TestPlainDedupesRollingCaptionsAndBreaksParagraphs(t *testing.T) {
	cues := []Cue{
		{Start: 0, Text: "so the first thing"},
		{Start: time.Second, Text: "so the first thing\nwe did"},
		{Start: 2 * time.Second, Text: "we did\nwas build a thing"},
		{Start: 3 * time.Second, Text: "was build a thing"},
		{Start: 40 * time.Second, Text: "and then a new paragraph starts"},
	}
	got := PlainAuto(cues)
	want := "so the first thing we did was build a thing\n\nand then a new paragraph starts"
	if got != want {
		t.Errorf("Plain = %q, want %q", got, want)
	}
}

// A repeated short caption after a pause is a real repeated line, not a
// rolling duplicate: the gap starts a paragraph and forgets the last line.
func TestPlainResetsTheRollingLineAtAParagraph(t *testing.T) {
	for name, plain := range map[string]func([]Cue) string{"Plain": Plain, "PlainAuto": PlainAuto} {
		got := plain([]Cue{
			{Start: 0, End: time.Second, Text: "Hello"},
			{Start: 40 * time.Second, End: 41 * time.Second, Text: "Hello"},
		})
		if got != "Hello\n\nHello" {
			t.Errorf("%s = %q, want Hello\\n\\nHello", name, got)
		}
	}
}

// The committed fixtures are the parser's real shapes, not only fuzz seeds:
// the rolling auto-caption fixture must come out without duplicates and with
// the pause as a paragraph break.
func TestPlainOnTheFixtureFiles(t *testing.T) {
	cases := []struct {
		file  string
		parse func([]byte) ([]Cue, error)
		auto  bool
		want  string
	}{
		{
			file:  "testdata/auto-rolling.json3",
			parse: ParseJSON3,
			auto:  true,
			want:  "the first thing we did was build a parser and then a store\n\na long pause later, a new paragraph",
		},
		{
			file:  "testdata/manual-en.json3",
			parse: ParseJSON3,
			want:  "[Music] Back in 1999 or 2000 I had this web design company called 37signals",
		},
		{
			file:  "testdata/manual-en.vtt",
			parse: ParseVTT,
			want:  "Hello there, general Kenobi & friends",
		},
		{
			file:  "testdata/manual-en.srt",
			parse: ParseSRT,
			want:  "Hello there, general Kenobi & friends",
		},
	}
	for _, tc := range cases {
		t.Run(tc.file, func(t *testing.T) {
			data, err := os.ReadFile(tc.file)
			if err != nil {
				t.Fatal(err)
			}
			cues, err := tc.parse(data)
			if err != nil {
				t.Fatalf("parse: %v", err)
			}
			plain := Plain
			if tc.auto {
				plain = PlainAuto
			}
			if got := plain(cues); got != tc.want {
				t.Errorf("Plain = %q, want %q", got, tc.want)
			}
		})
	}
}

// A repeated phrase across cue boundaries is real speech on a manual track:
// only automatic captions re-display a rolling window.
func TestPlainKeepsRepeatedWordsOnManualTracks(t *testing.T) {
	cues := []Cue{
		{Start: 0, End: time.Second, Text: "I went to the park"},
		{Start: time.Second, End: 2 * time.Second, Text: "the park was closed"},
	}
	if got, want := Plain(cues), "I went to the park the park was closed"; got != want {
		t.Errorf("Plain (manual) = %q, want %q", got, want)
	}
	if got, want := PlainAuto(cues), "I went to the park was closed"; got != want {
		t.Errorf("PlainAuto = %q, want %q", got, want)
	}
}

// The rolling overlap has to stay linear: with O(words^2) it took seconds on
// a few hundred KB of repeated tokens, and the payload cap allows 4 MB.
func TestPlainHandlesAdversarialOverlapLinearly(t *testing.T) {
	second := strings.Repeat("a ", 60000) + strings.Repeat("b ", 30000)
	first := strings.Repeat("a ", 90000)
	cues := []Cue{
		{Start: 0, End: time.Second, Text: first},
		{Start: time.Second, End: 2 * time.Second, Text: second},
	}
	started := time.Now()
	got := PlainAuto(cues)
	if elapsed := time.Since(started); elapsed > 5*time.Second {
		t.Fatalf("PlainAuto took %v on a ~1.2 MB adversarial pair; want linear", elapsed)
	}
	if !strings.Contains(got, "a a a") || !strings.HasSuffix(strings.TrimSpace(got), "b") {
		t.Errorf("PlainAuto lost text: %q", got[:min(40, len(got))])
	}
}

// TimedPlain prefixes each paragraph with its first cue's start time; the words
// and rolling dedupe are the same as Plain.
func TestTimedPlainStampsEachParagraph(t *testing.T) {
	cues := []Cue{
		{Start: 0, End: 2 * time.Second, Text: "first words"},
		{Start: 2 * time.Second, End: 3 * time.Second, Text: "more of it"},
		{Start: 75 * time.Second, End: 76 * time.Second, Text: "after the pause"},
		{Start: 3*time.Hour + 4*time.Minute + 5*time.Second, End: 3*time.Hour + 4*time.Minute + 6*time.Second, Text: "much later"},
	}
	got := TimedPlain(cues)
	want := "[0:00] first words more of it\n\n[1:15] after the pause\n\n[3:04:05] much later"
	if got != want {
		t.Errorf("TimedPlain = %q, want %q", got, want)
	}
}

func TestPlainSkipsEmptyAndNormalisesSpacing(t *testing.T) {
	got := Plain([]Cue{{Start: 0, Text: "  hello   <b>world</b>  "}, {Start: time.Second, Text: "   "}, {Start: 2 * time.Second, Text: "&amp; goodbye"}})
	if got != "hello world & goodbye" {
		t.Errorf("Plain = %q", got)
	}
	if !strings.HasPrefix(got, "hello") {
		t.Fatal("unreachable")
	}
}

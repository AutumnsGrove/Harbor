package transcripts

import (
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ytDlpInfo is the subset of `yt-dlp -j` this package reads: the two caption
// maps. Subtitles are the manual tracks; automatic_captions is YouTube's own
// ASR output plus every auto-translated language — never all of them, only the
// one pickTrack chooses.
type ytDlpInfo struct {
	Title string `json:"title"`
	// Pointers so absent keys (a throttled player answer silently omits the
	// maps — design §6) are distinguishable from explicit empty maps, which
	// really do mean "no caption tracks".
	Subtitles         *map[string][]subFormat `json:"subtitles"`
	AutomaticCaptions *map[string][]subFormat `json:"automatic_captions"`
}

// tracks reports the two caption maps and whether the answer carried them at
// all. A payload with neither key was not a real player answer.
func (i ytDlpInfo) tracks() (subtitles, auto map[string][]subFormat, present bool) {
	if i.Subtitles == nil && i.AutomaticCaptions == nil {
		return nil, nil, false
	}
	if i.Subtitles != nil {
		subtitles = *i.Subtitles
	}
	if i.AutomaticCaptions != nil {
		auto = *i.AutomaticCaptions
	}
	return subtitles, auto, true
}

type subFormat struct {
	Ext string `json:"ext"`
}

// pickTrack chooses the one caption track to fetch, in one order: for each
// preferred language a manual track, then for each an auto-generated one, then
// any manual track, then any auto track. A regional key (en-US) counts for its
// base preference (en). The fallback order over the maps is sorted so the
// choice does not depend on Go's map iteration.
func pickTrack(subtitles, automatic map[string][]subFormat, langs []string) (lang string, auto bool, ok bool) {
	for _, pref := range langs {
		if key := matchLang(subtitles, pref); key != "" {
			return key, false, true
		}
	}
	for _, pref := range langs {
		if key := matchLang(automatic, pref); key != "" {
			return key, true, true
		}
	}
	if key := firstSorted(subtitles); key != "" {
		return key, false, true
	}
	if key := firstSorted(automatic); key != "" {
		return key, true, true
	}
	return "", false, false
}

func matchLang(tracks map[string][]subFormat, pref string) string {
	pref = strings.ToLower(strings.TrimSpace(pref))
	if pref == "" || len(tracks) == 0 {
		return ""
	}
	keys := make([]string, 0, len(tracks))
	for key := range tracks {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if strings.ToLower(key) == pref {
			return key
		}
	}
	for _, key := range keys {
		if strings.HasPrefix(strings.ToLower(key), pref+"-") {
			return key
		}
	}
	return ""
}

func firstSorted(tracks map[string][]subFormat) string {
	if len(tracks) == 0 {
		return ""
	}
	keys := make([]string, 0, len(tracks))
	for key := range tracks {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys[0]
}

// Cue is one timed caption line or block, before paragraphing.
type Cue struct {
	Start time.Duration
	End   time.Duration
	Text  string
}

// ParagraphGap is how far apart captions can be before the plain text starts a
// new paragraph: a real pause, not the space between two cues of one sentence.
const ParagraphGap = 30 * time.Second

// Plain joins captions into plain text: HTML entities decoded and tags
// stripped, adjacent repeated cue lines removed, one line per paragraph with
// the rest joined by spaces. A gap of ParagraphGap starts a new paragraph and
// forgets the previous line, so a short cue like "[Music]" repeated after a
// pause still shows.
//
// Plain is for manual caption tracks: a phrase repeated across a cue boundary
// ("the park" / "the park was closed") is real speech and is kept. Auto is for
// YouTube's automatic captions, where each cue re-displays the rolling window
// of the previous cue; it strips that overlap (see rollingOverlap).
func Plain(cues []Cue) string { return plain(cues, false, false) }

// PlainAuto is Plain for automatic captions: the rolling overlap of each cue
// with the previous line is stripped so the text is not repeated.
func PlainAuto(cues []Cue) string { return plain(cues, true, false) }

// TimedPlain is Plain with each paragraph prefixed by the time its first cue
// started, `[m:ss] ` (or `[h:mm:ss] `). The item page turns those markers into
// links into the video; the words are unchanged, so FTS and the embedding read
// the same text.
func TimedPlain(cues []Cue) string { return plain(cues, false, true) }

// TimedPlainAuto is PlainAuto with the same paragraph timestamps.
func TimedPlainAuto(cues []Cue) string { return plain(cues, true, true) }

func plain(cues []Cue, auto, timed bool) string {
	var paras []string
	var current []string
	var prevEnd time.Duration
	havePrev := false
	var last []string // words of the previous line, for rolling-caption dedupe
	var paraStart time.Duration
	open := false // whether the current paragraph has any words yet

	flush := func() {
		if len(current) > 0 {
			para := strings.Join(current, " ")
			if timed {
				para = "[" + cueStamp(paraStart) + "] " + para
			}
			paras = append(paras, para)
			current = nil
		}
		last = nil
		open = false
	}
	for _, cue := range cues {
		end := cue.End
		if end < cue.Start {
			end = cue.Start
		}
		if havePrev && cue.Start-prevEnd >= ParagraphGap {
			flush()
		}
		prevEnd = end
		havePrev = true

		for _, raw := range strings.Split(cue.Text, "\n") {
			line := collapseSpace(cleanText(raw))
			if line == "" {
				continue
			}
			words := strings.Fields(line)
			if equalWords(last, words) {
				continue
			}
			if auto {
				if overlap := rollingOverlap(last, words); overlap > 0 {
					words = words[overlap:]
					line = strings.Join(words, " ")
				}
			}
			if line == "" {
				last = strings.Fields(collapseSpace(cleanText(raw)))
				continue
			}
			if !open {
				paraStart = cue.Start
				open = true
			}
			current = append(current, line)
			last = strings.Fields(collapseSpace(cleanText(raw)))
		}
	}
	flush()
	return strings.Join(paras, "\n\n")
}

// rollingOverlap is how many leading words of line repeat the tail of prev:
// the whole of prev when the previous line is repeated in full (the common
// two-line rolling window), or a suffix of at least two words that is at
// least half the shorter line. Linear in the two lines: a KMP prefix table
// over line + sentinel + prev gives every border, and only candidates that
// meet the rule are returned.
func rollingOverlap(prev, line []string) int {
	if len(prev) == 0 || len(line) == 0 {
		return 0
	}
	shorter := len(prev)
	if len(line) < shorter {
		shorter = len(line)
	}
	// Map words to small ints once so the prefix table compares integers and
	// the sentinel cannot alias a real word.
	ids := make(map[string]int, len(line)+len(prev))
	seq := make([]int, 0, len(line)+1+len(prev))
	for _, w := range line {
		id, ok := ids[w]
		if !ok {
			id = len(ids)
			ids[w] = id
		}
		seq = append(seq, id)
	}
	const sentinel = -1
	seq = append(seq, sentinel)
	for _, w := range prev {
		id, ok := ids[w]
		if !ok {
			id = len(ids)
			ids[w] = id
		}
		seq = append(seq, id)
	}

	pi := make([]int, len(seq))
	for i := 1; i < len(seq); i++ {
		j := pi[i-1]
		for j > 0 && seq[i] != seq[j] {
			j = pi[j-1]
		}
		if seq[i] == seq[j] {
			j++
		}
		pi[i] = j
	}
	for k := pi[len(seq)-1]; k > 0; k = pi[k-1] {
		if k > len(prev) || k > len(line) {
			continue
		}
		if k == len(prev) {
			return k
		}
		if k >= 2 && k*2 >= shorter {
			return k
		}
	}
	return 0
}

func equalWords(a, b []string) bool {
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

// cueStamp formats a cue time for a paragraph marker: m:ss, or h:mm:ss past an
// hour.
func cueStamp(d time.Duration) string {
	total := int64(d / time.Second)
	if total < 0 {
		total = 0
	}
	h := total / 3600
	m := (total % 3600) / 60
	sec := total % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, sec)
	}
	return fmt.Sprintf("%d:%02d", m, sec)
}

var tagRE = regexp.MustCompile(`<[^>]*>`)

func cleanText(s string) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	s = tagRE.ReplaceAllString(s, "")
	return html.UnescapeString(s)
}

func collapseSpace(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// ParseJSON3 reads YouTube's timedtext json3 document. Events with no segs are
// cue points, not text; events' segs join into one cue.
func ParseJSON3(data []byte) ([]Cue, error) {
	var doc struct {
		Events []struct {
			TStartMs int64 `json:"tStartMs"`
			Duration int64 `json:"dDurationMs"`
			Segs     []struct {
				UTF8 string `json:"utf8"`
			} `json:"segs"`
		} `json:"events"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("transcripts: caption payload: %w", err)
	}
	cues := make([]Cue, 0, len(doc.Events))
	for _, ev := range doc.Events {
		if len(ev.Segs) == 0 {
			continue
		}
		var b strings.Builder
		for _, seg := range ev.Segs {
			b.WriteString(seg.UTF8)
		}
		text := collapseSpace(cleanText(b.String()))
		if text == "" {
			continue
		}
		cues = append(cues, Cue{
			Start: time.Duration(ev.TStartMs) * time.Millisecond,
			End:   time.Duration(ev.TStartMs+ev.Duration) * time.Millisecond,
			Text:  text,
		})
	}
	return cues, nil
}

var cueTimeRE = regexp.MustCompile(`(?m)^\s*((?:\d{1,3}:)?\d{1,2}:\d{2}[.,]\d{1,3})\s*-->\s*((?:\d{1,3}:)?\d{1,2}:\d{2}[.,]\d{1,3})`)

// ParseVTT reads a WebVTT caption file: cue ids, STYLE/REGION/NOTE blocks and
// cue settings are skipped; inline tags are stripped by Plain.
func ParseVTT(data []byte) ([]Cue, error) {
	return parseTimedText(strings.ReplaceAll(string(data), "\r\n", "\n"))
}

// ParseSRT reads a SubRip caption file, including the comma milliseconds and
// CRLF line endings.
func ParseSRT(data []byte) ([]Cue, error) {
	return parseTimedText(strings.ReplaceAll(string(data), "\r\n", "\n"))
}

// parseTimedText handles the shared block shape of VTT and SRT: blocks
// separated by blank lines, a timing line, then the cue's text lines.
func parseTimedText(text string) ([]Cue, error) {
	text = strings.TrimPrefix(text, "\ufeff")
	blocks := splitBlocks(text)
	cues := make([]Cue, 0, len(blocks))
	for _, block := range blocks {
		lines := strings.Split(block, "\n")
		timingAt := -1
		var start, end time.Duration
		for i, line := range lines {
			m := cueTimeRE.FindStringSubmatch(line)
			if m == nil {
				continue
			}
			timingAt = i
			var err error
			start, err = parseCueTime(m[1])
			if err != nil {
				return nil, err
			}
			end, err = parseCueTime(m[2])
			if err != nil {
				return nil, err
			}
			break
		}
		if timingAt < 0 {
			continue // header, STYLE, REGION, NOTE or stray block
		}
		var body []string
		for _, line := range lines[timingAt+1:] {
			if t := strings.TrimSpace(line); t != "" {
				body = append(body, t)
			}
		}
		if len(body) == 0 {
			continue
		}
		cues = append(cues, Cue{Start: start, End: end, Text: strings.Join(body, " ")})
	}
	return cues, nil
}

func splitBlocks(text string) []string {
	var blocks []string
	var cur []string
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) == "" {
			if len(cur) > 0 {
				blocks = append(blocks, strings.Join(cur, "\n"))
				cur = nil
			}
			continue
		}
		cur = append(cur, line)
	}
	if len(cur) > 0 {
		blocks = append(blocks, strings.Join(cur, "\n"))
	}
	return blocks
}

// parseCueTime reads [HH:]MM:SS[.,]mmm — the comma is SRT's separator.
func parseCueTime(raw string) (time.Duration, error) {
	s := strings.ReplaceAll(strings.TrimSpace(raw), ",", ".")
	parts := strings.Split(s, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, fmt.Errorf("transcripts: bad cue time %q", raw)
	}
	var secs float64
	if len(parts) == 3 {
		h, err := strconv.Atoi(parts[0])
		if err != nil {
			return 0, fmt.Errorf("transcripts: bad cue time %q", raw)
		}
		m, err := strconv.Atoi(parts[1])
		if err != nil {
			return 0, fmt.Errorf("transcripts: bad cue time %q", raw)
		}
		f, err := strconv.ParseFloat(parts[2], 64)
		if err != nil {
			return 0, fmt.Errorf("transcripts: bad cue time %q", raw)
		}
		secs = float64(h*3600+m*60) + f
	} else {
		m, err := strconv.Atoi(parts[0])
		if err != nil {
			return 0, fmt.Errorf("transcripts: bad cue time %q", raw)
		}
		f, err := strconv.ParseFloat(parts[1], 64)
		if err != nil {
			return 0, fmt.Errorf("transcripts: bad cue time %q", raw)
		}
		secs = float64(m*60) + f
	}
	return time.Duration(secs * float64(time.Second)), nil
}

// firstSubtitleFile finds the one .json3 file yt-dlp wrote in its temp dir.
func firstSubtitleFile(dir string) (string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".json3") {
			return filepath.Join(dir, entry.Name()), nil
		}
	}
	return "", errors.New("no subtitle file")
}

func fileSize(path string) (int64, error) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, err
	}
	return info.Size(), nil
}

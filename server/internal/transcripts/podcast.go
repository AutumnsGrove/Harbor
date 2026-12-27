package transcripts

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// Published podcast transcripts (phase 7, plans/07): the episode page links an
// RSS feed, the feed item for the episode carries a Podcasting 2.0
// <podcast:transcript> URL, and that URL is the transcript. Nothing is
// downloaded but the page, the feed and the transcript — no audio, ever.

// FetchPodcast looks for a published transcript of a podcast episode. Every
// outcome is a Result like FetchYouTube: ok with text, unavailable when the
// page has no feed link, the feed has no matching item or none of that item's
// transcripts could be used, error for a network failure, too_large for a
// payload past the cap.
func (f *Fetcher) FetchPodcast(ctx context.Context, pageURL string) Result {
	if f.cfg.Get == nil {
		return Result{State: Unavailable, Reason: "no HTTP fetcher is configured for podcast transcripts"}
	}
	page, _, err := f.getPodcast(ctx, pageURL)
	if err != nil {
		return fetchFailure("fetching the episode page", err)
	}
	if len(page) > MaxPayloadBytes {
		return Result{State: TooLarge, Reason: fmt.Sprintf("the episode page is %d bytes, cap %d", len(page), MaxPayloadBytes)}
	}
	feedURL := feedLink(string(page), pageURL)
	if feedURL == "" {
		return Result{State: Unavailable, Reason: "the page links no podcast feed"}
	}
	feed, _, err := f.getPodcast(ctx, feedURL)
	if err != nil {
		return fetchFailure("fetching the podcast feed", err)
	}
	if len(feed) > MaxPayloadBytes {
		return Result{State: TooLarge, Reason: fmt.Sprintf("the podcast feed is %d bytes, cap %d", len(feed), MaxPayloadBytes)}
	}
	candidates := transcriptLinks(string(feed), pageURL)
	if len(candidates) == 0 {
		return Result{State: Unavailable, Reason: "the feed publishes no transcript for this episode"}
	}

	// Podcasting 2.0 items commonly list several transcripts (a JSON one beside
	// a VTT, say): try each in feed order until one yields text.
	sawError, sawTooLarge := false, false
	reason := "the published transcript was empty"
	for _, candidate := range candidates {
		body, contentType, err := f.getPodcast(ctx, candidate.url)
		if err != nil {
			if errors.Is(err, ErrTooLarge) {
				sawTooLarge = true
				reason = "a published transcript is over the payload cap"
			} else {
				sawError = true
				reason = "fetching the published transcript: " + err.Error()
			}
			continue
		}
		if len(body) > MaxPayloadBytes {
			sawTooLarge = true
			reason = fmt.Sprintf("the transcript payload is %d bytes, cap %d", len(body), MaxPayloadBytes)
			continue
		}
		text, ok := parsePublishedTranscript(body, candidate.typ+" "+contentType+" "+candidate.url)
		if !ok || text == "" {
			reason = "the published transcript could not be read"
			continue
		}
		if runes := []rune(text); len(runes) > MaxChars {
			text = string(runes[:MaxChars])
		}
		return Result{State: OK, Text: text}
	}
	switch {
	case sawError:
		return Result{State: Error, Reason: reason}
	case sawTooLarge:
		return Result{State: TooLarge, Reason: reason}
	default:
		return Result{State: Unavailable, Reason: reason}
	}
}

// getPodcast fetches one podcast URL through Config.Get with a per-host
// minimum gap. The episode page, its feed and the transcript often share a
// host, and a publisher must not get back-to-back requests. Requests to the
// same host serialise and wait MinGap after the previous one finished; other
// hosts do not wait on each other.
func (f *Fetcher) getPodcast(ctx context.Context, rawURL string) ([]byte, string, error) {
	if f.cfg.Get == nil {
		return nil, "", errors.New("no HTTP fetcher is configured for podcast transcripts")
	}
	host := ""
	if u, err := url.Parse(rawURL); err == nil {
		host = strings.ToLower(u.Host)
	}
	if host == "" {
		return f.cfg.Get(ctx, rawURL)
	}

	f.pacerMu.Lock()
	p := f.pacers[host]
	if p == nil {
		p = &hostPacer{turn: make(chan struct{}, 1)}
		f.pacers[host] = p
	}
	f.pacerMu.Unlock()

	select {
	case p.turn <- struct{}{}:
	case <-ctx.Done():
		return nil, "", ctx.Err()
	}
	defer func() { <-p.turn }()

	p.mu.Lock()
	last := p.last
	p.mu.Unlock()
	if !last.IsZero() {
		if wait := f.cfg.MinGap - f.cfg.now().Sub(last); wait > 0 {
			if err := f.cfg.sleep(ctx, wait); err != nil {
				return nil, "", err
			}
		}
	}
	body, contentType, err := f.cfg.Get(ctx, rawURL)
	p.mu.Lock()
	p.last = f.cfg.now()
	p.mu.Unlock()
	return body, contentType, err
}

// fetchFailure maps a Config.Get error to the outcome: over the cap is
// too_large (reused for 30 days), anything else is a retryable error.
func fetchFailure(step string, err error) Result {
	if errors.Is(err, ErrTooLarge) {
		return Result{State: TooLarge, Reason: step + ": payload over the cap"}
	}
	return Result{State: Error, Reason: step + ": " + err.Error()}
}

// parsePublishedTranscript reads one published transcript: VTT, SRT, json3 (if
// the JSON really is typed caption events) or plain text. Anything else, or a
// document that does not parse, reports false so the next candidate is tried.
func parsePublishedTranscript(body []byte, kind string) (string, bool) {
	kind = strings.ToLower(kind)
	switch {
	case strings.Contains(kind, "vtt"):
		cues, err := ParseVTT(body)
		if err != nil || len(cues) == 0 {
			return "", false
		}
		return TimedPlain(cues), true
	case strings.Contains(kind, "srt"), strings.Contains(kind, "subrip"):
		cues, err := ParseSRT(body)
		if err != nil || len(cues) == 0 {
			return "", false
		}
		return TimedPlain(cues), true
	case strings.Contains(kind, "json"):
		// Podcasting 2.0's application/json transcript is a different schema
		// from caption events; only json3-shaped documents parse here.
		cues, err := ParseJSON3(body)
		if err != nil || len(cues) == 0 {
			return "", false
		}
		return TimedPlain(cues), true
	case strings.Contains(kind, "text/plain"), strings.HasSuffix(strings.TrimSpace(kind), ".txt"):
		return strings.TrimSpace(string(body)), true
	default:
		return "", false
	}
}

var (
	linkTagRE      = regexp.MustCompile(`(?is)<link\b[^>]*>`)
	rssItemRE      = regexp.MustCompile(`(?is)<item\b[^>]*>(.*?)</item>`)
	atomEntryRE    = regexp.MustCompile(`(?is)<entry\b[^>]*>(.*?)</entry>`)
	enclosureRE    = regexp.MustCompile(`(?is)<enclosure\b[^>]*>`)
	podcastTransRE = regexp.MustCompile(`(?is)<podcast:transcript\b[^>]*>`)
	itemLinkTextRE = regexp.MustCompile(`(?is)<link\b[^>]*>(.*?)</link>`)
	rssFeedTypes   = []string{"application/rss+xml", "application/atom+xml"}
)

// feedLink finds an alternate feed link in a page's <head>.
func feedLink(html, pageURL string) string {
	for _, tag := range linkTagRE.FindAllString(html, -1) {
		rel := strings.ToLower(attr(tag, "rel"))
		typ := strings.ToLower(attr(tag, "type"))
		if !strings.Contains(rel, "alternate") {
			continue
		}
		matches := false
		for _, want := range rssFeedTypes {
			if strings.Contains(typ, want) {
				matches = true
				break
			}
		}
		if !matches {
			continue
		}
		if href := attr(tag, "href"); href != "" {
			return absoluteURL(pageURL, href)
		}
	}
	return ""
}

// podcastTranscript is one <podcast:transcript> link in the feed item.
type podcastTranscript struct {
	url string
	typ string
}

// transcriptLinks finds the feed item for the episode and every
// <podcast:transcript url=... type=...> it carries, in feed order. An item can
// publish several (Podcasting 2.0 JSON beside a VTT), so all of them are
// candidates and a tag with no URL is skipped without hiding the next one.
func transcriptLinks(feed, pageURL string) []podcastTranscript {
	for _, m := range rssItemRE.FindAllStringSubmatch(feed, -1) {
		body := m[1]
		if !itemMatches(body, pageURL) {
			continue
		}
		if list := itemTranscripts(body, pageURL); len(list) > 0 {
			return list
		}
	}
	// Atom entries carry their link in an href attribute.
	for _, m := range atomEntryRE.FindAllStringSubmatch(feed, -1) {
		body := m[1]
		if !atomItemMatches(body, pageURL) {
			continue
		}
		if list := itemTranscripts(body, pageURL); len(list) > 0 {
			return list
		}
	}
	return nil
}

func itemTranscripts(item, pageURL string) []podcastTranscript {
	var out []podcastTranscript
	for _, tag := range podcastTransRE.FindAllString(item, -1) {
		url := attr(tag, "url")
		if url == "" {
			continue
		}
		out = append(out, podcastTranscript{url: absoluteURL(pageURL, url), typ: attr(tag, "type")})
	}
	return out
}

func itemMatches(item, pageURL string) bool {
	if enclosure := enclosureRE.FindString(item); enclosure != "" {
		if sameURL(attr(enclosure, "url"), pageURL) {
			return true
		}
	}
	if m := itemLinkTextRE.FindStringSubmatch(item); m != nil {
		if sameURL(stripTags(m[1]), pageURL) {
			return true
		}
	}
	return false
}

func atomItemMatches(entry, pageURL string) bool {
	for _, tag := range linkTagRE.FindAllString(entry, -1) {
		if sameURL(attr(tag, "href"), pageURL) {
			return true
		}
	}
	return false
}

func sameURL(a, b string) bool {
	na, nb := normaliseURL(a), normaliseURL(b)
	return na != "" && na == nb
}

func normaliseURL(raw string) string {
	s := strings.TrimSpace(stripTags(raw))
	s = strings.TrimRight(s, "/")
	s = strings.ToLower(s)
	return s
}

var tagStripper = regexp.MustCompile(`(?s)<[^>]*>`)

func stripTags(s string) string {
	return strings.TrimSpace(tagStripper.ReplaceAllString(s, ""))
}

// attr reads name="value", name='value' or name=value from an HTML/XML tag.
func attr(tag, name string) string {
	re := regexp.MustCompile(`(?is)\b` + regexp.QuoteMeta(name) + `\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
	m := re.FindStringSubmatch(tag)
	if m == nil {
		return ""
	}
	for _, g := range m[1:] {
		if g != "" {
			return strings.TrimSpace(unescapeAttr(g))
		}
	}
	return ""
}

func unescapeAttr(s string) string {
	r := strings.NewReplacer("&amp;", "&", "&lt;", "<", "&gt;", ">", "&quot;", `"`, "&#39;", "'")
	return r.Replace(s)
}

// absoluteURL resolves a possibly relative link against the page it came from.
func absoluteURL(base, ref string) string {
	ref = strings.TrimSpace(ref)
	if strings.HasPrefix(ref, "http://") || strings.HasPrefix(ref, "https://") {
		return ref
	}
	if ref == "" {
		return ""
	}
	i := strings.Index(base, "://")
	if i < 0 {
		return ref
	}
	scheme := base[:i]
	rest := base[i+3:]
	slash := strings.Index(rest, "/")
	host := rest
	if slash >= 0 {
		host = rest[:slash]
	}
	if strings.HasPrefix(ref, "//") {
		return scheme + ":" + ref
	}
	if strings.HasPrefix(ref, "/") {
		return scheme + "://" + host + ref
	}
	return scheme + "://" + host + "/" + ref
}

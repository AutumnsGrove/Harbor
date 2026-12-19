package transcripts

import (
	"context"
	"fmt"
	"regexp"
	"strings"
)

// Published podcast transcripts (phase 7, plans/07): the episode page links an
// RSS feed, the feed item for the episode carries a Podcasting 2.0
// <podcast:transcript> URL, and that URL is the transcript. Nothing is
// downloaded but the page, the feed and the transcript — no audio, ever.

// FetchPodcast looks for a published transcript of a podcast episode. Every
// outcome is a Result like FetchYouTube: ok with text, unavailable when the
// page has no feed link, the feed has no matching item or that item publishes
// no transcript, error for a network failure.
func (f *Fetcher) FetchPodcast(ctx context.Context, pageURL string) Result {
	if f.cfg.Get == nil {
		return Result{State: Unavailable, Reason: "no HTTP fetcher is configured for podcast transcripts"}
	}
	page, _, err := f.cfg.Get(ctx, pageURL)
	if err != nil {
		return Result{State: Error, Reason: "fetching the episode page: " + err.Error()}
	}
	if len(page) > MaxPayloadBytes {
		return Result{State: TooLarge, Reason: fmt.Sprintf("the episode page is %d bytes, cap %d", len(page), MaxPayloadBytes)}
	}
	feedURL := feedLink(string(page), pageURL)
	if feedURL == "" {
		return Result{State: Unavailable, Reason: "the page links no podcast feed"}
	}
	feed, _, err := f.cfg.Get(ctx, feedURL)
	if err != nil {
		return Result{State: Error, Reason: "fetching the podcast feed: " + err.Error()}
	}
	transcriptURL, transcriptType, ok := transcriptLink(string(feed), pageURL)
	if !ok {
		return Result{State: Unavailable, Reason: "the feed publishes no transcript for this episode"}
	}
	body, contentType, err := f.cfg.Get(ctx, transcriptURL)
	if err != nil {
		return Result{State: Error, Reason: "fetching the published transcript: " + err.Error()}
	}
	if len(body) > MaxPayloadBytes {
		return Result{State: TooLarge, Reason: fmt.Sprintf("the transcript payload is %d bytes, cap %d", len(body), MaxPayloadBytes)}
	}
	kind := strings.ToLower(transcriptType + " " + contentType + " " + transcriptURL)
	var text string
	switch {
	case strings.Contains(kind, "vtt"):
		cues, err := ParseVTT(body)
		if err != nil {
			return Result{State: Unavailable, Reason: "the published transcript could not be read: " + err.Error()}
		}
		text = TimedPlain(cues)
	case strings.Contains(kind, "srt") || strings.Contains(kind, "subrip"):
		cues, err := ParseSRT(body)
		if err != nil {
			return Result{State: Unavailable, Reason: "the published transcript could not be read: " + err.Error()}
		}
		text = TimedPlain(cues)
	case strings.Contains(kind, "json"):
		cues, err := ParseJSON3(body)
		if err != nil {
			return Result{State: Unavailable, Reason: "the published transcript could not be read: " + err.Error()}
		}
		text = TimedPlain(cues)
	default:
		text = strings.TrimSpace(string(body))
	}
	if text == "" {
		return Result{State: Unavailable, Reason: "the published transcript was empty"}
	}
	if runes := []rune(text); len(runes) > MaxChars {
		text = string(runes[:MaxChars])
	}
	return Result{State: OK, Text: text}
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

// transcriptLink finds the feed item for the episode and its
// <podcast:transcript url=... type=...>.
func transcriptLink(feed, pageURL string) (string, string, bool) {
	items := rssItemRE.FindAllStringSubmatch(feed, -1)
	for _, m := range items {
		body := m[1]
		if !itemMatches(body, pageURL) {
			continue
		}
		tag := podcastTransRE.FindString(body)
		if tag == "" {
			continue
		}
		url := attr(tag, "url")
		if url == "" {
			continue
		}
		return absoluteURL(pageURL, url), attr(tag, "type"), true
	}
	// Atom entries carry their link in an href attribute.
	for _, m := range atomEntryRE.FindAllStringSubmatch(feed, -1) {
		body := m[1]
		if !atomItemMatches(body, pageURL) {
			continue
		}
		tag := podcastTransRE.FindString(body)
		if tag == "" {
			continue
		}
		if url := attr(tag, "url"); url != "" {
			return absoluteURL(pageURL, url), attr(tag, "type"), true
		}
	}
	return "", "", false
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

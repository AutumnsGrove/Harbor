// Package logsafe builds Harbor's logger: one JSON object per line, the shape
// the request middleware already writes, with saved content and credentials
// kept out of every line (design.md §11, plans/12).
//
// Redaction lives in the handler rather than at each call site. A failed fetch
// carries the item's URL in its error text, and a call site that one day logs
// a title would put it in `docker logs` long before a reviewer noticed. Call
// sites still should not log content; this is the floor under them.
package logsafe

import (
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"strings"
)

const redacted = "[redacted]"

// sensitiveKeys are attributes whose whole value is never a log's business:
// saved content or credential material. Error text under other keys ("error",
// "reason", "page_error") is kept, because an operator needs it to diagnose a
// failure; scrub removes the secrets and URLs inside it.
var sensitiveKeys = map[string]bool{
	// Saved or derived content.
	"title": true, "url": true, "link": true, "note": true, "notes": true,
	"text": true, "content": true, "body": true, "summary": true,
	"transcript": true, "highlight": true, "quote": true, "filename": true,
	// Credential material.
	"token": true, "secret": true, "password": true, "passphrase": true,
	"authorization": true, "cookie": true, "api_key": true, "apikey": true,
	"api-key": true, "credential": true, "bearer": true,
}

// The patterns scrub catches what a typed key cannot: a URL or a credential
// inside an error message.
var (
	// urlPattern matches a scheme and everything up to whitespace, a quote or an
	// angle bracket. Parentheses, commas and semicolons stay inside the match:
	// saved URLs routinely contain them (Wikipedia's `_(planet)`), and stopping
	// at one would leave the tail of the URL in the line.
	urlPattern = regexp.MustCompile(`(?i)\b(?:https?|ftp|wss?)://[^\s"'<>]+`)
	// bearerPattern matches an Authorization header value if one ever reaches
	// an error string.
	bearerPattern = regexp.MustCompile(`(?i)\bbearer\s+[A-Za-z0-9._~+/=-]+`)
	// querySecretPattern matches a credential carried in a URL's query string.
	// The URL itself is already gone by the time this runs; this is the belt to
	// that pair of braces for a bare fragment or a non-http reference.
	querySecretPattern = regexp.MustCompile(`(?i)([?&](?:token|access_token|api_key|apikey|key|secret|sig|signature)=)[^&\s"'<>]+`)
	// lookupPattern catches the hostname a net.DNSError repeats after the URL
	// has been scrubbed: "dial tcp: lookup private.example on ...".
	lookupPattern = regexp.MustCompile(`(?i)\blookup\s+[a-z0-9._-]+`)
)

// New returns Logger wiring the same way serve uses it: JSON at level to w,
// with every value in secrets scrubbed from every line.
func New(w io.Writer, level slog.Level, secrets ...string) *slog.Logger {
	return slog.New(slog.NewJSONHandler(w, &slog.HandlerOptions{
		Level:       level,
		ReplaceAttr: Redact(secrets...),
	}))
}

// Redact returns a slog ReplaceAttr that removes saved content, URLs and
// credentials from every attribute before the JSON encoder sees them. Secrets
// are exact values (the configured tokens and API keys); anything too short to
// be a real credential is ignored so a blank or one-character config value
// cannot redact ordinary prose.
func Redact(secrets ...string) func([]string, slog.Attr) slog.Attr {
	known := make([]string, 0, len(secrets))
	for _, secret := range secrets {
		if secret = strings.TrimSpace(secret); len(secret) >= 4 {
			known = append(known, secret)
		}
	}

	return func(_ []string, a slog.Attr) slog.Attr {
		// Groups are descended into by the handler and each child attribute
		// comes back through here on its own.
		if a.Value.Kind() == slog.KindGroup {
			return a
		}
		if sensitiveKeys[strings.ToLower(a.Key)] {
			return slog.String(a.Key, redacted)
		}
		switch a.Value.Kind() {
		case slog.KindString:
			return slog.String(a.Key, scrub(a.Value.String(), known))
		case slog.KindAny:
			// slog logs an error by its Error() text and would log any other
			// value as JSON; both can carry content, so reduce it to scrubbed
			// text (errors, durations, integers and bools keep their type).
			value := a.Value.Any()
			if value == nil {
				return a
			}
			if err, ok := value.(error); ok {
				return slog.String(a.Key, scrub(err.Error(), known))
			}
			return slog.String(a.Key, scrub(fmt.Sprint(value), known))
		}
		return a
	}
}

// scrub removes registered secrets, URL shapes and credential patterns from
// s. Exact secrets go first so a secret carried inside a URL is replaced even
// if the URL pattern somehow misses it.
func scrub(s string, secrets []string) string {
	for _, secret := range secrets {
		if strings.Contains(s, secret) {
			s = strings.ReplaceAll(s, secret, redacted)
		}
	}
	s = urlPattern.ReplaceAllString(s, "[url]")
	s = bearerPattern.ReplaceAllString(s, "Bearer "+redacted)
	s = querySecretPattern.ReplaceAllString(s, "${1}"+redacted)
	s = lookupPattern.ReplaceAllString(s, "lookup [host]")
	return s
}

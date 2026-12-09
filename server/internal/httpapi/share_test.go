package httpapi

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/AutumnsGrove/Harbor/server/internal/model"
	"github.com/AutumnsGrove/Harbor/server/internal/store"
)

// plans/04 test 7 — the Android share target is a form POST to /api/items. It is
// saved as `share`, tailnet-only, and tolerant of the shapes share sheets send.

func formPost(h http.Handler, kind string, fields map[string]string, headers map[string]string) *httptest.ResponseRecorder {
	var body bytes.Buffer
	contentType := "application/x-www-form-urlencoded"
	switch kind {
	case "multipart":
		mw := multipart.NewWriter(&body)
		for k, v := range fields {
			_ = mw.WriteField(k, v)
		}
		_ = mw.Close()
		contentType = mw.FormDataContentType()
	default:
		values := url.Values{}
		for k, v := range fields {
			values.Set(k, v)
		}
		body.WriteString(values.Encode())
	}
	req := httptest.NewRequest(http.MethodPost, "/api/items", &body)
	req.Host = "localhost"
	req.Header.Set("Content-Type", contentType)
	req.Header.Set(identityHeader, "autumn@grove.place")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestShareTargetSavesAFormPostAsShare(t *testing.T) {
	for _, kind := range []string{"multipart", "urlencoded"} {
		t.Run(kind, func(t *testing.T) {
			h, library := itemsHandler(t)
			rec := formPost(h, kind, map[string]string{
				"url": "https://Example.com/a?utm_source=x", "text": "worth a read", "title": "A page",
			}, nil)
			if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
				t.Fatalf("status %d location %q, want 303 to /", rec.Code, rec.Header().Get("Location"))
			}
			items, err := library.ListItems(context.Background(), store.ListOptions{})
			if err != nil || len(items) != 1 {
				t.Fatalf("items = %v err = %v", items, err)
			}
			if got := items[0]; got.Source != model.SourceShare || got.Title != "A page" || got.Note != "worth a read" ||
				got.URL == nil || *got.URL != "https://example.com/a" {
				t.Errorf("saved %+v", got)
			}
		})
	}
}

func savedItems(t *testing.T, library *store.Store) []model.Item {
	t.Helper()
	items, err := library.ListItems(context.Background(), store.ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	return items
}

func TestShareTargetFindsTheLinkInTextWhenUrlIsMissing(t *testing.T) {
	h, library := itemsHandler(t)
	rec := formPost(h, "multipart", map[string]string{
		"text": "Look at this https://example.com/b?utm_medium=x it is good", "title": "B",
	}, nil)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	got := savedItems(t, library)[0]
	if got.URL == nil || *got.URL != "https://example.com/b" || got.Note != "Look at this https://example.com/b?utm_medium=x it is good" {
		t.Errorf("saved %+v", got)
	}
}

func TestShareTargetDropsANoteThatIsOnlyTheLink(t *testing.T) {
	h, library := itemsHandler(t)
	formPost(h, "urlencoded", map[string]string{"url": "https://example.com/c", "text": "https://example.com/c", "title": "https://example.com/c"}, nil)
	got := savedItems(t, library)[0]
	if got.Note != "" {
		t.Errorf("note = %q, want empty", got.Note)
	}
}

func TestShareTargetKeepsATextOnlyShareAsANote(t *testing.T) {
	h, library := itemsHandler(t)
	if rec := formPost(h, "urlencoded", map[string]string{"text": "just a thought"}, nil); rec.Code != http.StatusSeeOther {
		t.Fatalf("status = %d", rec.Code)
	}
	if got := savedItems(t, library)[0]; got.Note != "just a thought" || got.URL != nil {
		t.Errorf("saved %+v", got)
	}
}

func TestShareTargetRefusesAnEmptyShareVisibly(t *testing.T) {
	h, library := itemsHandler(t)
	rec := formPost(h, "multipart", map[string]string{"title": ""}, nil)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "error") {
		t.Fatalf("status = %d body %s, want a visible 400", rec.Code, rec.Body)
	}
	if n := len(savedItems(t, library)); n != 0 {
		t.Errorf("%d items saved", n)
	}
}

func TestShareTargetCannotChooseItsOwnSource(t *testing.T) {
	h, library := itemsHandler(t)
	formPost(h, "urlencoded", map[string]string{"url": "https://example.com/d", "source": "telegram"}, nil)
	if got := savedItems(t, library)[0]; got.Source != model.SourceShare {
		t.Errorf("source = %q, want share", got.Source)
	}
}

func TestShareTargetRefusesACrossSitePost(t *testing.T) {
	h, library := itemsHandler(t)
	rec := formPost(h, "urlencoded", map[string]string{"url": "https://example.com/e"}, map[string]string{"Sec-Fetch-Site": "cross-site"})
	if rec.Code != http.StatusForbidden || len(savedItems(t, library)) != 0 {
		t.Fatalf("status = %d, saved %d", rec.Code, len(savedItems(t, library)))
	}
	for _, site := range []string{"same-origin", "none", ""} {
		if rec := formPost(h, "urlencoded", map[string]string{"url": "https://example.com/f" + site}, map[string]string{"Sec-Fetch-Site": site}); rec.Code != http.StatusSeeOther {
			t.Errorf("Sec-Fetch-Site %q = %d, want 303", site, rec.Code)
		}
	}
}

func TestShareTargetNeedsTheTailnetIdentity(t *testing.T) {
	h, library := itemsHandler(t)
	rec := formPost(h, "urlencoded", map[string]string{"url": "https://example.com/g"}, map[string]string{identityHeader: ""})
	if rec.Code != http.StatusForbidden || len(savedItems(t, library)) != 0 {
		t.Fatalf("status = %d", rec.Code)
	}
}

func TestJSONSavesAreUnaffectedByTheFormPath(t *testing.T) {
	h, _ := itemsHandler(t)
	saved := saveItem(t, h, map[string]any{"url": "https://example.com/h", "source": "quick"})
	if saved.Item.Source != "quick" {
		t.Errorf("source = %q, want quick", saved.Item.Source)
	}
}

func TestTrimLinkDropsWhatTheSentenceAddsAndNoMore(t *testing.T) {
	for in, want := range map[string]string{
		"https://example.com/a":                         "https://example.com/a",
		"https://example.com/a.":                        "https://example.com/a",
		"https://example.com/a.,":                       "https://example.com/a",
		"https://example.com/a?x=1!":                    "https://example.com/a?x=1",
		"https://example.com/a)":                        "https://example.com/a",
		"https://example.com/a]":                        "https://example.com/a",
		"https://en.wikipedia.org/wiki/Go_(language)":   "https://en.wikipedia.org/wiki/Go_(language)",
		"https://en.wikipedia.org/wiki/Go_(language)).": "https://en.wikipedia.org/wiki/Go_(language)",
		"https://example.com/a'":                        "https://example.com/a",
		"https://example.com/path/":                     "https://example.com/path/",
	} {
		if got := trimLink(in); got != want {
			t.Errorf("trimLink(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestShareTargetSavesALinkWithoutItsSentencePunctuation(t *testing.T) {
	for text, want := range map[string]string{
		"Read this https://example.com/a., it is good": "https://example.com/a",
		"see (https://example.com/b).":                 "https://example.com/b",
		"https://example.com/c!":                       "https://example.com/c",
	} {
		h, library := itemsHandler(t)
		if rec := formPost(h, "urlencoded", map[string]string{"text": text}, nil); rec.Code != http.StatusSeeOther {
			t.Fatalf("%q: status %d", text, rec.Code)
		}
		got := savedItems(t, library)[0]
		if got.URL == nil || *got.URL != want {
			t.Errorf("%q saved url %v, want %q", text, got.URL, want)
		}
	}
}

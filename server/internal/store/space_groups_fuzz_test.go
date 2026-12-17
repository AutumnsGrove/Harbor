package store

import (
	"testing"
)

// plans/14-quiet-chrome.md: an icon key is a short [a-z0-9-] string; anything
// accepted must satisfy that, and nothing may panic.
func FuzzValidateSpaceIcon(f *testing.F) {
	for _, seed := range []string{"", "folder", "book-open", "clock", "bad key", "UP", "grüße", "a-b-c-0"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, icon string) {
		err := validateSpaceIcon(icon)
		if err != nil {
			return
		}
		if len(icon) > 32 {
			t.Fatalf("accepted icon %q longer than 32", icon)
		}
		for _, r := range icon {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
				t.Fatalf("accepted icon %q containing %q", icon, r)
			}
		}
	})
}

// A group name is trimmed, whitespace-collapsed and capped at 60 runes; empty
// or blank is refused, and no input may panic.
func FuzzCleanSpaceGroupName(f *testing.F) {
	for _, seed := range []string{"Inbox", "  Inbox   & later  ", "", "   ", "ünïcode group", "a very very very very very very very very long group name over sixty characters"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, name string) {
		cleaned, err := cleanSpaceGroupName(name)
		if err != nil {
			if len([]rune(name)) > 0 && cleaned != "" {
				t.Fatalf("blank-looking %q produced %q", name, cleaned)
			}
			return
		}
		if n := len([]rune(cleaned)); n == 0 || n > spaceGroupNameMax {
			t.Fatalf("cleaned name %q has %d runes, want 1..%d", cleaned, n, spaceGroupNameMax)
		}
	})
}

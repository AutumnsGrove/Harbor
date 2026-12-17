package model

import (
	"strings"
	"testing"
)

// plans/15-something-to-look-at.md: the eight keys are one closed set shared by
// the decide criteria, the PATCH validation and the web client's FEEL_LIST.
func TestFeelsAreTheEight(t *testing.T) {
	want := "ember tide moss dusk paper lamp storm clay"
	var got []string
	for _, feel := range Feels() {
		got = append(got, string(feel))
		if !feel.Valid() {
			t.Errorf("%q from Feels() is not Valid()", feel)
		}
	}
	if strings.Join(got, " ") != want {
		t.Errorf("Feels() = %v, want %s", got, want)
	}
	for _, bad := range []Feel{"", "purple", "EMBERS", "unknown"} {
		if bad.Valid() {
			t.Errorf("%q reported Valid, want false", bad)
		}
	}
}

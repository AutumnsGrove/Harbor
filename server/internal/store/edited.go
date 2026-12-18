// Sticky edits (phase 16): a field a person changed by hand is theirs. Every
// writer that could overwrite one — enrichment, a re-save, a retry — asks this
// file, so the rule is one table and one function rather than a check scattered
// through the pipeline.
package store

import (
	"sort"
	"strings"
)

// The fields a person can mark as their own. The names are the wire names the
// PATCH route and the item page use, and what edited_fields stores.
const (
	FieldTitle     = "title"
	FieldSummary   = "summary"
	FieldURL       = "url"
	FieldKind      = "kind"
	FieldCreatedAt = "createdAt"
	FieldSavedAt   = "savedAt"
	FieldCover     = "cover"
)

// EditableFields is every field that can carry an edit mark, in the order the
// stored set is written.
var EditableFields = []string{FieldCover, FieldCreatedAt, FieldKind, FieldSavedAt, FieldSummary, FieldTitle, FieldURL}

// Writer is who is trying to write a field.
type Writer int

const (
	// ByPerson is an edit through the item page or the API: always allowed.
	ByPerson Writer = iota
	// ByEnrichment is the model or the page reader: enrichment, a retry, a
	// refile. It never overwrites a hand edit.
	ByEnrichment
	// ByResave is saving a URL that is already in the library.
	ByResave
)

// Allows is the one rule: a person may always write; every other writer may
// write a field only while it carries no edit mark.
func Allows(edited string, field string, by Writer) bool {
	if by == ByPerson {
		return true
	}
	return !editedSet(edited)[field]
}

// MarkEdited adds fields to a stored set and returns the new stored form, which
// is sorted and duplicate-free so equal sets compare equal as strings.
func MarkEdited(edited string, fields ...string) string {
	set := editedSet(edited)
	for _, f := range fields {
		set[f] = true
	}
	return joinSet(set)
}

// ClearEdited removes marks: the person's "Reset" on a field, which lets the
// next enrichment pass write it again.
func ClearEdited(edited string, fields ...string) string {
	set := editedSet(edited)
	for _, f := range fields {
		delete(set, f)
	}
	return joinSet(set)
}

// IsEditable reports whether name is a field that can carry a mark.
func IsEditable(name string) bool {
	for _, f := range EditableFields {
		if f == name {
			return true
		}
	}
	return false
}

// EditedList is the stored set as a slice, for the wire.
func EditedList(edited string) []string {
	set := editedSet(edited)
	out := make([]string, 0, len(set))
	for f := range set {
		out = append(out, f)
	}
	sort.Strings(out)
	return out
}

func editedSet(edited string) map[string]bool {
	set := map[string]bool{}
	for _, f := range strings.Split(edited, ",") {
		if f = strings.TrimSpace(f); f != "" {
			set[f] = true
		}
	}
	return set
}

func joinSet(set map[string]bool) string {
	names := make([]string, 0, len(set))
	for f := range set {
		names = append(names, f)
	}
	sort.Strings(names)
	return strings.Join(names, ",")
}

package model

// Feel is one of the eight painted covers a save without a picture wears
// (design.md §9, plans/15-something-to-look-at.md). The keys are a closed set:
// the decide question's criteria and the item page's picker both validate
// against it, and the web client's FEEL_LIST mirrors this list.
type Feel string

const (
	FeelEmber Feel = "ember"
	FeelTide  Feel = "tide"
	FeelMoss  Feel = "moss"
	FeelDusk  Feel = "dusk"
	FeelPaper Feel = "paper"
	FeelLamp  Feel = "lamp"
	FeelStorm Feel = "storm"
	FeelClay  Feel = "clay"
)

// Feels returns the eight cover feels in a stable order. It is the single
// source for the decide criteria, the PATCH validation and the tests.
func Feels() []Feel {
	return []Feel{FeelEmber, FeelTide, FeelMoss, FeelDusk, FeelPaper, FeelLamp, FeelStorm, FeelClay}
}

// Valid reports whether f is one of the eight. The empty string is not a valid
// Feel: a blank column means "no pick yet, draw the fallback".
func (f Feel) Valid() bool {
	for _, k := range Feels() {
		if f == k {
			return true
		}
	}
	return false
}

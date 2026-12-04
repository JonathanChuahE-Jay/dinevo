package ai

import (
	"fmt"
	"sort"
	"strings"
)

// Dish is the structured, merchant-verified view of a menu item used for safety decisions.
type Dish struct {
	ID             string
	Name           string
	PriceCents     int64
	Dietary        []string
	AllergenStatus string // unknown | declared | not_declared
	Allergens      []string
	CrossContact   []string
}

// Verdict is the only thing the rest of the system may say about allergen safety.
type Verdict string

const (
	VerdictSafe    Verdict = "no_declared_allergen" // verified: none of the avoided allergens declared
	VerdictContain Verdict = "contains"             // verified: declares an avoided allergen
	VerdictMaybe   Verdict = "may_contain"          // verified: declares cross-contact risk
	VerdictUnknown Verdict = "unknown"              // NOT verified: never treat as safe
)

type AllergenCheck struct {
	Verdict Verdict  `json:"verdict"`
	Matched []string `json:"matched,omitempty"`
	Message string   `json:"message"`
}

func has(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// CheckAllergens decides purely from verified data. avoid is a list of allergen codes.
func CheckAllergens(d Dish, avoid []string) AllergenCheck {
	if len(avoid) == 0 {
		return AllergenCheck{Verdict: VerdictSafe, Message: "no allergens to check"}
	}
	if d.AllergenStatus != "declared" && d.AllergenStatus != "not_declared" {
		return AllergenCheck{Verdict: VerdictUnknown, Message: fmt.Sprintf("%s: the restaurant has not confirmed allergen information for this dish. Please ask staff before ordering.", d.Name)}
	}
	var contains, maybe []string
	for _, a := range avoid {
		if has(d.Allergens, a) {
			contains = append(contains, a)
		} else if has(d.CrossContact, a) {
			maybe = append(maybe, a)
		}
	}
	sort.Strings(contains)
	sort.Strings(maybe)
	switch {
	case len(contains) > 0:
		return AllergenCheck{Verdict: VerdictContain, Matched: contains, Message: fmt.Sprintf("%s contains %s.", d.Name, strings.Join(contains, ", "))}
	case len(maybe) > 0:
		return AllergenCheck{Verdict: VerdictMaybe, Matched: maybe, Message: fmt.Sprintf("%s may contain traces of %s (cross-contact).", d.Name, strings.Join(maybe, ", "))}
	}
	return AllergenCheck{Verdict: VerdictSafe, Message: fmt.Sprintf("%s: the restaurant declares none of %s. Always tell staff about your allergy.", d.Name, strings.Join(avoid, ", "))}
}

// SafeAlternatives returns verified-safe dishes (verdict no_declared_allergen) other than the given one.
func SafeAlternatives(all []Dish, exclude string, avoid []string, max int) []Dish {
	var out []Dish
	for _, d := range all {
		if d.ID == exclude {
			continue
		}
		if CheckAllergens(d, avoid).Verdict == VerdictSafe && d.AllergenStatus != "unknown" {
			out = append(out, d)
			if len(out) == max {
				break
			}
		}
	}
	return out
}

// meetsDiet reports whether the dish carries all required merchant-declared dietary tags.
func meetsDiet(d Dish, diet []string) bool {
	for _, t := range diet {
		if !has(d.Dietary, t) {
			return false
		}
	}
	return true
}

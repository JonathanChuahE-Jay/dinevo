package ai

import "testing"

func TestAllergenVerdictsNeverTreatUnknownAsSafe(t *testing.T) {
	unknown := Dish{ID: "1", Name: "Mystery", AllergenStatus: "unknown"}
	declaredEgg := Dish{ID: "2", Name: "Toast", AllergenStatus: "declared", Allergens: []string{"egg"}, CrossContact: []string{"peanuts"}}
	none := Dish{ID: "3", Name: "Tea", AllergenStatus: "not_declared"}

	if v := CheckAllergens(unknown, []string{"egg"}).Verdict; v != VerdictUnknown {
		t.Fatalf("unknown must stay unknown, got %s", v)
	}
	if v := CheckAllergens(declaredEgg, []string{"egg"}).Verdict; v != VerdictContain {
		t.Fatalf("got %s", v)
	}
	if v := CheckAllergens(declaredEgg, []string{"peanuts"}).Verdict; v != VerdictMaybe {
		t.Fatalf("cross-contact must warn, got %s", v)
	}
	if v := CheckAllergens(declaredEgg, []string{"milk"}).Verdict; v != VerdictSafe {
		t.Fatalf("got %s", v)
	}
	if v := CheckAllergens(none, []string{"egg", "milk"}).Verdict; v != VerdictSafe {
		t.Fatalf("got %s", v)
	}
	// No allergy given: nothing to check, but an unknown dish is still not reported "verified".
	alts := SafeAlternatives([]Dish{unknown, declaredEgg, none}, "2", []string{"egg"}, 5)
	if len(alts) != 1 || alts[0].ID != "3" {
		t.Fatalf("alternatives must exclude unknown and unsafe dishes: %+v", alts)
	}
}

// Exhaustive: for every combination, a dish is only ever "safe" when verified and free of the allergen.
func TestAllergenExhaustive(t *testing.T) {
	codes := []string{"egg", "milk", "peanuts"}
	for _, status := range []string{"unknown", "declared", "not_declared"} {
		for mask := 0; mask < 8; mask++ {
			for cmask := 0; cmask < 8; cmask++ {
				d := Dish{Name: "x", AllergenStatus: status}
				if status == "declared" {
					for i, c := range codes {
						if mask&(1<<i) != 0 {
							d.Allergens = append(d.Allergens, c)
						}
						if cmask&(1<<i) != 0 {
							d.CrossContact = append(d.CrossContact, c)
						}
					}
				}
				for i, c := range codes {
					v := CheckAllergens(d, []string{c}).Verdict
					if v == VerdictSafe && (status == "unknown" || has(d.Allergens, c) || has(d.CrossContact, c)) {
						t.Fatalf("unsafe dish reported safe: status=%s allergens=%v cc=%v avoid=%s", status, d.Allergens, d.CrossContact, codes[i])
					}
				}
			}
		}
	}
}

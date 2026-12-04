package order

import "testing"

func TestRound5(t *testing.T) {
	cases := map[int64]int64{0: 0, 1: 0, 2: 0, 3: 5, 4: 5, 5: 5, 6: 5, 7: 5, 8: 10, 9: 10, 10: 10, 1234: 1235, 1232: 1230}
	for in, want := range cases {
		if got := Round5(in); got != want {
			t.Errorf("Round5(%d)=%d want %d", in, got, want)
		}
	}
}

func TestPrice(t *testing.T) {
	cases := []struct {
		name string
		sub  int64
		d    DiscountSpec
		c    PriceConfig
		want Totals
	}{
		{"plain", 1000, DiscountSpec{}, PriceConfig{}, Totals{SubtotalCents: 1000, TotalCents: 1000}},
		{"sst6", 1000, DiscountSpec{}, PriceConfig{TaxRateBps: 600}, Totals{SubtotalCents: 1000, TaxCents: 60, TotalCents: 1060}},
		{"svc10+sst6", 1000, DiscountSpec{}, PriceConfig{TaxRateBps: 600, ServiceChargeBps: 1000},
			Totals{SubtotalCents: 1000, ServiceChargeCents: 100, TaxCents: 66, TotalCents: 1166}},
		{"rounding", 1000, DiscountSpec{}, PriceConfig{TaxRateBps: 600, ServiceChargeBps: 1000, Rounding: true},
			Totals{SubtotalCents: 1000, ServiceChargeCents: 100, TaxCents: 66, RoundingCents: -1, TotalCents: 1165}},
		{"fixed discount", 1000, DiscountSpec{FixedCents: 200}, PriceConfig{TaxRateBps: 600},
			Totals{SubtotalCents: 1000, DiscountCents: 200, TaxCents: 48, TotalCents: 848}},
		{"discount capped", 500, DiscountSpec{FixedCents: 900}, PriceConfig{TaxRateBps: 600}, Totals{SubtotalCents: 500, DiscountCents: 500}},
		{"percent discount", 1999, DiscountSpec{PercentBps: 1000}, PriceConfig{},
			Totals{SubtotalCents: 1999, DiscountCents: 200, TotalCents: 1799}},
		{"inclusive", 1060, DiscountSpec{}, PriceConfig{TaxRateBps: 600, TaxInclusive: true},
			Totals{SubtotalCents: 1060, TaxCents: 60, TotalCents: 1060}},
		{"empty", 0, DiscountSpec{}, PriceConfig{TaxRateBps: 600, Rounding: true}, Totals{}},
	}
	for _, c := range cases {
		if got := Price(c.sub, c.d, c.c); got != c.want {
			t.Errorf("%s: got %+v want %+v", c.name, got, c.want)
		}
	}
}

// Invariant: total = subtotal - discount + service + (tax if exclusive) + rounding.
func TestPriceInvariant(t *testing.T) {
	for sub := int64(0); sub < 5000; sub += 37 {
		for _, tax := range []int{0, 600, 800} {
			for _, svc := range []int{0, 1000} {
				for _, incl := range []bool{false, true} {
					c := PriceConfig{TaxRateBps: tax, ServiceChargeBps: svc, TaxInclusive: incl, Rounding: true}
					got := Price(sub, DiscountSpec{PercentBps: 500}, c)
					want := got.SubtotalCents - got.DiscountCents + got.ServiceChargeCents + got.RoundingCents
					if !incl {
						want += got.TaxCents
					}
					if got.TotalCents != want || got.TotalCents%5 != 0 || got.TotalCents < 0 {
						t.Fatalf("invariant broken sub=%d cfg=%+v got=%+v", sub, c, got)
					}
				}
			}
		}
	}
}

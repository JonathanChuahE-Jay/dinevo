package order

// Totals is the result of pricing an order. All amounts are minor units (sen).
type Totals struct {
	SubtotalCents      int64
	DiscountCents      int64
	ServiceChargeCents int64
	TaxCents           int64
	RoundingCents      int64
	TotalCents         int64
}

type PriceConfig struct {
	TaxRateBps       int
	ServiceChargeBps int
	TaxInclusive     bool // item prices already include tax
	Rounding         bool // Malaysian 5-sen rounding of the payable total
}

// DiscountSpec is either a fixed amount or a percentage (basis points).
type DiscountSpec struct {
	FixedCents int64
	PercentBps int
}

// mulDivRound returns round-half-up(a*b/d) for non-negative inputs.
func mulDivRound(a, b, d int64) int64 {
	if d == 0 {
		return 0
	}
	return (a*b + d/2) / d
}

// Round5 rounds to the nearest 5 sen (1,2 -> down; 3,4 -> up).
func Round5(c int64) int64 {
	if c < 0 {
		return -Round5(-c)
	}
	return ((c + 2) / 5) * 5
}

// Price computes order totals.
//
//	net      = subtotal - discount
//	service  = net * service%
//	exclusive tax: tax = (net+service) * tax%;       total = net+service+tax
//	inclusive tax: tax = gross - gross/(1+tax%);     total = net+service (tax is already inside)
//	rounding adjusts the total to the nearest 5 sen and is recorded separately.
func Price(subtotal int64, d DiscountSpec, c PriceConfig) Totals {
	if subtotal < 0 {
		subtotal = 0
	}
	discount := d.FixedCents
	if d.PercentBps > 0 {
		discount = mulDivRound(subtotal, int64(d.PercentBps), 10000)
	}
	if discount < 0 {
		discount = 0
	}
	if discount > subtotal {
		discount = subtotal
	}
	net := subtotal - discount
	service := mulDivRound(net, int64(c.ServiceChargeBps), 10000)
	gross := net + service
	var tax, total int64
	if c.TaxInclusive {
		tax = gross - mulDivRound(gross, 10000, int64(10000+c.TaxRateBps))
		total = gross
	} else {
		tax = mulDivRound(gross, int64(c.TaxRateBps), 10000)
		total = gross + tax
	}
	t := Totals{SubtotalCents: subtotal, DiscountCents: discount, ServiceChargeCents: service, TaxCents: tax, TotalCents: total}
	if c.Rounding {
		r := Round5(total)
		t.RoundingCents = r - total
		t.TotalCents = r
	}
	return t
}

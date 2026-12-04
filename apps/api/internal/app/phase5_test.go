package app_test

import (
	"fmt"
	"strings"
	gosync "sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/dinevo/restaurant-os/api/internal/clock"
)

// sellOrder creates and places a takeaway order and returns (orderID, total).
func (rs *restaurant) sellOrder(t *testing.T, item string, qty int) (string, int64) {
	oid := uuid.NewString()
	o := rs.cashier.must("POST", "/orders", map[string]any{"id": oid, "branch_id": rs.branchID, "type": "takeaway", "place": true, "lines": []any{line(item, qty)}}, 201)
	return oid, num(o.Body, "total_cents")
}

func (rs *restaurant) listOnMarket(t *testing.T) {
	rs.owner.must("PUT", "/profile", map[string]any{"listed": true, "description": "x", "cuisines": []string{"malay"}, "price_level": 1, "halal_status": "certified", "accepts_online_orders": true}, 200)
}

func TestGiftCardsPurchaseRedeemRefundAndSecurity(t *testing.T) {
	e := newEnv(t)
	rs := e.setup("Gift Cafe", "owner@gift.test")
	rs.listOnMarket(t)
	rs.cashier.must("POST", "/branches/"+rs.branchID+"/shifts", map[string]any{}, 201)
	buyer := e.customer("buyer@gift.test")

	buy := func(amount int64, method, ref string, id string) resp {
		return buyer.do("POST", "/public/restaurants/"+rs.branchID+"/gift-cards", map[string]any{"id": id, "amount_cents": amount, "method": method, "reference": ref, "message": "Happy birthday"})
	}
	if r := buy(500, "card", "", uuid.NewString()); r.Status != 400 {
		t.Fatalf("below minimum: %d", r.Status)
	}
	if r := buy(5000, "cash", "", uuid.NewString()); r.Status != 400 {
		t.Fatalf("cash is not an online method: %d %s", r.Status, r.Raw)
	}
	if r := buy(5000, "card", "decline", uuid.NewString()); r.Status != 402 {
		t.Fatalf("declined: %d %s", r.Status, r.Raw)
	}
	var cards int
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT count(*) FROM gift_cards`).Scan(&cards)
	if cards != 0 {
		t.Fatal("a declined payment must not create a card")
	}
	pid := uuid.NewString()
	r := buy(5000, "card", "", pid)
	if r.Status != 201 {
		t.Fatalf("buy: %d %s", r.Status, r.Raw)
	}
	code := str(r.Body, "code")
	if len(code) != 19 {
		t.Fatalf("code format: %q", code)
	}
	// Retrying the same purchase returns the same card and never charges twice.
	r2 := buy(5000, "card", "", pid)
	if str(r2.Body, "code") != code || r2.Body["replayed"] != true {
		t.Fatalf("replay: %s", r2.Raw)
	}
	var n int
	var sold int64
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT count(*) FROM gift_cards`).Scan(&n)
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT coalesce(sum(amount_cents),0) FROM ledger_entries WHERE entry_type='gift_card_sale'`).Scan(&sold)
	if n != 1 || sold != 5000 {
		t.Fatalf("cards=%d sold=%d", n, sold)
	}
	// The code is stored hashed+encrypted: never in plaintext.
	var plain int
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT count(*) FROM gift_cards WHERE code_hash=$1 OR encode(code_enc,'escape') LIKE '%'||$1||'%'`, code).Scan(&plain)
	if plain != 0 {
		t.Fatal("gift card code stored in plaintext")
	}
	// Balance lookup: wrong codes look identical to unknown ones and are rate limited.
	g := &client{e: e}
	if b := g.must("POST", "/public/gift-cards/balance", map[string]any{"code": strings.ToLower(strings.ReplaceAll(code, "-", " "))}, 200); num(b.Body, "balance_cents") != 5000 {
		t.Fatalf("balance: %s", b.Raw)
	}
	for i := 0; i < 12; i++ {
		g.do("POST", "/public/gift-cards/balance", map[string]any{"code": fmt.Sprintf("AAAA-BBBB-CCCC-%04d", i)})
	}
	if r := g.do("POST", "/public/gift-cards/balance", map[string]any{"code": code}); r.Status != 429 {
		t.Fatalf("enumeration must be rate limited, got %d", r.Status)
	}

	// ---- redemption at the till ----
	oid, total := rs.sellOrder(t, rs.latte, 1)
	rid := uuid.NewString()
	rs.cashier.expectErr("POST", "/orders/"+oid+"/redeem-gift-card", map[string]any{"id": rid, "code": "WRONG-CODE-0000-0000"}, 404, "not_found")
	rr := rs.cashier.must("POST", "/orders/"+oid+"/redeem-gift-card", map[string]any{"id": rid, "code": code}, 200)
	if num(rr.Body, "redeemed_cents") != total {
		t.Fatalf("redeem: %s", rr.Raw)
	}
	rs.cashier.must("POST", "/orders/"+oid+"/redeem-gift-card", map[string]any{"id": rid, "code": code}, 200) // replay
	var bal int64
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT balance_cents FROM gift_cards WHERE id=$1`, pid).Scan(&bal)
	if bal != 5000-total {
		t.Fatalf("balance after replayed redeem: %d want %d", bal, 5000-total)
	}
	var st string
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT status FROM orders WHERE id=$1`, oid).Scan(&st)
	// A card worth less than the bill pays only what it holds, and the customer's order stays partly unpaid
	// (an application-level guarantee: the DB CHECK is only the last line of defence and returns a 500).
	small := buyer.must("POST", "/public/restaurants/"+rs.branchID+"/gift-cards", map[string]any{"id": uuid.NewString(), "amount_cents": 1000, "method": "card"}, 201)
	big, bigTotal := rs.sellOrder(t, rs.toast, 6)
	sr := rs.cashier.do("POST", "/orders/"+big+"/redeem-gift-card", map[string]any{"id": uuid.NewString(), "code": str(small.Body, "code")})
	if sr.Status != 200 || num(sr.Body, "redeemed_cents") != 1000 || bigTotal <= 1000 {
		t.Fatalf("a RM10 card must pay exactly RM10 of a RM%d bill: %d %s", bigTotal/100, sr.Status, sr.Raw)
	}
	var paidBig int64
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT paid_cents FROM orders WHERE id=$1`, big).Scan(&paidBig)
	if paidBig != 1000 {
		t.Fatalf("paid %d", paidBig)
	}
	// Concurrent redemption of one card by two tills: total redeemed never exceeds the balance.
	var wg gosync.WaitGroup
	oids := make([]string, 6)
	totals := make([]int64, 6)
	for i := range oids {
		oids[i], totals[i] = rs.sellOrder(t, rs.toast, 4)
	}
	for i := range oids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rs.cashier.do("POST", "/orders/"+oids[i]+"/redeem-gift-card", map[string]any{"id": uuid.NewString(), "code": code})
		}()
	}
	wg.Wait()
	var left, redeemed int64
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT balance_cents FROM gift_cards WHERE id=$1`, pid).Scan(&left)
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT coalesce(-sum(amount_cents),0) FROM gift_card_ledger WHERE kind='redeem' AND card_id=$1`, pid).Scan(&redeemed)
	if left < 0 || redeemed+left != 5000 {
		t.Fatalf("balance integrity broken: left=%d redeemed=%d (must sum to 5000)", left, redeemed)
	}
	// Ledger is append-only.
	if _, err := e.tu.DB.Platform.Exec(t.Context(), `UPDATE gift_card_ledger SET amount_cents=0`); err == nil {
		t.Fatal("gift card ledger must be immutable")
	}
	// Refunding a gift-card tender restores the value.
	var payID string
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT id FROM payments WHERE method='gift_card' AND order_id=$1`, oid).Scan(&payID)
	rs.owner.must("POST", "/branches/"+rs.branchID+"/shifts", map[string]any{}, 201)
	before := left
	rs.owner.must("POST", "/payments/"+payID+"/refunds", map[string]any{"id": uuid.NewString(), "amount_cents": total, "reason": "wrong order"}, 200)
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT balance_cents FROM gift_cards WHERE id=$1`, pid).Scan(&left)
	if left != before+total {
		t.Fatalf("refund must restore card value: %d -> %d (+%d)", before, left, total)
	}
	// Staff see only the last 4 digits; cannot use a card at another restaurant; voiding zeroes the balance.
	list := rs.owner.must("GET", "/gift-cards", nil, 200)
	if strings.Contains(string(list.Raw), code) || strings.Contains(string(list.Raw), "code_enc") {
		t.Fatal("staff must not see full gift card codes")
	}
	other := e.setup("Other Gift", "owner@othergift.test")
	other.cashier.must("POST", "/branches/"+other.branchID+"/shifts", map[string]any{}, 201)
	oo, _ := other.sellOrder(t, other.latte, 1)
	other.cashier.expectErr("POST", "/orders/"+oo+"/redeem-gift-card", map[string]any{"id": uuid.NewString(), "code": code}, 404, "not_found")
	cardID := pid
	rs.cashier.expectErr("POST", "/gift-cards/"+cardID+"/void", map[string]any{"reason": "x"}, 403, "forbidden")
	rs.owner.expectErr("POST", "/gift-cards/"+cardID+"/void", map[string]any{}, 400, "bad_request")
	rs.owner.must("POST", "/gift-cards/"+cardID+"/void", map[string]any{"reason": "fraud"}, 200)
	oid3, _ := rs.sellOrder(t, rs.tea, 1)
	rs.cashier.expectErr("POST", "/orders/"+oid3+"/redeem-gift-card", map[string]any{"id": uuid.NewString(), "code": code}, 409, "card_void")
	// Customers see their cards (last 4 only).
	mine := buyer.must("GET", "/customer/gift-cards", nil, 200)
	if len(jsonArr(mine.Raw)) != 2 || strings.Contains(string(mine.Raw), code) {
		t.Fatalf("my cards: %s", mine.Raw)
	}
	// Module gating: no add-on, no gift cards.
	bare := e.setupBare("Bare Gift", "owner@baregift.test")
	bare.owner.expectErr("GET", "/gift-cards", nil, 402, "module_not_included")
	_ = time.Now
}

func TestMealSubscriptionsCreditsRenewalAndRefunds(t *testing.T) {
	e := newEnv(t)
	rs := e.setup("Meal Cafe", "owner@meal.test")
	rs.listOnMarket(t)
	rs.cashier.must("POST", "/branches/"+rs.branchID+"/shifts", map[string]any{}, 201)
	// A plan that loses money by construction is refused.
	rs.owner.expectErr("POST", "/subscription-plans", map[string]any{"name": "Bad", "price_cents": 1000, "meals_per_period": 30, "max_meal_value_cents": 1500}, 400, "bad_request")
	plan := rs.owner.must("POST", "/subscription-plans", map[string]any{"name": "Lunch 10", "price_cents": 10000, "meals_per_period": 2, "max_meal_value_cents": 1200, "period_days": 30}, 201)
	pid := str(plan.Body, "id")
	rs.cashier.expectErr("POST", "/subscription-plans", map[string]any{"name": "x"}, 403, "forbidden")
	cust := e.customer("sub@meal.test")
	g := &client{e: e}
	g.expectErr("POST", "/public/subscription-plans/"+pid+"/subscribe", map[string]any{"id": uuid.NewString(), "method": "card"}, 401, "unauthorized")
	sid := uuid.NewString()
	cust.expectErr("POST", "/public/subscription-plans/"+pid+"/subscribe", map[string]any{"id": uuid.NewString(), "method": "card", "reference": "decline"}, 402, "payment_declined")
	r := cust.must("POST", "/public/subscription-plans/"+pid+"/subscribe", map[string]any{"id": sid, "method": "card"}, 201)
	if num(r.Body, "credits") != 2 {
		t.Fatalf("subscribe: %s", r.Raw)
	}
	cust.must("POST", "/public/subscription-plans/"+pid+"/subscribe", map[string]any{"id": sid, "method": "card"}, 201) // idempotent
	cust.expectErr("POST", "/public/subscription-plans/"+pid+"/subscribe", map[string]any{"id": uuid.NewString(), "method": "card"}, 409, "already_subscribed")
	var sold int64
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT coalesce(sum(amount_cents),0) FROM ledger_entries WHERE entry_type='subscription_sale'`).Scan(&sold)
	if sold != 10000 {
		t.Fatalf("charged %d, want exactly one charge of 10000", sold)
	}
	// Redeem: token proves presence; capped at the plan's max meal value; single use.
	oid, total := rs.sellOrder(t, rs.toast, 3) // 3 x 6.50 = way above 12.00
	tk := cust.must("POST", "/customer/subscriptions/"+sid+"/redeem-token", nil, 200)
	code := str(tk.Body, "code")
	rs.cashier.expectErr("POST", "/orders/"+oid+"/redeem-subscription", map[string]any{"id": uuid.NewString(), "code": "NOPE0000"}, 404, "not_found")
	rid := uuid.NewString()
	rr := rs.cashier.must("POST", "/orders/"+oid+"/redeem-subscription", map[string]any{"id": rid, "code": code}, 200)
	if num(rr.Body, "redeemed_cents") != 1200 || num(rr.Body, "credits_left") != 1 || num(rr.Body, "customer_pays_cents") != total-1200 {
		t.Fatalf("redeem: %s (total %d)", rr.Raw, total)
	}
	rs.cashier.must("POST", "/orders/"+oid+"/redeem-subscription", map[string]any{"id": rid, "code": code}, 200) // replay
	rs.cashier.expectErr("POST", "/orders/"+oid+"/redeem-subscription", map[string]any{"id": uuid.NewString(), "code": code}, 409, "code_expired")
	var credits int
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT credits FROM subscriptions`).Scan(&credits)
	if credits != 1 {
		t.Fatalf("credits %d, want 1 (replay must not consume another)", credits)
	}
	// Refunding the tender in full returns the credit once.
	var payID string
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT id FROM payments WHERE method='subscription'`).Scan(&payID)
	rs.owner.must("POST", "/branches/"+rs.branchID+"/shifts", map[string]any{}, 201)
	rf := map[string]any{"id": uuid.NewString(), "amount_cents": 1200, "reason": "mistake"}
	rs.owner.must("POST", "/payments/"+payID+"/refunds", rf, 200)
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT credits FROM subscriptions`).Scan(&credits)
	if credits != 2 {
		t.Fatalf("credit should be restored, got %d", credits)
	}
	// Not enough credits => refused; other restaurants' codes don't work.
	for i := 0; i < 2; i++ {
		o2, _ := rs.sellOrder(t, rs.tea, 1)
		c := str(cust.must("POST", "/customer/subscriptions/"+sid+"/redeem-token", nil, 200).Body, "code")
		rs.cashier.must("POST", "/orders/"+o2+"/redeem-subscription", map[string]any{"id": uuid.NewString(), "code": c}, 200)
	}
	cust.expectErr("POST", "/customer/subscriptions/"+sid+"/redeem-token", nil, 409, "no_credits")
	// ---- renewal: due subscriptions are charged once; failures go past_due then cancel ----
	_, _ = e.tu.Owner.Exec(t.Context(), `UPDATE subscriptions SET next_charge_at=now()-interval '1 minute', period_end=now()-interval '1 minute'`)
	a := newApp(e)
	for i := 0; i < 3; i++ { // run repeatedly: only the first run may charge
		if _, _, err := a.Stored.RenewDue(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT credits FROM subscriptions`).Scan(&credits)
	var renewals int
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT count(*) FROM subscription_events WHERE kind='renew'`).Scan(&renewals)
	if credits != 2 || renewals != 1 {
		t.Fatalf("renewal: credits=%d renewals=%d (want 2 and exactly 1)", credits, renewals)
	}
	// Failed renewal (declining gateway reference is not available here; simulate by an unknown method).
	_, _ = e.tu.Owner.Exec(t.Context(), `UPDATE subscriptions SET method='cash', next_charge_at=now()-interval '1 minute'`)
	for i := 0; i < 3; i++ {
		_, _ = e.tu.Owner.Exec(t.Context(), `UPDATE subscriptions SET next_charge_at=now()-interval '1 minute' WHERE status<>'cancelled'`)
		_, _, _ = a.Stored.RenewDue(t.Context())
	}
	var status string
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT status FROM subscriptions`).Scan(&status)
	if status != "cancelled" {
		t.Fatalf("3 failed renewals must cancel, got %s", status)
	}
	// Another customer cannot touch this subscription.
	e.customer("nosy@meal.test").expectErr("POST", "/customer/subscriptions/"+sid+"/redeem-token", nil, 404, "not_found")
	e.customer("nosy2@meal.test").expectErr("POST", "/customer/subscriptions/"+sid+"/cancel", nil, 404, "not_found")
}

func TestPlatformRewardsCrossMerchantAndSettlementNetsToZero(t *testing.T) {
	e := newEnv(t)
	adm := e.admin()
	a := e.setup("Reward A", "owner@ra.test")
	b := e.setup("Reward B", "owner@rb.test")
	c := e.setup("Reward C (not participating)", "owner@rc.test")
	for _, rs := range []*restaurant{a, b} {
		rs.owner.must("PUT", "/loyalty/program", map[string]any{"enabled": true, "points_per_rm": 1, "point_value_cents": 1, "platform_rewards": true}, 200)
	}
	c.owner.must("PUT", "/loyalty/program", map[string]any{"enabled": true, "points_per_rm": 1, "point_value_cents": 1, "platform_rewards": false}, 200)
	for _, rs := range []*restaurant{a, b, c} {
		rs.cashier.must("POST", "/branches/"+rs.branchID+"/shifts", map[string]any{}, 201)
	}
	// Platform settings cannot mint money.
	adm.expectErr("PUT", "/admin/rewards", map[string]any{"points_per_rm": 10, "point_value_cents": 20}, 400, "bad_request")
	adm.must("PUT", "/admin/rewards", map[string]any{"points_per_rm": 10, "point_value_cents": 10}, 200) // 10 pts/RM worth 10 sen = 100%... allowed (== spend)
	adm.must("PUT", "/admin/rewards", map[string]any{"points_per_rm": 5, "point_value_cents": 10}, 200)  // 50% back
	cust := e.customer("roamer@rewards.test")
	cid := str(cust.must("GET", "/customer/me", nil, 200).Body, "id")
	pay := func(rs *restaurant, item string, qty int) (string, int64) {
		oid, total := rs.sellOrder(t, item, qty)
		rs.cashier.must("POST", "/orders/"+oid+"/customer", map[string]any{"customer_id": cid}, 200)
		rs.cashier.must("POST", "/orders/"+oid+"/payments", map[string]any{"id": uuid.NewString(), "method": "cash", "amount_cents": total}, 200)
		return oid, total
	}
	// Earn at A (participating) and C (not): only A issues points.
	_, totalA := pay(a, a.latte, 3)
	pay(c, c.latte, 3)
	pts := func() int64 { return num(cust.must("GET", "/customer/platform-points", nil, 200).Body, "points") }
	wantPts := totalA / 100 * 5
	if pts() != wantPts || wantPts == 0 {
		t.Fatalf("points %d want %d", pts(), wantPts)
	}
	var earnRows int
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT count(*) FROM platform_points_ledger WHERE kind='earn'`).Scan(&earnRows)
	if earnRows != 1 {
		t.Fatalf("earn rows %d (non-participating restaurants must not issue)", earnRows)
	}
	// Redeem at B (a different restaurant); C refuses (not participating).
	oidB, totalB := b.sellOrder(t, b.latte, 2)
	b.cashier.must("POST", "/orders/"+oidB+"/customer", map[string]any{"customer_id": cid}, 200)
	oidC, _ := c.sellOrder(t, c.latte, 1)
	c.cashier.must("POST", "/orders/"+oidC+"/customer", map[string]any{"customer_id": cid}, 200)
	c.cashier.expectErr("POST", "/orders/"+oidC+"/redeem-platform-points", map[string]any{"id": uuid.NewString()}, 409, "not_participating")
	rid := uuid.NewString()
	r := b.cashier.must("POST", "/orders/"+oidB+"/redeem-platform-points", map[string]any{"id": rid, "points": 20}, 200)
	if num(r.Body, "value_cents") != 20*10 {
		t.Fatalf("redeem value: %s", r.Raw)
	}
	b.cashier.must("POST", "/orders/"+oidB+"/redeem-platform-points", map[string]any{"id": rid, "points": 20}, 200) // replay
	if pts() != wantPts-20 {
		t.Fatalf("points after redeem %d want %d (replay must not double spend)", pts(), wantPts-20)
	}
	var cross int64
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT coalesce(sum(value_cents),0) FROM reward_cross`).Scan(&cross)
	if cross != 200 {
		t.Fatalf("A owes B %d, want 200", cross)
	}
	// Cannot redeem more than the customer has or more than the order needs.
	r = b.cashier.must("POST", "/orders/"+oidB+"/redeem-platform-points", map[string]any{"id": uuid.NewString(), "points": 999999}, 200)
	if num(r.Body, "value_cents") > totalB {
		t.Fatalf("redeemed more than due: %s", r.Raw)
	}
	var neg int
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT count(*) FROM platform_points WHERE points<0`).Scan(&neg)
	if neg != 0 {
		t.Fatal("negative platform point balance")
	}
	// Refunding the points tender restores points AND reverses what A owes B.
	var ppPay string
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT id FROM payments WHERE method='platform_points' ORDER BY created_at LIMIT 1`).Scan(&ppPay)
	b.owner.must("POST", "/branches/"+b.branchID+"/shifts", map[string]any{}, 201)
	beforePts := pts()
	b.owner.must("POST", "/payments/"+ppPay+"/refunds", map[string]any{"id": uuid.NewString(), "amount_cents": 200, "reason": "customer changed mind"}, 200)
	if pts() != beforePts+20 {
		t.Fatalf("restore: %d -> %d", beforePts, pts())
	}
	// The remaining redemption stays; net cross-liability equals what is still redeemed.
	var net, redeemedVal int64
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT coalesce(sum(value_cents),0) FROM reward_cross`).Scan(&net)
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT coalesce(sum(value_cents) FILTER (WHERE kind='redeem'),0) - coalesce(sum(value_cents) FILTER (WHERE kind='restore'),0) FROM platform_points_ledger WHERE issuer_merchant_id<>redeemer_merchant_id`).Scan(&redeemedVal)
	if net != redeemedVal {
		t.Fatalf("cross liability %d must equal net cross-merchant redemptions %d", net, redeemedVal)
	}
	// ---- settlement nets cross-merchant rewards to zero across all merchants ----
	today := clock.Today()
	adm.must("POST", "/admin/settlements/run", map[string]any{"from": today, "to": today}, 200)
	var sum, openCross int64
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT coalesce(sum(reward_net_cents),0) FROM settlements`).Scan(&sum)
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT count(*) FROM reward_cross WHERE settlement_id IS NULL`).Scan(&openCross)
	if sum != 0 {
		t.Fatalf("reward nets across all settlements must sum to zero, got %d", sum)
	}
	if net != 0 && openCross != 0 {
		t.Fatalf("%d cross-merchant rows left unsettled", openCross)
	}
	// Merchants cannot read or write the global points tables directly.
	if _, err := e.tu.DB.App.Exec(t.Context(), `SELECT * FROM platform_points`); err == nil {
		t.Fatal("tenant role must not read platform_points")
	}
	if _, err := e.tu.DB.App.Exec(t.Context(), `UPDATE platform_points SET points=999999`); err == nil {
		t.Fatal("tenant role must not write platform_points")
	}
	// Ledger immutable.
	if _, err := e.tu.DB.Platform.Exec(t.Context(), `DELETE FROM platform_points_ledger`); err == nil {
		t.Fatal("points ledger must be immutable")
	}
	// A merchant cannot call the definer function for another merchant.
	if err := e.tu.DB.Tenant(t.Context(), uuid.MustParse(a.merchantID), func(tx pgxTx) error {
		_, err := tx.Exec(t.Context(), `SELECT platform_earn($1,$2,$3,100000)`, b.merchantID, cid, uuid.New())
		return err
	}); err == nil {
		t.Fatal("platform_earn must reject another merchant's id")
	}
}

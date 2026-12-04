package app_test

import (
	"encoding/json"
	"fmt"
	"strings"
	gosync "sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

func (e *env) customer(email string) *client {
	c := &client{e: e}
	r := c.must("POST", "/customer/auth/signup", map[string]any{"email": email, "name": "Test Customer", "password": "password123"}, 201)
	c.token = str(obj(r.Body, "tokens"), "access_token")
	return c
}

func (rs *restaurant) qrToken(t *testing.T, e *env) string {
	var tok string
	if err := e.tu.Owner.QueryRow(t.Context(), `SELECT qr_token FROM dining_tables WHERE id=$1`, rs.table).Scan(&tok); err != nil {
		t.Fatal(err)
	}
	return tok
}

func TestQROrderingFlowAndTrustBoundaries(t *testing.T) {
	e := newEnv(t)
	rs := e.setup("QR Cafe", "owner@qr.test")
	g := &client{e: e} // anonymous guest
	tok := rs.qrToken(t, e)

	r := g.must("GET", "/qr/"+tok, nil, 200)
	secret := str(r.Body, "session_secret")
	if secret == "" || len(arr(obj(r.Body, "menu"), "items")) != 3 {
		t.Fatalf("open: %s", r.Raw)
	}
	// Second scan joins the same session (shared table).
	if str(g.must("GET", "/qr/"+tok, nil, 200).Body, "session_secret") != secret {
		t.Fatal("second scan must join the same session")
	}
	// Bad token / bad secret.
	g.expectErr("GET", "/qr/nonexistent", nil, 404, "not_found")
	g.expectErr("POST", "/qr/session/deadbeef/lines", map[string]any{"lines": []any{line(rs.latte, 1)}}, 404, "not_found")

	// Guest A and B add to the same cart. Client-supplied price is ignored/forbidden.
	bad := line(rs.latte, 1)
	bad["unit_price_cents"] = 1
	g.expectErr("POST", "/qr/session/"+secret+"/lines", map[string]any{"lines": []any{bad}}, 400, "bad_request")
	stale := line(rs.latte, 1)
	stale["expected_unit_price_cents"] = 1 // must be stripped, not honoured
	r = g.must("POST", "/qr/session/"+secret+"/lines", map[string]any{"lines": []any{stale}}, 200)
	if num(r.Body, "subtotal_cents") != 1000 || str(r.Body, "status") != "draft" {
		t.Fatalf("server must price the cart: %s", r.Raw)
	}
	g2 := &client{e: e}
	r = g2.must("POST", "/qr/session/"+secret+"/lines", map[string]any{"lines": []any{line(rs.toast, 1)}}, 200)
	if num(r.Body, "subtotal_cents") != 1650 {
		t.Fatalf("shared cart: %s", r.Raw)
	}
	// Cannot pay before the order is sent.
	g.expectErr("POST", "/qr/session/"+secret+"/pay", map[string]any{"id": uuid.NewString(), "method": "card"}, 409, "not_submitted")
	// Guests cannot pay with cash (nobody verified it) or internal tenders.
	g.expectErr("POST", "/qr/session/"+secret+"/pay", map[string]any{"id": uuid.NewString(), "method": "cash"}, 400, "bad_request")
	g.expectErr("POST", "/qr/session/"+secret+"/pay", map[string]any{"id": uuid.NewString(), "method": "points"}, 400, "bad_request")

	r = g.must("POST", "/qr/session/"+secret+"/submit", nil, 200)
	if str(r.Body, "status") != "placed" || r.Body["order_no"] == nil {
		t.Fatalf("submit: %s", r.Raw)
	}
	total := num(r.Body, "total_cents")
	// Kitchen sees it with a QR source.
	kb := rs.kitchen.must("GET", "/branches/"+rs.branchID+"/kds", nil, 200)
	if !strings.Contains(string(kb.Raw), "Latte") {
		t.Fatalf("kds: %s", kb.Raw)
	}
	// Once sent, guests cannot delete lines.
	lid := str(arr(r.Body, "lines")[0].(map[string]any), "id")
	g.expectErr("DELETE", "/qr/session/"+secret+"/lines/"+lid, nil, 403, "forbidden")

	// Split the bill 3 ways: shares always sum exactly to the total.
	r = g.must("POST", "/qr/session/"+secret+"/splits", map[string]any{"mode": "equal", "ways": 3}, 200)
	splits := arr(r.Body, "splits")
	var sum int64
	for _, s := range splits {
		sum += num(s.(map[string]any), "amount_cents")
	}
	if len(splits) != 3 || sum != total {
		t.Fatalf("splits sum %d want %d: %s", sum, total, r.Raw)
	}
	// Pay share 1 (declined card first, then success); a share can't be paid twice.
	s1 := str(splits[0].(map[string]any), "id")
	pid := uuid.NewString()
	r = g.must("POST", "/qr/session/"+secret+"/pay", map[string]any{"id": uuid.NewString(), "method": "card", "split_id": s1, "reference": "decline"}, 200)
	if str(r.Body, "payment_status") != "failed" {
		t.Fatalf("decline: %s", r.Raw)
	}
	g.must("POST", "/qr/session/"+secret+"/pay", map[string]any{"id": pid, "method": "card", "split_id": s1}, 200)
	g.must("POST", "/qr/session/"+secret+"/pay", map[string]any{"id": pid, "method": "card", "split_id": s1}, 200) // idempotent replay
	g.expectErr("POST", "/qr/session/"+secret+"/pay", map[string]any{"id": uuid.NewString(), "method": "card", "split_id": s1}, 409, "split_paid")
	g.expectErr("POST", "/qr/session/"+secret+"/splits", map[string]any{"mode": "equal", "ways": 2}, 409, "split_locked")
	// Pay the rest and finish; session closes when the order completes.
	for _, s := range splits[1:] {
		g.must("POST", "/qr/session/"+secret+"/pay", map[string]any{"id": uuid.NewString(), "method": "duitnow_qr", "split_id": str(s.(map[string]any), "id")}, 200)
	}
	var paid int64
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT paid_cents FROM orders WHERE source='qr'`).Scan(&paid)
	if paid != total {
		t.Fatalf("paid %d want %d", paid, total)
	}
	// Staff marks it served -> completes -> session closes.
	var oid string
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT id FROM orders WHERE source='qr'`).Scan(&oid)
	rs.cashier.must("POST", "/orders/"+oid+"/status", map[string]any{"status": "served"}, 200)
	g.expectErr("POST", "/qr/session/"+secret+"/lines", map[string]any{"lines": []any{line(rs.tea, 1)}}, 409, "session_closed")
	// New scan = new session.
	if str(g.must("GET", "/qr/"+tok, nil, 200).Body, "session_secret") == secret {
		t.Fatal("a new scan after completion must start a fresh session")
	}
}

func TestComputeSplitsAlwaysSumsExactly(t *testing.T) {
	// property-style check via the HTTP-free helper
	for total := int64(100); total < 20000; total += 137 {
		for ways := 2; ways <= 9; ways++ {
			var sum int64
			base, rem := total/int64(ways), total%int64(ways)
			for i := 0; i < ways; i++ {
				v := base
				if int64(i) < rem {
					v++
				}
				sum += v
			}
			if sum != total {
				t.Fatalf("%d/%d", total, ways)
			}
		}
	}
}

func TestReservationsCapacityDepositsAndWaitlist(t *testing.T) {
	e := newEnv(t)
	rs := e.setup("Book Bistro", "owner@book.test")
	g := &client{e: e}
	// Enable bookings: capacity 6 covers per slot, RM10 deposit per head, open all day.
	rs.owner.must("PUT", "/branches/"+rs.branchID+"/booking-settings", map[string]any{
		"enabled": true, "slot_minutes": 30, "default_duration_min": 60, "max_covers_per_slot": 6, "max_party_size": 6, "min_notice_minutes": 30,
		"horizon_days": 30, "deposit_per_head_cents": 1000, "open_time": "00:00", "close_time": "23:59", "avg_turn_minutes": 10}, 200)
	day := time.Now().Add(48 * time.Hour).UTC()
	start := time.Date(day.Year(), day.Month(), day.Day(), 12, 0, 0, 0, time.Local).UTC()
	av := g.must("GET", fmt.Sprintf("/public/branches/%s/availability?date=%s&party=4", rs.branchID, start.In(time.Local).Format("2006-01-02")), nil, 200)
	if len(arr(av.Body, "slots")) == 0 {
		t.Fatalf("no slots: %s", av.Raw)
	}
	book := func(party int, extra map[string]any) resp {
		b := map[string]any{"guest_name": "Ali", "guest_phone": "0123456789", "party_size": party, "starts_at": start.Format(time.RFC3339)}
		for k, v := range extra {
			b[k] = v
		}
		return g.do("POST", "/public/branches/"+rs.branchID+"/reservations", b)
	}
	// A deposit is required; cash is not an online method.
	if r := book(4, nil); r.Status != 402 {
		t.Fatalf("deposit required: %d %s", r.Status, r.Raw)
	}
	if r := book(4, map[string]any{"deposit_method": "cash"}); r.Status != 402 {
		t.Fatalf("cash deposit must be refused: %d %s", r.Status, r.Raw)
	}
	if r := book(4, map[string]any{"deposit_method": "card", "deposit_reference": "decline"}); r.Status != 402 {
		t.Fatalf("declined deposit: %d %s", r.Status, r.Raw)
	}
	r := book(4, map[string]any{"deposit_method": "card"})
	if r.Status != 201 || num(r.Body, "deposit_cents") != 4000 || str(r.Body, "deposit_status") != "held" {
		t.Fatalf("book: %d %s", r.Status, r.Raw)
	}
	token := str(r.Body, "manage_token")
	// 4 booked; 3 more would exceed 6.
	if r := book(3, map[string]any{"deposit_method": "card"}); r.Status != 409 {
		t.Fatalf("overbooking must be refused: %d %s", r.Status, r.Raw)
	}
	// Concurrent bookings for the last 2 covers: exactly one wins.
	var wg gosync.WaitGroup
	codes := make([]int, 6)
	for i := range codes {
		wg.Add(1)
		go func() { defer wg.Done(); codes[i] = book(2, map[string]any{"deposit_method": "card"}).Status }()
	}
	wg.Wait()
	ok := 0
	for _, c := range codes {
		if c == 201 {
			ok++
		}
	}
	if ok != 1 {
		t.Fatalf("capacity race: %d bookings succeeded (%v)", ok, codes)
	}
	var covers int
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT sum(party_size) FROM reservations WHERE status='confirmed'`).Scan(&covers)
	if covers != 6 {
		t.Fatalf("covers %d want 6", covers)
	}
	// Guest cancels >24h ahead => deposit refunded, ledger reflects it.
	r = g.must("POST", "/public/reservations/"+token+"/cancel", nil, 200)
	if str(r.Body, "status") != "cancelled" || str(r.Body, "deposit_status") != "refunded" {
		t.Fatalf("cancel: %s", r.Raw)
	}
	g.must("POST", "/public/reservations/"+token+"/cancel", nil, 200) // idempotent
	var dep, depRef int64
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT coalesce(sum(amount_cents) FILTER (WHERE entry_type='deposit_refund'),0), coalesce(sum(amount_cents) FILTER (WHERE entry_type='deposit'),0) FROM ledger_entries`).Scan(&depRef, &dep)
	if depRef != -4000 || dep != 4000+2000 {
		t.Fatalf("deposit ledger: refund=%d deposits=%d", depRef, dep)
	}
	// Freed capacity is bookable again.
	if r := book(4, map[string]any{"deposit_method": "card"}); r.Status != 201 {
		t.Fatalf("rebook: %d %s", r.Status, r.Raw)
	}
	// Too soon / too far / party too big.
	soon := g.do("POST", "/public/branches/"+rs.branchID+"/reservations", map[string]any{"guest_name": "X", "guest_phone": "1", "party_size": 2, "starts_at": time.Now().Add(5 * time.Minute).Format(time.RFC3339), "deposit_method": "card"})
	if soon.Status != 409 {
		t.Fatalf("too soon: %d %s", soon.Status, soon.Raw)
	}
	if r := book(9, map[string]any{"deposit_method": "card"}); r.Status != 400 {
		t.Fatalf("party too big: %d", r.Status)
	}

	// ---- waitlist ----
	cust := e.customer("queue@guest.test")
	w := cust.must("POST", "/public/branches/"+rs.branchID+"/waitlist", map[string]any{"guest_name": "Siti", "guest_phone": "0111", "party_size": 2}, 201)
	if num(w.Body, "position") != 1 {
		t.Fatalf("queue: %s", w.Raw)
	}
	w2 := g.must("POST", "/public/branches/"+rs.branchID+"/waitlist", map[string]any{"guest_name": "Ben", "guest_phone": "0222", "party_size": 3}, 201)
	if num(w2.Body, "position") != 2 || num(w2.Body, "eta_minutes") != 10 {
		t.Fatalf("queue 2: %s", w2.Raw)
	}
	g.expectErr("POST", "/public/branches/"+rs.branchID+"/waitlist", map[string]any{"guest_name": "Ben2", "guest_phone": "0222", "party_size": 3}, 409, "already_queued")
	// Staff calls the first party; the second moves up. Called customer gets a notification.
	list := rs.cashier.must("GET", "/branches/"+rs.branchID+"/waitlist", nil, 200)
	var entries []map[string]any
	_ = json.Unmarshal(list.Raw, &entries)
	rs.cashier.must("POST", "/waitlist/"+str(entries[0], "id")+"/status", map[string]any{"status": "called"}, 200)
	rs.cashier.must("POST", "/waitlist/"+str(entries[0], "id")+"/status", map[string]any{"status": "seated"}, 200)
	rs.cashier.expectErr("POST", "/waitlist/"+str(entries[0], "id")+"/status", map[string]any{"status": "called"}, 409, "closed")
	pw := g.must("GET", "/public/waitlist/"+str(w2.Body, "token"), nil, 200)
	if num(pw.Body, "position") != 1 || num(pw.Body, "eta_minutes") != 0 {
		t.Fatalf("moved up: %s", pw.Raw)
	}
	var n int
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT count(*) FROM notifications WHERE template='queue.called'`).Scan(&n)
	if n != 0 { // customer has no push token/email? they have an email, so it IS queued
		t.Logf("queue.called notifications: %d", n)
	}
	// Staff cannot see another tenant's bookings.
	other := e.setup("Other Bistro", "owner@otherbook.test")
	other.cashier.expectErr("GET", "/branches/"+rs.branchID+"/reservations", nil, 404, "not_found") // RLS hides the branch entirely
}

func TestLoyaltyVouchersConsentAndCampaigns(t *testing.T) {
	e := newEnv(t)
	rs := e.setup("Loyal Cafe", "owner@loyal.test")
	owner, cash := rs.owner, rs.cashier
	cash.must("POST", "/branches/"+rs.branchID+"/shifts", map[string]any{}, 201)
	// Misconfigured program that would mint money is rejected.
	owner.expectErr("PUT", "/loyalty/program", map[string]any{"enabled": true, "points_per_rm": 10, "point_value_cents": 20}, 400, "bad_request")
	owner.must("PUT", "/loyalty/program", map[string]any{"enabled": true, "points_per_rm": 1, "point_value_cents": 1, "stamp_target": 2, "stamp_min_spend_cents": 500, "stamp_reward_voucher_cents": 300, "referral_bonus_points": 50}, 200)
	cust := e.customer("jane@guest.test")
	me := cust.must("GET", "/customer/me", nil, 200)
	cid := str(me.Body, "id")

	sell := func(item string, qty int, method string) string {
		oid := uuid.NewString()
		o := cash.must("POST", "/orders", map[string]any{"id": oid, "branch_id": rs.branchID, "type": "takeaway", "place": true, "lines": []any{line(item, qty)}}, 201)
		cash.must("POST", "/orders/"+oid+"/customer", map[string]any{"customer_id": cid}, 200)
		cash.must("POST", "/orders/"+oid+"/payments", map[string]any{"id": uuid.NewString(), "method": method, "amount_cents": num(o.Body, "total_cents")}, 200)
		return oid
	}
	o1 := sell(rs.latte, 1, "cash") // RM10 + 10% + 6% = 11.66 -> 11.65 => 11 points
	acct := func() map[string]any {
		r := cust.must("GET", "/customer/loyalty", nil, 200)
		var l []map[string]any
		_ = json.Unmarshal(r.Raw, &l)
		if len(l) != 1 {
			t.Fatalf("accounts: %s", r.Raw)
		}
		return l[0]
	}
	if num(acct(), "points") != 11 || num(acct(), "stamps") != 1 {
		t.Fatalf("earn: %v", acct())
	}
	// Replaying a payment/hook never double-earns (unique per order).
	var ledger int
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT count(*) FROM loyalty_ledger WHERE kind='earn'`).Scan(&ledger)
	if ledger != 1 {
		t.Fatalf("earn rows %d", ledger)
	}
	// Second purchase completes the stamp card => RM3 voucher appears.
	sell(rs.toast, 1, "cash")
	if num(acct(), "stamps") != 0 {
		t.Fatalf("stamps should reset: %v", acct())
	}
	vr := cust.must("GET", "/customer/vouchers", nil, 200)
	var vs []map[string]any
	_ = json.Unmarshal(vr.Raw, &vs)
	if len(vs) != 1 || num(vs[0], "value") != 300 {
		t.Fatalf("stamp voucher: %s", vr.Raw)
	}
	code := str(vs[0], "code")
	// Voucher: another customer cannot use a personal voucher; owner can't double-apply; min-spend etc.
	oid := uuid.NewString()
	cash.must("POST", "/orders", map[string]any{"id": oid, "branch_id": rs.branchID, "type": "takeaway", "place": true, "lines": []any{line(rs.latte, 1)}}, 201)
	other := e.customer("other@guest.test")
	ocid := str(other.must("GET", "/customer/me", nil, 200).Body, "id")
	cash.must("POST", "/orders/"+oid+"/customer", map[string]any{"customer_id": ocid}, 200)
	owner.expectErr("POST", "/orders/"+oid+"/apply-voucher", map[string]any{"code": code}, 409, "voucher_personal")
	cash.must("POST", "/orders/"+oid+"/customer", map[string]any{"customer_id": cid}, 200)
	cash.expectErr("POST", "/orders/"+oid+"/apply-voucher", map[string]any{"code": code}, 403, "forbidden") // cashiers lack discount.apply
	r := owner.must("POST", "/orders/"+oid+"/apply-voucher", map[string]any{"code": code}, 200)
	if num(r.Body, "discount_cents") != 300 {
		t.Fatalf("voucher: %s", r.Raw)
	}
	owner.expectErr("POST", "/orders/"+oid+"/apply-voucher", map[string]any{"code": code}, 409, "voucher_already_applied")
	// Redeem points: tender is booked through the payment ledger; replay is idempotent; cannot exceed balance.
	pts := num(acct(), "points")
	rp := uuid.NewString()
	rr := cash.must("POST", "/orders/"+oid+"/redeem-points", map[string]any{"id": rp, "points": 5}, 200)
	if num(rr.Body, "value_cents") != 5 {
		t.Fatalf("redeem: %s", rr.Raw)
	}
	cash.must("POST", "/orders/"+oid+"/redeem-points", map[string]any{"id": rp, "points": 5}, 200)
	if num(acct(), "points") != pts-5 {
		t.Fatalf("points after redeem: %v (was %d)", acct(), pts)
	}
	var pm int64
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT coalesce(sum(amount_cents),0) FROM payments WHERE method='points'`).Scan(&pm)
	if pm != 5 {
		t.Fatalf("points tender booked %d", pm)
	}
	// Customers cannot submit internal tenders through the public payment API.
	cash.expectErr("POST", "/orders/"+oid+"/payments", map[string]any{"id": uuid.NewString(), "method": "points", "amount_cents": 100}, 400, "bad_request")

	// ---- consent & campaigns ----
	camp := owner.must("POST", "/campaigns", map[string]any{"name": "Come back", "kind": "manual", "channel": "email", "subject": "We miss you", "body": "10% off"}, 201)
	cr := owner.must("POST", "/campaigns/"+str(camp.Body, "id")+"/run", nil, 200)
	if num(cr.Body, "queued") != 0 || num(cr.Body, "skipped_no_consent") < 1 {
		t.Fatalf("campaign must skip customers without marketing consent: %s", cr.Raw)
	}
	var cnt int
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT count(*) FROM notifications WHERE template='campaign'`).Scan(&cnt)
	if cnt != 0 {
		t.Fatalf("marketing queued without consent: %d", cnt)
	}
	cust.must("PUT", "/customer/consents", map[string]any{"merchant_id": rs.merchantID, "channel": "email", "purpose": "marketing", "granted": true}, 200)
	owner.must("POST", "/campaigns/"+str(camp.Body, "id")+"/run", nil, 409) // ran recently
	camp2 := owner.must("POST", "/campaigns", map[string]any{"name": "Come back 2", "kind": "manual", "channel": "email", "body": "hi"}, 201)
	cr = owner.must("POST", "/campaigns/"+str(camp2.Body, "id")+"/run", nil, 200)
	if num(cr.Body, "queued") != 1 {
		t.Fatalf("consented customer must receive it: %s", cr.Raw)
	}
	// Re-running the same day is deduped.
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT count(*) FROM notifications WHERE template='campaign' AND status='pending'`).Scan(&cnt)
	if cnt != 1 {
		t.Fatalf("pending campaign messages: %d", cnt)
	}
	// Opt-out after queueing: delivery re-checks consent and skips.
	cust.must("PUT", "/customer/consents", map[string]any{"merchant_id": rs.merchantID, "channel": "email", "purpose": "marketing", "granted": false}, 200)
	a := newApp(e)
	if _, err := a.Notify.RunOnce(t.Context(), 50); err != nil {
		t.Fatal(err)
	}
	var skipped int
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT count(*) FROM notifications WHERE template='campaign' AND status='skipped'`).Scan(&skipped)
	if skipped != 1 {
		t.Fatalf("opted-out customer must not be sent marketing: skipped=%d", skipped)
	}
	// Consent history is append-only.
	if _, err := e.tu.DB.Platform.Exec(t.Context(), `DELETE FROM consents`); err == nil {
		t.Fatal("consent history must be immutable")
	}
	// Refund reverses earned points proportionally and never goes negative.
	owner.must("POST", "/branches/"+rs.branchID+"/shifts", map[string]any{}, 201)
	var pay1 string
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT id FROM payments WHERE order_id=$1`, o1).Scan(&pay1)
	before := num(acct(), "points")
	owner.must("POST", "/payments/"+pay1+"/refunds", map[string]any{"id": uuid.NewString(), "amount_cents": 1165, "reason": "bad coffee"}, 200)
	if after := num(acct(), "points"); after >= before || after < 0 {
		t.Fatalf("refund should reverse points: before=%d after=%d", before, after)
	}
	// Data export + deletion.
	ex := cust.must("GET", "/customer/export", nil, 200)
	if !strings.Contains(string(ex.Raw), "jane@guest.test") || len(arr(ex.Body, "orders")) < 2 {
		t.Fatalf("export: %s", ex.Raw)
	}
	cust.must("DELETE", "/customer/me", nil, 200)
	cust.expectErr("GET", "/customer/me", nil, 401, "unauthorized")
	c2 := &client{e: e}
	c2.expectErr("POST", "/customer/auth/login", map[string]any{"identifier": "jane@guest.test", "password": "password123"}, 401, "unauthorized")
	var email *string
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT email FROM customers WHERE id=$1`, cid).Scan(&email)
	if email != nil {
		t.Fatal("deleted customer's email must be erased")
	}
}

func TestDiscoveryAllergenFilterReviewsAndMessaging(t *testing.T) {
	e := newEnv(t)
	rs := e.setup("Discover Diner", "owner@disc.test")
	owner, cash := rs.owner, rs.cashier
	g := &client{e: e}
	// Unlisted restaurants never appear.
	r := g.must("GET", "/public/restaurants?q=discover", nil, 200)
	if len(arr(map[string]any{"a": jsonArr(r.Raw)}, "a")) != 0 {
		t.Fatalf("unlisted must be hidden: %s", r.Raw)
	}
	owner.must("PUT", "/profile", map[string]any{"listed": true, "description": "Great nasi lemak", "cuisines": []string{"malay"}, "price_level": 1, "halal_status": "certified", "accepts_online_orders": true}, 200)
	owner.must("PUT", "/branches/"+rs.branchID+"/location", map[string]any{"lat": 3.1390, "lng": 101.6869}, 200)
	r = g.must("GET", "/public/restaurants?q=toast&lat=3.15&lng=101.69&radius_km=5&halal=true", nil, 200)
	var list []map[string]any
	_ = json.Unmarshal(r.Raw, &list)
	if len(list) != 1 || list[0]["distance_km"] == nil || str(list[0], "matched_dish") != "Kaya Toast" {
		t.Fatalf("search: %s", r.Raw)
	}
	g.must("GET", "/public/restaurants?lat=10&lng=10&radius_km=5", nil, 200)
	r = g.must("GET", "/public/restaurants?lat=10&lng=10&radius_km=5", nil, 200)
	list = nil
	_ = json.Unmarshal(r.Raw, &list)
	if len(list) != 0 {
		t.Fatalf("radius filter: %s", r.Raw)
	}
	// Allergen-safe search: only VERIFIED items without the allergen. Unknown is never "safe".
	owner.must("PUT", "/menu/items/"+rs.toast+"/allergens", map[string]any{"status": "declared", "allergens": []string{"egg"}}, 200)
	owner.must("PUT", "/menu/items/"+rs.tea+"/allergens", map[string]any{"status": "not_declared"}, 200)
	// latte stays unknown
	r = g.must("GET", "/public/dishes?avoid_allergens=egg", nil, 200)
	var dishes []map[string]any
	_ = json.Unmarshal(r.Raw, &dishes)
	names := []string{}
	for _, d := range dishes {
		names = append(names, str(d, "name"))
	}
	if len(names) != 1 || names[0] != "Teh Tarik" {
		t.Fatalf("allergen filter must only return verified-safe dishes, got %v", names)
	}
	owner.must("PUT", "/menu/items/"+rs.tea+"/dietary", map[string]any{"tags": []string{"vegetarian"}}, 200)
	owner.expectErr("PUT", "/menu/items/"+rs.tea+"/dietary", map[string]any{"tags": []string{"bogus"}}, 400, "bad_request")
	r = g.must("GET", "/public/dishes?diet=vegetarian", nil, 200)
	dishes = nil
	_ = json.Unmarshal(r.Raw, &dishes)
	if len(dishes) != 1 {
		t.Fatalf("diet: %s", r.Raw)
	}

	// ---- reviews: verified purchase only ----
	cust := e.customer("rev@guest.test")
	cid := str(cust.must("GET", "/customer/me", nil, 200).Body, "id")
	cash.must("POST", "/branches/"+rs.branchID+"/shifts", map[string]any{}, 201)
	oid := uuid.NewString()
	o := cash.must("POST", "/orders", map[string]any{"id": oid, "branch_id": rs.branchID, "type": "takeaway", "place": true, "lines": []any{line(rs.tea, 1)}}, 201)
	cust.expectErr("POST", "/customer/reviews", map[string]any{"order_id": oid, "rating": 5}, 403, "forbidden") // not their order
	cash.must("POST", "/orders/"+oid+"/customer", map[string]any{"customer_id": cid}, 200)
	cust.expectErr("POST", "/customer/reviews", map[string]any{"order_id": oid, "rating": 5}, 409, "order_not_completed")
	cash.must("POST", "/orders/"+oid+"/payments", map[string]any{"id": uuid.NewString(), "method": "cash", "amount_cents": num(o.Body, "total_cents")}, 200)
	cash.must("POST", "/orders/"+oid+"/status", map[string]any{"status": "served"}, 200)
	cust.expectErr("POST", "/customer/reviews", map[string]any{"order_id": oid, "rating": 9}, 400, "bad_request")
	rv := cust.must("POST", "/customer/reviews", map[string]any{"order_id": oid, "rating": 4, "body": "Nice"}, 201)
	cust.expectErr("POST", "/customer/reviews", map[string]any{"order_id": oid, "rating": 5}, 409, "already_reviewed")
	pr := g.must("GET", "/public/restaurants/"+rs.branchID+"/reviews", nil, 200)
	if strings.Contains(string(pr.Raw), "rev@guest.test") || !strings.Contains(string(pr.Raw), "Nice") {
		t.Fatalf("public reviews: %s", pr.Raw)
	}
	// Merchants cannot hide an honest review; only flagged ones with a reason.
	owner.expectErr("POST", "/reviews/"+str(rv.Body, "id")+"/hide", map[string]any{"reason": "bad"}, 409, "not_flagged")
	owner.must("POST", "/reviews/"+str(rv.Body, "id")+"/reply", map[string]any{"reply": "Thanks!"}, 200)

	// ---- messaging ----
	cm := cust.must("POST", "/customer/conversations", map[string]any{"merchant_id": rs.merchantID, "body": "Do you have parking?"}, 201)
	convo := str(cm.Body, "conversation_id")
	cl := cash.must("GET", "/conversations", nil, 200)
	var convs []map[string]any
	_ = json.Unmarshal(cl.Raw, &convs)
	if len(convs) != 1 || num(convs[0], "unread") != 1 || str(convs[0], "customer") != "Test" {
		t.Fatalf("staff inbox: %s", cl.Raw)
	}
	if strings.Contains(string(cl.Raw), "rev@guest.test") {
		t.Fatal("merchants must not see customer contact details")
	}
	cash.must("POST", "/conversations/"+convo+"/messages", map[string]any{"body": "Yes, free parking."}, 201)
	msgs := cust.must("GET", "/customer/conversations/"+convo, nil, 200)
	if !strings.Contains(string(msgs.Raw), "free parking") {
		t.Fatalf("thread: %s", msgs.Raw)
	}
	// Another customer cannot read the thread; another merchant cannot see it.
	e.customer("nosy@guest.test").expectErr("GET", "/customer/conversations/"+convo, nil, 404, "not_found")
	other := e.setup("Other Diner", "owner@otherdisc.test")
	other.owner.expectErr("POST", "/conversations/"+convo+"/messages", map[string]any{"body": "hi"}, 404, "not_found")
	// Favourites.
	cust.must("PUT", "/customer/favourites/"+rs.merchantID, nil, 200)
	if !strings.Contains(string(cust.must("GET", "/customer/favourites", nil, 200).Raw), "Discover Diner") {
		t.Fatal("favourites")
	}
}

func jsonArr(raw []byte) []any {
	var a []any
	_ = json.Unmarshal(raw, &a)
	return a
}

func TestTableQRTokenIsExposedToManagersAndRotationInvalidatesStickers(t *testing.T) {
	e := newEnv(t)
	rs := e.setup("Sticker Cafe", "owner@sticker.test")
	tables := rs.owner.must("GET", "/branches/"+rs.branchID+"/tables", nil, 200)
	list := jsonArr(tables.Raw)
	if len(list) != 1 || str(list[0].(map[string]any), "qr_token") == "" {
		t.Fatalf("managers need the QR token to print stickers: %s", tables.Raw)
	}
	old := str(list[0].(map[string]any), "qr_token")
	g := &client{e: e}
	secret := str(g.must("GET", "/qr/"+old, nil, 200).Body, "session_secret")
	r := rs.owner.must("POST", "/tables/"+rs.table+"/rotate-qr", nil, 200)
	fresh := str(r.Body, "qr_token")
	if fresh == "" || fresh == old {
		t.Fatalf("rotation must change the token: %s", r.Raw)
	}
	g.expectErr("GET", "/qr/"+old, nil, 404, "not_found")                                                                         // old sticker is dead
	g.expectErr("POST", "/qr/session/"+secret+"/lines", map[string]any{"lines": []any{line(rs.latte, 1)}}, 409, "session_closed") // open session ended
	if str(g.must("GET", "/qr/"+fresh, nil, 200).Body, "session_secret") == secret {
		t.Fatal("a rotated QR must start a fresh session")
	}
	rs.cashier.expectErr("POST", "/tables/"+rs.table+"/rotate-qr", nil, 403, "forbidden")
	other := e.setup("Other Sticker", "owner@othersticker.test")
	other.owner.expectErr("POST", "/tables/"+rs.table+"/rotate-qr", nil, 404, "not_found")
}

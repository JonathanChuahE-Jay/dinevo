package app_test

import (
	"encoding/json"
	"strings"
	gosync "sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestSurplusFoodNoOversellRefundsAndExpiry(t *testing.T) {
	e := newEnv(t)
	rs := e.setup("Surplus Cafe", "owner@surplus.test")
	rs.listOnMarket(t)
	now := time.Now()
	mk := func(body map[string]any, want int) resp {
		return rs.owner.must("POST", "/surplus/offers", body, want)
	}
	base := map[string]any{"branch_id": rs.branchID, "title": "Pastry box", "original_cents": 2000, "price_cents": 800, "qty": 3,
		"pickup_from": now.Add(time.Hour).UTC().Format(time.RFC3339), "pickup_until": now.Add(4 * time.Hour).UTC().Format(time.RFC3339)}
	bad := map[string]any{}
	for k, v := range base {
		bad[k] = v
	}
	bad["price_cents"] = 2500
	rs.owner.expectErr("POST", "/surplus/offers", bad, 400, "bad_request") // cannot price above original
	bad["price_cents"] = 800
	bad["pickup_until"] = now.Add(30 * time.Hour).UTC().Format(time.RFC3339)
	rs.owner.expectErr("POST", "/surplus/offers", bad, 400, "bad_request") // window too long
	off := mk(base, 201)
	oid := str(off.Body, "id")
	rs.cashier.expectErr("POST", "/surplus/offers", base, 403, "forbidden")

	g := &client{e: e}
	list := g.must("GET", "/public/surplus", nil, 200)
	if len(jsonArr(list.Raw)) != 1 {
		t.Fatalf("public offers: %s", list.Raw)
	}
	// 8 customers race for 3 portions: exactly 3 succeed and nobody is charged for a failed claim.
	var wg gosync.WaitGroup
	custs := make([]*client, 8)
	for i := range custs {
		custs[i] = e.customer("s" + string(rune('a'+i)) + "@surplus.test")
	}
	codes := make([]int, 8)
	ids := make([]string, 8)
	for i := range custs {
		ids[i] = uuid.NewString()
		wg.Add(1)
		go func() {
			defer wg.Done()
			codes[i] = custs[i].do("POST", "/customer/surplus/"+oid+"/claim", map[string]any{"id": ids[i], "qty": 1, "method": "card"}).Status
		}()
	}
	wg.Wait()
	won := 0
	for _, c := range codes {
		if c == 201 {
			won++
		}
	}
	var left int
	var charged int64
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT qty_left FROM surplus_offers`).Scan(&left)
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT coalesce(sum(amount_cents),0) FROM ledger_entries WHERE entry_type='surplus_sale'`).Scan(&charged)
	if won != 3 || left != 0 || charged != 2400 {
		t.Fatalf("oversell! won=%d left=%d charged=%d (codes %v)", won, left, charged, codes)
	}
	sold := custs[0]
	for i, c := range codes {
		if c == 201 {
			sold = custs[i]
			// replay of a successful claim returns the same code, no second charge
			r := custs[i].must("POST", "/customer/surplus/"+oid+"/claim", map[string]any{"id": ids[i], "qty": 1, "method": "card"}, 201)
			if r.Body["replayed"] != true {
				t.Fatalf("replay: %s", r.Raw)
			}
		}
	}
	// A failed card claim neither takes stock nor money.
	e2 := newEnv(t)
	rs2 := e2.setup("Surplus 2", "owner@surplus2.test")
	rs2.listOnMarket(t)
	o2 := rs2.owner.must("POST", "/surplus/offers", map[string]any{"branch_id": rs2.branchID, "title": "Bread", "original_cents": 1000, "price_cents": 400, "qty": 2,
		"pickup_from": now.Add(time.Hour).UTC().Format(time.RFC3339), "pickup_until": now.Add(5 * time.Hour).UTC().Format(time.RFC3339)}, 201)
	c2 := e2.customer("d@surplus2.test")
	c2.expectErr("POST", "/customer/surplus/"+str(o2.Body, "id")+"/claim", map[string]any{"id": uuid.NewString(), "qty": 1, "method": "card", "reference": "decline"}, 402, "payment_declined")
	var l2 int
	_ = e2.tu.Owner.QueryRow(t.Context(), `SELECT qty_left FROM surplus_offers`).Scan(&l2)
	if l2 != 2 {
		t.Fatalf("declined claim must not take stock: %d", l2)
	}
	// Per-customer cap.
	c2.must("POST", "/customer/surplus/"+str(o2.Body, "id")+"/claim", map[string]any{"id": uuid.NewString(), "qty": 2, "method": "card"}, 201)
	// Collect with the pickup code; wrong codes are rate limited; codes work once.
	myc := sold.must("GET", "/customer/surplus/claims", nil, 200)
	var claims []map[string]any
	_ = json.Unmarshal(myc.Raw, &claims)
	code := str(claims[0], "pickup_code")
	rs.cashier.expectErr("POST", "/surplus/collect", map[string]any{"code": "ZZZZZZ"}, 404, "not_found")
	rs.cashier.must("POST", "/surplus/collect", map[string]any{"code": strings.ToLower(code)}, 200)
	rs.cashier.expectErr("POST", "/surplus/collect", map[string]any{"code": code}, 404, "not_found")
	// Cancel > 1h before close: refund + stock returns. Another customer cannot cancel it.
	var other *client
	var otherClaim string
	for i, c := range codes {
		if c == 201 && custs[i] != sold {
			other = custs[i]
			var cl []map[string]any
			_ = json.Unmarshal(custs[i].must("GET", "/customer/surplus/claims", nil, 200).Raw, &cl)
			otherClaim = str(cl[0], "id")
			break
		}
	}
	sold.expectErr("POST", "/customer/surplus/claims/"+otherClaim+"/cancel", nil, 404, "not_found")
	r := other.must("POST", "/customer/surplus/claims/"+otherClaim+"/cancel", nil, 200)
	if num(r.Body, "refunded_cents") != 800 {
		t.Fatalf("cancel: %s", r.Raw)
	}
	other.must("POST", "/customer/surplus/claims/"+otherClaim+"/cancel", nil, 200) // idempotent
	var net int64
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT coalesce(sum(amount_cents),0) FROM ledger_entries WHERE entry_type IN ('surplus_sale','surplus_refund')`).Scan(&net)
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT qty_left FROM surplus_offers`).Scan(&left)
	if net != 1600 || left != 1 {
		t.Fatalf("after one refund: net=%d left=%d (want 1600 and 1)", net, left)
	}
	// Unclaimed-at-close claims are refunded by the expiry job.
	_, _ = e.tu.Owner.Exec(t.Context(), `UPDATE surplus_offers SET pickup_from=now()-interval '5 hours',pickup_until=now()-interval '2 hours'`)
	n, err := newApp(e).Market.ExpireClaims(t.Context())
	if err != nil || n != 1 {
		t.Fatalf("expire: n=%d err=%v", n, err)
	}
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT coalesce(sum(amount_cents),0) FROM ledger_entries WHERE entry_type IN ('surplus_sale','surplus_refund')`).Scan(&net)
	if net != 800 { // only the collected portion remains as revenue
		t.Fatalf("after expiry the merchant keeps only the collected claim: %d", net)
	}
	n, _ = newApp(e).Market.ExpireClaims(t.Context())
	if n != 0 {
		t.Fatal("expiry must be idempotent")
	}
	bare := e.setupBare("Bare Surplus", "owner@baresurplus.test")
	bare.owner.expectErr("GET", "/surplus/offers", nil, 402, "module_not_included")
}

func TestCateringDepositsAndRecruitmentPrivacy(t *testing.T) {
	e := newEnv(t)
	rs := e.setup("Event Cafe", "owner@event.test")
	rs.listOnMarket(t)
	cust := e.customer("host@event.test")
	pkg := rs.owner.must("POST", "/catering/packages", map[string]any{"name": "Buffet", "price_per_head_cents": 3500, "min_pax": 20, "max_pax": 100, "lead_days": 3}, 201)
	rs.owner.expectErr("POST", "/catering/packages", map[string]any{"name": "x"}, 400, "bad_request")
	g := &client{e: e}
	if len(jsonArr(g.must("GET", "/public/restaurants/"+rs.branchID+"/catering", nil, 200).Raw)) != 1 {
		t.Fatal("public packages")
	}
	ev := time.Now().AddDate(0, 0, 20).UTC().Format(time.RFC3339)
	req := func(body map[string]any, want int) resp {
		b := map[string]any{"branch_id": rs.branchID, "kind": "catering", "event_at": ev, "pax": 40, "contact_name": "Mei", "contact_phone": "012", "package_id": str(pkg.Body, "id")}
		for k, v := range body {
			b[k] = v
		}
		return cust.must("POST", "/customer/catering/requests", b, want)
	}
	cust.expectErr("POST", "/customer/catering/requests", map[string]any{"branch_id": rs.branchID, "kind": "catering", "event_at": time.Now().Add(2 * time.Hour).UTC().Format(time.RFC3339), "pax": 40, "contact_name": "M", "contact_phone": "1"}, 400, "bad_request")
	cust.expectErr("POST", "/customer/catering/requests", map[string]any{"branch_id": rs.branchID, "kind": "catering", "event_at": ev, "pax": 5, "contact_name": "M", "contact_phone": "1", "package_id": str(pkg.Body, "id")}, 400, "bad_request")
	r := req(nil, 201)
	if num(r.Body, "quote_cents") != 3500*40 || str(r.Body, "status") != "quoted" {
		t.Fatalf("package request must be auto-quoted: %s", r.Raw)
	}
	rid := str(r.Body, "id")
	// Deposit: owner sets 30% (for package quote they were auto-quoted with deposit 0) -> re-quote with deposit.
	rs.owner.expectErr("POST", "/catering/requests/"+rid+"/quote", map[string]any{"quote_cents": 140000, "deposit_cents": 200000}, 400, "bad_request")
	rs.owner.must("POST", "/catering/requests/"+rid+"/quote", map[string]any{"quote_cents": 140000, "deposit_cents": 42000}, 200)
	e.customer("stranger@event.test").expectErr("POST", "/customer/catering/requests/"+rid+"/accept", map[string]any{"method": "card"}, 404, "not_found")
	cust.expectErr("POST", "/customer/catering/requests/"+rid+"/accept", map[string]any{"method": "card", "reference": "decline"}, 402, "payment_declined")
	cust.expectErr("POST", "/customer/catering/requests/"+rid+"/accept", map[string]any{"method": "cash"}, 400, "bad_request")
	cust.must("POST", "/customer/catering/requests/"+rid+"/accept", map[string]any{"method": "card"}, 200)
	cust.must("POST", "/customer/catering/requests/"+rid+"/accept", map[string]any{"method": "card"}, 200) // idempotent: no second charge
	var held int64
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT coalesce(sum(amount_cents),0) FROM ledger_entries WHERE entry_type='catering_deposit'`).Scan(&held)
	if held != 42000 {
		t.Fatalf("deposit charged %d, want exactly 42000", held)
	}
	// Cancelling 20 days out refunds the deposit; replays do not double refund.
	cust.must("POST", "/customer/catering/requests/"+rid+"/cancel", nil, 200)
	cust.must("POST", "/customer/catering/requests/"+rid+"/cancel", nil, 200)
	var net int64
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT coalesce(sum(amount_cents),0) FROM ledger_entries WHERE entry_type IN ('catering_deposit','catering_refund')`).Scan(&net)
	if net != 0 {
		t.Fatalf("deposit must net to zero after an early cancellation: %d", net)
	}
	// Late cancellation (3 days out) forfeits the deposit.
	soon := time.Now().AddDate(0, 0, 4).UTC().Format(time.RFC3339)
	r2 := cust.must("POST", "/customer/catering/requests", map[string]any{"branch_id": rs.branchID, "kind": "event", "event_at": soon, "pax": 30, "contact_name": "M", "contact_phone": "1"}, 201)
	rid2 := str(r2.Body, "id")
	if str(r2.Body, "status") != "requested" {
		t.Fatalf("custom events need a human quote: %s", r2.Raw)
	}
	cust.expectErr("POST", "/customer/catering/requests/"+rid2+"/accept", map[string]any{"method": "card"}, 409, "not_quoted")
	rs.owner.must("POST", "/catering/requests/"+rid2+"/quote", map[string]any{"quote_cents": 90000, "deposit_cents": 20000}, 200)
	cust.must("POST", "/customer/catering/requests/"+rid2+"/accept", map[string]any{"method": "card"}, 200)
	cust.must("POST", "/customer/catering/requests/"+rid2+"/cancel", nil, 200)
	var dst string
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT deposit_status FROM catering_requests WHERE id=$1`, rid2).Scan(&dst)
	if dst != "forfeited" {
		t.Fatalf("late cancellation must forfeit the deposit, got %s", dst)
	}
	// Restaurant declining always refunds.
	r3 := cust.must("POST", "/customer/catering/requests", map[string]any{"branch_id": rs.branchID, "kind": "event", "event_at": soon, "pax": 30, "contact_name": "M", "contact_phone": "1"}, 201)
	rid3 := str(r3.Body, "id")
	rs.owner.must("POST", "/catering/requests/"+rid3+"/quote", map[string]any{"quote_cents": 90000, "deposit_cents": 20000}, 200)
	cust.must("POST", "/customer/catering/requests/"+rid3+"/accept", map[string]any{"method": "card"}, 200)
	rs.owner.must("POST", "/catering/requests/"+rid3+"/decline", nil, 200)
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT deposit_status FROM catering_requests WHERE id=$1`, rid3).Scan(&dst)
	if dst != "refunded" {
		t.Fatalf("restaurant decline must refund: %s", dst)
	}
	// Other restaurants never see these requests.
	other := e.setup("Other Event", "owner@otherevent.test")
	if len(jsonArr(other.owner.must("GET", "/catering/requests", nil, 200).Raw)) != 0 {
		t.Fatal("catering requests leaked across tenants")
	}

	// ---- recruitment ----
	job := rs.owner.must("POST", "/jobs", map[string]any{"title": "Barista", "description": "Full-time barista", "pay_min_cents": 200000, "pay_max_cents": 300000}, 201)
	jid := str(job.Body, "id")
	rs.owner.expectErr("POST", "/jobs", map[string]any{"title": "x", "pay_min_cents": 5, "pay_max_cents": 1}, 400, "bad_request")
	pj := g.must("GET", "/public/jobs?q=barista", nil, 200)
	if len(jsonArr(pj.Raw)) != 1 || strings.Contains(string(pj.Raw), "applications") {
		t.Fatalf("public jobs: %s", pj.Raw)
	}
	g.expectErr("POST", "/public/jobs/"+jid+"/apply", map[string]any{"name": "Ali", "email": "not-an-email"}, 400, "bad_request")
	ap := g.must("POST", "/public/jobs/"+jid+"/apply", map[string]any{"name": "Ali", "email": "Ali@Mail.test", "phone": "011", "message": "I love coffee"}, 201)
	g.expectErr("POST", "/public/jobs/"+jid+"/apply", map[string]any{"name": "Ali", "email": "ali@mail.test"}, 409, "already_applied")
	apps := rs.owner.must("GET", "/jobs/"+jid+"/applications", nil, 200)
	if !strings.Contains(string(apps.Raw), "ali@mail.test") {
		t.Fatalf("owner must see applicant: %s", apps.Raw)
	}
	var list []map[string]any
	_ = json.Unmarshal(apps.Raw, &list)
	rs.owner.must("POST", "/applications/"+str(list[0], "id")+"/status", map[string]any{"status": "shortlisted"}, 200)
	rs.owner.expectErr("POST", "/applications/"+str(list[0], "id")+"/status", map[string]any{"status": "new"}, 400, "bad_request")
	// Another restaurant never sees applicants; withdrawing erases the personal message.
	if len(jsonArr(other.owner.must("GET", "/jobs", nil, 200).Raw)) != 0 {
		t.Fatal("jobs leaked")
	}
	other.owner.expectErr("GET", "/jobs/"+jid+"/applications", nil, 200, "")
	if r := other.owner.must("GET", "/jobs/"+jid+"/applications", nil, 200); strings.Contains(string(r.Raw), "ali@mail.test") {
		t.Fatal("applicant data leaked to another restaurant")
	}
	g.must("POST", "/public/applications/"+str(ap.Body, "withdraw_token")+"/withdraw", nil, 200)
	var msg string
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT message FROM job_applications`).Scan(&msg)
	if msg != "" {
		t.Fatal("withdrawn application must erase the personal message")
	}
	rs.owner.must("POST", "/jobs/"+jid+"/close", nil, 200)
	g.expectErr("POST", "/public/jobs/"+jid+"/apply", map[string]any{"name": "Bo", "email": "bo@mail.test"}, 404, "not_found")
}

func TestProcurementMarketplaceVendorsStockAndIsolation(t *testing.T) {
	e := newEnv(t)
	adm := e.admin()
	rs := e.setup("Buyer Cafe", "owner@buyer.test")
	other := e.setup("Other Buyer", "owner@otherbuyer.test")
	// A vendor registers (as a normal user), is pending until the platform approves.
	vend := &client{e: e}
	vend.must("POST", "/auth/signup", map[string]any{"merchant_name": "Vendor Co", "owner_name": "Vee", "email": "vee@vendor.test", "password": "password123"}, 201)
	lr := vend.must("POST", "/auth/login", map[string]any{"email": "vee@vendor.test", "password": "password123"}, 200)
	vend.token = str(obj(lr.Body, "tokens"), "access_token")
	vend.expectErr("POST", "/vendor/listings", map[string]any{"title": "Beans", "price_cents": 100}, 403, "forbidden")
	v := vend.must("POST", "/vendor/register", map[string]any{"name": "Beans Ltd", "kind": "supplier", "contact_email": "vee@vendor.test"}, 201)
	vend.expectErr("POST", "/vendor/listings", map[string]any{"title": "Beans", "price_cents": 100}, 403, "forbidden") // still pending
	rs.owner.expectErr("POST", "/admin/vendors/"+str(v.Body, "id")+"/status", map[string]any{"status": "approved"}, 403, "forbidden")
	adm.must("POST", "/admin/vendors/"+str(v.Body, "id")+"/status", map[string]any{"status": "approved"}, 200)
	l1 := vend.must("POST", "/vendor/listings", map[string]any{"title": "Arabica beans 1kg", "category": "coffee", "unit": "kg", "price_cents": 6500, "min_qty": 2, "stock_qty": 10}, 201)
	lid := str(l1.Body, "id")
	// Restaurants browse approved listings only.
	bl := rs.owner.must("GET", "/procurement/listings?category=coffee", nil, 200)
	if len(jsonArr(bl.Raw)) != 1 {
		t.Fatalf("browse: %s", bl.Raw)
	}
	po := uuid.NewString()
	rs.owner.expectErr("POST", "/procurement/orders", map[string]any{"id": po, "lines": []any{map[string]any{"listing_id": lid, "qty": 1}}}, 400, "bad_request") // below MOQ
	rs.owner.expectErr("POST", "/procurement/orders", map[string]any{"id": po, "lines": []any{map[string]any{"listing_id": lid, "qty": 50}}}, 409, "out_of_stock")
	r := rs.owner.must("POST", "/procurement/orders", map[string]any{"id": po, "lines": []any{map[string]any{"listing_id": lid, "qty": 4}}}, 201)
	if num(r.Body, "total_cents") != 26000 {
		t.Fatalf("po: %s", r.Raw)
	}
	rs.owner.must("POST", "/procurement/orders", map[string]any{"id": po, "lines": []any{map[string]any{"listing_id": lid, "qty": 4}}}, 201) // idempotent
	var n int
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT count(*) FROM purchase_orders`).Scan(&n)
	if n != 1 {
		t.Fatalf("duplicate POs: %d", n)
	}
	// Price snapshot: a later price change does not alter the order.
	vend.must("PATCH", "/vendor/listings/"+lid, map[string]any{"price_cents": 9999}, 200)
	mine := rs.owner.must("GET", "/procurement/orders", nil, 200)
	if !strings.Contains(string(mine.Raw), `"unit_price_cents":6500`) || !strings.Contains(string(mine.Raw), "Beans Ltd") {
		t.Fatalf("price must be snapshotted: %s", mine.Raw)
	}
	// Vendors see their orders; other restaurants' POs and the vendor's other tenants never cross.
	vo := vend.must("GET", "/vendor/orders", nil, 200)
	if !strings.Contains(string(vo.Raw), "Buyer Cafe") || len(jsonArr(vo.Raw)) != 1 {
		t.Fatalf("vendor orders: %s", vo.Raw)
	}
	if len(jsonArr(other.owner.must("GET", "/procurement/orders", nil, 200).Raw)) != 0 {
		t.Fatal("purchase orders leaked across tenants")
	}
	other.owner.expectErr("POST", "/procurement/orders/"+po+"/cancel", nil, 404, "not_found")
	// Accepting reserves stock exactly once; competing orders cannot oversell.
	po2 := uuid.NewString()
	other.owner.must("POST", "/procurement/orders", map[string]any{"id": po2, "lines": []any{map[string]any{"listing_id": lid, "qty": 8}}}, 201)
	vend.must("POST", "/vendor/orders/"+po+"/status", map[string]any{"status": "accepted"}, 200)
	vend.must("POST", "/vendor/orders/"+po+"/status", map[string]any{"status": "accepted"}, 200) // idempotent
	vend.expectErr("POST", "/vendor/orders/"+po2+"/status", map[string]any{"status": "accepted"}, 409, "out_of_stock")
	var stock int
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT stock_qty FROM vendor_listings`).Scan(&stock)
	if stock != 6 {
		t.Fatalf("stock %d, want 6 (10 - 4 once)", stock)
	}
	vend.expectErr("POST", "/vendor/orders/"+po+"/status", map[string]any{"status": "delivered"}, 409, "invalid_transition")
	rs.owner.expectErr("POST", "/procurement/orders/"+po+"/cancel", nil, 409, "not_cancellable")
	vend.expectErr("POST", "/vendor/orders/"+po2+"/status", map[string]any{"status": "shipped"}, 409, "invalid_transition")
	vend.must("POST", "/vendor/orders/"+po+"/status", map[string]any{"status": "shipped"}, 200)
	rs.owner.expectErr("POST", "/procurement/orders/"+po2+"/receive", map[string]any{}, 404, "not_found") // po2 belongs to another restaurant
	other.owner.expectErr("POST", "/procurement/orders/"+po2+"/receive", map[string]any{}, 409, "not_delivered")
	// Receiving into inventory is idempotent.
	ing := str(rs.owner.must("POST", "/inventory/ingredients", map[string]any{"name": "Beans", "unit": "kg"}, 201).Body, "id")
	rcv := map[string]any{"branch_id": rs.branchID, "stock": []any{map[string]any{"title": "Arabica", "ingredient_id": ing, "qty": 4}}}
	rs.owner.must("POST", "/procurement/orders/"+po+"/receive", rcv, 200)
	rs.owner.must("POST", "/procurement/orders/"+po+"/receive", rcv, 200)
	var qty float64
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT qty FROM stock_levels WHERE ingredient_id=$1`, ing).Scan(&qty)
	if qty != 4 {
		t.Fatalf("stock received %v, want 4 (replay must not double-add)", qty)
	}
	// Another vendor cannot touch this vendor's listings; suspended vendors vanish from browse.
	v2 := &client{e: e}
	v2.must("POST", "/auth/signup", map[string]any{"merchant_name": "V2", "owner_name": "V", "email": "v2@vendor.test", "password": "password123"}, 201)
	l2 := v2.must("POST", "/auth/login", map[string]any{"email": "v2@vendor.test", "password": "password123"}, 200)
	v2.token = str(obj(l2.Body, "tokens"), "access_token")
	vv := v2.must("POST", "/vendor/register", map[string]any{"name": "Rival", "kind": "equipment", "contact_email": "v2@vendor.test"}, 201)
	adm.must("POST", "/admin/vendors/"+str(vv.Body, "id")+"/status", map[string]any{"status": "approved"}, 200)
	v2.expectErr("PATCH", "/vendor/listings/"+lid, map[string]any{"price_cents": 1}, 404, "not_found")
	v2.expectErr("POST", "/vendor/orders/"+po+"/status", map[string]any{"status": "delivered"}, 404, "not_found")
	adm.must("POST", "/admin/vendors/"+str(v.Body, "id")+"/status", map[string]any{"status": "suspended"}, 200)
	if len(jsonArr(rs.owner.must("GET", "/procurement/listings", nil, 200).Raw)) != 0 {
		t.Fatal("suspended vendor listings must disappear")
	}
	bare := e.setupBare("Bare Buyer", "owner@barebuyer.test")
	bare.owner.expectErr("GET", "/procurement/listings", nil, 402, "module_not_included")
}

func TestWhiteLabelBrandingAndDeploymentMode(t *testing.T) {
	e := newEnv(t)
	adm := e.admin()
	rs := e.setup("Brand Cafe", "owner@brand.test")
	g := &client{e: e}
	d := rs.owner.must("GET", "/branding", nil, 200)
	if str(d.Body, "deployment_mode") != "shared" {
		t.Fatalf("default mode: %s", d.Raw)
	}
	rs.owner.expectErr("PUT", "/branding", map[string]any{"app_name": "Brand", "primary_colour": "red"}, 400, "bad_request")
	rs.owner.expectErr("PUT", "/branding", map[string]any{"primary_colour": "#112233", "logo_url": "http://insecure/x.png"}, 400, "bad_request")
	rs.owner.expectErr("PUT", "/branding", map[string]any{"primary_colour": "#112233", "hide_platform_brand": true}, 402, "white_label_required")
	rs.owner.must("PUT", "/branding", map[string]any{"app_name": "Brand Bites", "primary_colour": "#112233", "logo_url": "https://cdn.example/logo.png", "support_email": "help@brand.test"}, 200)
	var slug string
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT slug FROM merchants WHERE id=$1`, rs.merchantID).Scan(&slug)
	pb := g.must("GET", "/public/branding/"+slug, nil, 200)
	if str(pb.Body, "app_name") != "Brand Bites" || str(pb.Body, "primary_colour") != "#112233" {
		t.Fatalf("public branding: %s", pb.Raw)
	}
	g.expectErr("GET", "/public/branding/nope", nil, 404, "not_found")
	rs.owner.expectErr("POST", "/admin/merchants/"+rs.merchantID+"/deployment", map[string]any{"mode": "white_label"}, 403, "forbidden")
	adm.expectErr("POST", "/admin/merchants/"+rs.merchantID+"/deployment", map[string]any{"mode": "weird"}, 400, "bad_request")
	adm.must("POST", "/admin/merchants/"+rs.merchantID+"/deployment", map[string]any{"mode": "white_label"}, 200)
	rs.owner.must("PUT", "/branding", map[string]any{"app_name": "Brand Bites", "primary_colour": "#112233", "hide_platform_brand": true}, 200)
	if pb := g.must("GET", "/public/branding/"+slug, nil, 200); pb.Body["hide_platform_brand"] != true {
		t.Fatalf("white-label brand hiding: %s", pb.Raw)
	}
	// Dropping the white-label agreement re-shows the platform brand.
	adm.must("POST", "/admin/merchants/"+rs.merchantID+"/deployment", map[string]any{"mode": "shared"}, 200)
	if pb := g.must("GET", "/public/branding/"+slug, nil, 200); pb.Body["hide_platform_brand"] == true {
		t.Fatalf("brand must be shown again: %s", pb.Raw)
	}
}

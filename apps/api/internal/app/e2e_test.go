package app_test

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/dinevo/restaurant-os/api/internal/app"
	"github.com/dinevo/restaurant-os/api/internal/clock"
	"github.com/dinevo/restaurant-os/api/internal/config"
	"github.com/dinevo/restaurant-os/api/internal/testutil"
)

func TestMain(m *testing.M) {
	code := m.Run()
	testutil.Stop()
	os.Exit(code)
}

type env struct {
	t   *testing.T
	srv *httptest.Server
	tu  *testutil.Env
}

func newEnv(t *testing.T) *env {
	tu := testutil.New(t)
	cfg := config.Config{JWTSecret: "test-secret-test-secret-test-secret-123", AccessTTL: time.Hour, RefreshTTL: 24 * time.Hour, AutoApprove: true}
	a := app.New(cfg, tu.DB, true)
	srv := httptest.NewServer(a.Handler)
	t.Cleanup(srv.Close)
	return &env{t: t, srv: srv, tu: tu}
}

type client struct {
	e     *env
	token string
}

type resp struct {
	Status int
	Body   map[string]any
	Raw    []byte
}

func (c *client) do(method, path string, body any) resp {
	c.e.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, c.e.srv.URL+"/v1"+path, rd)
	req.Header.Set("Content-Type", "application/json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		c.e.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	var m map[string]any
	_ = json.Unmarshal(raw, &m)
	return resp{res.StatusCode, m, raw}
}

func (c *client) must(method, path string, body any, want int) resp {
	c.e.t.Helper()
	r := c.do(method, path, body)
	if r.Status != want {
		c.e.t.Fatalf("%s %s: status %d want %d: %s", method, path, r.Status, want, r.Raw)
	}
	return r
}

func (c *client) expectErr(method, path string, body any, status int, code string) {
	c.e.t.Helper()
	r := c.do(method, path, body)
	if r.Status != status {
		c.e.t.Fatalf("%s %s: status %d want %d: %s", method, path, r.Status, status, r.Raw)
	}
	if code != "" {
		er, _ := r.Body["error"].(map[string]any)
		if er["code"] != code {
			c.e.t.Fatalf("%s %s: code %v want %s", method, path, er["code"], code)
		}
	}
}

func str(m map[string]any, k string) string { s, _ := m[k].(string); return s }
func num(m map[string]any, k string) int64  { f, _ := m[k].(float64); return int64(f) }
func obj(m map[string]any, k string) map[string]any {
	o, _ := m[k].(map[string]any)
	return o
}
func arr(m map[string]any, k string) []any { a, _ := m[k].([]any); return a }

// restaurant holds one fully-set-up merchant.
type restaurant struct {
	owner, cashier, kitchen *client
	merchantID, branchID    string
	latte, toast, tea       string // item ids
	slug                    string
	table                   string
	cashierMembership       string
}

func (e *env) signup(name, email string) (*client, string) {
	c := &client{e: e}
	c.must("POST", "/auth/signup", map[string]any{"merchant_name": name, "owner_name": "Owner", "email": email, "password": "password123"}, 201)
	r := c.must("POST", "/auth/login", map[string]any{"email": email, "password": "password123"}, 200)
	c.token = str(obj(r.Body, "tokens"), "access_token")
	me := c.must("GET", "/auth/me", nil, 200)
	return c, str(me.Body, "merchant_id")
}

// setup creates a merchant with every add-on enabled (most tests exercise features, not billing).
func (e *env) setup(name, email string) *restaurant {
	rs := e.setupBare(name, email)
	_, err := e.tu.Owner.Exec(context.Background(), `INSERT INTO merchant_addons(merchant_id,addon_code) SELECT $1,code FROM addons`, rs.merchantID)
	if err != nil {
		e.t.Fatal(err)
	}
	return rs
}

// setupBare is a merchant on the Starter plan with no add-ons.
func (e *env) setupBare(name, email string) *restaurant {
	owner, mid := e.signup(name, email)
	rs := &restaurant{owner: owner, merchantID: mid}
	br := owner.must("GET", "/branches", nil, 200)
	var branches []any
	_ = json.Unmarshal(br.Raw, &branches)
	rs.branchID = str(branches[0].(map[string]any), "id")
	owner.must("PATCH", "/branches/"+rs.branchID, map[string]any{"tax_rate_bps": 600, "service_charge_bps": 1000, "rounding_enabled": true}, 200)
	m := owner.must("GET", "/merchant", nil, 200)
	rs.slug = str(m.Body, "slug")
	st := owner.must("POST", "/branches/"+rs.branchID+"/stations", map[string]any{"name": "Bar"}, 201)
	station := str(st.Body, "id")
	tb := owner.must("POST", "/branches/"+rs.branchID+"/tables", map[string]any{"name": "T1", "seats": 4}, 201)
	rs.table = str(tb.Body, "id")
	cat := owner.must("POST", "/menu/categories", map[string]any{"name": "Drinks"}, 201)
	mk := func(n string, p int64, stn any) string {
		r := owner.must("POST", "/menu/items", map[string]any{"name": n, "base_price_cents": p, "category_id": str(cat.Body, "id"), "station_id": stn}, 201)
		return str(r.Body, "id")
	}
	rs.latte = mk("Latte", 1000, station)
	rs.toast = mk("Kaya Toast", 650, nil)
	rs.tea = mk("Teh Tarik", 400, nil)
	// staff
	cr := owner.must("POST", "/staff", map[string]any{"name": "Cara", "email": "cara-" + email, "password": "password123", "role": "cashier", "staff_code": "C1", "pin": "1234"}, 201)
	rs.cashierMembership = str(cr.Body, "membership_id")
	owner.must("POST", "/staff", map[string]any{"name": "Ken", "email": "ken-" + email, "password": "password123", "role": "kitchen", "staff_code": "K1", "pin": "4321"}, 201)
	rs.cashier = e.pin(rs.slug, "C1", "1234")
	rs.kitchen = e.pin(rs.slug, "K1", "4321")
	return rs
}

func (e *env) pin(slug, code, pin string) *client {
	c := &client{e: e}
	r := c.must("POST", "/auth/pin-login", map[string]any{"merchant": slug, "staff_code": code, "pin": pin}, 200)
	c.token = str(obj(r.Body, "tokens"), "access_token")
	return c
}

func line(item string, qty int) map[string]any {
	return map[string]any{"id": uuid.NewString(), "item_id": item, "qty": qty}
}

func TestFullServiceFlow(t *testing.T) {
	e := newEnv(t)
	rs := e.setup("Kopi Corner", "owner@kopi.test")
	cash, kitchen, owner := rs.cashier, rs.kitchen, rs.owner

	// Cashier cannot manage menu or see reports.
	cash.expectErr("POST", "/menu/items", map[string]any{"name": "x", "base_price_cents": 1}, 403, "forbidden")
	cash.expectErr("GET", "/reports/sales", nil, 403, "forbidden")

	// Open shift with a float.
	sh := cash.must("POST", "/branches/"+rs.branchID+"/shifts", map[string]any{"opening_float_cents": 10000}, 201)
	shiftID := str(sh.Body, "id")

	// Create + place an order. 2 lattes + 1 toast = 2650; svc 10% = 265; tax 6% of 2915 = 175 (174.9); total 3090.
	oid := uuid.NewString()
	body := map[string]any{"id": oid, "branch_id": rs.branchID, "type": "dine_in", "table_id": rs.table, "place": true,
		"lines": []any{line(rs.latte, 2), line(rs.toast, 1)}}
	r := cash.must("POST", "/orders", body, 201)
	if num(r.Body, "subtotal_cents") != 2650 || num(r.Body, "service_charge_cents") != 265 || num(r.Body, "tax_cents") != 175 || num(r.Body, "total_cents") != 3090 {
		t.Fatalf("totals wrong: %s", r.Raw)
	}
	if str(r.Body, "status") != "placed" || num(r.Body, "order_no") != 1 {
		t.Fatalf("expected placed #1: %s", r.Raw)
	}
	// Retry of the exact same create is idempotent: same order, no new number.
	r2 := cash.must("POST", "/orders", body, 201)
	if str(r2.Body, "id") != oid || num(r2.Body, "order_no") != 1 {
		t.Fatalf("idempotent create broken: %s", r2.Raw)
	}
	var cnt int
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT count(*) FROM orders`).Scan(&cnt)
	if cnt != 1 {
		t.Fatalf("duplicate order rows: %d", cnt)
	}

	// KDS: kitchen sees the ticket with 3 lines (2 distinct), can bump.
	kb := kitchen.must("GET", "/branches/"+rs.branchID+"/kds", nil, 200)
	var tickets []map[string]any
	_ = json.Unmarshal(kb.Raw, &tickets)
	if len(tickets) != 1 || len(tickets[0]["lines"].([]any)) != 2 {
		t.Fatalf("kds board wrong: %s", kb.Raw)
	}
	lines := tickets[0]["lines"].([]any)
	for _, l := range lines {
		lid := str(l.(map[string]any), "id")
		kitchen.must("POST", "/orders/"+oid+"/lines/"+lid+"/status", map[string]any{"status": "preparing"}, 200)
	}
	for _, l := range lines {
		lid := str(l.(map[string]any), "id")
		r = kitchen.must("POST", "/orders/"+oid+"/lines/"+lid+"/status", map[string]any{"status": "ready"}, 200)
	}
	if str(r.Body, "status") != "ready" {
		t.Fatalf("order should be ready: %s", r.Raw)
	}
	// Kitchen cannot take payments.
	kitchen.expectErr("POST", "/orders/"+oid+"/payments", map[string]any{"id": uuid.NewString(), "method": "cash", "amount_cents": 3090}, 403, "forbidden")

	// Cannot complete unpaid.
	cash.expectErr("POST", "/orders/"+oid+"/status", map[string]any{"status": "completed"}, 409, "unpaid")

	// Partial cash payment, then card (mock) for the rest. Retry of a payment is safe.
	p1 := uuid.NewString()
	pay1 := map[string]any{"id": p1, "method": "cash", "amount_cents": 1000, "tendered_cents": 2000}
	r = cash.must("POST", "/orders/"+oid+"/payments", pay1, 200)
	if num(obj(r.Body, "payment"), "change_cents") != 1000 || num(obj(r.Body, "order"), "paid_cents") != 1000 {
		t.Fatalf("cash payment wrong: %s", r.Raw)
	}
	r = cash.must("POST", "/orders/"+oid+"/payments", pay1, 200) // replay
	if num(obj(r.Body, "order"), "paid_cents") != 1000 {
		t.Fatalf("replayed payment double counted: %s", r.Raw)
	}
	cash.expectErr("POST", "/orders/"+oid+"/payments", map[string]any{"id": uuid.NewString(), "method": "cash", "amount_cents": 99999}, 409, "overpayment")
	// Declined card leaves the order unpaid and records a failed attempt.
	r = cash.must("POST", "/orders/"+oid+"/payments", map[string]any{"id": uuid.NewString(), "method": "card", "amount_cents": 2090, "reference": "decline"}, 200)
	if str(obj(r.Body, "payment"), "status") != "failed" || num(obj(r.Body, "order"), "paid_cents") != 1000 {
		t.Fatalf("declined card handled wrong: %s", r.Raw)
	}
	// Provider outage: nothing recorded.
	cash.expectErr("POST", "/orders/"+oid+"/payments", map[string]any{"id": uuid.NewString(), "method": "card", "amount_cents": 2090, "reference": "error"}, 502, "provider_unavailable")
	p2 := uuid.NewString()
	r = cash.must("POST", "/orders/"+oid+"/payments", map[string]any{"id": p2, "method": "card", "amount_cents": 2090}, 200)
	o := obj(r.Body, "order")
	if num(o, "paid_cents") != 3090 || num(o, "balance_cents") != 0 {
		t.Fatalf("not fully paid: %s", r.Raw)
	}
	// Mark served -> auto completes because paid.
	r = cash.must("POST", "/orders/"+oid+"/status", map[string]any{"status": "served"}, 200)
	if str(r.Body, "status") != "completed" {
		t.Fatalf("expected completed: %s", r.Raw)
	}

	// Refunds: cashier cannot; owner can, bounded by remaining.
	cash.expectErr("POST", "/payments/"+p1+"/refunds", map[string]any{"id": uuid.NewString(), "amount_cents": 500, "reason": "x"}, 403, "forbidden")
	owner.must("POST", "/branches/"+rs.branchID+"/shifts", map[string]any{"opening_float_cents": 0}, 201)
	owner.expectErr("POST", "/payments/"+p1+"/refunds", map[string]any{"id": uuid.NewString(), "amount_cents": 500}, 400, "bad_request") // reason required
	owner.expectErr("POST", "/payments/"+p1+"/refunds", map[string]any{"id": uuid.NewString(), "amount_cents": 1500, "reason": "x"}, 409, "refund_too_large")
	rf := uuid.NewString()
	rbody := map[string]any{"id": rf, "amount_cents": 400, "reason": "wrong item"}
	r = owner.must("POST", "/payments/"+p1+"/refunds", rbody, 200)
	owner.must("POST", "/payments/"+p1+"/refunds", rbody, 200) // idempotent replay
	if num(obj(r.Body, "order"), "refunded_cents") != 400 {
		t.Fatalf("refund not applied once: %s", r.Raw)
	}
	r = cash.must("GET", "/orders/"+oid, nil, 200)
	if num(r.Body, "refunded_cents") != 400 {
		t.Fatalf("replayed refund double counted: %s", r.Raw)
	}

	// Ledger is append-only and matches: +1000 +2090 -400 = 2690.
	var sum int64
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT sum(amount_cents) FROM ledger_entries`).Scan(&sum)
	if sum != 2690 {
		t.Fatalf("ledger sum %d want 2690", sum)
	}
	if _, err := e.tu.DB.Platform.Exec(t.Context(), `UPDATE ledger_entries SET amount_cents=1`); err == nil {
		t.Fatal("ledger must be immutable")
	}

	// Close the cashier's shift: expected cash = float 10000 + 1000 cash sale (refund was booked on the owner's shift).
	r = cash.must("POST", "/shifts/"+shiftID+"/close", map[string]any{"counted_cash_cents": 10900, "note": "short 1.00"}, 200)
	sh2 := obj(r.Body, "shift")
	if num(sh2, "expected_cash_cents") != 11000 || num(sh2, "variance_cents") != -100 || str(sh2, "status") != "closed" {
		t.Fatalf("shift reconciliation wrong: %s", r.Raw)
	}

	// Reports match the ledger: net = paid - refunded.
	today := clock.Today()
	r = owner.must("GET", "/reports/sales?from="+today+"&to="+today, nil, 200)
	var rows []map[string]any
	_ = json.Unmarshal(r.Raw, &rows)
	if len(rows) != 1 || num(rows[0], "net_cents") != 2690 || num(rows[0], "total_cents") != 3090 {
		t.Fatalf("sales report wrong: %s", r.Raw)
	}
	// Receipt renders.
	rec := cash.do("GET", "/orders/"+oid+"/receipt", nil)
	if rec.Status != 200 || !bytes.Contains(rec.Raw, []byte("TOTAL")) || !bytes.Contains(rec.Raw, []byte("30.90")) {
		t.Fatalf("receipt wrong: %s", rec.Raw)
	}
	// Audit trail has the refund.
	r = owner.must("GET", "/audit", nil, 200)
	var audit []map[string]any
	_ = json.Unmarshal(r.Raw, &audit)
	found := false
	for _, a := range audit {
		if a["action"] == "payment.refund" {
			found = true
		}
	}
	if !found {
		t.Fatal("refund missing from audit log")
	}
}

func TestOrderRulesAndStateMachine(t *testing.T) {
	e := newEnv(t)
	rs := e.setup("Rules Cafe", "owner@rules.test")
	cash, owner := rs.cashier, rs.owner

	mk := func(place bool, lines ...any) string {
		id := uuid.NewString()
		cash.must("POST", "/orders", map[string]any{"id": id, "branch_id": rs.branchID, "type": "takeaway", "place": place, "lines": lines}, 201)
		return id
	}
	// Empty order cannot be placed.
	id := mk(false)
	cash.expectErr("POST", "/orders/"+id+"/place", nil, 400, "bad_request")
	// Unknown item rejected, expected-price mismatch rejected.
	cash.expectErr("POST", "/orders", map[string]any{"id": uuid.NewString(), "branch_id": rs.branchID, "type": "takeaway", "lines": []any{line(uuid.NewString(), 1)}}, 400, "bad_request")
	stale := line(rs.latte, 1)
	stale["expected_unit_price_cents"] = 900
	cash.expectErr("POST", "/orders", map[string]any{"id": uuid.NewString(), "branch_id": rs.branchID, "type": "takeaway", "lines": []any{stale}}, 409, "price_changed")
	// Client cannot set its own price: unknown field rejected.
	bad := line(rs.latte, 1)
	bad["unit_price_cents"] = 1
	cash.expectErr("POST", "/orders", map[string]any{"id": uuid.NewString(), "branch_id": rs.branchID, "type": "takeaway", "lines": []any{bad}}, 400, "bad_request")

	// Branch availability: 86'd item cannot be ordered.
	owner.must("PUT", "/branches/"+rs.branchID+"/menu/items/"+rs.tea, map[string]any{"available": false}, 200)
	cash.expectErr("POST", "/orders", map[string]any{"id": uuid.NewString(), "branch_id": rs.branchID, "type": "takeaway", "lines": []any{line(rs.tea, 1)}}, 409, "item_unavailable")
	// Branch price override applies.
	owner.must("PUT", "/branches/"+rs.branchID+"/menu/items/"+rs.toast, map[string]any{"price_cents": 700, "available": true}, 200)
	id = mk(true, line(rs.toast, 1))
	r := cash.must("GET", "/orders/"+id, nil, 200)
	if num(r.Body, "subtotal_cents") != 700 {
		t.Fatalf("branch price not applied: %s", r.Raw)
	}
	// Sequential numbers.
	id2 := mk(true, line(rs.latte, 1))
	r = cash.must("GET", "/orders/"+id2, nil, 200)
	if num(r.Body, "order_no") != 2 {
		t.Fatalf("order numbers: %s", r.Raw)
	}
	// Illegal transitions.
	cash.expectErr("POST", "/orders/"+id+"/status", map[string]any{"status": "draft"}, 409, "invalid_transition")
	// Voiding a placed order needs permission + reason; cashier lacks permission.
	cash.expectErr("POST", "/orders/"+id+"/status", map[string]any{"status": "void", "reason": "oops"}, 403, "forbidden")
	owner.expectErr("POST", "/orders/"+id+"/status", map[string]any{"status": "void"}, 400, "bad_request")
	r = owner.must("POST", "/orders/"+id+"/status", map[string]any{"status": "void", "reason": "customer left"}, 200)
	if str(r.Body, "status") != "void" {
		t.Fatalf("not voided: %s", r.Raw)
	}
	// Closed order: no more lines, no payments.
	cash.expectErr("POST", "/orders/"+id+"/lines", map[string]any{"lines": []any{line(rs.latte, 1)}}, 409, "order_closed")
	cash.expectErr("POST", "/orders/"+id+"/payments", map[string]any{"id": uuid.NewString(), "method": "cash", "amount_cents": 100}, 409, "order_not_payable")
	// Cannot void a paid order without refunding first.
	cash.must("POST", "/branches/"+rs.branchID+"/shifts", map[string]any{}, 201)
	cash.must("POST", "/orders/"+id2+"/payments", map[string]any{"id": uuid.NewString(), "method": "cash", "amount_cents": 1000}, 200)
	// (latte 1000 + 10% + 6% => 1166 -> rounded 1165; 1000 is partial)
	owner.expectErr("POST", "/orders/"+id2+"/status", map[string]any{"status": "void", "reason": "x"}, 409, "has_payments")
	// Discount needs permission; cashier lacks discount.apply.
	cash.expectErr("POST", "/orders/"+id2+"/discount", map[string]any{"percent_bps": 1000}, 403, "forbidden")
	r = owner.must("POST", "/orders/"+id2+"/discount", map[string]any{"percent_bps": 1000, "note": "staff"}, 200)
	if num(r.Body, "discount_cents") != 100 {
		t.Fatalf("discount: %s", r.Raw)
	}
	// Discount that would leave order overpaid is refused.
	owner.expectErr("POST", "/orders/"+id2+"/discount", map[string]any{"percent_bps": 5000}, 409, "overpaid")
}

func TestModifiersVariantsAndAllergens(t *testing.T) {
	e := newEnv(t)
	rs := e.setup("Mod Cafe", "owner@mod.test")
	owner, cash := rs.owner, rs.cashier

	v := owner.must("POST", "/menu/items/"+rs.latte+"/variants", map[string]any{"name": "Large", "price_delta_cents": 200}, 201)
	vid := str(v.Body, "id")
	g := owner.must("POST", "/menu/modifier-groups", map[string]any{"name": "Milk", "min_select": 1, "max_select": 1}, 201)
	gid := str(g.Body, "id")
	oat := str(owner.must("POST", "/menu/modifier-groups/"+gid+"/modifiers", map[string]any{"name": "Oat", "price_delta_cents": 150}, 201).Body, "id")
	soy := str(owner.must("POST", "/menu/modifier-groups/"+gid+"/modifiers", map[string]any{"name": "Soy", "price_delta_cents": 100}, 201).Body, "id")
	owner.must("PUT", "/menu/items/"+rs.latte+"/modifier-groups", map[string]any{"group_ids": []string{gid}}, 200)

	mk := func(l map[string]any, want int) resp {
		return cash.must("POST", "/orders", map[string]any{"id": uuid.NewString(), "branch_id": rs.branchID, "type": "takeaway", "lines": []any{l}}, want)
	}
	// Missing variant / missing required modifier / too many modifiers rejected.
	cash.expectErr("POST", "/orders", map[string]any{"id": uuid.NewString(), "branch_id": rs.branchID, "type": "takeaway", "lines": []any{line(rs.latte, 1)}}, 400, "bad_request")
	l := line(rs.latte, 1)
	l["variant_id"] = vid
	cash.expectErr("POST", "/orders", map[string]any{"id": uuid.NewString(), "branch_id": rs.branchID, "type": "takeaway", "lines": []any{l}}, 400, "bad_request")
	l["modifier_ids"] = []string{oat, soy}
	cash.expectErr("POST", "/orders", map[string]any{"id": uuid.NewString(), "branch_id": rs.branchID, "type": "takeaway", "lines": []any{l}}, 400, "bad_request")
	// Valid: 1000 + 200 + 150 = 1350 per cup x2.
	l["modifier_ids"] = []string{oat}
	l["qty"] = 2
	r := mk(l, 201)
	if num(r.Body, "subtotal_cents") != 2700 {
		t.Fatalf("modifier pricing: %s", r.Raw)
	}
	// Item from another menu cannot be smuggled as a variant.
	other := e.setup("Other Cafe", "owner@other.test")
	ov := other.owner.must("POST", "/menu/items/"+other.latte+"/variants", map[string]any{"name": "X"}, 201)
	l2 := line(rs.toast, 1)
	l2["variant_id"] = str(ov.Body, "id")
	cash.expectErr("POST", "/orders", map[string]any{"id": uuid.NewString(), "branch_id": rs.branchID, "type": "takeaway", "lines": []any{l2}}, 400, "bad_request")

	// Allergens default to unknown; declaring records the verifier; vocabulary enforced.
	it := owner.must("GET", "/menu/items", nil, 200)
	var items []map[string]any
	_ = json.Unmarshal(it.Raw, &items)
	for _, i := range items {
		if str(obj(i, "allergens"), "status") != "unknown" {
			t.Fatalf("new items must be allergen-unknown: %v", i)
		}
	}
	owner.expectErr("PUT", "/menu/items/"+rs.toast+"/allergens", map[string]any{"status": "declared", "allergens": []string{"unicorn"}}, 400, "bad_request")
	owner.expectErr("PUT", "/menu/items/"+rs.toast+"/allergens", map[string]any{"status": "declared"}, 400, "bad_request")
	r = owner.must("PUT", "/menu/items/"+rs.toast+"/allergens", map[string]any{"status": "declared", "allergens": []string{"egg", "wheat_gluten"}, "cross_contact": []string{"peanuts"}}, 200)
	al := obj(r.Body, "allergens")
	if str(al, "status") != "declared" || al["verified_by"] == nil || len(arr(al, "allergens")) != 2 {
		t.Fatalf("allergen declaration: %s", r.Raw)
	}
	// The database refuses a "declared" item with no verifier even if app code is wrong.
	if _, err := e.tu.Owner.Exec(t.Context(), `UPDATE menu_items SET allergen_status='not_declared' WHERE id=$1`, rs.tea); err == nil {
		t.Fatal("DB must require a verifier for non-unknown allergen status")
	}
	// Cashiers cannot declare allergens.
	cash.expectErr("PUT", "/menu/items/"+rs.tea+"/allergens", map[string]any{"status": "not_declared"}, 403, "forbidden")
}

func TestTenantIsolationOverHTTP(t *testing.T) {
	e := newEnv(t)
	a := e.setup("Alpha", "a@alpha.test")
	b := e.setup("Beta", "b@beta.test")

	// B places an order. A (even owner) cannot read, pay, cancel or use B's ids.
	oid := uuid.NewString()
	b.cashier.must("POST", "/orders", map[string]any{"id": oid, "branch_id": b.branchID, "type": "takeaway", "place": true, "lines": []any{line(b.latte, 1)}}, 201)
	a.owner.expectErr("GET", "/orders/"+oid, nil, 404, "not_found")
	a.owner.expectErr("POST", "/orders/"+oid+"/payments", map[string]any{"id": uuid.NewString(), "method": "cash", "amount_cents": 100}, 404, "not_found")
	a.owner.expectErr("GET", "/branches/"+b.branchID+"/orders", nil, 200, "") // empty list under RLS, never B's data
	r := a.owner.do("GET", "/branches/"+b.branchID+"/orders", nil)
	if bytes.Contains(r.Raw, []byte(oid)) {
		t.Fatal("tenant A listed tenant B's order")
	}
	a.owner.expectErr("PATCH", "/branches/"+b.branchID, map[string]any{"name": "pwn"}, 404, "not_found")
	a.owner.expectErr("GET", "/branches/"+b.branchID+"/menu", nil, 200, "")
	// A cannot create an order using B's branch or B's menu item.
	a.cashier.expectErr("POST", "/orders", map[string]any{"id": uuid.NewString(), "branch_id": b.branchID, "type": "takeaway", "lines": []any{line(a.latte, 1)}}, 400, "bad_request")
	a.cashier.expectErr("POST", "/orders", map[string]any{"id": uuid.NewString(), "branch_id": a.branchID, "type": "takeaway", "lines": []any{line(b.latte, 1)}}, 400, "bad_request")
	// Staff listing only shows own staff.
	r = a.owner.do("GET", "/staff", nil)
	if bytes.Contains(r.Raw, []byte("beta.test")) {
		t.Fatal("staff list leaked other tenant")
	}
	// Non-admins cannot use the admin API.
	a.owner.expectErr("GET", "/admin/merchants", nil, 403, "forbidden")
	// A shared order id from another tenant must not leak via idempotent replay.
	a.cashier.must("POST", "/branches/"+a.branchID+"/shifts", map[string]any{}, 201)
	rr := a.cashier.do("POST", "/orders", map[string]any{"id": oid, "branch_id": a.branchID, "type": "takeaway", "lines": []any{line(a.latte, 1)}})
	if rr.Status == 201 && num(rr.Body, "total_cents") != 0 && str(rr.Body, "branch_id") == b.branchID {
		t.Fatal("replay exposed another tenant's order")
	}
}

func TestSuspensionAndTokens(t *testing.T) {
	e := newEnv(t)
	rs := e.setup("Susp Cafe", "owner@susp.test")
	// Promote a platform admin directly.
	adminC := &client{e: e}
	adminC.must("POST", "/auth/signup", map[string]any{"merchant_name": "Platform", "owner_name": "Root", "email": "root@platform.test", "password": "password123"}, 201)
	_, _ = e.tu.Owner.Exec(t.Context(), `UPDATE users SET is_platform_admin=true WHERE email='root@platform.test'`)
	r := adminC.must("POST", "/auth/login", map[string]any{"email": "root@platform.test", "password": "password123"}, 200)
	adminC.token = str(obj(r.Body, "tokens"), "access_token")

	rs.cashier.must("GET", "/branches", nil, 200)
	adminC.must("POST", "/admin/merchants/"+rs.merchantID+"/status", map[string]any{"status": "suspended", "reason": "non-payment"}, 200)
	rs.cashier.expectErr("GET", "/branches", nil, 401, "unauthorized") // effective immediately
	c := &client{e: e}
	c.expectErr("POST", "/auth/pin-login", map[string]any{"merchant": rs.slug, "staff_code": "C1", "pin": "1234"}, 401, "unauthorized")
	adminC.must("POST", "/admin/merchants/"+rs.merchantID+"/status", map[string]any{"status": "active"}, 200)
	rs.cashier.must("GET", "/branches", nil, 200)

	// Wrong PIN locks out after repeated failures.
	for i := 0; i < 5; i++ {
		c.expectErr("POST", "/auth/pin-login", map[string]any{"merchant": rs.slug, "staff_code": "C1", "pin": "0000"}, 401, "unauthorized")
	}
	c.expectErr("POST", "/auth/pin-login", map[string]any{"merchant": rs.slug, "staff_code": "C1", "pin": "1234"}, 429, "pin_locked")

	// Refresh rotation + reuse detection.
	lr := c.must("POST", "/auth/login", map[string]any{"email": "owner@susp.test", "password": "password123"}, 200)
	rt := str(obj(lr.Body, "tokens"), "refresh_token")
	n1 := c.must("POST", "/auth/refresh", map[string]any{"refresh_token": rt}, 200)
	rt2 := str(n1.Body, "refresh_token")
	c.expectErr("POST", "/auth/refresh", map[string]any{"refresh_token": rt}, 401, "unauthorized")  // reuse
	c.expectErr("POST", "/auth/refresh", map[string]any{"refresh_token": rt2}, 401, "unauthorized") // family revoked
	// Bad credentials & garbage tokens.
	c.expectErr("POST", "/auth/login", map[string]any{"email": "owner@susp.test", "password": "nope"}, 401, "unauthorized")
	bad := &client{e: e, token: "garbage"}
	bad.expectErr("GET", "/branches", nil, 401, "unauthorized")
}

func TestOfflineSyncIsIdempotentAndFlagsConflicts(t *testing.T) {
	e := newEnv(t)
	rs := e.setup("Offline Cafe", "owner@off.test")
	cash, owner := rs.cashier, rs.owner
	cash.must("POST", "/branches/"+rs.branchID+"/shifts", map[string]any{"opening_float_cents": 0}, 201)

	oid, pid := uuid.NewString(), uuid.NewString()
	// The till saw the latte at RM9.00 while offline; the server price is RM10.00.
	stale := line(rs.latte, 1)
	stale["expected_unit_price_cents"] = 900
	ops := []any{
		map[string]any{"id": uuid.NewString(), "type": "order.create", "payload": map[string]any{
			"id": oid, "branch_id": rs.branchID, "type": "takeaway", "local_ref": "OFF-1", "place": true, "lines": []any{stale},
			"client_created_at": time.Now().Add(-30 * time.Minute).UTC().Format(time.RFC3339)}},
		// Customer paid RM9.00 cash offline (client wins on money taken).
		map[string]any{"id": uuid.NewString(), "type": "payment.take", "payload": map[string]any{"order_id": oid, "id": pid, "method": "cash", "amount_cents": 1300}},
		// Operation against an order that never existed fails alone.
		map[string]any{"id": uuid.NewString(), "type": "order.place", "payload": map[string]any{"order_id": uuid.NewString()}},
	}
	batch := map[string]any{"ops": ops}
	r := cash.must("POST", "/sync", batch, 200)
	res := arr(r.Body, "results")
	if len(res) != 3 || str(res[0].(map[string]any), "status") != "ok" || str(res[1].(map[string]any), "status") != "ok" || str(res[2].(map[string]any), "status") != "error" {
		t.Fatalf("sync results: %s", r.Raw)
	}
	// Replaying the whole batch changes nothing.
	for i := 0; i < 3; i++ {
		cash.must("POST", "/sync", batch, 200)
	}
	var orders, payments int
	var paid int64
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT count(*) FROM orders`).Scan(&orders)
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT count(*), coalesce(sum(amount_cents),0) FROM payments`).Scan(&payments, &paid)
	var ledger int64
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT coalesce(sum(amount_cents),0) FROM ledger_entries`).Scan(&ledger)
	if orders != 1 || payments != 1 || paid != 1300 || ledger != 1300 {
		t.Fatalf("replay not idempotent: orders=%d payments=%d paid=%d ledger=%d", orders, payments, paid, ledger)
	}
	got := owner.must("GET", "/orders/"+oid, nil, 200)
	if num(got.Body, "subtotal_cents") != 1000 { // server price wins
		t.Fatalf("server price must win: %s", got.Raw)
	}
	if got.Body["needs_review"] != true || str(got.Body, "local_ref") != "OFF-1" {
		t.Fatalf("conflicting order must be flagged for review: %s", got.Raw)
	}
	// Business day uses the (sane) client timestamp; a wildly old timestamp is ignored.
	oid2 := uuid.NewString()
	cash.must("POST", "/sync", map[string]any{"ops": []any{map[string]any{"id": uuid.NewString(), "type": "order.create", "payload": map[string]any{
		"id": oid2, "branch_id": rs.branchID, "type": "takeaway", "lines": []any{line(rs.tea, 1)}, "client_created_at": "2001-01-01T00:00:00Z"}}}}, 200)
	g2 := owner.must("GET", "/orders/"+oid2, nil, 200)
	if str(g2.Body, "business_day") != clock.Today() {
		t.Fatalf("absurd client time must be ignored: %s", g2.Raw)
	}
	// Unknown ops/fields are rejected per-op, not the whole batch.
	r = cash.must("POST", "/sync", map[string]any{"ops": []any{map[string]any{"id": uuid.NewString(), "type": "nope", "payload": map[string]any{}}}}, 200)
	if str(arr(r.Body, "results")[0].(map[string]any), "status") != "error" {
		t.Fatal("unknown op should error")
	}
}

func TestInventoryDeduction(t *testing.T) {
	e := newEnv(t)
	rs := e.setup("Stock Cafe", "owner@stock.test")
	owner, cash := rs.owner, rs.cashier
	ing := str(owner.must("POST", "/inventory/ingredients", map[string]any{"name": "Coffee beans", "unit": "g", "cost_per_unit_cents": 0.5, "reorder_level": 100}, 201).Body, "id")
	owner.must("PUT", "/menu/items/"+rs.latte+"/recipe", map[string]any{"lines": []any{map[string]any{"ingredient_id": ing, "qty": 18}}}, 200)
	owner.must("POST", "/branches/"+rs.branchID+"/stock/adjust", map[string]any{"ingredient_id": ing, "type": "purchase", "qty_delta": 1000}, 200)

	stock := func() float64 {
		var rows []map[string]any
		_ = json.Unmarshal(owner.must("GET", "/branches/"+rs.branchID+"/stock", nil, 200).Raw, &rows)
		return rows[0]["qty"].(float64)
	}
	oid := uuid.NewString()
	body := map[string]any{"id": oid, "branch_id": rs.branchID, "type": "takeaway", "place": true, "lines": []any{line(rs.latte, 2)}}
	cash.must("POST", "/orders", body, 201)
	cash.must("POST", "/orders", body, 201) // replay must not deduct twice
	if got := stock(); got != 964 {
		t.Fatalf("stock after sale = %v want 964", got)
	}
	// Voiding returns stock for food not yet made.
	owner.must("POST", "/orders/"+oid+"/status", map[string]any{"status": "void", "reason": "mistake"}, 200)
	if got := stock(); got != 1000 {
		t.Fatalf("stock after void = %v want 1000", got)
	}
	owner.must("POST", "/orders/"+oid+"/status", map[string]any{"status": "void", "reason": "mistake"}, 200) // replay
	if got := stock(); got != 1000 {
		t.Fatalf("void replay changed stock: %v", got)
	}
}

// Regression: listing a branch's orders with no filters must return them (a nil status slice
// used to turn the filter into NULL and hide everything).
func TestListOrdersWithoutFilters(t *testing.T) {
	e := newEnv(t)
	rs := e.setup("List Cafe", "owner@list.test")
	rs.cashier.must("POST", "/branches/"+rs.branchID+"/shifts", map[string]any{}, 201)
	id := uuid.NewString()
	rs.cashier.must("POST", "/orders", map[string]any{"id": id, "branch_id": rs.branchID, "type": "takeaway", "place": true, "lines": []any{line(rs.latte, 1)}}, 201)
	for _, q := range []string{"", "?active=true", "?status=placed", "?status=completed"} {
		r := rs.cashier.must("GET", "/branches/"+rs.branchID+"/orders"+q, nil, 200)
		want := 1
		if q == "?status=completed" {
			want = 0
		}
		if got := len(jsonArr(r.Raw)); got != want {
			t.Fatalf("list %q returned %d orders, want %d: %s", q, got, want, r.Raw)
		}
	}
}

// Regression: a platform admin has no restaurant membership. Login/me must return an empty LIST, not JSON null
// (clients call .length on it; null crashed the Super Admin sign-in screen).
func TestPlatformAdminLoginReturnsEmptyMembershipsNotNull(t *testing.T) {
	e := newEnv(t)
	adm := e.admin()
	c := &client{e: e}
	r := c.must("POST", "/auth/login", map[string]any{"email": "root@hq.test", "password": "password123"}, 200)
	if _, ok := r.Body["memberships"].([]any); !ok {
		t.Fatalf("memberships must be a JSON array, got %T: %s", r.Body["memberships"], r.Raw)
	}
	if !strings.Contains(string(r.Raw), `"memberships":[`) {
		t.Fatalf("login JSON must contain an empty array, not null: %s", r.Raw)
	}
	// The HQ signup created a membership, so strip it to model a pure platform account.
	_, _ = e.tu.Owner.Exec(t.Context(), `DELETE FROM memberships WHERE user_id=(SELECT id FROM users WHERE email='root@hq.test')`)
	r = c.must("POST", "/auth/login", map[string]any{"email": "root@hq.test", "password": "password123"}, 200)
	if strings.Contains(string(r.Raw), `"memberships":null`) || !strings.Contains(string(r.Raw), `"memberships":[]`) {
		t.Fatalf("a user with no memberships must get [], got: %s", r.Raw)
	}
	tok := str(obj(r.Body, "tokens"), "access_token")
	me := (&client{e: e, token: tok}).must("GET", "/auth/me", nil, 200)
	if !strings.Contains(string(me.Raw), `"memberships":[]`) {
		t.Fatalf("/auth/me must also return [], got: %s", me.Raw)
	}
	_ = adm
}

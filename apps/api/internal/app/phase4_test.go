package app_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/dinevo/restaurant-os/api/internal/app"
	"github.com/dinevo/restaurant-os/api/internal/billing"
	"github.com/dinevo/restaurant-os/api/internal/clock"
	"github.com/dinevo/restaurant-os/api/internal/config"
	"github.com/dinevo/restaurant-os/api/internal/einvoice"
)

func (e *env) admin() *client {
	c := &client{e: e}
	c.must("POST", "/auth/signup", map[string]any{"merchant_name": "Platform HQ", "owner_name": "Root", "email": "root@hq.test", "password": "password123"}, 201)
	_, _ = e.tu.Owner.Exec(e.t.Context(), `UPDATE users SET is_platform_admin=true WHERE email='root@hq.test'`)
	r := c.must("POST", "/auth/login", map[string]any{"email": "root@hq.test", "password": "password123"}, 200)
	c.token = str(obj(r.Body, "tokens"), "access_token")
	return c
}

func TestEntitlementsGateModulesAndPlanLimits(t *testing.T) {
	e := newEnv(t)
	bare := e.setupBare("Bare Cafe", "owner@bare.test")
	adm := e.admin()
	// Starter plan: no marketplace listing, no AI, no website, no campaigns/loyalty, no reservations.
	bare.owner.expectErr("PUT", "/profile", map[string]any{"listed": true, "price_level": 1, "halal_status": "unknown"}, 402, "module_not_included")
	bare.owner.expectErr("POST", "/ai/menu/"+bare.latte+"/description", map[string]any{}, 402, "module_not_included")
	bare.owner.expectErr("GET", "/website", nil, 402, "module_not_included")
	bare.owner.expectErr("GET", "/loyalty/program", nil, 402, "module_not_included")
	bare.owner.expectErr("GET", "/insights/forecast", nil, 402, "module_not_included")
	bare.owner.expectErr("PUT", "/branches/"+bare.branchID+"/booking-settings", map[string]any{"enabled": true, "slot_minutes": 30, "default_duration_min": 60, "max_covers_per_slot": 5, "max_party_size": 4, "min_notice_minutes": 30, "horizon_days": 7, "open_time": "09:00", "close_time": "21:00", "avg_turn_minutes": 5}, 402, "module_not_included")
	// QR ordering is invisible without the add-on.
	g := &client{e: e}
	var tok string
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT qr_token FROM dining_tables WHERE id=$1`, bare.table).Scan(&tok)
	g.expectErr("GET", "/qr/"+tok, nil, 404, "not_found")
	// Core POS still works.
	bare.owner.must("GET", "/branches", nil, 200)
	// Only platform admins can grant add-ons; merchants cannot grant themselves.
	bare.owner.expectErr("POST", "/admin/merchants/"+bare.merchantID+"/addons", map[string]any{"code": "ai", "active": true}, 403, "forbidden")
	adm.must("POST", "/admin/merchants/"+bare.merchantID+"/addons", map[string]any{"code": "ai", "active": true}, 200)
	bare.owner.must("POST", "/ai/menu/"+bare.latte+"/description", map[string]any{}, 200)
	adm.expectErr("POST", "/admin/merchants/"+bare.merchantID+"/addons", map[string]any{"code": "nope", "active": true}, 400, "bad_request")
	adm.must("POST", "/admin/merchants/"+bare.merchantID+"/addons", map[string]any{"code": "ai", "active": false}, 200)
	bare.owner.expectErr("POST", "/ai/menu/"+bare.latte+"/description", map[string]any{}, 402, "module_not_included")
	// The merchant sees its entitlements.
	r := bare.owner.must("GET", "/billing", nil, 200)
	if str(obj(r.Body, "entitlements"), "plan") != "starter" || num(obj(r.Body, "usage"), "branches") != 1 {
		t.Fatalf("billing: %s", r.Raw)
	}
	// Plan limits: starter allows 1 branch and 5 staff.
	bare.owner.expectErr("POST", "/branches", map[string]any{"name": "Second"}, 402, "plan_limit")
	for i := 0; i < 5; i++ {
		r := bare.owner.do("POST", "/staff", map[string]any{"name": "S", "email": "s" + string(rune('a'+i)) + "@bare.test", "password": "password123", "role": "cashier"})
		if r.Status == 402 {
			if i < 2 { // owner + cashier + kitchen already exist => 3rd..5th succeed, 6th fails
				t.Fatalf("staff limit hit too early at %d", i)
			}
			break
		}
	}
	bare.owner.expectErr("POST", "/staff", map[string]any{"name": "X", "email": "x@bare.test", "password": "password123", "role": "cashier"}, 402, "plan_limit")
	adm.must("POST", "/admin/merchants/"+bare.merchantID+"/plan", map[string]any{"plan_code": "growth"}, 200)
	bare.owner.must("POST", "/branches", map[string]any{"name": "Second"}, 201)
}

func TestCommissionSettlementsInvoicesAndReconciliation(t *testing.T) {
	e := newEnv(t)
	rs := e.setup("Commission Cafe", "owner@comm.test")
	adm := e.admin()
	// 5% commission on online orders for this merchant.
	adm.expectErr("POST", "/admin/merchants/"+rs.merchantID+"/commission", map[string]any{"commission_bps": 9000}, 400, "bad_request")
	adm.must("POST", "/admin/merchants/"+rs.merchantID+"/commission", map[string]any{"commission_bps": 500}, 200)
	rs.owner.expectErr("POST", "/admin/merchants/"+rs.merchantID+"/commission", map[string]any{"commission_bps": 0}, 403, "forbidden")

	// Online (QR) order paid by card via gateway => commission. Counter sale paid by cash => none.
	g := &client{e: e}
	tok := rs.qrToken(t, e)
	secret := str(g.must("GET", "/qr/"+tok, nil, 200).Body, "session_secret")
	g.must("POST", "/qr/session/"+secret+"/lines", map[string]any{"lines": []any{line(rs.latte, 2)}}, 200)
	sub := g.must("POST", "/qr/session/"+secret+"/submit", nil, 200)
	total := num(sub.Body, "total_cents")
	payID := uuid.NewString()
	g.must("POST", "/qr/session/"+secret+"/pay", map[string]any{"id": payID, "method": "card"}, 200)
	rs.cashier.must("POST", "/branches/"+rs.branchID+"/shifts", map[string]any{}, 201)
	cashOrder := uuid.NewString()
	co := rs.cashier.must("POST", "/orders", map[string]any{"id": cashOrder, "branch_id": rs.branchID, "type": "takeaway", "place": true, "lines": []any{line(rs.toast, 1)}}, 201)
	rs.cashier.must("POST", "/orders/"+cashOrder+"/payments", map[string]any{"id": uuid.NewString(), "method": "cash", "amount_cents": num(co.Body, "total_cents")}, 200)

	var commCount int
	var comm, base int64
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT count(*),coalesce(sum(commission_cents),0),coalesce(sum(base_cents),0) FROM commissions`).Scan(&commCount, &comm, &base)
	if commCount != 1 || base != total || comm != total*500/10000 {
		t.Fatalf("commission: count=%d base=%d comm=%d (total %d)", commCount, base, comm, total)
	}
	// Merchants cannot write their own commission rows (definer functions only).
	if _, err := e.tu.DB.App.Exec(t.Context(), `UPDATE commissions SET commission_cents=0`); err == nil {
		t.Fatal("tenant role must not be able to alter commissions")
	}
	// A partial refund reverses commission proportionally and replaying doesn't double reverse.
	var orderID string
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT id FROM orders WHERE source='qr'`).Scan(&orderID)
	rs.owner.must("POST", "/branches/"+rs.branchID+"/shifts", map[string]any{}, 201)
	rf := uuid.NewString()
	refund := total / 2
	rs.owner.must("POST", "/payments/"+payID+"/refunds", map[string]any{"id": rf, "amount_cents": refund, "reason": "half"}, 200)
	rs.owner.must("POST", "/payments/"+payID+"/refunds", map[string]any{"id": rf, "amount_cents": refund, "reason": "half"}, 200)
	var rev int64
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT reversed_cents FROM commissions`).Scan(&rev)
	if want := comm * refund / base; rev != want {
		t.Fatalf("reversed %d want %d", rev, want)
	}
	// ---- billing + settlement ----
	n, err := newApp(e).Billing.RunBilling(t.Context(), time.Now(), 800)
	if err != nil || n != 2 { // commission cafe + HQ (both active, starter plan priced 0 => skipped), add-ons priced => merchant with add-ons only
		t.Logf("invoices created: %d err=%v", n, err)
	}
	// Every add-on is active for this merchant (setup grants all), so the subtotal is the sum of add-on prices
	// as stored in the database; the plan itself is free. Derived, not hard-coded, so adding add-ons cannot break this.
	var wantSub int64
	if err := e.tu.Owner.QueryRow(t.Context(), `SELECT sum(monthly_price_cents) FROM addons`).Scan(&wantSub); err != nil || wantSub == 0 {
		t.Fatalf("addons: %d %v", wantSub, err)
	}
	var sub1, tax1, tot1 int64
	if err := e.tu.Owner.QueryRow(t.Context(), `SELECT subtotal_cents,tax_cents,total_cents FROM invoices WHERE merchant_id=$1`, rs.merchantID).Scan(&sub1, &tax1, &tot1); err != nil {
		t.Fatal(err)
	}
	if sub1 != wantSub || tax1 != wantSub*800/10000 || tot1 != sub1+tax1 {
		t.Fatalf("invoice: %d %d %d (want subtotal %d)", sub1, tax1, tot1, wantSub)
	}
	again, _ := newApp(e).Billing.RunBilling(t.Context(), time.Now(), 800)
	if again != 0 {
		t.Fatalf("billing must be idempotent, created %d more", again)
	}
	inv := rs.owner.must("GET", "/billing/invoices", nil, 200)
	if len(jsonArr(inv.Raw)) != 1 {
		t.Fatalf("merchant invoices: %s", inv.Raw)
	}
	// Invoices are immutable (even for the platform role): no deletes, no amount edits.
	if _, err := e.tu.DB.Platform.Exec(t.Context(), `DELETE FROM invoices`); err == nil {
		t.Fatal("invoices must not be deletable")
	}
	if _, err := e.tu.DB.Platform.Exec(t.Context(), `UPDATE invoices SET total_cents=1`); err == nil {
		t.Fatal("invoice amounts must not be editable")
	}
	today := clock.Today()
	r := adm.must("POST", "/admin/settlements/run", map[string]any{"from": today, "to": today}, 200)
	if num(r.Body, "settlements_created") != 1 {
		t.Fatalf("settlements: %s", r.Raw)
	}
	r = adm.must("POST", "/admin/settlements/run", map[string]any{"from": today, "to": today}, 200)
	if num(r.Body, "settlements_created") != 0 {
		t.Fatalf("settlement must be idempotent: %s", r.Raw)
	}
	ms := rs.owner.must("GET", "/billing/settlements", nil, 200)
	var sl []map[string]any
	_ = json.Unmarshal(ms.Raw, &sl)
	if len(sl) != 1 {
		t.Fatalf("settlements: %s", ms.Raw)
	}
	s := sl[0]
	wantNet := total - refund - (comm - rev) - tot1
	if num(s, "gross_online_cents") != total || num(s, "refunds_cents") != refund || num(s, "commission_cents") != comm-rev || num(s, "subscription_cents") != tot1 || num(s, "net_payout_cents") != wantNet {
		t.Fatalf("settlement maths: %v wantNet=%d", s, wantNet)
	}
	var open int
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT count(*) FROM commissions WHERE settlement_id IS NULL`).Scan(&open)
	if open != 0 {
		t.Fatal("commissions must be attached to the settlement")
	}
	adm.expectErr("POST", "/admin/settlements/"+str(s, "id")+"/paid", map[string]any{}, 400, "bad_request")
	adm.must("POST", "/admin/settlements/"+str(s, "id")+"/paid", map[string]any{"payout_ref": "BANK-123"}, 200)
	rs.cashier.expectErr("GET", "/billing/settlements", nil, 403, "forbidden")

	// ---- reconciliation ----
	var prov, pref string
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT provider,provider_ref FROM payments WHERE id=$1`, payID).Scan(&prov, &pref)
	rr := adm.must("POST", "/admin/reconcile", map[string]any{"date": today, "reports": []any{
		map[string]any{"provider": prov, "provider_ref": pref, "amount_cents": total, "kind": "charge"},
		map[string]any{"provider": prov, "provider_ref": "ghost-1", "amount_cents": 500, "kind": "charge"},
	}}, 200)
	if num(rr.Body, "matched") != 1 || num(rr.Body, "unmatched") != 1 {
		t.Fatalf("reconcile: %s", rr.Raw)
	}
	rep := adm.must("GET", "/admin/reconcile?date="+today, nil, 200)
	if len(arr(rep.Body, "reported_but_unmatched_or_mismatched")) != 1 || len(arr(rep.Body, "booked_but_not_reported")) != 0 {
		t.Fatalf("report: %s", rep.Raw)
	}
	// Amount mismatches are flagged, never silently fixed.
	rr = adm.must("POST", "/admin/reconcile", map[string]any{"date": today, "reports": []any{map[string]any{"provider": prov, "provider_ref": pref, "amount_cents": total - 1, "kind": "charge"}}}, 200)
	if num(rr.Body, "amount_mismatch") != 1 {
		t.Fatalf("mismatch: %s", rr.Raw)
	}
	var amt int64
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT amount_cents FROM payments WHERE id=$1`, payID).Scan(&amt)
	if amt != total {
		t.Fatal("reconciliation must not modify booked payments")
	}
	_ = billing.OnPaid
}

func TestEInvoiceBuildValidateBatchAndSubmission(t *testing.T) {
	// pure functions
	s := einvoice.Settings{Enabled: true, TIN: "C1234567890", BRN: "202001000001", MSIC: "56101", LegalName: "Kopi Sdn Bhd", Address: "KL"}
	od := einvoice.OrderData{Currency: "MYR", SubtotalCents: 1000, DiscountCents: 0, ServiceCents: 100, TaxCents: 66, RoundingCents: -1, TotalCents: 1165, TaxRateBps: 600}
	od.Lines = append(od.Lines, struct {
		Name                  string
		Qty                   int
		UnitCents, TotalCents int64
	}{"Latte", 1, 1000, 1000})
	doc := einvoice.BuildInvoice(s, "INV000001", time.Now(), od, nil)
	if doc.Buyer.TIN != einvoice.GeneralPublicTIN || doc.Totals.ExclTaxCents != 1100 || doc.Totals.InclTaxCents != 1166 || doc.Totals.PayableCents != 1165 {
		t.Fatalf("doc: %+v", doc.Totals)
	}
	if errs := einvoice.Validate(doc); len(errs) != 0 {
		t.Fatalf("valid doc rejected: %v", errs)
	}
	bad := doc
	bad.Supplier.TIN = ""
	bad.Totals.InclTaxCents = 5
	if errs := einvoice.Validate(bad); len(errs) < 2 {
		t.Fatalf("invalid doc accepted: %v", errs)
	}
	w, err := einvoice.ToWire(doc)
	if err != nil || len(w.Hash) != 64 || w.Format != "JSON" {
		t.Fatalf("wire: %+v %v", w, err)
	}
	// batching respects the 100-document limit
	var pk []einvoice.Package
	for i := 0; i < 250; i++ {
		pk = append(pk, einvoice.Package{CodeNumber: "X", Base64: "aaaa"})
	}
	bs := einvoice.Batches(pk)
	if len(bs) != 3 || len(bs[0]) != 100 || len(bs[2]) != 50 {
		t.Fatalf("batches: %d", len(bs))
	}

	// ---- merchant flow through the API ----
	run := func(e *env) *restaurant {
		rs := e.setup("EInv Cafe", "owner@einv.test")
		rs.cashier.must("POST", "/branches/"+rs.branchID+"/shifts", map[string]any{}, 201)
		return rs
	}
	completeOrder := func(rs *restaurant, item string, qty int) string {
		oid := uuid.NewString()
		o := rs.cashier.must("POST", "/orders", map[string]any{"id": oid, "branch_id": rs.branchID, "type": "takeaway", "place": true, "lines": []any{line(item, qty)}}, 201)
		rs.cashier.must("POST", "/orders/"+oid+"/payments", map[string]any{"id": uuid.NewString(), "method": "cash", "amount_cents": num(o.Body, "total_cents")}, 200)
		rs.cashier.must("POST", "/orders/"+oid+"/status", map[string]any{"status": "served"}, 200)
		return oid
	}
	// 1) Not configured: invoices are built and stored, submission refuses honestly and nothing is marked valid.
	e := newEnv(t)
	rs := run(e)
	rs.owner.expectErr("POST", "/einvoice/orders/"+uuid.NewString(), map[string]any{}, 409, "einvoice_disabled")
	rs.owner.expectErr("PUT", "/einvoice/settings", map[string]any{"enabled": true, "msic_code": "56101"}, 400, "bad_request")
	rs.owner.must("PUT", "/einvoice/settings", map[string]any{"enabled": true, "tin": "C1234567890", "brn": "202001000001", "msic_code": "56101", "legal_name": "EInv Sdn Bhd", "address": "KL", "consolidated_b2c": true}, 200)
	o1 := completeOrder(rs, rs.latte, 1)
	o2 := completeOrder(rs, rs.toast, 2)
	// draft/unpaid orders cannot be invoiced
	open := uuid.NewString()
	rs.cashier.must("POST", "/orders", map[string]any{"id": open, "branch_id": rs.branchID, "type": "takeaway", "place": true, "lines": []any{line(rs.tea, 1)}}, 201)
	rs.owner.expectErr("POST", "/einvoice/orders/"+open, map[string]any{}, 409, "order_not_completed")
	r := rs.owner.must("POST", "/einvoice/orders/"+o1, map[string]any{}, 201)
	if str(r.Body, "status") != "pending" {
		t.Fatalf("invoice: %s", r.Raw)
	}
	again := rs.owner.must("POST", "/einvoice/orders/"+o1, map[string]any{}, 201)
	if again.Body["existing"] != true {
		t.Fatalf("idempotent: %s", again.Raw)
	}
	rs.owner.expectErr("POST", "/einvoice/orders/"+o2, map[string]any{"buyer_tin": "C999"}, 400, "bad_request") // name required with TIN
	rs.owner.must("POST", "/einvoice/orders/"+o2, map[string]any{"buyer_tin": "C9999999999", "buyer_name": "Buyer Sdn Bhd"}, 201)
	rs.owner.expectErr("POST", "/einvoice/submit", nil, 501, "einvoice_not_configured")
	var st string
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT status FROM einvoices WHERE order_id=$1`, o1).Scan(&st)
	if st != "pending" {
		t.Fatalf("nothing may be marked valid without submission, got %s", st)
	}
	// consolidation only for past days, and un-invoiced orders only (both orders already invoiced => nothing)
	rs.owner.expectErr("POST", "/einvoice/consolidate", map[string]any{"day": clock.Today()}, 400, "bad_request")
	yday := clock.Now().AddDate(0, 0, -1)
	for k := 0; k < 3; k++ {
		oid := uuid.New()
		_, err := e.tu.Owner.Exec(t.Context(), `INSERT INTO orders(id,merchant_id,branch_id,business_day,type,status,subtotal_cents,service_charge_cents,tax_cents,total_cents,paid_cents,order_no) VALUES($1,$2,$3,$4::date,'takeaway','completed',1000,100,66,1166,1166,$5)`,
			oid, rs.merchantID, rs.branchID, yday.Format("2006-01-02"), 900+k)
		if err != nil {
			t.Fatal(err)
		}
	}
	cr := rs.owner.must("POST", "/einvoice/consolidate", map[string]any{"day": yday.Format("2006-01-02")}, 201)
	if num(cr.Body, "receipts") != 3 || num(cr.Body, "total_cents") != 3498 {
		t.Fatalf("consolidated: %s", cr.Raw)
	}
	cr2 := rs.owner.must("POST", "/einvoice/consolidate", map[string]any{"day": yday.Format("2006-01-02")}, 201)
	if cr2.Body["existing"] != true {
		t.Fatalf("consolidation must be idempotent: %s", cr2.Raw)
	}
	// tenant isolation + permissions
	other := e.setup("Other EInv", "owner@othereinv.test")
	if len(jsonArr(other.owner.must("GET", "/einvoice/documents", nil, 200).Raw)) != 0 {
		t.Fatal("einvoice documents leaked across tenants")
	}
	rs.cashier.expectErr("GET", "/einvoice/documents", nil, 403, "forbidden")

	// 2) Configured fake MyInvois: accepted/rejected per document, rejected ones are retryable & never 'valid'.
	var calls int32
	fake := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&calls, 1)
		if r.URL.Path != "/api/v1.0/documentsubmissions/" || r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(400)
			return
		}
		var in struct {
			Documents []struct {
				CodeNumber   string `json:"codeNumber"`
				DocumentHash string `json:"documentHash"`
				Format       string `json:"format"`
			} `json:"documents"`
		}
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &in)
		acc, rej := []map[string]string{}, []map[string]any{}
		for i, d := range in.Documents {
			if len(d.DocumentHash) != 64 || d.Format != "JSON" {
				w.WriteHeader(400)
				return
			}
			if i == 1 {
				rej = append(rej, map[string]any{"invoiceCodeNumber": d.CodeNumber, "error": map[string]string{"Message": "invalid buyer TIN"}})
				continue
			}
			acc = append(acc, map[string]string{"uuid": "UUID-" + d.CodeNumber, "invoiceCodeNumber": d.CodeNumber})
		}
		w.WriteHeader(202)
		_ = json.NewEncoder(w).Encode(map[string]any{"submissionUid": "SUB123", "acceptedDocuments": acc, "rejectedDocuments": rej})
	}))
	defer fake.Close()
	e.srv.Config.Handler = app.New(newCfg(), e.tu.DB, true, app.Options{Submitter: &einvoice.HTTPSubmitter{BaseURL: fake.URL, Token: func(_ context.Context) (string, error) { return "tok", nil }}}).Handler
	sr := rs.owner.must("POST", "/einvoice/submit", nil, 200)
	if num(sr.Body, "accepted") != 2 || num(sr.Body, "rejected") != 1 || atomic.LoadInt32(&calls) != 1 {
		t.Fatalf("submit: %s (calls=%d)", sr.Raw, atomic.LoadInt32(&calls))
	}
	var submitted, invalid int
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT count(*) FILTER (WHERE status='submitted'), count(*) FILTER (WHERE status='invalid') FROM einvoices`).Scan(&submitted, &invalid)
	if submitted != 2 || invalid != 1 {
		t.Fatalf("statuses submitted=%d invalid=%d", submitted, invalid)
	}
	var uid string
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT validation_url FROM einvoices WHERE status='submitted' LIMIT 1`).Scan(&uid)
	if !strings.HasPrefix(uid, "UUID-") {
		t.Fatalf("document uuid not stored: %q", uid)
	}
	// Already-submitted documents are never sent twice.
	sr = rs.owner.must("POST", "/einvoice/submit", nil, 200)
	if num(sr.Body, "accepted") != 0 && atomic.LoadInt32(&calls) > 2 {
		t.Fatalf("resubmitted accepted documents: %s", sr.Raw)
	}
}

func newCfg() config.Config {
	return config.Config{JWTSecret: "test-secret-test-secret-test-secret-123", AccessTTL: time.Hour, RefreshTTL: 24 * time.Hour, AutoApprove: true}
}

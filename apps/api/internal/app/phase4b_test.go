package app_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/dinevo/restaurant-os/api/internal/app"
	"github.com/dinevo/restaurant-os/api/internal/platform"
)

func TestWebhooksSignedDedupedRetriedAndSSRFSafe(t *testing.T) {
	var mu sync.Mutex
	var got []map[string]any
	var sigs []string
	status := 200
	recv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		if status != 200 {
			w.WriteHeader(status)
			return
		}
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		m["_sig"] = r.Header.Get("X-ROS-Signature")
		m["_raw"] = string(b)
		got = append(got, m)
		sigs = append(sigs, r.Header.Get("X-ROS-Signature"))
		w.WriteHeader(200)
	}))
	defer recv.Close()

	// Production-like (private targets refused) vs test mode (loopback allowed).
	prod := newEnv(t)
	rsP := prod.setup("Hook Cafe P", "owner@hookp.test")
	rsP.owner.expectErr("POST", "/integrations/webhooks", map[string]any{"url": "http://example.com/hook", "events": []string{"order.paid"}}, 400, "bad_request")
	rsP.owner.expectErr("POST", "/integrations/webhooks", map[string]any{"url": "https://127.0.0.1/hook", "events": []string{"order.paid"}}, 400, "bad_request")
	rsP.owner.expectErr("POST", "/integrations/webhooks", map[string]any{"url": "https://169.254.169.254/latest", "events": []string{"order.paid"}}, 400, "bad_request")
	rsP.owner.expectErr("POST", "/integrations/webhooks", map[string]any{"url": "https://localhost/x", "events": []string{"order.paid"}}, 400, "bad_request")
	rsP.owner.expectErr("POST", "/integrations/webhooks", map[string]any{"url": "https://example.com/x", "events": []string{"bogus"}}, 400, "bad_request")

	e := newEnvWith(t, app.Options{AllowPrivateWebhooks: true})
	rs := e.setup("Hook Cafe", "owner@hook.test")
	// httptest TLS would be needed for https; use the https-only check against a TLS test server.
	tls := httptest.NewTLSServer(recv.Config.Handler)
	defer tls.Close()
	p := newApp(e)
	p.Platform.AllowPrivate = true
	p.Platform.Client = tls.Client()
	hook := rs.owner.must("POST", "/integrations/webhooks", map[string]any{"url": tls.URL + "/hook", "events": []string{"order.paid", "order.placed"}}, 201)
	secret := str(hook.Body, "secret")
	hid := str(hook.Body, "id")

	rs.cashier.must("POST", "/branches/"+rs.branchID+"/shifts", map[string]any{}, 201)
	oid := uuid.NewString()
	o := rs.cashier.must("POST", "/orders", map[string]any{"id": oid, "branch_id": rs.branchID, "type": "takeaway", "place": true, "lines": []any{line(rs.latte, 1)}}, 201)
	// Failing receiver: retried with back-off, then delivered.
	mu.Lock()
	status = 500
	mu.Unlock()
	n, err := p.Platform.DeliverOnce(t.Context(), 50)
	if err != nil || n == 0 {
		t.Fatalf("deliver: %d %v", n, err)
	}
	var pending, failedOnce int
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT count(*) FILTER (WHERE status='pending'), count(*) FILTER (WHERE attempts=1) FROM webhook_deliveries`).Scan(&pending, &failedOnce)
	if pending == 0 || failedOnce == 0 {
		t.Fatalf("failed delivery must stay pending with attempts counted: pending=%d once=%d", pending, failedOnce)
	}
	// Back-off: immediately retrying delivers nothing.
	if n, _ := p.Platform.DeliverOnce(t.Context(), 50); n != 0 {
		t.Fatalf("back-off ignored, redelivered %d", n)
	}
	_, _ = e.tu.Owner.Exec(t.Context(), `UPDATE webhook_deliveries SET available_at=now()`)
	mu.Lock()
	status = 200
	mu.Unlock()
	if _, err := p.Platform.DeliverOnce(t.Context(), 50); err != nil {
		t.Fatal(err)
	}
	// Pay => order.paid event; then verify signature on every received payload.
	rs.cashier.must("POST", "/orders/"+oid+"/payments", map[string]any{"id": uuid.NewString(), "method": "cash", "amount_cents": num(o.Body, "total_cents")}, 200)
	if _, err := p.Platform.DeliverOnce(t.Context(), 50); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	events := map[string]int{}
	for _, m := range got {
		raw := m["_raw"].(string)
		if platform.Sign(secret, []byte(raw)) != m["_sig"] {
			t.Fatalf("bad signature on %s", raw)
		}
		events[str(m, "event")]++
	}
	if events["order.placed"] != 1 || events["order.paid"] < 1 {
		t.Fatalf("events: %v", events)
	}
	// Replays/duplicates: re-running delivery sends nothing new for delivered events.
	before := len(got)
	mu.Unlock()
	_, _ = p.Platform.DeliverOnce(t.Context(), 50)
	mu.Lock()
	if len(got) != before {
		t.Fatalf("delivered events were re-sent: %d -> %d", before, len(got))
	}
	// Merchant can inspect deliveries; secrets are never listed.
	d := rs.owner.must("GET", "/integrations/webhooks/"+hid+"/deliveries", nil, 200)
	if !strings.Contains(string(d.Raw), "delivered") {
		t.Fatalf("deliveries: %s", d.Raw)
	}
	l := rs.owner.must("GET", "/integrations/webhooks", nil, 200)
	if strings.Contains(string(l.Raw), "whsec_") {
		t.Fatal("webhook secrets must not be listed")
	}
	// Another tenant's events are never sent to this endpoint.
	other := e.setup("Hook Other", "owner@hookother.test")
	other.cashier.must("POST", "/branches/"+other.branchID+"/shifts", map[string]any{}, 201)
	other.cashier.must("POST", "/orders", map[string]any{"id": uuid.NewString(), "branch_id": other.branchID, "type": "takeaway", "place": true, "lines": []any{line(other.latte, 1)}}, 201)
	mu.Unlock()
	_, _ = p.Platform.DeliverOnce(t.Context(), 50)
	mu.Lock()
	if len(got) != before {
		t.Fatalf("another tenant's order leaked to this webhook (%d -> %d)", before, len(got))
	}
	rs.cashier.expectErr("GET", "/integrations/webhooks", nil, 403, "forbidden")
}

func TestAPIKeysReadOnlyScopedAndRevocable(t *testing.T) {
	e := newEnv(t)
	rs := e.setup("Key Cafe", "owner@key.test")
	other := e.setup("Key Other", "owner@keyother.test")
	rs.cashier.must("POST", "/branches/"+rs.branchID+"/shifts", map[string]any{}, 201)
	rs.cashier.must("POST", "/orders", map[string]any{"id": uuid.NewString(), "branch_id": rs.branchID, "type": "takeaway", "place": true, "lines": []any{line(rs.latte, 1)}}, 201)

	rs.owner.expectErr("POST", "/integrations/api-keys", map[string]any{"name": "x", "scopes": []string{"admin"}}, 400, "bad_request")
	k := rs.owner.must("POST", "/integrations/api-keys", map[string]any{"name": "erp", "scopes": []string{"orders:read"}}, 201)
	key := str(k.Body, "key")
	if !strings.HasPrefix(key, "ros_") {
		t.Fatalf("key: %s", k.Raw)
	}
	// The secret is only returned once and stored hashed.
	if l := rs.owner.must("GET", "/integrations/api-keys", nil, 200); strings.Contains(string(l.Raw), key) {
		t.Fatal("api key secret must not be listed")
	}
	var stored string
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT key_hash FROM api_keys`).Scan(&stored)
	if strings.Contains(stored, key) || len(stored) != 64 {
		t.Fatalf("key must be stored hashed: %q", stored)
	}
	api := &client{e: e, token: key}
	r := api.must("GET", "/api/orders?branch_id="+rs.branchID, nil, 200)
	if len(jsonArr(r.Raw)) != 1 {
		t.Fatalf("orders: %s", r.Raw)
	}
	// Scope enforcement, read-only, and cross-tenant branch ids yield nothing.
	api.expectErr("GET", "/api/menu?branch_id="+rs.branchID, nil, 403, "forbidden")
	api.expectErr("POST", "/orders", map[string]any{"id": uuid.NewString()}, 401, "unauthorized") // a key is not a staff login
	api.expectErr("GET", "/staff", nil, 401, "unauthorized")
	if r := api.must("GET", "/api/orders?branch_id="+other.branchID, nil, 200); len(jsonArr(r.Raw)) != 0 {
		t.Fatalf("cross-tenant read via api key: %s", r.Raw)
	}
	(&client{e: e, token: "ros_deadbeef"}).expectErr("GET", "/api/orders", nil, 401, "unauthorized")
	(&client{e: e}).expectErr("GET", "/api/orders", nil, 401, "unauthorized")
	// Revocation is immediate; cashiers can't manage keys.
	rs.cashier.expectErr("POST", "/integrations/api-keys", map[string]any{"name": "x"}, 403, "forbidden")
	rs.owner.must("DELETE", "/integrations/api-keys/"+str(k.Body, "id"), nil, 200)
	api.expectErr("GET", "/api/orders?branch_id="+rs.branchID, nil, 401, "unauthorized")
}

func TestSupportModerationHealthAndCustomerControls(t *testing.T) {
	e := newEnv(t)
	rs := e.setup("Care Cafe", "owner@care.test")
	adm := e.admin()
	cust := e.customer("care@guest.test")
	cid := str(cust.must("GET", "/customer/me", nil, 200).Body, "id")
	rs.cashier.must("POST", "/branches/"+rs.branchID+"/shifts", map[string]any{}, 201)
	oid := uuid.NewString()
	o := rs.cashier.must("POST", "/orders", map[string]any{"id": oid, "branch_id": rs.branchID, "type": "takeaway", "place": true, "lines": []any{line(rs.tea, 1)}}, 201)
	rs.cashier.must("POST", "/orders/"+oid+"/customer", map[string]any{"customer_id": cid}, 200)
	rs.cashier.must("POST", "/orders/"+oid+"/payments", map[string]any{"id": uuid.NewString(), "method": "cash", "amount_cents": num(o.Body, "total_cents")}, 200)
	rs.cashier.must("POST", "/orders/"+oid+"/status", map[string]any{"status": "served"}, 200)

	// ---- support cases ----
	stranger := e.customer("stranger@guest.test")
	stranger.expectErr("POST", "/customer/support/cases", map[string]any{"kind": "dispute", "subject": "wrong charge", "order_id": oid}, 403, "forbidden")
	cs := cust.must("POST", "/customer/support/cases", map[string]any{"kind": "dispute", "subject": "Charged twice", "body": "see receipt", "order_id": oid}, 201)
	rs.owner.must("POST", "/support/cases", map[string]any{"kind": "support", "subject": "Printer question"}, 201)
	rs.owner.expectErr("POST", "/support/cases", map[string]any{"kind": "wat", "subject": "x"}, 400, "bad_request")
	list := adm.must("GET", "/admin/support/cases", nil, 200)
	if len(jsonArr(list.Raw)) != 2 {
		t.Fatalf("cases: %s", list.Raw)
	}
	rs.owner.expectErr("GET", "/admin/support/cases", nil, 403, "forbidden")
	adm.expectErr("POST", "/admin/support/cases/"+str(cs.Body, "id")+"/resolve", map[string]any{"status": "resolved"}, 400, "bad_request")
	adm.must("POST", "/admin/support/cases/"+str(cs.Body, "id")+"/resolve", map[string]any{"status": "resolved", "resolution": "Refund issued by merchant"}, 200)

	// ---- review moderation ----
	rv := cust.must("POST", "/customer/reviews", map[string]any{"order_id": oid, "rating": 1, "body": "abusive text"}, 201)
	rid := str(rv.Body, "id")
	cust.must("POST", "/reviews/"+rid+"/flag", nil, 200)
	if len(jsonArr(adm.must("GET", "/admin/flagged-reviews", nil, 200).Raw)) != 1 {
		t.Fatal("flagged review should be listed")
	}
	adm.expectErr("POST", "/admin/reviews/"+rid+"/moderate", map[string]any{"action": "hide"}, 400, "bad_request")
	adm.must("POST", "/admin/reviews/"+rid+"/moderate", map[string]any{"action": "hide", "reason": "abusive language"}, 200)
	g := &client{e: e}
	pr := g.must("GET", "/public/restaurants/"+rs.branchID+"/reviews", nil, 200)
	if strings.Contains(string(pr.Raw), "abusive") {
		t.Fatal("hidden review must not be public")
	}
	// ---- customer suspension revokes sessions immediately ----
	adm.must("POST", "/admin/customers/"+cid+"/status", map[string]any{"status": "disabled", "reason": "fraud"}, 200)
	cust.expectErr("GET", "/customer/me", nil, 401, "unauthorized")
	adm.expectErr("POST", "/admin/customers/"+cid+"/status", map[string]any{"status": "disabled"}, 400, "bad_request")

	// ---- audit & health ----
	au := adm.must("GET", "/admin/audit", nil, 200)
	if !strings.Contains(string(au.Raw), "admin.review.hide") || !strings.Contains(string(au.Raw), "admin.customer.status") {
		t.Fatalf("admin actions must be audited: %s", au.Raw)
	}
	h := adm.must("GET", "/admin/health", nil, 200)
	if str(h.Body, "status") == "" || obj(h.Body, "queues") == nil || num(obj(h.Body, "platform"), "merchants") < 1 {
		t.Fatalf("health: %s", h.Raw)
	}
	rs.owner.expectErr("GET", "/admin/health", nil, 403, "forbidden")
	// A stuck notification queue shows as degraded.
	_, _ = e.tu.Owner.Exec(t.Context(), `INSERT INTO notifications(customer_id,channel,template,created_at,status) SELECT id,'email','x',now()-interval '1 hour','pending' FROM customers LIMIT 1`)
	h = adm.must("GET", "/admin/health", nil, 200)
	if str(h.Body, "status") != "degraded" {
		t.Fatalf("stale queue must degrade health: %s", h.Raw)
	}
	_ = time.Now
}

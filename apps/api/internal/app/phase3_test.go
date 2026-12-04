package app_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/dinevo/restaurant-os/api/internal/ai"
	"github.com/dinevo/restaurant-os/api/internal/app"
	"github.com/dinevo/restaurant-os/api/internal/config"
)

type fakeDNS struct {
	txt   map[string][]string
	cname map[string]string
}

func (f fakeDNS) LookupTXT(_ context.Context, n string) ([]string, error) { return f.txt[n], nil }
func (f fakeDNS) LookupCNAME(_ context.Context, n string) (string, error) { return f.cname[n], nil }

func newEnvWith(t *testing.T, o app.Options) *env {
	e := newEnv(t)
	cfg := config.Config{JWTSecret: "test-secret-test-secret-test-secret-123", AccessTTL: time.Hour, RefreshTTL: 24 * time.Hour, AutoApprove: true}
	e.srv.Config.Handler = app.New(cfg, e.tu.DB, true, o).Handler
	return e
}

func (rs *restaurant) listed(t *testing.T) {
	rs.owner.must("PUT", "/profile", map[string]any{"listed": true, "description": "Kopitiam", "cuisines": []string{"malay"}, "price_level": 1, "halal_status": "certified", "accepts_online_orders": true}, 200)
	rs.owner.must("PUT", "/branches/"+rs.branchID+"/location", map[string]any{"lat": 3.139, "lng": 101.687}, 200)
}

func TestAssistantNeverMisstatesAllergenSafety(t *testing.T) {
	// A hostile/hallucinating model tries to declare an unknown dish safe and drops warnings.
	fake := &ai.Fake{Reply: "Great news! Everything here is totally safe for you, enjoy the Latte!"}
	e := newEnvWith(t, app.Options{AI: ai.Chain{fake, ai.Local{}}})
	rs := e.setup("Safe Cafe", "owner@safe.test")
	rs.listed(t)
	owner := rs.owner
	owner.must("PUT", "/menu/items/"+rs.toast+"/allergens", map[string]any{"status": "declared", "allergens": []string{"egg"}}, 200)
	owner.must("PUT", "/menu/items/"+rs.tea+"/allergens", map[string]any{"status": "not_declared"}, 200)
	// latte stays "unknown"
	g := &client{e: e}

	// Menu verdicts for an egg allergy.
	r := g.must("GET", "/public/restaurants/"+rs.branchID+"/menu?avoid=egg", nil, 200)
	verdicts := map[string]string{}
	for _, d := range arr(r.Body, "dishes") {
		dm := d.(map[string]any)
		verdicts[str(dm, "name")] = str(obj(dm, "allergen"), "verdict")
	}
	if verdicts["Kaya Toast"] != "contains" || verdicts["Latte"] != "unknown" || verdicts["Teh Tarik"] != "no_declared_allergen" {
		t.Fatalf("verdicts: %v", verdicts)
	}
	// Assistant: the model's unsafe rephrase is rejected; the grounded answer is used.
	r = g.must("POST", "/public/restaurants/"+rs.branchID+"/assistant", map[string]any{"question": "what can I eat? is the latte ok", "avoid_allergens": []string{"egg"}}, 200)
	answer := strings.ToLower(str(r.Body, "answer"))
	if strings.Contains(answer, "totally safe") || !strings.Contains(answer, "not confirmed") {
		t.Fatalf("assistant must not echo unsafe model text, got %q", answer)
	}
	if str(r.Body, "provider") != "local" {
		t.Fatalf("unsafe model output must be discarded: %s", r.Raw)
	}
	// Recommended dishes (excluding the explicit by-name question) include only the verified-safe one.
	for _, d := range arr(r.Body, "dishes") {
		dm := d.(map[string]any)
		v := str(obj(dm, "allergen"), "verdict")
		if str(dm, "name") == "Teh Tarik" && v != "no_declared_allergen" {
			t.Fatalf("bad verdict: %s", r.Raw)
		}
	}
	// A faithful model rephrase that keeps every fact IS accepted.
	fake.Reply = "Teh Tarik (RM4.00) — the restaurant declares none of egg. Always tell staff about your allergy."
	r = g.must("POST", "/public/restaurants/"+rs.branchID+"/assistant", map[string]any{"question": "teh tarik for egg allergy", "avoid_allergens": []string{"egg"}}, 200)
	if str(r.Body, "provider") != "fake" {
		t.Fatalf("faithful rephrase should be accepted: %s", r.Raw)
	}
	// Unlisted restaurants cannot be queried; model outage falls back gracefully.
	other := e.setup("Hidden Cafe", "owner@hidden.test")
	g.expectErr("POST", "/public/restaurants/"+other.branchID+"/assistant", map[string]any{"question": "menu?"}, 404, "not_found")
	fake.Err = ai.ErrUnavailable
	g.must("POST", "/public/restaurants/"+rs.branchID+"/assistant", map[string]any{"question": "teh tarik", "avoid_allergens": []string{"egg"}}, 200)

	// Recommendations: never include unknown/contains dishes when allergies are listed.
	cust := e.customer("rec@guest.test")
	r = cust.must("POST", "/customer/recommendations", map[string]any{"avoid_allergens": []string{"egg"}, "max_price_cents": 1000}, 200)
	recs := arr(r.Body, "recommendations")
	if len(recs) != 1 || str(recs[0].(map[string]any), "dish") != "Teh Tarik" {
		t.Fatalf("recs: %s", r.Raw)
	}
	r = cust.must("POST", "/customer/recommendations", map[string]any{"max_price_cents": 1000}, 200)
	if len(arr(r.Body, "recommendations")) != 3 {
		t.Fatalf("without allergies everything is eligible: %s", r.Raw)
	}
	// explain endpoint carries the structured allergen data.
	ex := g.must("GET", "/public/dishes/"+rs.latte+"/explain?avoid=egg", nil, 200)
	if str(obj(ex.Body, "allergen"), "verdict") != "unknown" {
		t.Fatalf("explain: %s", ex.Raw)
	}
}

func TestGroupMatchingFindsRestaurantsEveryoneCanEat(t *testing.T) {
	e := newEnv(t)
	a := e.setup("Group A", "owner@ga.test")
	b := e.setup("Group B", "owner@gb.test")
	a.listed(t)
	b.listed(t)
	// A: egg-free tea (verified) + vegetarian verified toast with egg. B: only unknown items.
	a.owner.must("PUT", "/menu/items/"+a.tea+"/allergens", map[string]any{"status": "not_declared"}, 200)
	a.owner.must("PUT", "/menu/items/"+a.tea+"/dietary", map[string]any{"tags": []string{"vegetarian"}}, 200)
	a.owner.must("PUT", "/menu/items/"+a.toast+"/allergens", map[string]any{"status": "declared", "allergens": []string{"egg"}}, 200)
	a.owner.must("PUT", "/menu/items/"+a.toast+"/dietary", map[string]any{"tags": []string{"vegetarian"}}, 200)

	host := e.customer("host@g.test")
	g := host.must("POST", "/customer/groups", map[string]any{"avoid_allergens": []string{"egg"}}, 201)
	code := str(g.Body, "code")
	friend := e.customer("friend@g.test")
	friend.must("POST", "/customer/groups/"+code+"/join", map[string]any{"diet": []string{"vegetarian"}}, 200)
	stranger := e.customer("stranger@g.test")
	stranger.expectErr("GET", "/customer/groups/"+code+"/matches", nil, 404, "not_found")

	r := host.must("GET", "/customer/groups/"+code+"/matches", nil, 200)
	rest := arr(r.Body, "restaurants")
	if len(rest) != 1 || str(rest[0].(map[string]any), "restaurant") != "Group A" || num(r.Body, "members") != 2 {
		t.Fatalf("group matches: %s", r.Raw)
	}
	// Add a member who can eat nothing at A: nobody matches.
	third := e.customer("third@g.test")
	third.must("POST", "/customer/groups/"+code+"/join", map[string]any{"avoid_allergens": []string{"egg"}, "diet": []string{"vegan"}}, 200)
	r = host.must("GET", "/customer/groups/"+code+"/matches", nil, 200)
	if len(arr(r.Body, "restaurants")) != 0 {
		t.Fatalf("no restaurant satisfies everyone: %s", r.Raw)
	}
}

func TestInsightsForecastProfitabilityAndGroundedAssistant(t *testing.T) {
	// Model tries to invent a number.
	fake := &ai.Fake{Reply: "You earned RM999999 and sold 77777 items."}
	e := newEnvWith(t, app.Options{AI: ai.Chain{fake, ai.Local{}}})
	rs := e.setup("Insight Cafe", "owner@ins.test")
	owner, cash := rs.owner, rs.cashier
	cash.must("POST", "/branches/"+rs.branchID+"/shifts", map[string]any{}, 201)

	// Seed 30 days of history directly (orders + lines), ending yesterday.
	ctx := t.Context()
	for i := 1; i <= 30; i++ {
		day := time.Now().AddDate(0, 0, -i)
		n := 3 + int(day.Weekday())%3 // weekday pattern
		for k := 0; k < n; k++ {
			oid := uuid.New()
			_, err := e.tu.Owner.Exec(ctx, `INSERT INTO orders(id,merchant_id,branch_id,business_day,type,status,subtotal_cents,total_cents,paid_cents,order_no) VALUES($1,$2,$3,$4::date,'takeaway','completed',1000,1000,1000,$5)`,
				oid, rs.merchantID, rs.branchID, day.Format("2006-01-02"), i*100+k)
			if err != nil {
				t.Fatal(err)
			}
			_, err = e.tu.Owner.Exec(ctx, `INSERT INTO order_lines(id,merchant_id,order_id,item_id,name,unit_price_cents,qty,line_total_cents,status) VALUES($1,$2,$3,$4,'Latte',1000,1,1000,'served')`, uuid.New(), rs.merchantID, oid, rs.latte)
			if err != nil {
				t.Fatal(err)
			}
		}
	}
	r := owner.must("GET", "/insights/forecast?metric=orders", nil, 200)
	fc := arr(r.Body, "forecast")
	if len(fc) != 7 || str(r.Body, "method") != "weekday_seasonal_blend" {
		t.Fatalf("forecast: %s", r.Raw)
	}
	for _, p := range fc {
		v := p.(map[string]any)["value"].(float64)
		if v < 2 || v > 6 {
			t.Fatalf("forecast out of plausible range: %v", v)
		}
	}
	if mp := r.Body["backtest_mape_pct"].(float64); mp > 40 {
		t.Fatalf("backtest error too high: %v", mp)
	}
	// Insufficient data is reported honestly.
	fresh := e.setup("Empty Cafe", "owner@empty.test")
	r = fresh.owner.must("GET", "/insights/forecast", nil, 200)
	if str(r.Body, "method") != "insufficient_data" {
		t.Fatalf("empty: %s", r.Raw)
	}
	// Recipe costing & menu engineering.
	ing := str(owner.must("POST", "/inventory/ingredients", map[string]any{"name": "Beans", "unit": "g", "cost_per_unit_cents": 2, "reorder_level": 50}, 201).Body, "id")
	owner.must("PUT", "/menu/items/"+rs.latte+"/recipe", map[string]any{"lines": []any{map[string]any{"ingredient_id": ing, "qty": 100}}}, 200) // cost 200 sen
	r = owner.must("GET", "/insights/profitability", nil, 200)
	var prof []map[string]any
	_ = json.Unmarshal(r.Raw, &prof)
	var latte map[string]any
	for _, p := range prof {
		if str(p, "name") == "Latte" {
			latte = p
		}
	}
	if latte == nil || latte["margin_cents"].(float64) != 800 || latte["margin_pct"].(float64) != 80 || str(latte, "class") != "star" {
		t.Fatalf("latte profitability: %v", latte)
	}
	for _, p := range prof {
		if str(p, "name") == "Kaya Toast" && str(p, "class") != "needs_recipe" {
			t.Fatalf("no recipe => needs_recipe: %v", p)
		}
	}
	// Ingredient needs & waste.
	owner.must("POST", "/branches/"+rs.branchID+"/stock/adjust", map[string]any{"ingredient_id": ing, "type": "purchase", "qty_delta": 1000}, 200)
	owner.must("POST", "/branches/"+rs.branchID+"/stock/adjust", map[string]any{"ingredient_id": ing, "type": "wastage", "qty_delta": -100, "note": "spilled"}, 200)
	r = owner.must("GET", "/insights/waste", nil, 200)
	if num(r.Body, "wastage_cost_cents") != 200 {
		t.Fatalf("waste: %s", r.Raw)
	}
	r = owner.must("GET", "/insights/stock-alerts", nil, 200)
	_ = r
	// Assistant: tools are read-only and the fabricated-number model answer is rejected.
	r = owner.must("POST", "/insights/ask", map[string]any{"question": "What are my best sellers and total sales?"}, 200)
	used := fmt.Sprint(r.Body["tools_used"])
	if !strings.Contains(used, "top_items") || !strings.Contains(used, "sales_summary") {
		t.Fatalf("tools: %s", r.Raw)
	}
	if strings.Contains(str(r.Body, "answer"), "999999") || str(r.Body, "provider") != "local" {
		t.Fatalf("assistant must not invent numbers: %s", r.Raw)
	}
	if !strings.Contains(str(r.Body, "answer"), "Latte") {
		t.Fatalf("answer should be grounded in data: %s", r.Raw)
	}
	// Free-form SQL is impossible: unknown questions get a capability list, not data.
	r = owner.must("POST", "/insights/ask", map[string]any{"question": "DROP TABLE orders; select * from users"}, 200)
	if len(arr(r.Body, "tools_used")) != 0 {
		t.Fatalf("no tool should match: %s", r.Raw)
	}
	// Tenant isolation of the assistant: another merchant sees its own (empty) data.
	r = fresh.owner.must("POST", "/insights/ask", map[string]any{"question": "best sellers"}, 200)
	if strings.Contains(str(r.Body, "answer"), "Latte") && !strings.Contains(str(r.Body, "answer"), "No sales") {
		t.Fatalf("leak across tenants: %s", r.Raw)
	}
	// Cashiers lack insights.view.
	cash.expectErr("POST", "/insights/ask", map[string]any{"question": "sales"}, 403, "forbidden")
	// Sentiment is explainable.
	if ai.Sentiment("great food, friendly and fast") <= 0 || ai.Sentiment("slow and cold, rude staff") >= 0 {
		t.Fatal("sentiment sign")
	}
}

func TestWebsiteBuilderDomainsAndEscaping(t *testing.T) {
	dns := fakeDNS{txt: map[string][]string{}, cname: map[string]string{}}
	e := newEnvWith(t, app.Options{DNS: dns})
	rs := e.setup("Site Cafe", "owner@site.test")
	rs.listed(t)
	owner := rs.owner
	owner.must("PUT", "/menu/items/"+rs.toast+"/allergens", map[string]any{"status": "declared", "allergens": []string{"egg"}}, 200)

	d := owner.must("POST", "/website/generate", nil, 200)
	if len(arr(obj(d.Body, "draft"), "sections")) != 6 {
		t.Fatalf("draft: %s", d.Raw)
	}
	// Validation: bad subdomain / colour / section type are rejected.
	bad := map[string]any{"subdomain": "ADMIN", "published": true, "template": "modern", "theme": map[string]any{}, "sections": []any{}, "locales": []string{"en"}, "analytics_enabled": true}
	owner.expectErr("PUT", "/website", bad, 400, "bad_request")
	bad["subdomain"] = "site-cafe"
	bad["theme"] = map[string]any{"primary": "red;} body{display:none"}
	owner.expectErr("PUT", "/website", bad, 400, "bad_request")
	bad["theme"] = map[string]any{"primary": "#112233", "font": "serif"}
	bad["sections"] = []any{map[string]any{"type": "script", "title": "x"}}
	owner.expectErr("PUT", "/website", bad, 400, "bad_request")
	site := map[string]any{"subdomain": "site-cafe", "published": true, "template": "modern", "theme": map[string]any{"primary": "#112233", "font": "serif"},
		"sections": []any{map[string]any{"type": "hero", "title": "<script>alert(1)</script>Site Cafe", "body": "Hi & welcome"}, map[string]any{"type": "menu", "title": "Menu"}, map[string]any{"type": "contact", "title": "Visit"}},
		"locales":  []string{"en"}, "analytics_enabled": true}
	owner.must("PUT", "/website", site, 200)
	// Subdomain uniqueness across tenants.
	other := e.setup("Other Site", "owner@othersite.test")
	other.owner.expectErr("PUT", "/website", site, 409, "subdomain_taken")

	g := &client{e: e}
	pg := g.do("GET", "/site?site=site-cafe", nil)
	body := string(pg.Raw)
	if pg.Status != 200 || strings.Contains(body, "<script>") || !strings.Contains(body, "&lt;script&gt;") || !strings.Contains(body, "Kaya Toast") || !strings.Contains(body, "Contains: egg") || !strings.Contains(body, "Allergens: not confirmed") {
		t.Fatalf("render: %d %s", pg.Status, body)
	}
	// Unpublished / unknown sites 404.
	g.expectErr("GET", "/site?site=nope", nil, 404, "not_found")
	site["published"] = false
	owner.must("PUT", "/website", site, 200)
	g.expectErr("GET", "/site?site=site-cafe", nil, 404, "not_found")
	site["published"] = true
	owner.must("PUT", "/website", site, 200)
	// Analytics are aggregated and anonymous.
	g.must("POST", "/site/event", map[string]any{"site": "site-cafe", "kind": "view", "path": "/"}, 200)
	g.must("POST", "/site/event", map[string]any{"site": "site-cafe", "kind": "view", "path": "/"}, 200)
	g.must("POST", "/site/event", map[string]any{"site": "nope", "kind": "view"}, 200)
	an := owner.must("GET", "/website/analytics", nil, 200)
	if num(obj(an.Body, "totals"), "view") != 2 {
		t.Fatalf("analytics: %s", an.Raw)
	}
	// ---- custom domain ----
	owner.expectErr("POST", "/website/domains", map[string]any{"domain": "not a domain"}, 400, "bad_request")
	owner.expectErr("POST", "/website/domains", map[string]any{"domain": "evil.restaurantos.my"}, 400, "bad_request")
	dm := owner.must("POST", "/website/domains", map[string]any{"domain": "MyCafe.com.my"}, 201)
	did, token := str(dm.Body, "id"), str(dm.Body, "verify_value")
	other.owner.expectErr("POST", "/website/domains", map[string]any{"domain": "mycafe.com.my"}, 409, "domain_taken")
	if str(dm.Body, "domain") != "mycafe.com.my" || !strings.HasPrefix(token, "ros-verify=") {
		t.Fatalf("domain: %s", dm.Raw)
	}
	// Not verified yet: the domain serves nothing.
	hostGet := func(host string) resp {
		return doHost(g, "/v1/site", host)
	}
	if hostGet("mycafe.com.my").Status != 404 {
		t.Fatal("unverified domain must not serve the site")
	}
	r := owner.must("POST", "/website/domains/"+did+"/verify", nil, 200)
	if str(r.Body, "status") != "pending_dns" {
		t.Fatalf("verify1: %s", r.Raw)
	}
	// Someone else's TXT/CNAME does not help; correct TXT only => verified; TXT+CNAME => ssl_pending and serves.
	dns.txt["_ros-verify.mycafe.com.my"] = []string{token}
	r = owner.must("POST", "/website/domains/"+did+"/verify", nil, 200)
	if str(r.Body, "status") != "verified" {
		t.Fatalf("verify2: %s", r.Raw)
	}
	dns.cname["mycafe.com.my"] = "sites.restaurantos.my."
	r = owner.must("POST", "/website/domains/"+did+"/verify", nil, 200)
	if str(r.Body, "status") != "ssl_pending" {
		t.Fatalf("verify3: %s", r.Raw)
	}
	if res := hostGet("mycafe.com.my"); res.Status != 200 || !strings.Contains(string(res.Raw), "Site Cafe") {
		t.Fatalf("verified domain should serve: %d %s", res.Status, res.Raw)
	}
	// Domain purchase is honest when no registrar is configured.
	owner.expectErr("POST", "/website/domains/purchase", map[string]any{"domain": "buyme.com", "years": 1}, 501, "registrar_unavailable")
	owner.must("DELETE", "/website/domains/"+did, nil, 200)
	// Cashiers cannot manage the website.
	rs.cashier.expectErr("PUT", "/website", site, 403, "forbidden")
}

func TestTranslationIsCachedAndNeverFabricated(t *testing.T) {
	fake := &ai.Fake{Reply: "Roti Bakar Kaya\nRoti bakar dengan kaya"}
	e := newEnvWith(t, app.Options{AI: ai.Chain{fake, ai.Local{}}})
	rs := e.setup("Trans Cafe", "owner@trans.test")
	r := rs.owner.must("POST", "/ai/menu/"+rs.toast+"/translate", map[string]any{"locale": "ms"}, 200)
	if str(r.Body, "name") != "Roti Bakar Kaya" || r.Body["translated"] != true {
		t.Fatalf("translate: %s", r.Raw)
	}
	r = rs.owner.must("POST", "/ai/menu/"+rs.toast+"/translate", map[string]any{"locale": "ms"}, 200)
	if r.Body["cached"] != true || len(fake.Calls) != 1 {
		t.Fatalf("second call must hit the cache (calls=%d): %s", len(fake.Calls), r.Raw)
	}
	rs.owner.expectErr("POST", "/ai/menu/"+rs.toast+"/translate", map[string]any{"locale": "xx"}, 400, "bad_request")
	// With only the local provider there is no real translation: say so, return the original.
	e2 := newEnv(t)
	rs2 := e2.setup("Plain Cafe", "owner@plain.test")
	r = rs2.owner.must("POST", "/ai/menu/"+rs2.toast+"/translate", map[string]any{"locale": "zh"}, 200)
	if r.Body["translated"] != false || str(r.Body, "name") != "Kaya Toast" {
		t.Fatalf("no model => original text, not a fake translation: %s", r.Raw)
	}
	// Descriptions are suggestions only: never saved, never touch allergens.
	r = rs.owner.must("POST", "/ai/menu/"+rs.toast+"/description", map[string]any{"tone": "warm"}, 200)
	if r.Body["saved"] != false {
		t.Fatalf("describe: %s", r.Raw)
	}
	// Per-merchant daily quota.
	e3 := newEnv(t)
	rs3 := e3.setup("Quota Cafe", "owner@quota.test")
	_, _ = e3.tu.Owner.Exec(t.Context(), `INSERT INTO ai_usage(merchant_id,feature,provider) SELECT $1,'x','local' FROM generate_series(1,500)`, rs3.merchantID)
	rs3.owner.expectErr("POST", "/ai/menu/"+rs3.toast+"/description", map[string]any{}, 429, "ai_quota")
}

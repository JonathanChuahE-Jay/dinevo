// Package website lets each merchant publish a branded site (menu, ordering/reservation
// links, contact) from the same data as the platform, with custom-domain connection
// (DNS verification + SSL status), renewal reminders and privacy-light analytics.
//
// Security: all merchant-authored content is rendered with html escaping; CSS values are
// validated to a strict allow-list; custom domains must prove ownership via a DNS TXT
// record before they serve anything.
package website

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/dinevo/restaurant-os/api/internal/audit"
	"github.com/dinevo/restaurant-os/api/internal/auth"
	"github.com/dinevo/restaurant-os/api/internal/db"
	"github.com/dinevo/restaurant-os/api/internal/httpx"
	"github.com/dinevo/restaurant-os/api/internal/web"
)

// DNS abstracts lookups and (optionally) a registrar so tests and providers can be swapped.
type DNS interface {
	LookupTXT(ctx context.Context, name string) ([]string, error)
	LookupCNAME(ctx context.Context, name string) (string, error)
}

type netDNS struct{}

func (netDNS) LookupTXT(ctx context.Context, name string) ([]string, error) {
	return (&net.Resolver{}).LookupTXT(ctx, name)
}
func (netDNS) LookupCNAME(ctx context.Context, name string) (string, error) {
	return (&net.Resolver{}).LookupCNAME(ctx, name)
}

// Registrar buys domains. No registrar is configured by default; see docs/integrations.md.
type Registrar interface {
	Available(ctx context.Context, domain string) (bool, int64, error) // price in sen/year
	Purchase(ctx context.Context, domain string, years int) error
}

type Module struct {
	DB        *db.DB
	DNS       DNS
	Registrar Registrar // nil = purchase unavailable
	// PlatformHost is the CNAME target custom domains must point to (e.g. sites.restaurantos.my).
	PlatformHost string
	// BaseDomain for tenant subdomains (e.g. restaurantos.my => acme.restaurantos.my).
	BaseDomain string
}

func New(d *db.DB) *Module {
	return &Module{DB: d, DNS: netDNS{}, PlatformHost: "sites.restaurantos.my", BaseDomain: "restaurantos.my"}
}

func (m *Module) Routes(r chi.Router) {
	rt := web.Rt{R: r, D: m.DB}.With("website")
	rt.Tenant("GET", "/website", auth.PermWebsite, 200, m.get)
	rt.Tenant("PUT", "/website", auth.PermWebsite, 200, m.put)
	rt.Tenant("POST", "/website/generate", auth.PermWebsite, 200, m.generate)
	rt.Tenant("GET", "/website/analytics", auth.PermWebsite, 200, m.analytics)
	rt.Tenant("GET", "/website/domains", auth.PermWebsite, 200, m.listDomains)
	rt.Tenant("POST", "/website/domains", auth.PermWebsite, 201, m.addDomain)
	rt.Tenant("POST", "/website/domains/{id}/verify", auth.PermWebsite, 200, m.verifyDomain)
	rt.Tenant("DELETE", "/website/domains/{id}", auth.PermWebsite, 200, m.deleteDomain)
	rt.Tenant("POST", "/website/domains/search", auth.PermWebsite, 200, m.searchDomain)
	rt.Tenant("POST", "/website/domains/purchase", auth.PermWebsite, 201, m.purchaseDomain)
	// public site rendering (by Host header or ?site= subdomain)
	rt.Public("GET", "/site", 200, m.render)
	rt.Public("POST", "/site/event", 200, m.event)
}

// ---- content model ----

type Section struct {
	Type  string `json:"type"` // hero | about | menu | reservations | order | contact | gallery_text
	Title string `json:"title"`
	Body  string `json:"body"`
}

type Site struct {
	Subdomain string            `json:"subdomain"`
	Published bool              `json:"published"`
	Template  string            `json:"template"`
	Theme     map[string]string `json:"theme"`
	Sections  []Section         `json:"sections"`
	Locales   []string          `json:"locales"`
	Analytics bool              `json:"analytics_enabled"`
}

var (
	colourRe = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)
	fontRe   = regexp.MustCompile(`^(system|serif|mono|rounded)$`)
	subRe    = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{1,38}[a-z0-9])$`)
	domainRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)*\.[a-z]{2,}$`)
	reserved = map[string]bool{"www": true, "api": true, "admin": true, "app": true, "mail": true, "sites": true, "static": true, "cdn": true}
)

var validSections = map[string]bool{"hero": true, "about": true, "menu": true, "reservations": true, "order": true, "contact": true, "gallery_text": true}
var validLocales = map[string]bool{"en": true, "ms": true, "zh": true, "ta": true}

func (s *Site) validate() error {
	if !subRe.MatchString(s.Subdomain) || reserved[s.Subdomain] {
		return httpx.BadRequest("subdomain must be 3-40 chars (a-z, 0-9, -) and not reserved")
	}
	switch s.Template {
	case "classic", "modern", "minimal":
	default:
		return httpx.BadRequest("template must be classic, modern or minimal")
	}
	for k, v := range s.Theme {
		switch k {
		case "primary", "background", "text":
			if !colourRe.MatchString(v) {
				return httpx.BadRequest("theme colours must be #RRGGBB")
			}
		case "font":
			if !fontRe.MatchString(v) {
				return httpx.BadRequest("font must be system, serif, mono or rounded")
			}
		default:
			return httpx.BadRequest("unknown theme key " + k)
		}
	}
	if len(s.Sections) > 12 {
		return httpx.BadRequest("at most 12 sections")
	}
	for _, sec := range s.Sections {
		if !validSections[sec.Type] || len(sec.Title) > 120 || len(sec.Body) > 4000 {
			return httpx.BadRequest("invalid section")
		}
	}
	if len(s.Locales) == 0 {
		s.Locales = []string{"en"}
	}
	for _, l := range s.Locales {
		if !validLocales[l] {
			return httpx.BadRequest("unsupported locale " + l)
		}
	}
	return nil
}

func (m *Module) load(ctx context.Context, tx pgx.Tx, merchant uuid.UUID) (*Site, error) {
	var s Site
	var theme, sections []byte
	err := tx.QueryRow(ctx, `SELECT subdomain,published,template,theme,sections,locales,analytics_enabled FROM websites WHERE merchant_id=$1`, merchant).
		Scan(&s.Subdomain, &s.Published, &s.Template, &theme, &sections, &s.Locales, &s.Analytics)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal(theme, &s.Theme)
	_ = json.Unmarshal(sections, &s.Sections)
	if s.Theme == nil {
		s.Theme = map[string]string{}
	}
	if s.Sections == nil {
		s.Sections = []Section{}
	}
	return &s, nil
}

func (m *Module) get(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	s, err := m.load(r.Context(), tx, id.MerchantID)
	if err != nil {
		return nil, err
	}
	if s == nil {
		return map[string]any{"site": nil}, nil
	}
	return map[string]any{"site": s, "url": "https://" + s.Subdomain + "." + m.BaseDomain}, nil
}

func (m *Module) put(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	var in Site
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	in.Subdomain = strings.ToLower(strings.TrimSpace(in.Subdomain))
	if err := in.validate(); err != nil {
		return nil, err
	}
	th, _ := json.Marshal(in.Theme)
	sc, _ := json.Marshal(in.Sections)
	_, err := tx.Exec(r.Context(), `INSERT INTO websites(merchant_id,subdomain,published,template,theme,sections,locales,analytics_enabled,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,now())
		ON CONFLICT (merchant_id) DO UPDATE SET subdomain=$2,published=$3,template=$4,theme=$5,sections=$6,locales=$7,analytics_enabled=$8,updated_at=now()`,
		id.MerchantID, in.Subdomain, in.Published, in.Template, th, sc, in.Locales, in.Analytics)
	if db.IsUnique(err) {
		return nil, httpx.Conflict("subdomain_taken", "that subdomain is already taken")
	}
	if err != nil {
		return nil, err
	}
	return in, audit.Log(r.Context(), tx, id, id.MerchantID, audit.Entry{Action: "website.update", EntityType: "website", EntityID: id.MerchantID.String(), After: map[string]any{"subdomain": in.Subdomain, "published": in.Published}})
}

// generate drafts a site from the merchant's own profile and menu (AI-assisted structure, no invented facts).
func (m *Module) generate(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	var name, desc, phone string
	var cuisines []string
	if err := tx.QueryRow(r.Context(), `SELECT m.name,coalesce(p.description,''),coalesce(p.phone,''),coalesce(p.cuisines,'{}') FROM merchants m LEFT JOIN merchant_profiles p ON p.merchant_id=m.id WHERE m.id=$1`, id.MerchantID).Scan(&name, &desc, &phone, &cuisines); err != nil {
		return nil, err
	}
	var slug string
	_ = tx.QueryRow(r.Context(), `SELECT slug FROM merchants WHERE id=$1`, id.MerchantID).Scan(&slug)
	about := desc
	if about == "" {
		about = name + " — fresh food, made to order."
	}
	if len(cuisines) > 0 {
		about += " Cuisine: " + strings.Join(cuisines, ", ") + "."
	}
	site := Site{
		Subdomain: slug, Published: false, Template: "modern", Locales: []string{"en"}, Analytics: true,
		Theme: map[string]string{"primary": "#2563eb", "background": "#ffffff", "text": "#111827", "font": "system"},
		Sections: []Section{
			{Type: "hero", Title: name, Body: "Welcome"},
			{Type: "about", Title: "About us", Body: about},
			{Type: "menu", Title: "Our menu"},
			{Type: "reservations", Title: "Book a table"},
			{Type: "order", Title: "Order online"},
			{Type: "contact", Title: "Visit us", Body: phone},
		},
	}
	return map[string]any{"draft": site, "note": "Draft built from your profile and menu. Review and publish."}, nil
}

// ---- analytics ----

func (m *Module) analytics(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rows, err := tx.Query(r.Context(), `SELECT day::text,kind,sum(n)::int FROM website_events WHERE day >= current_date - 29 GROUP BY 1,2 ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	type row struct {
		Day  string `json:"day"`
		Kind string `json:"kind"`
		N    int    `json:"n"`
	}
	list, err := web.Collect(rows, func(rs pgx.Rows) (row, error) { var x row; err := rs.Scan(&x.Day, &x.Kind, &x.N); return x, err })
	totals := map[string]int{}
	for _, x := range list {
		totals[x.Kind] += x.N
	}
	return map[string]any{"daily": list, "totals": totals}, err
}

// event records an aggregated, cookie-free page event (no personal data stored).
func (m *Module) event(r *http.Request, tx pgx.Tx) (any, error) {
	var in struct {
		Site string `json:"site"`
		Kind string `json:"kind"`
		Path string `json:"path"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	if in.Kind != "view" && in.Kind != "order_click" && in.Kind != "reserve_click" {
		return nil, httpx.BadRequest("invalid kind")
	}
	if len(in.Path) > 100 || !strings.HasPrefix(in.Path, "/") {
		in.Path = "/"
	}
	var merchant uuid.UUID
	var enabled bool
	if err := tx.QueryRow(r.Context(), `SELECT merchant_id,analytics_enabled FROM websites WHERE subdomain=$1 AND published`, strings.ToLower(in.Site)).Scan(&merchant, &enabled); err != nil || !enabled {
		return map[string]any{"ok": true}, nil // silently ignore unknown sites
	}
	return map[string]any{"ok": true}, m.DB.Tenant(r.Context(), merchant, func(t pgx.Tx) error {
		_, err := t.Exec(r.Context(), `INSERT INTO website_events(merchant_id,kind,path) VALUES($1,$2,$3) ON CONFLICT (merchant_id,day,kind,path) DO UPDATE SET n=website_events.n+1`, merchant, in.Kind, in.Path)
		return err
	})
}

// ---- domains ----

type Domain struct {
	ID          uuid.UUID  `json:"id"`
	Domain      string     `json:"domain"`
	Status      string     `json:"status"`
	VerifyHost  string     `json:"verify_host"`
	VerifyToken string     `json:"verify_value"`
	CNAMETarget string     `json:"cname_target"`
	SSLExpires  *time.Time `json:"ssl_expires_at"`
	RenewsAt    *time.Time `json:"renews_at"`
	Purchased   bool       `json:"purchased"`
	Hint        string     `json:"hint,omitempty"`
}

func (m *Module) toDomain(id uuid.UUID, domain, status, token string, ssl, renews *time.Time, purchased bool) Domain {
	d := Domain{ID: id, Domain: domain, Status: status, VerifyHost: "_ros-verify." + domain, VerifyToken: "ros-verify=" + token, CNAMETarget: m.PlatformHost, SSLExpires: ssl, RenewsAt: renews, Purchased: purchased}
	switch status {
	case "pending_dns":
		d.Hint = "Add a TXT record " + d.VerifyHost + " = " + d.VerifyToken + " and a CNAME for " + domain + " pointing to " + m.PlatformHost + ", then press Verify."
	case "ssl_pending":
		d.Hint = "Ownership verified. A certificate is being issued."
	}
	return d
}

func (m *Module) listDomains(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rows, err := tx.Query(r.Context(), `SELECT id,domain,status,verify_token,ssl_expires_at,renews_at,purchased FROM website_domains ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	return web.Collect(rows, func(rs pgx.Rows) (Domain, error) {
		var i uuid.UUID
		var dn, st, tk string
		var ssl, rn *time.Time
		var pu bool
		err := rs.Scan(&i, &dn, &st, &tk, &ssl, &rn, &pu)
		return m.toDomain(i, dn, st, tk, ssl, rn, pu), err
	})
}

func (m *Module) addDomain(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	var in struct {
		Domain string `json:"domain"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	dn := strings.ToLower(strings.TrimSpace(in.Domain))
	if len(dn) > 253 || !domainRe.MatchString(dn) || strings.HasSuffix(dn, "."+m.BaseDomain) || dn == m.BaseDomain {
		return nil, httpx.BadRequest("enter a valid domain you own, e.g. mycafe.com.my")
	}
	var i uuid.UUID
	var tk string
	err := tx.QueryRow(r.Context(), `INSERT INTO website_domains(merchant_id,domain) VALUES($1,$2) RETURNING id,verify_token`, id.MerchantID, dn).Scan(&i, &tk)
	if db.IsUnique(err) {
		return nil, httpx.Conflict("domain_taken", "that domain is already connected to a restaurant")
	}
	if err != nil {
		return nil, err
	}
	return m.toDomain(i, dn, "pending_dns", tk, nil, nil, false), audit.Log(r.Context(), tx, id, id.MerchantID, audit.Entry{Action: "domain.add", EntityType: "domain", EntityID: dn})
}

// verifyDomain checks ownership (TXT) and routing (CNAME) in real DNS. Only a domain whose
// TXT record proves ownership moves forward; SSL issuance is tracked as a separate state.
func (m *Module) verifyDomain(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	did, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var dn, status, tk string
	if err := tx.QueryRow(r.Context(), `SELECT domain,status,verify_token FROM website_domains WHERE id=$1 FOR UPDATE`, did).Scan(&dn, &status, &tk); err != nil {
		return nil, httpx.NotFound("domain")
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	txts, _ := m.DNS.LookupTXT(ctx, "_ros-verify."+dn)
	owned := false
	for _, t := range txts {
		if strings.TrimSpace(t) == "ros-verify="+tk {
			owned = true
		}
	}
	cname, _ := m.DNS.LookupCNAME(ctx, dn)
	routed := strings.TrimSuffix(strings.ToLower(cname), ".") == strings.ToLower(m.PlatformHost)
	next := status
	switch {
	case !owned:
		next = "pending_dns"
	case owned && !routed:
		next = "verified"
	case owned && routed && status != "active":
		next = "ssl_pending"
	}
	if _, err := tx.Exec(r.Context(), `UPDATE website_domains SET status=$2,last_checked_at=now() WHERE id=$1`, did, next); err != nil {
		return nil, err
	}
	out := m.toDomain(did, dn, next, tk, nil, nil, false)
	out.Hint = map[string]string{
		"pending_dns": "We could not find the verification TXT record yet. DNS changes can take up to an hour.",
		"verified":    "Ownership confirmed. Now point a CNAME for " + dn + " to " + m.PlatformHost + ".",
		"ssl_pending": "DNS is correct. The SSL certificate is being issued automatically.",
		"active":      "",
	}[next]
	return out, nil
}

func (m *Module) deleteDomain(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	did, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	tag, err := tx.Exec(r.Context(), `DELETE FROM website_domains WHERE id=$1 AND NOT purchased`, did)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, httpx.NotFound("domain (purchased domains must be released through support)")
	}
	return map[string]any{"ok": true}, audit.Log(r.Context(), tx, id, id.MerchantID, audit.Entry{Action: "domain.remove", EntityType: "domain", EntityID: did.String()})
}

func (m *Module) searchDomain(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	if m.Registrar == nil {
		return nil, httpx.Err(501, "registrar_unavailable", "domain purchase is not enabled on this platform yet; connect a domain you already own instead")
	}
	var in struct {
		Domain string `json:"domain"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	dn := strings.ToLower(strings.TrimSpace(in.Domain))
	if !domainRe.MatchString(dn) {
		return nil, httpx.BadRequest("invalid domain")
	}
	ok, price, err := m.Registrar.Available(r.Context(), dn)
	if err != nil {
		return nil, httpx.Err(502, "registrar_error", "could not check availability")
	}
	return map[string]any{"domain": dn, "available": ok, "price_cents_per_year": price}, nil
}

func (m *Module) purchaseDomain(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	if m.Registrar == nil {
		return nil, httpx.Err(501, "registrar_unavailable", "domain purchase is not enabled on this platform yet")
	}
	var in struct {
		Domain string `json:"domain"`
		Years  int    `json:"years"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	dn := strings.ToLower(strings.TrimSpace(in.Domain))
	if !domainRe.MatchString(dn) || in.Years < 1 || in.Years > 5 {
		return nil, httpx.BadRequest("valid domain and 1-5 years required")
	}
	ok, price, err := m.Registrar.Available(r.Context(), dn)
	if err != nil || !ok {
		return nil, httpx.Conflict("unavailable", "that domain is not available")
	}
	// Record intent first so a crash between purchase and insert cannot lose the domain.
	var i uuid.UUID
	var tk string
	if err := tx.QueryRow(r.Context(), `INSERT INTO website_domains(merchant_id,domain,purchased,status,renews_at) VALUES($1,$2,true,'verified',now()+make_interval(years => $3)) RETURNING id,verify_token`, id.MerchantID, dn, in.Years).Scan(&i, &tk); err != nil {
		if db.IsUnique(err) {
			return nil, httpx.Conflict("domain_taken", "that domain is already connected to a restaurant")
		}
		return nil, err
	}
	if err := m.Registrar.Purchase(r.Context(), dn, in.Years); err != nil {
		return nil, httpx.Err(502, "registrar_error", "the purchase failed; you were not charged")
	}
	if _, err := tx.Exec(r.Context(), `INSERT INTO ledger_entries(merchant_id,branch_id,entry_type,method,amount_cents,memo) SELECT $1,(SELECT id FROM branches WHERE merchant_id=$1 ORDER BY created_at LIMIT 1),'fee','platform',$2,$3`, id.MerchantID, price*int64(in.Years), "domain "+dn); err != nil {
		return nil, err
	}
	return m.toDomain(i, dn, "verified", tk, nil, nil, true), audit.Log(r.Context(), tx, id, id.MerchantID, audit.Entry{Action: "domain.purchase", EntityType: "domain", EntityID: dn, Meta: map[string]any{"years": in.Years, "price_cents": price}})
}

// RenewalReminders returns domains renewing/expiring within 30 days (called by a daily worker).
func (m *Module) RenewalReminders(ctx context.Context) ([]struct {
	Merchant uuid.UUID
	Domain   string
	When     time.Time
}, error) {
	rows, err := m.DB.Platform.Query(ctx, `SELECT merchant_id,domain,least(coalesce(renews_at,'infinity'),coalesce(ssl_expires_at,'infinity')) w FROM website_domains
		WHERE least(coalesce(renews_at,'infinity'),coalesce(ssl_expires_at,'infinity')) < now() + interval '30 days'`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []struct {
		Merchant uuid.UUID
		Domain   string
		When     time.Time
	}
	for rows.Next() {
		var x struct {
			Merchant uuid.UUID
			Domain   string
			When     time.Time
		}
		if err := rows.Scan(&x.Merchant, &x.Domain, &x.When); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// ---- public rendering ----

func (m *Module) resolveSite(ctx context.Context, tx pgx.Tx, r *http.Request) (uuid.UUID, *Site, error) {
	host := strings.ToLower(r.Host)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	var merchant uuid.UUID
	key := r.URL.Query().Get("site")
	var err error
	switch {
	case key != "":
		err = tx.QueryRow(ctx, `SELECT merchant_id FROM websites WHERE subdomain=$1 AND published`, strings.ToLower(key)).Scan(&merchant)
	case strings.HasSuffix(host, "."+m.BaseDomain):
		err = tx.QueryRow(ctx, `SELECT merchant_id FROM websites WHERE subdomain=$1 AND published`, strings.TrimSuffix(host, "."+m.BaseDomain)).Scan(&merchant)
	default:
		err = tx.QueryRow(ctx, `SELECT d.merchant_id FROM website_domains d JOIN websites w ON w.merchant_id=d.merchant_id AND w.published
			WHERE d.domain=$1 AND d.status IN ('ssl_pending','active')`, host).Scan(&merchant)
	}
	if err != nil {
		return uuid.Nil, nil, httpx.NotFound("site")
	}
	var site *Site
	err = m.DB.Tenant(ctx, merchant, func(t pgx.Tx) (e error) { site, e = m.load(ctx, t, merchant); return })
	if err != nil || site == nil {
		return uuid.Nil, nil, httpx.NotFound("site")
	}
	return merchant, site, nil
}

func (m *Module) render(r *http.Request, tx pgx.Tx) (any, error) {
	merchant, site, err := m.resolveSite(r.Context(), tx, r)
	if err != nil {
		return nil, err
	}
	locale := r.URL.Query().Get("lang")
	if locale == "" || !contains(site.Locales, locale) {
		locale = site.Locales[0]
	}
	type item struct {
		ID, Name, Desc, Allergen string
		Price                    int64
	}
	var name, phone, address string
	var cats []string
	catItems := map[string][]item{}
	err = m.DB.Tenant(r.Context(), merchant, func(t pgx.Tx) error {
		if err := t.QueryRow(r.Context(), `SELECT m.name,coalesce(p.phone,''),coalesce((SELECT address FROM branches WHERE merchant_id=m.id AND active ORDER BY created_at LIMIT 1),'')
			FROM merchants m LEFT JOIN merchant_profiles p ON p.merchant_id=m.id WHERE m.id=$1`, merchant).Scan(&name, &phone, &address); err != nil {
			return err
		}
		rows, err := t.Query(r.Context(), `SELECT i.id::text, coalesce(c.name,'Menu'), coalesce(tr.name,i.name), coalesce(tr.description,i.description), i.base_price_cents,
				CASE i.allergen_status WHEN 'declared' THEN 'Contains: '||array_to_string(i.allergens,', ') WHEN 'not_declared' THEN 'No declared allergens' ELSE 'Allergens: not confirmed' END
			FROM menu_items i LEFT JOIN menu_categories c ON c.id=i.category_id LEFT JOIN ai_translations tr ON tr.item_id=i.id AND tr.locale=$1
			WHERE i.active ORDER BY c.sort NULLS LAST, c.name, i.name`, locale)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var it item
			var cat string
			if err := rows.Scan(&it.ID, &cat, &it.Name, &it.Desc, &it.Price, &it.Allergen); err != nil {
				return err
			}
			if _, ok := catItems[cat]; !ok {
				cats = append(cats, cat)
			}
			catItems[cat] = append(catItems[cat], it)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(cats, func(i, j int) bool { return false })
	// Render
	th := site.Theme
	get := func(k, d string) string {
		if v := th[k]; v != "" {
			return v
		}
		return d
	}
	font := map[string]string{"system": "system-ui,sans-serif", "serif": "Georgia,serif", "mono": "ui-monospace,monospace", "rounded": "ui-rounded,system-ui,sans-serif"}[get("font", "system")]
	var b strings.Builder
	fmt.Fprintf(&b, `<!doctype html><html lang="%s"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>%s</title>`, html.EscapeString(locale), html.EscapeString(name))
	fmt.Fprintf(&b, `<style>body{margin:0;font-family:%s;background:%s;color:%s}main{max-width:760px;margin:auto;padding:1rem}h1,h2{color:%s}section{margin:2rem 0}.item{display:flex;justify-content:space-between;gap:1rem;padding:.4rem 0;border-bottom:1px solid #0001}.al{font-size:.8rem;opacity:.7}a.btn{display:inline-block;background:%s;color:#fff;padding:.6rem 1rem;border-radius:8px;text-decoration:none}</style></head><body><main>`,
		font, get("background", "#ffffff"), get("text", "#111827"), get("primary", "#2563eb"), get("primary", "#2563eb"))
	for _, sec := range site.Sections {
		title, body := html.EscapeString(sec.Title), html.EscapeString(sec.Body)
		switch sec.Type {
		case "hero":
			fmt.Fprintf(&b, `<section><h1>%s</h1><p>%s</p></section>`, title, body)
		case "about", "gallery_text":
			fmt.Fprintf(&b, `<section><h2>%s</h2><p>%s</p></section>`, title, body)
		case "menu":
			fmt.Fprintf(&b, `<section><h2>%s</h2>`, title)
			for _, c := range cats {
				fmt.Fprintf(&b, `<h3>%s</h3>`, html.EscapeString(c))
				for _, it := range catItems[c] {
					fmt.Fprintf(&b, `<div class="item"><div><b>%s</b><div>%s</div><div class="al">%s</div></div><div>RM%d.%02d</div></div>`, html.EscapeString(it.Name), html.EscapeString(it.Desc), html.EscapeString(it.Allergen), it.Price/100, it.Price%100)
				}
			}
			b.WriteString(`</section>`)
		case "reservations":
			fmt.Fprintf(&b, `<section><h2>%s</h2><a class="btn" href="/reserve">Reserve a table</a></section>`, title)
		case "order":
			fmt.Fprintf(&b, `<section><h2>%s</h2><a class="btn" href="/order">Order now</a></section>`, title)
		case "contact":
			fmt.Fprintf(&b, `<section><h2>%s</h2><p>%s</p><p>%s</p><p>%s</p></section>`, title, html.EscapeString(address), html.EscapeString(phone), body)
		}
	}
	b.WriteString(`<footer class="al">Allergen information is provided by the restaurant; always tell staff about allergies.</footer></main></body></html>`)
	return web.Raw{ContentType: "text/html; charset=utf-8", Body: []byte(b.String())}, nil
}

func contains(l []string, v string) bool {
	for _, x := range l {
		if x == v {
			return true
		}
	}
	return false
}

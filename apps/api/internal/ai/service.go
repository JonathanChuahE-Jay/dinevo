package ai

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/dinevo/restaurant-os/api/internal/auth"
	"github.com/dinevo/restaurant-os/api/internal/db"
	"github.com/dinevo/restaurant-os/api/internal/httpx"
	"github.com/dinevo/restaurant-os/api/internal/web"
)

type Module struct {
	DB       *db.DB
	Provider Chain
	// DailyLimit caps AI calls per merchant per day (cost control). 0 = default 500.
	DailyLimit int
}

func (m *Module) Routes(r chi.Router) {
	rt := web.Rt{R: r, D: m.DB}.With("ai")
	// merchant tools
	rt.Tenant("POST", "/ai/menu/{id}/description", auth.PermAI, 200, m.describe)
	rt.Tenant("POST", "/ai/menu/{id}/translate", auth.PermAI, 200, m.translateItem)
	rt.Tenant("POST", "/ai/marketing-copy", auth.PermAI, 200, m.marketingCopy)
	rt.Tenant("POST", "/ai/sentiment", auth.PermAI, 200, m.sentiment)
	// public (guest/customer) menu assistant, grounded in one restaurant's verified menu
	rt.Public("POST", "/public/restaurants/{id}/assistant", 200, m.assistant)
	rt.Public("GET", "/public/restaurants/{id}/menu", 200, m.publicMenu)
	rt.Public("GET", "/public/dishes/{id}/explain", 200, m.explain)
	// recommendations & group matching (customer)
	rt.Customer("POST", "/customer/recommendations", 200, m.recommend)
	rt.Customer("POST", "/customer/groups", 201, m.groupCreate)
	rt.Customer("POST", "/customer/groups/{code}/join", 200, m.groupJoin)
	rt.Customer("GET", "/customer/groups/{code}/matches", 200, m.groupMatches)
}

func (m *Module) limit() int {
	if m.DailyLimit > 0 {
		return m.DailyLimit
	}
	return 500
}

func hash(parts ...string) string {
	h := sha256.Sum256([]byte(strings.Join(parts, "\x1f")))
	return hex.EncodeToString(h[:8])
}

// guard enforces the per-merchant daily call budget and records usage. Runs inside a tenant tx.
func (m *Module) guard(ctx context.Context, tx pgx.Tx, merchant uuid.UUID, feature string) error {
	var n int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM ai_usage WHERE merchant_id=$1 AND created_at > now() - interval '24 hours'`, merchant).Scan(&n); err != nil {
		return err
	}
	if n >= m.limit() {
		return httpx.Err(429, "ai_quota", "daily AI limit reached")
	}
	return nil
}

func (m *Module) record(ctx context.Context, tx pgx.Tx, merchant uuid.UUID, feature, provider string, in, out int) error {
	_, err := tx.Exec(ctx, `INSERT INTO ai_usage(merchant_id,feature,provider,input_chars,output_chars) VALUES($1,$2,$3,$4,$5)`, merchant, feature, provider, in, out)
	return err
}

// ---- merchant: menu descriptions ----

const systemDescribe = "You write short, appetising menu descriptions (max 25 words). Use ONLY the facts given. " +
	"Never mention allergens, health claims, origin or ingredients that are not in the facts. Plain text, no quotes."

func (m *Module) describe(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	iid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var in struct {
		Tone string `json:"tone"`
	}
	_ = web.Decode(r, &in)
	var name, ingredients string
	var price int64
	if err := tx.QueryRow(r.Context(), `SELECT name,ingredients_text,base_price_cents FROM menu_items WHERE id=$1`, iid).Scan(&name, &ingredients, &price); err != nil {
		return nil, httpx.NotFound("item")
	}
	if err := m.guard(r.Context(), tx, id.MerchantID, "describe"); err != nil {
		return nil, err
	}
	facts := fmt.Sprintf("Dish: %s. Confirmed ingredients: %s. Tone: %s.", name, orDash(ingredients), orDefault(in.Tone, "warm"))
	text, prov, err := m.Provider.CompleteWith(r.Context(), systemDescribe, facts)
	if err != nil {
		return nil, httpx.Err(502, "ai_unavailable", "AI is unavailable right now")
	}
	if prov == "local" { // deterministic fallback: simple, factual
		text = name
		if strings.TrimSpace(ingredients) != "" {
			text = name + " made with " + ingredients + "."
		}
	}
	text = sanitize(text)
	// Suggestion only: it is never auto-saved and never touches allergen fields.
	return map[string]any{"suggestion": text, "provider": prov, "saved": false}, m.record(r.Context(), tx, id.MerchantID, "describe", prov, len(facts), len(text))
}

func (m *Module) marketingCopy(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	var in struct {
		Goal    string `json:"goal"`
		Offer   string `json:"offer"`
		Channel string `json:"channel"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.Goal) == "" || len(in.Goal) > 300 || len(in.Offer) > 300 {
		return nil, httpx.BadRequest("goal required (max 300 chars)")
	}
	if err := m.guard(r.Context(), tx, id.MerchantID, "marketing"); err != nil {
		return nil, err
	}
	var name string
	_ = tx.QueryRow(r.Context(), `SELECT name FROM merchants WHERE id=$1`, id.MerchantID).Scan(&name)
	facts := fmt.Sprintf("Restaurant: %s. Goal: %s. Offer: %s. Channel: %s.", name, in.Goal, orDash(in.Offer), orDefault(in.Channel, "push"))
	text, prov, err := m.Provider.CompleteWith(r.Context(), "Write one short marketing message (max 30 words). Use only the facts. Do not invent discounts, dates or claims.", facts)
	if err != nil {
		return nil, httpx.Err(502, "ai_unavailable", "AI is unavailable right now")
	}
	if prov == "local" {
		text = fmt.Sprintf("%s: %s", name, in.Goal)
		if in.Offer != "" {
			text += " — " + in.Offer
		}
	}
	text = sanitize(text)
	return map[string]any{"suggestion": text, "provider": prov}, m.record(r.Context(), tx, id.MerchantID, "marketing", prov, len(facts), len(text))
}

// ---- translation (cached by content hash) ----

var supportedLocales = map[string]string{"en": "English", "ms": "Malay", "zh": "Chinese", "ta": "Tamil"}

func (m *Module) translateItem(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	iid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var in struct {
		Locale string `json:"locale"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	lang, ok := supportedLocales[in.Locale]
	if !ok {
		return nil, httpx.BadRequest("locale must be one of en, ms, zh, ta")
	}
	var name, desc string
	if err := tx.QueryRow(r.Context(), `SELECT name,description FROM menu_items WHERE id=$1`, iid).Scan(&name, &desc); err != nil {
		return nil, httpx.NotFound("item")
	}
	return m.translateCached(r.Context(), tx, id.MerchantID, iid, in.Locale, lang, name, desc, true)
}

func (m *Module) translateCached(ctx context.Context, tx pgx.Tx, merchant, item uuid.UUID, locale, lang, name, desc string, record bool) (any, error) {
	src := hash(name, desc, locale)
	var tn, td, prov, sh string
	err := tx.QueryRow(ctx, `SELECT name,description,provider,source_hash FROM ai_translations WHERE item_id=$1 AND locale=$2`, item, locale).Scan(&tn, &td, &prov, &sh)
	if err == nil && sh == src {
		return map[string]any{"name": tn, "description": td, "locale": locale, "cached": true}, nil
	}
	if err := m.guard(ctx, tx, merchant, "translate"); err != nil {
		return nil, err
	}
	out, p, perr := m.Provider.CompleteWith(ctx, "Translate to "+lang+". Return exactly two lines: the dish name, then the description. Do not add or remove information.", name+"\n"+desc)
	if perr != nil || p == "local" {
		// Never fabricate a translation: without a real model, return the original and say so.
		return map[string]any{"name": name, "description": desc, "locale": locale, "translated": false, "note": "automatic translation is not configured; showing the original text"}, nil
	}
	lines := strings.SplitN(strings.TrimSpace(out), "\n", 2)
	tn = sanitize(lines[0])
	td = ""
	if len(lines) > 1 {
		td = sanitize(lines[1])
	}
	if _, err := tx.Exec(ctx, `INSERT INTO ai_translations(merchant_id,item_id,locale,source_hash,name,description,provider) VALUES($1,$2,$3,$4,$5,$6,$7)
		ON CONFLICT (item_id,locale) DO UPDATE SET source_hash=$4,name=$5,description=$6,provider=$7,created_at=now()`, merchant, item, locale, src, tn, td, p); err != nil {
		return nil, err
	}
	if record {
		if err := m.record(ctx, tx, merchant, "translate", p, len(name)+len(desc), len(out)); err != nil {
			return nil, err
		}
	}
	return map[string]any{"name": tn, "description": td, "locale": locale, "translated": true}, nil
}

// ---- merchant: customer feedback sentiment (deterministic lexicon; model optional for summary) ----

var pos = []string{"great", "good", "delicious", "excellent", "love", "tasty", "friendly", "fast", "fresh", "amazing", "sedap", "best", "nice", "clean"}
var neg = []string{"bad", "slow", "cold", "rude", "dirty", "late", "bland", "awful", "terrible", "expensive", "stale", "hair", "wrong", "worst", "lambat", "tak sedap"}

// Sentiment scores text from -1..1 using a transparent word list (explainable, no model needed).
func Sentiment(text string) float64 {
	t := " " + strings.ToLower(text) + " "
	p, n := 0, 0
	for _, w := range pos {
		p += strings.Count(t, w)
	}
	for _, w := range neg {
		n += strings.Count(t, w)
	}
	if p+n == 0 {
		return 0
	}
	return float64(p-n) / float64(p+n)
}

func (m *Module) sentiment(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rows, err := tx.Query(r.Context(), `SELECT id,rating,body,created_at FROM reviews WHERE status='published' AND created_at > now() - interval '90 days' ORDER BY created_at DESC LIMIT 500`)
	if err != nil {
		return nil, err
	}
	type item struct {
		ID    uuid.UUID `json:"id"`
		Score float64   `json:"score"`
		Label string    `json:"label"`
	}
	var items []item
	var total float64
	var counts = map[string]int{"positive": 0, "neutral": 0, "negative": 0}
	themes := map[string]int{}
	for rows.Next() {
		var rid uuid.UUID
		var rating int
		var body string
		var at any
		if err := rows.Scan(&rid, &rating, &body, &at); err != nil {
			rows.Close()
			return nil, err
		}
		// Blend the star rating (strong signal) with text sentiment.
		s := (float64(rating-3)/2)*0.7 + Sentiment(body)*0.3
		label := "neutral"
		switch {
		case s > 0.25:
			label = "positive"
		case s < -0.25:
			label = "negative"
		}
		counts[label]++
		total += s
		items = append(items, item{rid, s, label})
		low := strings.ToLower(body)
		for _, th := range []string{"service", "slow", "price", "expensive", "clean", "portion", "wait", "cold", "tasty", "parking"} {
			if strings.Contains(low, th) {
				themes[th]++
			}
		}
	}
	rows.Close()
	avg := 0.0
	if len(items) > 0 {
		avg = total / float64(len(items))
	}
	type kv struct {
		K string `json:"theme"`
		N int    `json:"mentions"`
	}
	var top []kv
	for k, n := range themes {
		top = append(top, kv{k, n})
	}
	sort.Slice(top, func(i, j int) bool { return top[i].N > top[j].N || (top[i].N == top[j].N && top[i].K < top[j].K) })
	if len(top) > 5 {
		top = top[:5]
	}
	return map[string]any{"count": len(items), "average_score": avg, "breakdown": counts, "top_themes": top}, nil
}

func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "(none provided)"
	}
	return s
}
func orDefault(s, d string) string {
	if strings.TrimSpace(s) == "" {
		return d
	}
	return s
}

// sanitize strips markdown/quotes and clamps length.
func sanitize(s string) string {
	s = strings.NewReplacer("**", "", "`", "", "\"", "").Replace(strings.TrimSpace(s))
	if len(s) > 600 {
		s = s[:600]
	}
	return s
}

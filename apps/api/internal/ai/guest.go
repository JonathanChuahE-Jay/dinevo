package ai

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/dinevo/restaurant-os/api/internal/httpx"
	"github.com/dinevo/restaurant-os/api/internal/web"
)

// loadDishes reads the verified menu of one restaurant branch (tenant tx).
func loadDishes(ctx context.Context, tx pgx.Tx, branch uuid.UUID) ([]Dish, error) {
	rows, err := tx.Query(ctx, `SELECT i.id,i.name,coalesce(bi.price_cents,i.base_price_cents),i.dietary,i.allergen_status,i.allergens,i.cross_contact
		FROM menu_items i LEFT JOIN branch_items bi ON bi.item_id=i.id AND bi.branch_id=$1 WHERE i.active AND coalesce(bi.available,true) ORDER BY i.name`, branch)
	if err != nil {
		return nil, err
	}
	return web.Collect(rows, func(rs pgx.Rows) (Dish, error) {
		var d Dish
		var id uuid.UUID
		err := rs.Scan(&id, &d.Name, &d.PriceCents, &d.Dietary, &d.AllergenStatus, &d.Allergens, &d.CrossContact)
		d.ID = id.String()
		return d, err
	})
}

func (m *Module) branchMerchant(ctx context.Context, tx pgx.Tx, branch uuid.UUID) (uuid.UUID, error) {
	var merchant uuid.UUID
	err := tx.QueryRow(ctx, `SELECT b.merchant_id FROM branches b JOIN merchants m ON m.id=b.merchant_id JOIN merchant_profiles p ON p.merchant_id=m.id WHERE b.id=$1 AND b.active AND m.status='active' AND p.listed`, branch).Scan(&merchant)
	if err != nil {
		return merchant, httpx.NotFound("restaurant")
	}
	return merchant, nil
}

// DishView is a menu line with its allergen verdict for the requested allergies.
type DishView struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	PriceCents  int64         `json:"price_cents"`
	Dietary     []string      `json:"dietary"`
	Allergen    AllergenCheck `json:"allergen"`
	Description string        `json:"description,omitempty"`
}

func parseList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.ToLower(strings.TrimSpace(p)); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// publicMenu lists the menu with deterministic allergen verdicts for ?avoid=egg,milk&diet=vegetarian.
func (m *Module) publicMenu(r *http.Request, ptx pgx.Tx) (any, error) {
	bid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	merchant, err := m.branchMerchant(r.Context(), ptx, bid)
	if err != nil {
		return nil, err
	}
	avoid, diet := parseList(r.URL.Query().Get("avoid")), parseList(r.URL.Query().Get("diet"))
	var out []DishView
	err = m.DB.Tenant(r.Context(), merchant, func(tx pgx.Tx) error {
		ds, err := loadDishes(r.Context(), tx, bid)
		if err != nil {
			return err
		}
		for _, d := range ds {
			if !meetsDiet(d, diet) {
				continue
			}
			out = append(out, DishView{ID: d.ID, Name: d.Name, PriceCents: d.PriceCents, Dietary: d.Dietary, Allergen: CheckAllergens(d, avoid)})
		}
		return nil
	})
	if out == nil {
		out = []DishView{}
	}
	return map[string]any{"dishes": out, "disclaimer": "Allergen information is provided by the restaurant. 'unknown' means it has not been confirmed. Always tell staff about allergies."}, err
}

// explain describes one dish factually (what the restaurant has confirmed) for an optional allergy list.
func (m *Module) explain(r *http.Request, ptx pgx.Tx) (any, error) {
	iid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var merchant uuid.UUID
	var branch uuid.UUID
	if err := ptx.QueryRow(r.Context(), `SELECT i.merchant_id,(SELECT id FROM branches WHERE merchant_id=i.merchant_id AND active ORDER BY created_at LIMIT 1)
		FROM menu_items i JOIN merchants m ON m.id=i.merchant_id JOIN merchant_profiles p ON p.merchant_id=m.id WHERE i.id=$1 AND i.active AND m.status='active' AND p.listed`, iid).Scan(&merchant, &branch); err != nil {
		return nil, httpx.NotFound("dish")
	}
	avoid := parseList(r.URL.Query().Get("avoid"))
	locale := r.URL.Query().Get("locale")
	var res map[string]any
	err = m.DB.Tenant(r.Context(), merchant, func(tx pgx.Tx) error {
		var d Dish
		var desc, ingredients string
		var id uuid.UUID
		if err := tx.QueryRow(r.Context(), `SELECT id,name,description,ingredients_text,base_price_cents,dietary,allergen_status,allergens,cross_contact FROM menu_items WHERE id=$1`, iid).
			Scan(&id, &d.Name, &desc, &ingredients, &d.PriceCents, &d.Dietary, &d.AllergenStatus, &d.Allergens, &d.CrossContact); err != nil {
			return err
		}
		d.ID = id.String()
		res = map[string]any{"name": d.Name, "description": desc, "ingredients": ingredients, "dietary": d.Dietary, "allergen": CheckAllergens(d, avoid),
			"allergen_status": d.AllergenStatus, "allergens": d.Allergens, "cross_contact": d.CrossContact}
		if lang, ok := supportedLocales[locale]; ok && locale != "en" {
			t, err := m.translateCached(r.Context(), tx, merchant, iid, locale, lang, d.Name, desc, false)
			if err == nil {
				res["translation"] = t
			}
		}
		return nil
	})
	return res, err
}

type assistantIn struct {
	Question string   `json:"question"`
	Avoid    []string `json:"avoid_allergens"`
	Diet     []string `json:"diet"`
	MaxPrice int64    `json:"max_price_cents"`
}

// assistant answers menu questions. Facts and safety verdicts are computed in Go; the
// model (if configured) only phrases an introduction around the structured result.
func (m *Module) assistant(r *http.Request, ptx pgx.Tx) (any, error) {
	bid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var in assistantIn
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	in.Question = strings.TrimSpace(in.Question)
	if in.Question == "" || len(in.Question) > 500 {
		return nil, httpx.BadRequest("question required (max 500 chars)")
	}
	merchant, err := m.branchMerchant(r.Context(), ptx, bid)
	if err != nil {
		return nil, err
	}
	for i := range in.Avoid {
		in.Avoid[i] = strings.ToLower(strings.TrimSpace(in.Avoid[i]))
	}
	var out map[string]any
	err = m.DB.Tenant(r.Context(), merchant, func(tx pgx.Tx) error {
		if err := m.guard(r.Context(), tx, merchant, "assistant"); err != nil {
			return err
		}
		ds, err := loadDishes(r.Context(), tx, bid)
		if err != nil {
			return err
		}
		q := strings.ToLower(in.Question)
		var matches []DishView
		for _, d := range ds {
			if !meetsDiet(d, in.Diet) || (in.MaxPrice > 0 && d.PriceCents > in.MaxPrice) {
				continue
			}
			if !mentions(q, d.Name) && len(in.Avoid) == 0 && len(in.Diet) == 0 && in.MaxPrice == 0 {
				continue
			}
			a := CheckAllergens(d, in.Avoid)
			if len(in.Avoid) > 0 && a.Verdict != VerdictSafe { // only recommend verified-safe dishes when allergies are given
				if mentions(q, d.Name) { // but if they asked about this dish by name, tell them the truth
					matches = append(matches, DishView{ID: d.ID, Name: d.Name, PriceCents: d.PriceCents, Dietary: d.Dietary, Allergen: a})
				}
				continue
			}
			matches = append(matches, DishView{ID: d.ID, Name: d.Name, PriceCents: d.PriceCents, Dietary: d.Dietary, Allergen: a})
		}
		sort.Slice(matches, func(i, j int) bool { return matches[i].PriceCents < matches[j].PriceCents })
		if len(matches) > 8 {
			matches = matches[:8]
		}
		answer := composeAnswer(in, matches)
		prov := "local"
		if len(matches) > 0 {
			facts := answer
			if text, p, err := m.Provider.CompleteWith(r.Context(), "Rephrase the following restaurant menu answer in a friendly, concise way. Keep every dish name, price and allergen statement EXACTLY as written. Do not add facts.", facts); err == nil && p != "local" && preservesFacts(text, matches) {
				answer, prov = sanitize(text), p
			}
		}
		out = map[string]any{"answer": answer, "dishes": matches, "provider": prov,
			"disclaimer": "Allergen information comes from the restaurant. 'unknown' means not confirmed. Always tell staff about allergies."}
		return m.record(r.Context(), tx, merchant, "assistant", prov, len(in.Question), len(answer))
	})
	return out, err
}

func mentions(question, name string) bool {
	n := strings.ToLower(name)
	if strings.Contains(question, n) {
		return true
	}
	for _, w := range strings.Fields(n) {
		if len(w) > 3 && strings.Contains(question, w) {
			return true
		}
	}
	return false
}

// preservesFacts rejects model output that drops or alters any dish name or allergen warning.
func preservesFacts(text string, ds []DishView) bool {
	low := strings.ToLower(text)
	for _, d := range ds {
		if !strings.Contains(low, strings.ToLower(d.Name)) {
			return false
		}
		if d.Allergen.Verdict == VerdictUnknown && !strings.Contains(low, "unknown") && !strings.Contains(low, "not confirmed") && !strings.Contains(low, "ask staff") {
			return false
		}
		if (d.Allergen.Verdict == VerdictContain || d.Allergen.Verdict == VerdictMaybe) && !strings.Contains(low, "contain") {
			return false
		}
	}
	return true
}

func composeAnswer(in assistantIn, ms []DishView) string {
	if len(ms) == 0 {
		if len(in.Avoid) > 0 {
			return "I couldn't find dishes that the restaurant has confirmed are free of " + strings.Join(in.Avoid, ", ") + ". Please ask the staff to help you choose."
		}
		return "I couldn't find a matching dish on this menu."
	}
	var b strings.Builder
	if len(in.Avoid) > 0 {
		b.WriteString("Based on what the restaurant has confirmed, ")
	}
	b.WriteString("here are some options: ")
	for i, d := range ms {
		if i > 0 {
			b.WriteString("; ")
		}
		fmt.Fprintf(&b, "%s (RM%d.%02d) — %s", d.Name, d.PriceCents/100, d.PriceCents%100, d.Allergen.Message)
	}
	return b.String()
}

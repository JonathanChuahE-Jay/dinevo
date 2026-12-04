package ai

import (
	"context"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/dinevo/restaurant-os/api/internal/db"
	"github.com/dinevo/restaurant-os/api/internal/httpx"
	"github.com/dinevo/restaurant-os/api/internal/web"
)

type Prefs struct {
	Avoid    []string `json:"avoid_allergens"`
	Diet     []string `json:"diet"`
	MaxPrice int64    `json:"max_price_cents"`
	Cuisines []string `json:"cuisines"`
	Lat      *float64 `json:"lat"`
	Lng      *float64 `json:"lng"`
	RadiusKm float64  `json:"radius_km"`
	Halal    bool     `json:"halal"`
	Limit    int      `json:"limit"`
}

type Rec struct {
	DishID     uuid.UUID     `json:"dish_id"`
	Dish       string        `json:"dish"`
	PriceCents int64         `json:"price_cents"`
	MerchantID uuid.UUID     `json:"merchant_id"`
	BranchID   uuid.UUID     `json:"branch_id"`
	Restaurant string        `json:"restaurant"`
	DistanceKm *float64      `json:"distance_km,omitempty"`
	Score      float64       `json:"score"`
	Reasons    []string      `json:"reasons"`
	Allergen   AllergenCheck `json:"allergen"`
}

type candidate struct {
	Rec
	cuisines []string
	dietary  []string
	d        Dish
	lat, lng *float64
	rating   float64
	n        int
}

func hav(lat1, lng1, lat2, lng2 float64) float64 {
	const R = 6371.0
	rad := math.Pi / 180
	a := math.Sin((lat2-lat1)*rad/2)*math.Sin((lat2-lat1)*rad/2) + math.Cos(lat1*rad)*math.Cos(lat2*rad)*math.Sin((lng2-lng1)*rad/2)*math.Sin((lng2-lng1)*rad/2)
	return 2 * R * math.Asin(math.Sqrt(a))
}

// Recommend ranks dishes. Hard constraints (verified allergen safety, diet, budget, halal, distance) are
// filters; taste/time/location/history are soft score signals with human-readable reasons.
func Recommend(ctx context.Context, d *db.DB, customer uuid.UUID, p Prefs, now time.Time) ([]Rec, error) {
	if p.Limit <= 0 || p.Limit > 30 {
		p.Limit = 10
	}
	for i := range p.Avoid {
		p.Avoid[i] = strings.ToLower(strings.TrimSpace(p.Avoid[i]))
	}
	var cands []candidate
	var orderedMerchants = map[uuid.UUID]int{}
	var orderedItems = map[string]int{}
	var favCuisine = map[string]int{}
	err := d.PlatformTx(ctx, func(tx pgx.Tx) error {
		// taste signals from this customer's own history only
		rows, err := tx.Query(ctx, `SELECT o.merchant_id, l.item_id::text, coalesce(pr.cuisines,'{}') FROM orders o JOIN order_lines l ON l.order_id=o.id
			LEFT JOIN merchant_profiles pr ON pr.merchant_id=o.merchant_id WHERE o.customer_id=$1 AND o.status='completed' AND l.status<>'cancelled' ORDER BY o.created_at DESC LIMIT 400`, customer)
		if err != nil {
			return err
		}
		for rows.Next() {
			var m uuid.UUID
			var it string
			var cu []string
			if err := rows.Scan(&m, &it, &cu); err != nil {
				rows.Close()
				return err
			}
			orderedMerchants[m]++
			orderedItems[it]++
			for _, c := range cu {
				favCuisine[c]++
			}
		}
		rows.Close()
		rows, err = tx.Query(ctx, `SELECT i.id,i.name,i.base_price_cents,i.dietary,i.allergen_status,i.allergens,i.cross_contact,m.id,b.id,m.name,p.cuisines,p.halal_status,b.lat,b.lng,
				coalesce(rv.avg,0),coalesce(rv.n,0)
			FROM menu_items i JOIN merchants m ON m.id=i.merchant_id JOIN merchant_profiles p ON p.merchant_id=m.id
			JOIN LATERAL (SELECT id,lat,lng FROM branches WHERE merchant_id=m.id AND active ORDER BY created_at LIMIT 1) b ON true
			LEFT JOIN (SELECT merchant_id,avg(rating)::float8 avg,count(*) n FROM reviews WHERE status='published' GROUP BY merchant_id) rv ON rv.merchant_id=m.id
			WHERE m.status='active' AND p.listed AND i.active LIMIT 3000`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var c candidate
			var id uuid.UUID
			var halal string
			if err := rows.Scan(&id, &c.d.Name, &c.d.PriceCents, &c.dietary, &c.d.AllergenStatus, &c.d.Allergens, &c.d.CrossContact, &c.MerchantID, &c.BranchID, &c.Restaurant, &c.cuisines, &halal, &c.lat, &c.lng, &c.rating, &c.n); err != nil {
				return err
			}
			c.d.ID, c.d.Dietary = id.String(), c.dietary
			c.DishID, c.Dish, c.PriceCents = id, c.d.Name, c.d.PriceCents
			if p.Halal && halal != "certified" && halal != "muslim_owned" {
				continue
			}
			cands = append(cands, c)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	hour := now.Hour()
	var out []Rec
	for _, c := range cands {
		// ---- hard constraints ----
		if !meetsDiet(c.d, p.Diet) {
			continue
		}
		if p.MaxPrice > 0 && c.PriceCents > p.MaxPrice {
			continue
		}
		al := CheckAllergens(c.d, p.Avoid)
		if len(p.Avoid) > 0 && al.Verdict != VerdictSafe { // never recommend unknown/contains/may-contain when avoiding
			continue
		}
		c.Allergen = al
		if p.Lat != nil && p.Lng != nil && c.lat != nil && c.lng != nil {
			km := math.Round(hav(*p.Lat, *p.Lng, *c.lat, *c.lng)*10) / 10
			c.DistanceKm = &km
			if p.RadiusKm > 0 && km > p.RadiusKm {
				continue
			}
		} else if p.RadiusKm > 0 {
			continue
		}
		// ---- soft score ----
		score := 1.0
		var why []string
		if len(p.Avoid) > 0 {
			why = append(why, "restaurant-confirmed free of "+strings.Join(p.Avoid, ", "))
		}
		for _, cu := range c.cuisines {
			if hasStr(p.Cuisines, cu) {
				score += 2
				why = append(why, "matches your cuisine preference ("+cu+")")
				break
			}
			if favCuisine[cu] > 0 {
				score += 1 + math.Min(2, float64(favCuisine[cu])*0.2)
				why = append(why, "you often order "+cu)
				break
			}
		}
		if n := orderedItems[c.DishID.String()]; n > 0 {
			score += 1.5
			why = append(why, "you've ordered this before")
		} else if orderedMerchants[c.MerchantID] > 0 {
			score += 0.8
			why = append(why, "from a restaurant you like")
		}
		if c.n >= 3 && c.rating >= 4.2 {
			score += 1
			why = append(why, "highly rated")
		}
		if p.MaxPrice > 0 {
			score += 0.5 * (1 - float64(c.PriceCents)/float64(p.MaxPrice)) // prefer comfortably within budget
		}
		if c.DistanceKm != nil {
			score += math.Max(0, 1.5-*c.DistanceKm/4)
			if *c.DistanceKm <= 1.5 {
				why = append(why, "close to you")
			}
		}
		lname := strings.ToLower(c.Dish)
		switch {
		case hour >= 6 && hour < 11 && (strings.Contains(lname, "toast") || strings.Contains(lname, "kopi") || strings.Contains(lname, "nasi lemak") || strings.Contains(lname, "roti") || strings.Contains(lname, "egg")):
			score += 0.7
			why = append(why, "good for breakfast")
		case hour >= 15 && hour < 18 && (strings.Contains(lname, "tea") || strings.Contains(lname, "cake") || strings.Contains(lname, "kopi") || strings.Contains(lname, "teh")):
			score += 0.7
			why = append(why, "good for teatime")
		}
		c.Score = math.Round(score*100) / 100
		c.Reasons = why
		out = append(out, c.Rec)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		return out[i].Dish < out[j].Dish
	})
	if len(out) > p.Limit {
		out = out[:p.Limit]
	}
	return out, nil
}

func hasStr(l []string, v string) bool {
	for _, x := range l {
		if strings.EqualFold(x, v) {
			return true
		}
	}
	return false
}

func (m *Module) recommend(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	var p Prefs
	if err := web.Decode(r, &p); err != nil {
		return nil, err
	}
	recs, err := Recommend(r.Context(), m.DB, id.CustomerID, p, time.Now())
	if err != nil {
		return nil, err
	}
	if recs == nil {
		recs = []Rec{}
	}
	return map[string]any{"recommendations": recs, "disclaimer": "Allergen filtering uses only information confirmed by restaurants. Dishes with unconfirmed allergens are never recommended when you list allergies."}, nil
}

// ---- group matching ----

func (m *Module) groupCreate(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	var in Prefs
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	var sid uuid.UUID
	var code string
	if err := tx.QueryRow(r.Context(), `INSERT INTO group_sessions(host_customer_id) VALUES($1) RETURNING id,code`, id.CustomerID).Scan(&sid, &code); err != nil {
		return nil, err
	}
	if err := saveMember(r.Context(), tx, sid, id.CustomerID, in); err != nil {
		return nil, err
	}
	return map[string]any{"code": code}, nil
}

func saveMember(ctx context.Context, tx pgx.Tx, sid, cust uuid.UUID, p Prefs) error {
	if p.Avoid == nil {
		p.Avoid = []string{}
	}
	if p.Diet == nil {
		p.Diet = []string{}
	}
	var mp any
	if p.MaxPrice > 0 {
		mp = p.MaxPrice
	}
	_, err := tx.Exec(ctx, `INSERT INTO group_members(session_id,customer_id,avoid_allergens,diet,max_price_cents) VALUES($1,$2,$3,$4,$5)
		ON CONFLICT (session_id,customer_id) DO UPDATE SET avoid_allergens=$3,diet=$4,max_price_cents=$5`, sid, cust, p.Avoid, p.Diet, mp)
	return err
}

func (m *Module) groupJoin(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	var in Prefs
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	var sid uuid.UUID
	var n int
	if err := tx.QueryRow(r.Context(), `SELECT id,(SELECT count(*) FROM group_members WHERE session_id=group_sessions.id) FROM group_sessions WHERE code=upper($1) AND status='open'`, web.Param(r, "code")).Scan(&sid, &n); err != nil {
		return nil, httpx.NotFound("group")
	}
	if n >= 20 {
		return nil, httpx.Conflict("group_full", "this group is full")
	}
	return map[string]any{"ok": true}, saveMember(r.Context(), tx, sid, id.CustomerID, in)
}

// groupMatches finds dishes at ONE restaurant that satisfy every member's verified allergen needs and diet,
// i.e. the intersection of constraints, so a single order can please everyone. Members only share their
// constraints with the group, not identities; the response lists counts, not names.
func (m *Module) groupMatches(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	code := web.Param(r, "code")
	var sid uuid.UUID
	if err := tx.QueryRow(r.Context(), `SELECT g.id FROM group_sessions g JOIN group_members gm ON gm.session_id=g.id WHERE g.code=upper($1) AND gm.customer_id=$2`, code, id.CustomerID).Scan(&sid); err != nil {
		return nil, httpx.NotFound("group")
	}
	rows, err := tx.Query(r.Context(), `SELECT avoid_allergens,diet,max_price_cents FROM group_members WHERE session_id=$1`, sid)
	if err != nil {
		return nil, err
	}
	var members []Prefs
	for rows.Next() {
		var p Prefs
		var mp *int64
		if err := rows.Scan(&p.Avoid, &p.Diet, &mp); err != nil {
			rows.Close()
			return nil, err
		}
		if mp != nil {
			p.MaxPrice = *mp
		}
		members = append(members, p)
	}
	rows.Close()
	res, err := MatchGroup(r.Context(), m.DB, members)
	if err != nil {
		return nil, err
	}
	return map[string]any{"members": len(members), "restaurants": res}, nil
}

type GroupMatch struct {
	MerchantID uuid.UUID `json:"merchant_id"`
	BranchID   uuid.UUID `json:"branch_id"`
	Restaurant string    `json:"restaurant"`
	Dishes     []string  `json:"dishes"`
	// PerMember[i] = number of dishes at this restaurant member i can safely eat (verified).
	PerMember []int `json:"per_member_options"`
	Everyone  bool  `json:"everyone_covered"`
}

// MatchGroup ranks restaurants by whether EVERY member has at least one verified-safe, in-budget dish.
func MatchGroup(ctx context.Context, d *db.DB, members []Prefs) ([]GroupMatch, error) {
	if len(members) == 0 {
		return []GroupMatch{}, nil
	}
	type cand struct {
		merchant, branch uuid.UUID
		name             string
		dish             Dish
	}
	var all []cand
	err := d.PlatformTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT m.id,b.id,m.name,i.id::text,i.name,i.base_price_cents,i.dietary,i.allergen_status,i.allergens,i.cross_contact
			FROM menu_items i JOIN merchants m ON m.id=i.merchant_id JOIN merchant_profiles p ON p.merchant_id=m.id
			JOIN LATERAL (SELECT id FROM branches WHERE merchant_id=m.id AND active ORDER BY created_at LIMIT 1) b ON true
			WHERE m.status='active' AND p.listed AND i.active LIMIT 5000`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var c cand
			if err := rows.Scan(&c.merchant, &c.branch, &c.name, &c.dish.ID, &c.dish.Name, &c.dish.PriceCents, &c.dish.Dietary, &c.dish.AllergenStatus, &c.dish.Allergens, &c.dish.CrossContact); err != nil {
				return err
			}
			all = append(all, c)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	by := map[uuid.UUID]*GroupMatch{}
	var order []uuid.UUID
	for _, c := range all {
		gm := by[c.merchant]
		if gm == nil {
			gm = &GroupMatch{MerchantID: c.merchant, BranchID: c.branch, Restaurant: c.name, Dishes: []string{}, PerMember: make([]int, len(members))}
			by[c.merchant] = gm
			order = append(order, c.merchant)
		}
		coveredBy := 0
		for i, mp := range members {
			if !meetsDiet(c.dish, mp.Diet) || (mp.MaxPrice > 0 && c.dish.PriceCents > mp.MaxPrice) {
				continue
			}
			if len(mp.Avoid) > 0 && CheckAllergens(c.dish, mp.Avoid).Verdict != VerdictSafe {
				continue
			}
			gm.PerMember[i]++
			coveredBy++
		}
		if coveredBy > 0 {
			gm.Dishes = append(gm.Dishes, c.dish.Name)
		}
	}
	var out []GroupMatch
	for _, id := range order {
		gm := by[id]
		gm.Everyone = true
		min := math.MaxInt
		for _, n := range gm.PerMember {
			if n == 0 {
				gm.Everyone = false
			}
			if n < min {
				min = n
			}
		}
		if gm.Everyone {
			out = append(out, *gm)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		si, sj := sum(out[i].PerMember), sum(out[j].PerMember)
		if si != sj {
			return si > sj
		}
		return out[i].Restaurant < out[j].Restaurant
	})
	if len(out) > 20 {
		out = out[:20]
	}
	if out == nil {
		out = []GroupMatch{}
	}
	return out, nil
}

func sum(l []int) int {
	t := 0
	for _, x := range l {
		t += x
	}
	return t
}

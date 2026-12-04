// Package engage holds the customer-facing marketplace features: public discovery
// and search, reviews, favourites, messaging, consent and marketing campaigns.
package engage

import (
	"context"
	"math"
	"net/http"
	"strconv"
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

type Module struct{ DB *db.DB }

func (m *Module) Routes(r chi.Router) {
	rt := web.Rt{R: r, D: m.DB}
	msg := rt.With("messaging")
	camp := rt.With("campaigns")
	// profile (merchant)
	rt.Tenant("GET", "/profile", auth.PermMerchantManage, 200, m.getProfile)
	rt.Tenant("PUT", "/profile", auth.PermMerchantManage, 200, m.putProfile)
	rt.Tenant("PUT", "/branches/{id}/location", auth.PermBranchManage, 200, m.putLocation)
	rt.Tenant("PUT", "/menu/items/{id}/dietary", auth.PermMenuManage, 200, m.putDietary)
	// public discovery
	rt.Public("GET", "/public/restaurants", 200, m.search)
	rt.Public("GET", "/public/restaurants/{id}", 200, m.detail)
	rt.Public("GET", "/public/dishes", 200, m.dishSearch)
	rt.Public("GET", "/public/restaurants/{id}/reviews", 200, m.publicReviews)
	// reviews
	rt.Customer("POST", "/customer/reviews", 201, m.createReview)
	rt.Tenant("GET", "/reviews", auth.PermReviews, 200, m.listReviews)
	rt.Tenant("POST", "/reviews/{id}/reply", auth.PermReviews, 200, m.replyReview)
	rt.Tenant("POST", "/reviews/{id}/hide", auth.PermReviews, 200, m.hideReview)
	rt.Customer("POST", "/reviews/{id}/flag", 200, m.flagReview)
	// favourites
	rt.Customer("GET", "/customer/favourites", 200, m.myFavourites)
	rt.Customer("PUT", "/customer/favourites/{id}", 200, m.addFavourite)
	rt.Customer("DELETE", "/customer/favourites/{id}", 200, m.removeFavourite)
	// messaging
	rt.Customer("POST", "/customer/conversations", 201, m.startConversation)
	rt.Customer("GET", "/customer/conversations", 200, m.myConversations)
	rt.Customer("GET", "/customer/conversations/{id}", 200, m.myConversation)
	rt.Customer("POST", "/customer/conversations/{id}/messages", 201, m.customerSend)
	msg.Tenant("GET", "/conversations", auth.PermMessaging, 200, m.staffConversations)
	msg.Tenant("GET", "/conversations/{id}", auth.PermMessaging, 200, m.staffConversation)
	msg.Tenant("POST", "/conversations/{id}/messages", auth.PermMessaging, 201, m.staffSend)
	// consent & data rights
	rt.Customer("GET", "/customer/consents", 200, m.getConsents)
	rt.Customer("PUT", "/customer/consents", 200, m.setConsent)
	rt.Customer("POST", "/customer/push-token", 200, m.pushToken)
	rt.Customer("GET", "/customer/export", 200, m.exportData)
	rt.Public("GET", "/public/unsubscribe/{token}", 200, m.unsubscribe)
	// campaigns
	camp.Tenant("GET", "/campaigns", auth.PermMarketing, 200, m.listCampaigns)
	camp.Tenant("POST", "/campaigns", auth.PermMarketing, 201, m.createCampaign)
	camp.Tenant("POST", "/campaigns/{id}/run", auth.PermMarketing, 200, m.runCampaign)
}

// ---- merchant public profile ----

type Profile struct {
	Listed        bool     `json:"listed"`
	Description   string   `json:"description"`
	Cuisines      []string `json:"cuisines"`
	PriceLevel    int      `json:"price_level"`
	Phone         string   `json:"phone"`
	Website       string   `json:"website"`
	LogoURL       string   `json:"logo_url"`
	CoverURL      string   `json:"cover_url"`
	HalalStatus   string   `json:"halal_status"`
	AcceptsOrders bool     `json:"accepts_online_orders"`
}

func (m *Module) getProfile(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	p := Profile{Cuisines: []string{}, PriceLevel: 2, HalalStatus: "unknown"}
	err := tx.QueryRow(r.Context(), `SELECT listed,description,cuisines,price_level,phone,website,logo_url,cover_url,halal_status,accepts_online_orders FROM merchant_profiles WHERE merchant_id=$1`, id.MerchantID).
		Scan(&p.Listed, &p.Description, &p.Cuisines, &p.PriceLevel, &p.Phone, &p.Website, &p.LogoURL, &p.CoverURL, &p.HalalStatus, &p.AcceptsOrders)
	if err != nil && err != pgx.ErrNoRows {
		return nil, err
	}
	return p, nil
}

func (m *Module) putProfile(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	var in Profile
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	if in.PriceLevel < 1 || in.PriceLevel > 4 || len(in.Description) > 2000 || len(in.Cuisines) > 10 {
		return nil, httpx.BadRequest("invalid profile")
	}
	switch in.HalalStatus {
	case "unknown", "certified", "muslim_owned", "non_halal":
	default:
		return nil, httpx.BadRequest("invalid halal_status")
	}
	if in.Cuisines == nil {
		in.Cuisines = []string{}
	}
	for i := range in.Cuisines {
		in.Cuisines[i] = strings.ToLower(strings.TrimSpace(in.Cuisines[i]))
	}
	if in.Listed {
		var ok bool
		if err := tx.QueryRow(r.Context(), `SELECT merchant_has_module($1,'marketplace')`, id.MerchantID).Scan(&ok); err != nil {
			return nil, err
		}
		if !ok {
			return nil, httpx.Err(402, "module_not_included", "listing on the marketplace is not included in your plan").With("module", "marketplace")
		}
	}
	_, err := tx.Exec(r.Context(), `INSERT INTO merchant_profiles(merchant_id,listed,description,cuisines,price_level,phone,website,logo_url,cover_url,halal_status,accepts_online_orders,updated_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,now()) ON CONFLICT (merchant_id) DO UPDATE SET listed=$2,description=$3,cuisines=$4,price_level=$5,phone=$6,website=$7,logo_url=$8,cover_url=$9,halal_status=$10,accepts_online_orders=$11,updated_at=now()`,
		id.MerchantID, in.Listed, in.Description, in.Cuisines, in.PriceLevel, in.Phone, in.Website, in.LogoURL, in.CoverURL, in.HalalStatus, in.AcceptsOrders)
	if err != nil {
		return nil, err
	}
	return in, audit.Log(r.Context(), tx, id, id.MerchantID, audit.Entry{Action: "profile.update", EntityType: "merchant", EntityID: id.MerchantID.String(), After: in})
}

func (m *Module) putLocation(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	bid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	if !id.CanBranch(bid) {
		return nil, httpx.Forbidden("no access to this branch")
	}
	var in struct{ Lat, Lng float64 }
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	if in.Lat < -90 || in.Lat > 90 || in.Lng < -180 || in.Lng > 180 {
		return nil, httpx.BadRequest("invalid coordinates")
	}
	tag, err := tx.Exec(r.Context(), `UPDATE branches SET lat=$2,lng=$3 WHERE id=$1`, bid, in.Lat, in.Lng)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, httpx.NotFound("branch")
	}
	return map[string]any{"ok": true}, nil
}

var dietaryTags = map[string]bool{"vegetarian": true, "vegan": true, "halal": true, "gluten_free_claim": true, "spicy": true}

func (m *Module) putDietary(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	iid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var in struct {
		Tags []string `json:"tags"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	for _, t := range in.Tags {
		if !dietaryTags[t] {
			return nil, httpx.BadRequest("unknown dietary tag " + t)
		}
	}
	if in.Tags == nil {
		in.Tags = []string{}
	}
	tag, err := tx.Exec(r.Context(), `UPDATE menu_items SET dietary=$2 WHERE id=$1`, iid, in.Tags)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, httpx.NotFound("item")
	}
	return map[string]any{"ok": true}, nil
}

// ---- public search ----

func haversineKm(lat1, lng1, lat2, lng2 float64) float64 {
	const R = 6371.0
	rad := math.Pi / 180
	dLat, dLng := (lat2-lat1)*rad, (lng2-lng1)*rad
	a := math.Sin(dLat/2)*math.Sin(dLat/2) + math.Cos(lat1*rad)*math.Cos(lat2*rad)*math.Sin(dLng/2)*math.Sin(dLng/2)
	return 2 * R * math.Asin(math.Sqrt(a))
}

type Restaurant struct {
	MerchantID  uuid.UUID `json:"merchant_id"`
	BranchID    uuid.UUID `json:"branch_id"`
	Name        string    `json:"name"`
	BranchName  string    `json:"branch_name"`
	Address     string    `json:"address"`
	Description string    `json:"description"`
	Cuisines    []string  `json:"cuisines"`
	PriceLevel  int       `json:"price_level"`
	Halal       string    `json:"halal_status"`
	Lat         *float64  `json:"lat,omitempty"`
	Lng         *float64  `json:"lng,omitempty"`
	DistanceKm  *float64  `json:"distance_km,omitempty"`
	Rating      float64   `json:"rating"`
	ReviewCount int       `json:"review_count"`
	LogoURL     string    `json:"logo_url"`
	Orders      bool      `json:"accepts_online_orders"`
	Sponsored   bool      `json:"sponsored"`
	Bookings    bool      `json:"bookings_enabled"`
	MatchedDish string    `json:"matched_dish,omitempty"`
}

const listedFrom = `FROM branches b JOIN merchants m ON m.id=b.merchant_id JOIN merchant_profiles p ON p.merchant_id=m.id
	LEFT JOIN (SELECT merchant_id,avg(rating)::float8 avg,count(*) n FROM reviews WHERE status='published' GROUP BY merchant_id) rv ON rv.merchant_id=m.id
	LEFT JOIN booking_settings bs ON bs.branch_id=b.id
	WHERE m.status='active' AND p.listed AND b.active AND merchant_has_module(m.id,'marketplace')`

// search: filters by text (name/cuisine/dish), cuisine, price, halal, distance; sorted by sponsorship then distance/rating.
func (m *Module) search(r *http.Request, tx pgx.Tx) (any, error) {
	q := r.URL.Query()
	text := strings.ToLower(strings.TrimSpace(q.Get("q")))
	cuisine := strings.ToLower(strings.TrimSpace(q.Get("cuisine")))
	maxPrice, _ := strconv.Atoi(q.Get("max_price"))
	halal := q.Get("halal") == "true"
	lat, lng, maxKm := 0.0, 0.0, 0.0
	hasLoc := false
	if la, err1 := strconv.ParseFloat(q.Get("lat"), 64); err1 == nil {
		if lo, err2 := strconv.ParseFloat(q.Get("lng"), 64); err2 == nil && la >= -90 && la <= 90 && lo >= -180 && lo <= 180 {
			lat, lng, hasLoc = la, lo, true
		}
	}
	if k, err := strconv.ParseFloat(q.Get("radius_km"), 64); err == nil && k > 0 {
		maxKm = k
	}
	limit := 50
	if l, _ := strconv.Atoi(q.Get("limit")); l > 0 && l <= 100 {
		limit = l
	}
	rows, err := tx.Query(r.Context(), `SELECT m.id,b.id,m.name,b.name,b.address,p.description,p.cuisines,p.price_level,p.halal_status,b.lat,b.lng,coalesce(rv.avg,0),coalesce(rv.n,0),p.logo_url,p.accepts_online_orders,
			coalesce(bs.enabled,false),
			coalesce((SELECT i.name FROM menu_items i WHERE i.merchant_id=m.id AND i.active AND $1<>'' AND (to_tsvector('simple', i.name||' '||i.description) @@ plainto_tsquery('simple',$1) OR lower(i.name) LIKE '%'||$1||'%') LIMIT 1),''),
			EXISTS(SELECT 1 FROM sponsored_listings s WHERE s.merchant_id=m.id AND s.active AND now() BETWEEN s.starts_at AND s.ends_at AND s.budget_cents>s.spent_cents)
		`+listedFrom+`
		AND ($2='' OR $2=ANY(p.cuisines)) AND ($3=0 OR p.price_level<=$3) AND (NOT $4 OR p.halal_status IN ('certified','muslim_owned'))
		AND ($1='' OR lower(m.name) LIKE '%'||$1||'%' OR EXISTS(SELECT 1 FROM unnest(p.cuisines) c WHERE c LIKE '%'||$1||'%')
		     OR EXISTS(SELECT 1 FROM menu_items i WHERE i.merchant_id=m.id AND i.active AND (to_tsvector('simple', i.name||' '||i.description) @@ plainto_tsquery('simple',$1) OR lower(i.name) LIKE '%'||$1||'%')))
		LIMIT 500`, text, cuisine, maxPrice, halal)
	if err != nil {
		return nil, err
	}
	list, err := web.Collect(rows, func(rs pgx.Rows) (Restaurant, error) {
		var x Restaurant
		err := rs.Scan(&x.MerchantID, &x.BranchID, &x.Name, &x.BranchName, &x.Address, &x.Description, &x.Cuisines, &x.PriceLevel, &x.Halal, &x.Lat, &x.Lng, &x.Rating, &x.ReviewCount, &x.LogoURL, &x.Orders, &x.Bookings, &x.MatchedDish, &x.Sponsored)
		return x, err
	})
	if err != nil {
		return nil, err
	}
	out := list[:0]
	for _, x := range list {
		if hasLoc && x.Lat != nil && x.Lng != nil {
			d := math.Round(haversineKm(lat, lng, *x.Lat, *x.Lng)*10) / 10
			x.DistanceKm = &d
			if maxKm > 0 && d > maxKm {
				continue
			}
		} else if maxKm > 0 {
			continue
		}
		out = append(out, x)
	}
	sortRestaurants(out)
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// sortRestaurants: sponsored first (clearly labelled in the UI), then nearest, then best rated.
func sortRestaurants(l []Restaurant) {
	less := func(a, b Restaurant) bool {
		if a.Sponsored != b.Sponsored {
			return a.Sponsored
		}
		if a.DistanceKm != nil && b.DistanceKm != nil && *a.DistanceKm != *b.DistanceKm {
			return *a.DistanceKm < *b.DistanceKm
		}
		if a.Rating != b.Rating {
			return a.Rating > b.Rating
		}
		return a.Name < b.Name
	}
	for i := 1; i < len(l); i++ {
		for j := i; j > 0 && less(l[j], l[j-1]); j-- {
			l[j], l[j-1] = l[j-1], l[j]
		}
	}
}

func (m *Module) detail(r *http.Request, tx pgx.Tx) (any, error) {
	bid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var x Restaurant
	err = tx.QueryRow(r.Context(), `SELECT m.id,b.id,m.name,b.name,b.address,p.description,p.cuisines,p.price_level,p.halal_status,b.lat,b.lng,coalesce(rv.avg,0),coalesce(rv.n,0),p.logo_url,p.accepts_online_orders,coalesce(bs.enabled,false)
		`+listedFrom+` AND b.id=$1`, bid).Scan(&x.MerchantID, &x.BranchID, &x.Name, &x.BranchName, &x.Address, &x.Description, &x.Cuisines, &x.PriceLevel, &x.Halal, &x.Lat, &x.Lng, &x.Rating, &x.ReviewCount, &x.LogoURL, &x.Orders, &x.Bookings)
	if err != nil {
		return nil, httpx.NotFound("restaurant")
	}
	var hours []byte
	_ = tx.QueryRow(r.Context(), `SELECT opening_hours FROM branches WHERE id=$1`, bid).Scan(&hours)
	return map[string]any{"restaurant": x, "opening_hours": jsonRaw(hours)}, nil
}

// dishSearch finds dishes across listed restaurants by dish text, cuisine, price, dietary tags and allergen exclusions.
// Allergen filtering only trusts VERIFIED declarations: items with unknown allergen status are never returned when
// excluding an allergen, and items that declare the allergen or a cross-contact risk are excluded.
func (m *Module) dishSearch(r *http.Request, tx pgx.Tx) (any, error) {
	q := r.URL.Query()
	text := strings.ToLower(strings.TrimSpace(q.Get("q")))
	maxPrice, _ := strconv.ParseInt(q.Get("max_price_cents"), 10, 64)
	diet, avoid := []string{}, []string{}
	for _, t := range strings.Split(q.Get("diet"), ",") {
		if t = strings.TrimSpace(t); t != "" {
			diet = append(diet, t)
		}
	}
	for _, a := range strings.Split(q.Get("avoid_allergens"), ",") {
		if a = strings.TrimSpace(a); a != "" {
			avoid = append(avoid, a)
		}
	}
	rows, err := tx.Query(r.Context(), `SELECT i.id,i.name,i.description,i.base_price_cents,i.dietary,i.allergen_status,i.allergens,i.cross_contact,m.id,b.id,m.name
		FROM menu_items i JOIN merchants m ON m.id=i.merchant_id JOIN merchant_profiles p ON p.merchant_id=m.id
		JOIN LATERAL (SELECT id FROM branches WHERE merchant_id=m.id AND active ORDER BY created_at LIMIT 1) b ON true
		WHERE m.status='active' AND p.listed AND i.active
		AND ($1='' OR to_tsvector('simple', i.name||' '||i.description) @@ plainto_tsquery('simple',$1) OR lower(i.name) LIKE '%'||$1||'%')
		AND ($2=0 OR i.base_price_cents<=$2) AND i.dietary @> $3::text[]
		AND (cardinality($4::text[])=0 OR (i.allergen_status IN ('declared','not_declared') AND NOT (i.allergens && $4::text[]) AND NOT (i.cross_contact && $4::text[])))
		ORDER BY i.base_price_cents LIMIT 100`, text, maxPrice, diet, avoid)
	if err != nil {
		return nil, err
	}
	type dish struct {
		ID             uuid.UUID `json:"id"`
		Name           string    `json:"name"`
		Description    string    `json:"description"`
		PriceCents     int64     `json:"price_cents"`
		Dietary        []string  `json:"dietary"`
		AllergenStatus string    `json:"allergen_status"`
		Allergens      []string  `json:"allergens"`
		CrossContact   []string  `json:"cross_contact"`
		MerchantID     uuid.UUID `json:"merchant_id"`
		BranchID       uuid.UUID `json:"branch_id"`
		Restaurant     string    `json:"restaurant"`
	}
	return web.Collect(rows, func(rs pgx.Rows) (dish, error) {
		var d dish
		err := rs.Scan(&d.ID, &d.Name, &d.Description, &d.PriceCents, &d.Dietary, &d.AllergenStatus, &d.Allergens, &d.CrossContact, &d.MerchantID, &d.BranchID, &d.Restaurant)
		return d, err
	})
}

var _ = time.Now
var _ context.Context

// Package insights computes merchant business intelligence from the merchant's own
// data: sales & demand forecasts, ingredient needs, recipe costs, dish profitability,
// waste, stock alerts, and a data-grounded assistant.
//
// Everything here is computed in SQL/Go from real records. The assistant does NOT run
// free-form SQL: it routes a question to a fixed set of read-only, tenant-scoped
// "tools" (functions below) and only phrases their results.
package insights

import (
	"context"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/dinevo/restaurant-os/api/internal/ai"
	"github.com/dinevo/restaurant-os/api/internal/auth"
	"github.com/dinevo/restaurant-os/api/internal/db"
	"github.com/dinevo/restaurant-os/api/internal/httpx"
	"github.com/dinevo/restaurant-os/api/internal/web"
)

type Module struct {
	DB       *db.DB
	Provider ai.Chain
}

func (m *Module) Routes(r chi.Router) {
	rt := web.Rt{R: r, D: m.DB}.With("insights")
	rt.Tenant("GET", "/insights/forecast", auth.PermInsights, 200, m.forecast)
	rt.Tenant("GET", "/insights/ingredients", auth.PermInsights, 200, m.ingredientNeeds)
	rt.Tenant("GET", "/insights/profitability", auth.PermInsights, 200, m.profitability)
	rt.Tenant("GET", "/insights/waste", auth.PermInsights, 200, m.waste)
	rt.Tenant("GET", "/insights/stock-alerts", auth.PermInsights, 200, m.stockAlerts)
	rt.Tenant("POST", "/insights/ask", auth.PermInsights, 200, m.ask)
}

func branchFilter(r *http.Request, id *httpx.Identity) (*uuid.UUID, error) {
	var b *uuid.UUID
	if s := r.URL.Query().Get("branch_id"); s != "" {
		u, err := httpx.ParseUUID(s, "branch_id")
		if err != nil {
			return nil, err
		}
		b = &u
	}
	if id.BranchID != nil {
		if b != nil && *b != *id.BranchID {
			return nil, httpx.Forbidden("no access to this branch")
		}
		b = id.BranchID
	}
	return b, nil
}

// ---- forecasting ----

// DayPoint is one day of history or forecast.
type DayPoint struct {
	Day    string  `json:"day"`
	Value  float64 `json:"value"`
	Actual bool    `json:"actual"`
}

// Forecast predicts the next n days from daily history using a day-of-week seasonal
// average over the last weeks blended with the recent level (simple, explainable, robust
// for small restaurants). Returns the forecast and the model's back-test error (MAPE %).
func Forecast(history map[string]float64, from time.Time, n int) (pts []DayPoint, mape float64, method string) {
	// Build a dense daily series for the last 56 days ending yesterday.
	series := map[string]float64{}
	var days []time.Time
	for i := 56; i >= 1; i-- {
		d := from.AddDate(0, 0, -i)
		k := d.Format("2006-01-02")
		series[k] = history[k]
		days = append(days, d)
	}
	nonzero := 0
	for _, v := range series {
		if v > 0 {
			nonzero++
		}
	}
	if nonzero < 7 {
		return nil, 0, "insufficient_data"
	}
	predict := func(target time.Time, upTo time.Time) float64 {
		// seasonal: mean of the same weekday in the previous 8 weeks (before upTo)
		var sum float64
		var cnt int
		for w := 1; w <= 8; w++ {
			d := target.AddDate(0, 0, -7*w)
			if !d.Before(upTo) {
				continue
			}
			if v, ok := series[d.Format("2006-01-02")]; ok {
				sum += v
				cnt++
			}
		}
		seasonal := 0.0
		if cnt > 0 {
			seasonal = sum / float64(cnt)
		}
		// level: mean of the last 14 days before upTo
		var ls float64
		var lc int
		for i := 1; i <= 14; i++ {
			d := upTo.AddDate(0, 0, -i)
			if v, ok := series[d.Format("2006-01-02")]; ok {
				ls += v
				lc++
			}
		}
		level := 0.0
		if lc > 0 {
			level = ls / float64(lc)
		}
		// all-weeks mean to normalise the weekday effect
		var as float64
		var ac int
		for _, d := range days {
			if d.Before(upTo) {
				as += series[d.Format("2006-01-02")]
				ac++
			}
		}
		overall := level
		if ac > 0 {
			overall = as / float64(ac)
		}
		if overall == 0 {
			return level
		}
		return 0.6*seasonal + 0.4*seasonal*(level/overall)
	}
	// back-test the last 14 days
	var errSum float64
	var errN int
	for i := 14; i >= 1; i-- {
		t := from.AddDate(0, 0, -i)
		actual := series[t.Format("2006-01-02")]
		if actual <= 0 {
			continue
		}
		p := predict(t, t)
		errSum += math.Abs(p-actual) / actual
		errN++
	}
	if errN > 0 {
		mape = math.Round(errSum/float64(errN)*1000) / 10
	}
	for i := 0; i < n; i++ {
		t := from.AddDate(0, 0, i)
		pts = append(pts, DayPoint{Day: t.Format("2006-01-02"), Value: math.Round(predict(t, from)*100) / 100})
	}
	return pts, mape, "weekday_seasonal_blend"
}

func (m *Module) dailySeries(ctx context.Context, tx pgx.Tx, branch *uuid.UUID, metric string) (map[string]float64, error) {
	expr := "sum(o.total_cents - o.refunded_cents)::float8"
	if metric == "orders" {
		expr = "count(*)::float8"
	}
	rows, err := tx.Query(ctx, `SELECT o.business_day::text, `+expr+` FROM orders o WHERE o.status IN ('completed','served','ready','preparing','placed','accepted')
		AND o.business_day >= current_date - 56 AND o.business_day < current_date AND ($1::uuid IS NULL OR o.branch_id=$1) GROUP BY 1`, branch)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]float64{}
	for rows.Next() {
		var d string
		var v float64
		if err := rows.Scan(&d, &v); err != nil {
			return nil, err
		}
		out[d] = v
	}
	return out, rows.Err()
}

func (m *Module) forecast(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	b, err := branchFilter(r, id)
	if err != nil {
		return nil, err
	}
	metric := r.URL.Query().Get("metric")
	if metric != "orders" {
		metric = "sales_cents"
	}
	h, err := m.dailySeries(r.Context(), tx, b, metric)
	if err != nil {
		return nil, err
	}
	pts, mape, method := Forecast(h, time.Now(), 7)
	if method == "insufficient_data" {
		return map[string]any{"method": method, "message": "At least 7 days with sales are needed to forecast.", "forecast": []DayPoint{}}, nil
	}
	return map[string]any{"metric": metric, "method": method, "backtest_mape_pct": mape, "forecast": pts}, nil
}

// ---- ingredient needs ----

func (m *Module) ingredientNeeds(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	b, err := branchFilter(r, id)
	if err != nil {
		return nil, err
	}
	// Average daily usage over 28 days (from sale movements) vs current stock => days of cover and 7-day need.
	rows, err := tx.Query(r.Context(), `SELECT i.id,i.name,i.unit,
			coalesce((SELECT sum(qty) FROM stock_levels s WHERE s.ingredient_id=i.id AND ($1::uuid IS NULL OR s.branch_id=$1)),0)::float8 stock,
			coalesce((SELECT -sum(qty_delta) FROM stock_movements x WHERE x.ingredient_id=i.id AND x.movement_type IN ('sale','sale_reversal') AND x.created_at > now() - interval '28 days' AND ($1::uuid IS NULL OR x.branch_id=$1)),0)::float8 used28,
			i.reorder_level::float8
		FROM ingredients i WHERE i.active ORDER BY i.name`, b)
	if err != nil {
		return nil, err
	}
	type row struct {
		IngredientID uuid.UUID `json:"ingredient_id"`
		Name         string    `json:"name"`
		Unit         string    `json:"unit"`
		Stock        float64   `json:"stock"`
		DailyUse     float64   `json:"avg_daily_use"`
		DaysCover    *float64  `json:"days_of_cover"`
		Need7        float64   `json:"need_next_7_days"`
		Order        float64   `json:"suggested_order_qty"`
		Status       string    `json:"status"`
	}
	return web.Collect(rows, func(rs pgx.Rows) (row, error) {
		var x row
		var used, reorder float64
		err := rs.Scan(&x.IngredientID, &x.Name, &x.Unit, &x.Stock, &used, &reorder)
		x.DailyUse = math.Round(used/28*100) / 100
		x.Need7 = math.Round(x.DailyUse*7*100) / 100
		if x.DailyUse > 0 {
			d := math.Round(x.Stock/x.DailyUse*10) / 10
			x.DaysCover = &d
		}
		x.Status = "ok"
		switch {
		case x.Stock <= 0 && x.DailyUse > 0:
			x.Status = "out_of_stock"
		case x.Stock <= reorder || (x.DaysCover != nil && *x.DaysCover < 3):
			x.Status = "low"
		}
		if gap := x.Need7*1.1 - x.Stock; gap > 0 { // 10% safety buffer
			x.Order = math.Ceil(gap)
		}
		return x, err
	})
}

// ---- recipe costing & profitability ----

func (m *Module) profitability(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	b, err := branchFilter(r, id)
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(r.Context(), `SELECT i.id,i.name,coalesce(bi.price_cents,i.base_price_cents) price,
			coalesce((SELECT sum(rc.qty*ing.cost_per_unit_cents) FROM recipes rc JOIN ingredients ing ON ing.id=rc.ingredient_id WHERE rc.item_id=i.id),0)::float8 cost,
			EXISTS(SELECT 1 FROM recipes rc WHERE rc.item_id=i.id) has_recipe,
			coalesce((SELECT sum(l.qty) FROM order_lines l JOIN orders o ON o.id=l.order_id WHERE l.item_id=i.id AND l.status<>'cancelled' AND o.status NOT IN ('draft','cancelled','void')
				AND o.business_day >= current_date - 28 AND ($1::uuid IS NULL OR o.branch_id=$1)),0)::bigint sold
		FROM menu_items i LEFT JOIN branch_items bi ON bi.item_id=i.id AND bi.branch_id=$1 WHERE i.active ORDER BY i.name`, b)
	if err != nil {
		return nil, err
	}
	type row struct {
		ItemID     uuid.UUID `json:"item_id"`
		Name       string    `json:"name"`
		PriceCents int64     `json:"price_cents"`
		CostCents  float64   `json:"recipe_cost_cents"`
		HasRecipe  bool      `json:"has_recipe"`
		Margin     *float64  `json:"margin_cents"`
		MarginPct  *float64  `json:"margin_pct"`
		Sold28     int64     `json:"sold_28d"`
		Profit28   *float64  `json:"profit_28d_cents"`
		Class      string    `json:"class"`
	}
	list, err := web.Collect(rows, func(rs pgx.Rows) (row, error) {
		var x row
		err := rs.Scan(&x.ItemID, &x.Name, &x.PriceCents, &x.CostCents, &x.HasRecipe, &x.Sold28)
		x.CostCents = math.Round(x.CostCents*100) / 100
		if x.HasRecipe {
			mg := float64(x.PriceCents) - x.CostCents
			x.Margin = &mg
			if x.PriceCents > 0 {
				p := math.Round(mg/float64(x.PriceCents)*1000) / 10
				x.MarginPct = &p
			}
			pf := mg * float64(x.Sold28)
			x.Profit28 = &pf
		}
		return x, err
	})
	if err != nil {
		return nil, err
	}
	// Menu-engineering class: popularity vs margin relative to the medians of costed items.
	var sold []float64
	var margins []float64
	for _, x := range list {
		if x.HasRecipe {
			sold = append(sold, float64(x.Sold28))
			margins = append(margins, *x.Margin)
		}
	}
	medS, medM := median(sold), median(margins)
	for i := range list {
		x := &list[i]
		if !x.HasRecipe {
			x.Class = "needs_recipe"
			continue
		}
		hiS, hiM := float64(x.Sold28) >= medS, *x.Margin >= medM
		switch {
		case hiS && hiM:
			x.Class = "star"
		case hiS && !hiM:
			x.Class = "workhorse"
		case !hiS && hiM:
			x.Class = "puzzle"
		default:
			x.Class = "dog"
		}
	}
	return list, nil
}

func median(v []float64) float64 {
	if len(v) == 0 {
		return 0
	}
	c := append([]float64(nil), v...)
	sort.Float64s(c)
	if len(c)%2 == 1 {
		return c[len(c)/2]
	}
	return (c[len(c)/2-1] + c[len(c)/2]) / 2
}

// ---- waste & stock alerts ----

func (m *Module) waste(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	b, err := branchFilter(r, id)
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(r.Context(), `SELECT i.name,i.unit,-sum(x.qty_delta)::float8 qty,(-sum(x.qty_delta)*i.cost_per_unit_cents)::float8 cost
		FROM stock_movements x JOIN ingredients i ON i.id=x.ingredient_id WHERE x.movement_type='wastage' AND x.created_at > now() - interval '28 days' AND ($1::uuid IS NULL OR x.branch_id=$1)
		GROUP BY i.name,i.unit,i.cost_per_unit_cents ORDER BY cost DESC`, b)
	if err != nil {
		return nil, err
	}
	type row struct {
		Ingredient string  `json:"ingredient"`
		Unit       string  `json:"unit"`
		Qty        float64 `json:"qty_wasted"`
		CostCents  float64 `json:"cost_cents"`
	}
	list, err := web.Collect(rows, func(rs pgx.Rows) (row, error) {
		var x row
		err := rs.Scan(&x.Ingredient, &x.Unit, &x.Qty, &x.CostCents)
		x.CostCents = math.Round(x.CostCents)
		return x, err
	})
	var total float64
	for _, x := range list {
		total += x.CostCents
	}
	var voided int64
	_ = tx.QueryRow(r.Context(), `SELECT coalesce(sum(total_cents),0) FROM orders WHERE status='void' AND created_at > now() - interval '28 days' AND ($1::uuid IS NULL OR branch_id=$1)`, b).Scan(&voided)
	return map[string]any{"wastage": list, "wastage_cost_cents": total, "voided_order_value_cents": voided}, err
}

func (m *Module) stockAlerts(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	v, err := m.ingredientNeeds(r, tx, id)
	if err != nil {
		return nil, err
	}
	b, _ := json2(v)
	_ = b
	return alertsOnly(v), nil
}

// ---- assistant ----

// tool is a fixed, read-only, tenant-scoped data function the assistant may call.
type tool struct {
	name     string
	keywords []string
	run      func(m *Module, r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error)
}

func (m *Module) tools() []tool {
	return []tool{
		{"top_items", []string{"best", "top", "popular", "selling", "bestseller"}, func(m *Module, r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
			rows, err := tx.Query(r.Context(), `SELECT l.name,sum(l.qty)::bigint,sum(l.line_total_cents)::bigint FROM order_lines l JOIN orders o ON o.id=l.order_id
				WHERE o.business_day >= current_date - 30 AND o.status NOT IN ('draft','cancelled','void') AND l.status<>'cancelled' GROUP BY l.name ORDER BY 2 DESC LIMIT 5`)
			if err != nil {
				return nil, err
			}
			type row struct {
				Name    string `json:"name"`
				Qty     int64  `json:"qty"`
				Revenue int64  `json:"revenue_cents"`
			}
			return web.Collect(rows, func(rs pgx.Rows) (row, error) { var x row; err := rs.Scan(&x.Name, &x.Qty, &x.Revenue); return x, err })
		}},
		{"sales_summary", []string{"sales", "revenue", "earn", "made", "income", "takings"}, func(m *Module, r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
			var today, week, month int64
			var orders int64
			err := tx.QueryRow(r.Context(), `SELECT
				coalesce(sum(paid_cents-refunded_cents) FILTER (WHERE business_day=current_date),0),
				coalesce(sum(paid_cents-refunded_cents) FILTER (WHERE business_day>=current_date-6),0),
				coalesce(sum(paid_cents-refunded_cents) FILTER (WHERE business_day>=current_date-29),0),
				count(*) FILTER (WHERE business_day>=current_date-29)
				FROM orders WHERE status NOT IN ('draft','cancelled','void')`).Scan(&today, &week, &month, &orders)
			return map[string]any{"today_cents": today, "last_7_days_cents": week, "last_30_days_cents": month, "orders_30_days": orders}, err
		}},
		{"low_stock", []string{"stock", "inventory", "running out", "reorder", "low"}, func(m *Module, r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
			v, err := m.ingredientNeeds(r, tx, id)
			return alertsOnly(v), err
		}},
		{"profitability", []string{"profit", "margin", "cost", "expensive", "cheap"}, func(m *Module, r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
			return m.profitability(r, tx, id)
		}},
		{"forecast", []string{"forecast", "predict", "tomorrow", "next week", "expect"}, func(m *Module, r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
			return m.forecast(r, tx, id)
		}},
		{"reviews", []string{"review", "feedback", "customers say", "complain", "rating", "sentiment"}, func(m *Module, r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
			var avg float64
			var n int
			err := tx.QueryRow(r.Context(), `SELECT coalesce(avg(rating),0)::float8,count(*) FROM reviews WHERE status='published' AND created_at > now() - interval '90 days'`).Scan(&avg, &n)
			return map[string]any{"average_rating_90d": math.Round(avg*100) / 100, "reviews_90d": n}, err
		}},
		{"waste", []string{"waste", "wastage", "spoil", "void"}, func(m *Module, r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
			return m.waste(r, tx, id)
		}},
	}
}

func (m *Module) ask(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	var in struct {
		Question string `json:"question"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	q := strings.ToLower(strings.TrimSpace(in.Question))
	if q == "" || len(q) > 500 {
		return nil, httpx.BadRequest("question required (max 500 chars)")
	}
	// Branch-scoped users only ever see their own branch's numbers: the tools receive the same
	// request and apply branchFilter; tools that ignore branches only run for all-branch roles.
	var used []string
	data := map[string]any{}
	for _, t := range m.tools() {
		for _, k := range t.keywords {
			if strings.Contains(q, k) {
				if id.BranchID != nil && (t.name == "sales_summary" || t.name == "top_items" || t.name == "reviews") {
					break // these tools aggregate the whole merchant; not available to branch-scoped staff
				}
				res, err := t.run(m, r, tx, id)
				if err != nil {
					return nil, err
				}
				data[t.name] = res
				used = append(used, t.name)
				break
			}
		}
	}
	if len(used) == 0 {
		return map[string]any{"answer": "I can answer questions about sales, best sellers, stock levels, profitability, forecasts, waste and customer reviews. Try: \"what are my best sellers?\"", "tools_used": []string{}, "data": map[string]any{}}, nil
	}
	answer := summarise(used, data)
	prov := "local"
	if text, p, err := m.Provider.CompleteWith(r.Context(), "You are a restaurant business analyst. Summarise the JSON facts for the owner in 2-4 short sentences. Use ONLY numbers present in the facts; amounts ending in _cents are sen (100 sen = RM1). Do not speculate.", jsonString(data)); err == nil && p != "local" {
		if numbersGrounded(text, jsonString(data)) {
			answer, prov = strings.TrimSpace(text), p
		}
	}
	return map[string]any{"answer": answer, "tools_used": used, "data": data, "provider": prov}, nil
}

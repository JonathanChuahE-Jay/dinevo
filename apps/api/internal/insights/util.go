package insights

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

func json2(v any) ([]byte, error) { return json.Marshal(v) }

func jsonString(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// alertsOnly keeps only low / out-of-stock ingredient rows.
func alertsOnly(v any) any {
	b, _ := json.Marshal(v)
	var rows []map[string]any
	_ = json.Unmarshal(b, &rows)
	out := []map[string]any{}
	for _, r := range rows {
		if s, _ := r["status"].(string); s == "low" || s == "out_of_stock" {
			out = append(out, r)
		}
	}
	return out
}

func rm(c int64) string { return fmt.Sprintf("RM%d.%02d", c/100, c%100) }

func fnum(m map[string]any, k string) int64 {
	f, _ := m[k].(float64)
	return int64(f)
}

// summarise builds a deterministic, fully-grounded answer from tool results.
func summarise(used []string, data map[string]any) string {
	var parts []string
	norm := func(v any) any { var o any; b, _ := json.Marshal(v); _ = json.Unmarshal(b, &o); return o }
	keys := append([]string(nil), used...)
	sort.Strings(keys)
	for _, name := range keys {
		v := norm(data[name])
		switch name {
		case "sales_summary":
			m := v.(map[string]any)
			parts = append(parts, fmt.Sprintf("Sales: %s today, %s in the last 7 days and %s in the last 30 days (%d orders in 30 days).", rm(fnum(m, "today_cents")), rm(fnum(m, "last_7_days_cents")), rm(fnum(m, "last_30_days_cents")), fnum(m, "orders_30_days")))
		case "top_items":
			l, _ := v.([]any)
			if len(l) == 0 {
				parts = append(parts, "No sales in the last 30 days yet.")
				break
			}
			var s []string
			for _, x := range l {
				m := x.(map[string]any)
				s = append(s, fmt.Sprintf("%s (%d sold)", m["name"], fnum(m, "qty")))
			}
			parts = append(parts, "Best sellers (30 days): "+strings.Join(s, ", ")+".")
		case "low_stock":
			l, _ := v.([]any)
			if len(l) == 0 {
				parts = append(parts, "No ingredients are low on stock.")
				break
			}
			var s []string
			for _, x := range l {
				m := x.(map[string]any)
				s = append(s, fmt.Sprintf("%s (%v %s left)", m["name"], m["stock"], m["unit"]))
			}
			parts = append(parts, "Low stock: "+strings.Join(s, ", ")+".")
		case "profitability":
			l, _ := v.([]any)
			var stars, needs int
			for _, x := range l {
				switch x.(map[string]any)["class"] {
				case "star":
					stars++
				case "needs_recipe":
					needs++
				}
			}
			parts = append(parts, fmt.Sprintf("Profitability: %d star dishes; %d dishes still need a recipe to calculate cost.", stars, needs))
		case "forecast":
			m := v.(map[string]any)
			if f, _ := m["forecast"].([]any); len(f) > 0 {
				var t float64
				for _, x := range f {
					t += x.(map[string]any)["value"].(float64)
				}
				if m["metric"] == "orders" {
					parts = append(parts, fmt.Sprintf("Forecast: about %.0f orders over the next 7 days.", t))
				} else {
					parts = append(parts, fmt.Sprintf("Forecast: about %s in sales over the next 7 days.", rm(int64(t))))
				}
			} else {
				parts = append(parts, "Not enough sales history to forecast yet.")
			}
		case "reviews":
			m := v.(map[string]any)
			parts = append(parts, fmt.Sprintf("Reviews: average rating %.2f from %d reviews in the last 90 days.", m["average_rating_90d"], fnum(m, "reviews_90d")))
		case "waste":
			m := v.(map[string]any)
			parts = append(parts, fmt.Sprintf("Waste: %s of recorded wastage and %s of voided orders in the last 28 days.", rm(fnum(m, "wastage_cost_cents")), rm(fnum(m, "voided_order_value_cents"))))
		}
	}
	return strings.Join(parts, " ")
}

var numRe = regexp.MustCompile(`\d[\d,]*\.?\d*`)

// numbersGrounded rejects model text that contains numbers not present in the source facts
// (allowing RM-converted amounts of sen values), so the assistant cannot invent figures.
func numbersGrounded(text, facts string) bool {
	allowed := map[string]bool{}
	for _, n := range numRe.FindAllString(facts, -1) {
		allowed[strings.ReplaceAll(n, ",", "")] = true
		var f float64
		if _, err := fmt.Sscanf(strings.ReplaceAll(n, ",", ""), "%f", &f); err == nil {
			allowed[fmt.Sprintf("%.2f", f/100)] = true
			allowed[fmt.Sprintf("%.1f", f/100)] = true
			allowed[fmt.Sprintf("%.0f", f/100)] = true
			allowed[fmt.Sprintf("%.0f", f)] = true
			allowed[fmt.Sprintf("%.1f", f)] = true
			allowed[fmt.Sprintf("%.2f", f)] = true
		}
	}
	for _, n := range numRe.FindAllString(text, -1) {
		n = strings.TrimRight(strings.ReplaceAll(n, ",", ""), ".")
		if n == "" || allowed[n] {
			continue
		}
		if len(n) <= 1 { // small counts like "2 sentences"
			continue
		}
		return false
	}
	return true
}

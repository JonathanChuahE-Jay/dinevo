package inventory

import (
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/dinevo/restaurant-os/api/internal/audit"
	"github.com/dinevo/restaurant-os/api/internal/auth"
	"github.com/dinevo/restaurant-os/api/internal/db"
	"github.com/dinevo/restaurant-os/api/internal/httpx"
)

type Module struct{ DB *db.DB }

func (m *Module) Routes(r chi.Router) {
	h := func(f func(http.ResponseWriter, *http.Request) error) http.Handler { return httpx.Handler(f) }
	r.Method("GET", "/inventory/ingredients", h(m.listIngredients))
	r.Method("POST", "/inventory/ingredients", h(m.createIngredient))
	r.Method("PUT", "/menu/items/{id}/recipe", h(m.putRecipe))
	r.Method("GET", "/menu/items/{id}/recipe", h(m.getRecipe))
	r.Method("GET", "/branches/{id}/stock", h(m.stock))
	r.Method("POST", "/branches/{id}/stock/adjust", h(m.adjust))
}

type Ingredient struct {
	ID               uuid.UUID `json:"id"`
	Name             string    `json:"name"`
	Unit             string    `json:"unit"`
	CostPerUnitCents float64   `json:"cost_per_unit_cents"`
	ReorderLevel     float64   `json:"reorder_level"`
}

func (m *Module) listIngredients(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermInventory)
	if err != nil {
		return err
	}
	out := []Ingredient{}
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `SELECT id,name,unit,cost_per_unit_cents::float8,reorder_level::float8 FROM ingredients WHERE active ORDER BY name`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var i Ingredient
			if err := rows.Scan(&i.ID, &i.Name, &i.Unit, &i.CostPerUnitCents, &i.ReorderLevel); err != nil {
				return err
			}
			out = append(out, i)
		}
		return rows.Err()
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 200, out)
	return nil
}

func (m *Module) createIngredient(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermInventory)
	if err != nil {
		return err
	}
	var in Ingredient
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	if strings.TrimSpace(in.Name) == "" || in.CostPerUnitCents < 0 || in.ReorderLevel < 0 {
		return httpx.BadRequest("name required; cost and reorder level must be non-negative")
	}
	if in.Unit == "" {
		in.Unit = "g"
	}
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) error {
		err := tx.QueryRow(r.Context(), `INSERT INTO ingredients(merchant_id,name,unit,cost_per_unit_cents,reorder_level) VALUES($1,$2,$3,$4,$5) RETURNING id`,
			id.MerchantID, in.Name, in.Unit, in.CostPerUnitCents, in.ReorderLevel).Scan(&in.ID)
		if db.IsUnique(err) {
			return httpx.Conflict("duplicate", "ingredient already exists")
		}
		return err
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 201, in)
	return nil
}

type RecipeLine struct {
	IngredientID uuid.UUID `json:"ingredient_id"`
	Qty          float64   `json:"qty"`
}

func (m *Module) getRecipe(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermInventory)
	if err != nil {
		return err
	}
	iid, err := httpx.ParseUUID(chi.URLParam(r, "id"), "item id")
	if err != nil {
		return err
	}
	out := []RecipeLine{}
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `SELECT ingredient_id,qty::float8 FROM recipes WHERE item_id=$1`, iid)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var l RecipeLine
			if err := rows.Scan(&l.IngredientID, &l.Qty); err != nil {
				return err
			}
			out = append(out, l)
		}
		return rows.Err()
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 200, out)
	return nil
}

func (m *Module) putRecipe(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermInventory)
	if err != nil {
		return err
	}
	iid, err := httpx.ParseUUID(chi.URLParam(r, "id"), "item id")
	if err != nil {
		return err
	}
	var in struct {
		Lines []RecipeLine `json:"lines"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	seen := map[uuid.UUID]bool{}
	for _, l := range in.Lines {
		if l.Qty <= 0 || seen[l.IngredientID] {
			return httpx.BadRequest("recipe lines need a positive qty and unique ingredients")
		}
		seen[l.IngredientID] = true
	}
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) error {
		var ok bool
		if err := tx.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM menu_items WHERE id=$1)`, iid).Scan(&ok); err != nil || !ok {
			return httpx.NotFound("item")
		}
		if _, err := tx.Exec(r.Context(), `DELETE FROM recipes WHERE item_id=$1`, iid); err != nil {
			return err
		}
		for _, l := range in.Lines {
			if _, err := tx.Exec(r.Context(), `INSERT INTO recipes(merchant_id,item_id,ingredient_id,qty) VALUES($1,$2,$3,$4)`, id.MerchantID, iid, l.IngredientID, l.Qty); err != nil {
				if db.IsFK(err) {
					return httpx.BadRequest("unknown ingredient")
				}
				return err
			}
		}
		return audit.Log(r.Context(), tx, id, id.MerchantID, audit.Entry{Action: "recipe.set", EntityType: "menu_item", EntityID: iid.String(), After: in})
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 200, map[string]any{"ok": true})
	return nil
}

type StockRow struct {
	IngredientID uuid.UUID `json:"ingredient_id"`
	Name         string    `json:"name"`
	Unit         string    `json:"unit"`
	Qty          float64   `json:"qty"`
	ReorderLevel float64   `json:"reorder_level"`
	Low          bool      `json:"low"`
}

func (m *Module) stock(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermInventory)
	if err != nil {
		return err
	}
	bid, err := httpx.ParseUUID(chi.URLParam(r, "id"), "branch id")
	if err != nil {
		return err
	}
	if !id.CanBranch(bid) {
		return httpx.Forbidden("no access to this branch")
	}
	out := []StockRow{}
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `SELECT i.id,i.name,i.unit,coalesce(s.qty,0)::float8,i.reorder_level::float8
			FROM ingredients i LEFT JOIN stock_levels s ON s.ingredient_id=i.id AND s.branch_id=$1 WHERE i.active ORDER BY i.name`, bid)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var s StockRow
			if err := rows.Scan(&s.IngredientID, &s.Name, &s.Unit, &s.Qty, &s.ReorderLevel); err != nil {
				return err
			}
			s.Low = s.Qty <= s.ReorderLevel
			out = append(out, s)
		}
		return rows.Err()
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 200, out)
	return nil
}

// adjust records purchases, wastage and stocktake corrections.
func (m *Module) adjust(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermInventory)
	if err != nil {
		return err
	}
	bid, err := httpx.ParseUUID(chi.URLParam(r, "id"), "branch id")
	if err != nil {
		return err
	}
	if !id.CanBranch(bid) {
		return httpx.Forbidden("no access to this branch")
	}
	var in struct {
		IngredientID uuid.UUID `json:"ingredient_id"`
		Type         string    `json:"type"` // purchase | wastage | adjustment
		QtyDelta     float64   `json:"qty_delta"`
		Note         string    `json:"note"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	switch in.Type {
	case "purchase":
		if in.QtyDelta <= 0 {
			return httpx.BadRequest("purchase qty must be positive")
		}
	case "wastage":
		if in.QtyDelta >= 0 {
			return httpx.BadRequest("wastage qty must be negative")
		}
	case "adjustment":
		if in.QtyDelta == 0 {
			return httpx.BadRequest("adjustment cannot be zero")
		}
	default:
		return httpx.BadRequest("type must be purchase, wastage or adjustment")
	}
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `INSERT INTO stock_movements(merchant_id,branch_id,ingredient_id,movement_type,qty_delta,note,created_by) VALUES($1,$2,$3,$4,$5,$6,$7)`,
			id.MerchantID, bid, in.IngredientID, in.Type, in.QtyDelta, in.Note, id.MembershipID); err != nil {
			if db.IsFK(err) {
				return httpx.BadRequest("unknown branch or ingredient")
			}
			return err
		}
		return bump(r.Context(), tx, id.MerchantID, bid, in.IngredientID, in.QtyDelta)
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 200, map[string]any{"ok": true})
	return nil
}

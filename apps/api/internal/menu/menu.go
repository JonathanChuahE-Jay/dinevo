// Package menu manages categories, items, variants, modifiers, per-branch
// availability/price and allergen declarations.
//
// Allergy safety: an item is 'unknown' until a staff member explicitly declares
// its allergens (or declares none). Declarations record who verified them.
// 'unknown' is surfaced as unknown everywhere; nothing infers safety.
package menu

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"sort"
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
	r.Method("GET", "/menu/categories", h(m.listCategories))
	r.Method("POST", "/menu/categories", h(m.createCategory))
	r.Method("PATCH", "/menu/categories/{id}", h(m.patchCategory))
	r.Method("GET", "/menu/items", h(m.listItems))
	r.Method("POST", "/menu/items", h(m.createItem))
	r.Method("PATCH", "/menu/items/{id}", h(m.patchItem))
	r.Method("PUT", "/menu/items/{id}/allergens", h(m.putAllergens))
	r.Method("POST", "/menu/items/{id}/variants", h(m.createVariant))
	r.Method("PUT", "/menu/items/{id}/modifier-groups", h(m.putItemGroups))
	r.Method("GET", "/menu/modifier-groups", h(m.listGroups))
	r.Method("POST", "/menu/modifier-groups", h(m.createGroup))
	r.Method("POST", "/menu/modifier-groups/{id}/modifiers", h(m.createModifier))
	r.Method("PUT", "/branches/{id}/menu/items/{itemId}", h(m.putBranchItem))
	r.Method("GET", "/branches/{id}/menu", h(m.branchMenu))
}

type Category struct {
	ID     uuid.UUID `json:"id"`
	Name   string    `json:"name"`
	Sort   int       `json:"sort"`
	Active bool      `json:"active"`
}

func (m *Module) listCategories(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermMenuView)
	if err != nil {
		return err
	}
	out := []Category{}
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `SELECT id,name,sort,active FROM menu_categories ORDER BY sort,name`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var c Category
			if err := rows.Scan(&c.ID, &c.Name, &c.Sort, &c.Active); err != nil {
				return err
			}
			out = append(out, c)
		}
		return rows.Err()
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 200, out)
	return nil
}

func (m *Module) createCategory(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermMenuManage)
	if err != nil {
		return err
	}
	var in struct {
		Name string `json:"name"`
		Sort int    `json:"sort"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	if strings.TrimSpace(in.Name) == "" {
		return httpx.BadRequest("name required")
	}
	var c Category
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) error {
		if err := tx.QueryRow(r.Context(), `INSERT INTO menu_categories(merchant_id,name,sort) VALUES($1,$2,$3) RETURNING id,name,sort,active`, id.MerchantID, in.Name, in.Sort).
			Scan(&c.ID, &c.Name, &c.Sort, &c.Active); err != nil {
			return err
		}
		return audit.Log(r.Context(), tx, id, id.MerchantID, audit.Entry{Action: "menu.category.create", EntityType: "menu_category", EntityID: c.ID.String(), After: c})
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 201, c)
	return nil
}

func (m *Module) patchCategory(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermMenuManage)
	if err != nil {
		return err
	}
	cid, err := httpx.ParseUUID(chi.URLParam(r, "id"), "category id")
	if err != nil {
		return err
	}
	var in struct {
		Name   *string `json:"name"`
		Sort   *int    `json:"sort"`
		Active *bool   `json:"active"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	var c Category
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) error {
		err := tx.QueryRow(r.Context(), `UPDATE menu_categories SET name=coalesce($2,name),sort=coalesce($3,sort),active=coalesce($4,active) WHERE id=$1 RETURNING id,name,sort,active`,
			cid, in.Name, in.Sort, in.Active).Scan(&c.ID, &c.Name, &c.Sort, &c.Active)
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.NotFound("category")
		}
		return err
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 200, c)
	return nil
}

// ---- items ----

type Variant struct {
	ID              uuid.UUID `json:"id"`
	Name            string    `json:"name"`
	PriceDeltaCents int64     `json:"price_delta_cents"`
	Active          bool      `json:"active"`
}

type Modifier struct {
	ID              uuid.UUID `json:"id"`
	Name            string    `json:"name"`
	PriceDeltaCents int64     `json:"price_delta_cents"`
	Active          bool      `json:"active"`
}

type ModifierGroup struct {
	ID        uuid.UUID  `json:"id"`
	Name      string     `json:"name"`
	MinSelect int        `json:"min_select"`
	MaxSelect int        `json:"max_select"`
	Modifiers []Modifier `json:"modifiers"`
}

type Allergens struct {
	Status       string     `json:"status"` // unknown | declared | not_declared
	Allergens    []string   `json:"allergens"`
	CrossContact []string   `json:"cross_contact"`
	Ingredients  string     `json:"ingredients_text"`
	VerifiedBy   *uuid.UUID `json:"verified_by,omitempty"`
}

type Item struct {
	ID             uuid.UUID       `json:"id"`
	CategoryID     *uuid.UUID      `json:"category_id"`
	Name           string          `json:"name"`
	Description    string          `json:"description"`
	BasePriceCents int64           `json:"base_price_cents"`
	StationID      *uuid.UUID      `json:"station_id"`
	ImageURL       string          `json:"image_url"`
	Active         bool            `json:"active"`
	Allergens      Allergens       `json:"allergens"`
	Variants       []Variant       `json:"variants"`
	Groups         []ModifierGroup `json:"modifier_groups"`
	// branch-resolved (only in /branches/{id}/menu)
	PriceCents *int64 `json:"price_cents,omitempty"`
	Available  *bool  `json:"available,omitempty"`
}

const itemCols = `i.id,i.category_id,i.name,i.description,i.base_price_cents,i.station_id,i.image_url,i.active,i.allergen_status,i.allergens,i.cross_contact,i.ingredients_text,i.allergen_verified_by`

func scanItem(row pgx.Row) (Item, error) {
	var it Item
	err := row.Scan(&it.ID, &it.CategoryID, &it.Name, &it.Description, &it.BasePriceCents, &it.StationID, &it.ImageURL, &it.Active,
		&it.Allergens.Status, &it.Allergens.Allergens, &it.Allergens.CrossContact, &it.Allergens.Ingredients, &it.Allergens.VerifiedBy)
	if it.Allergens.Allergens == nil {
		it.Allergens.Allergens = []string{}
	}
	if it.Allergens.CrossContact == nil {
		it.Allergens.CrossContact = []string{}
	}
	it.Variants, it.Groups = []Variant{}, []ModifierGroup{}
	return it, err
}

// loadItems loads items plus variants and modifier groups. branch may be uuid.Nil.
func loadItems(ctx context.Context, tx pgx.Tx, where string, args ...any) ([]Item, error) {
	rows, err := tx.Query(ctx, `SELECT `+itemCols+` FROM menu_items i `+where+` ORDER BY i.name`, args...)
	if err != nil {
		return nil, err
	}
	var items []Item
	for rows.Next() {
		it, err := scanItem(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		items = append(items, it)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return []Item{}, nil
	}
	idx := map[uuid.UUID]int{}
	ids := make([]uuid.UUID, len(items))
	for i, it := range items {
		idx[it.ID] = i
		ids[i] = it.ID
	}
	vr, err := tx.Query(ctx, `SELECT item_id,id,name,price_delta_cents,active FROM menu_variants WHERE item_id=ANY($1) ORDER BY sort,name`, ids)
	if err != nil {
		return nil, err
	}
	for vr.Next() {
		var iid uuid.UUID
		var v Variant
		if err := vr.Scan(&iid, &v.ID, &v.Name, &v.PriceDeltaCents, &v.Active); err != nil {
			vr.Close()
			return nil, err
		}
		items[idx[iid]].Variants = append(items[idx[iid]].Variants, v)
	}
	vr.Close()
	gr, err := tx.Query(ctx, `SELECT img.item_id,g.id,g.name,g.min_select,g.max_select FROM item_modifier_groups img JOIN modifier_groups g ON g.id=img.group_id WHERE img.item_id=ANY($1) ORDER BY g.name`, ids)
	if err != nil {
		return nil, err
	}
	gidx := map[uuid.UUID][]int{}
	var gids []uuid.UUID
	type pos struct{ item, g int }
	groupPos := map[uuid.UUID][]pos{}
	for gr.Next() {
		var iid uuid.UUID
		var g ModifierGroup
		if err := gr.Scan(&iid, &g.ID, &g.Name, &g.MinSelect, &g.MaxSelect); err != nil {
			gr.Close()
			return nil, err
		}
		g.Modifiers = []Modifier{}
		items[idx[iid]].Groups = append(items[idx[iid]].Groups, g)
		if _, ok := gidx[g.ID]; !ok {
			gids = append(gids, g.ID)
			gidx[g.ID] = nil
		}
		groupPos[g.ID] = append(groupPos[g.ID], pos{idx[iid], len(items[idx[iid]].Groups) - 1})
	}
	gr.Close()
	if len(gids) > 0 {
		mr, err := tx.Query(ctx, `SELECT group_id,id,name,price_delta_cents,active FROM modifiers WHERE group_id=ANY($1) ORDER BY name`, gids)
		if err != nil {
			return nil, err
		}
		for mr.Next() {
			var gid uuid.UUID
			var md Modifier
			if err := mr.Scan(&gid, &md.ID, &md.Name, &md.PriceDeltaCents, &md.Active); err != nil {
				mr.Close()
				return nil, err
			}
			for _, p := range groupPos[gid] {
				items[p.item].Groups[p.g].Modifiers = append(items[p.item].Groups[p.g].Modifiers, md)
			}
		}
		mr.Close()
	}
	return items, nil
}

func (m *Module) listItems(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermMenuView)
	if err != nil {
		return err
	}
	var items []Item
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) (e error) {
		items, e = loadItems(r.Context(), tx, ``)
		return
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 200, items)
	return nil
}

type itemIn struct {
	CategoryID     *uuid.UUID `json:"category_id"`
	Name           *string    `json:"name"`
	Description    *string    `json:"description"`
	BasePriceCents *int64     `json:"base_price_cents"`
	StationID      *uuid.UUID `json:"station_id"`
	ImageURL       *string    `json:"image_url"`
	Active         *bool      `json:"active"`
}

func (m *Module) createItem(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermMenuManage)
	if err != nil {
		return err
	}
	var in itemIn
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	if in.Name == nil || strings.TrimSpace(*in.Name) == "" || in.BasePriceCents == nil || *in.BasePriceCents < 0 {
		return httpx.BadRequest("name and non-negative base_price_cents required")
	}
	var it Item
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) error {
		var iid uuid.UUID
		err := tx.QueryRow(r.Context(), `INSERT INTO menu_items(merchant_id,category_id,name,description,base_price_cents,station_id,image_url)
			VALUES($1,$2,$3,coalesce($4,''),$5,$6,coalesce($7,'')) RETURNING id`, id.MerchantID, in.CategoryID, *in.Name, in.Description, *in.BasePriceCents, in.StationID, in.ImageURL).Scan(&iid)
		if db.IsFK(err) {
			return httpx.BadRequest("unknown category or station")
		}
		if err != nil {
			return err
		}
		items, err := loadItems(r.Context(), tx, `WHERE i.id=$1`, iid)
		if err != nil {
			return err
		}
		it = items[0]
		return audit.Log(r.Context(), tx, id, id.MerchantID, audit.Entry{Action: "menu.item.create", EntityType: "menu_item", EntityID: iid.String(), After: it})
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 201, it)
	return nil
}

func (m *Module) patchItem(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermMenuManage)
	if err != nil {
		return err
	}
	iid, err := httpx.ParseUUID(chi.URLParam(r, "id"), "item id")
	if err != nil {
		return err
	}
	var in itemIn
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	if in.BasePriceCents != nil && *in.BasePriceCents < 0 {
		return httpx.BadRequest("price must be non-negative")
	}
	var it Item
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) error {
		before, err := loadItems(r.Context(), tx, `WHERE i.id=$1`, iid)
		if err != nil {
			return err
		}
		if len(before) == 0 {
			return httpx.NotFound("item")
		}
		_, err = tx.Exec(r.Context(), `UPDATE menu_items SET category_id=coalesce($2,category_id),name=coalesce($3,name),description=coalesce($4,description),
			base_price_cents=coalesce($5,base_price_cents),station_id=coalesce($6,station_id),image_url=coalesce($7,image_url),active=coalesce($8,active) WHERE id=$1`,
			iid, in.CategoryID, in.Name, in.Description, in.BasePriceCents, in.StationID, in.ImageURL, in.Active)
		if db.IsFK(err) {
			return httpx.BadRequest("unknown category or station")
		}
		if err != nil {
			return err
		}
		after, err := loadItems(r.Context(), tx, `WHERE i.id=$1`, iid)
		if err != nil {
			return err
		}
		it = after[0]
		return audit.Log(r.Context(), tx, id, id.MerchantID, audit.Entry{Action: "menu.item.update", EntityType: "menu_item", EntityID: iid.String(), Before: before[0], After: it})
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 200, it)
	return nil
}

// KnownAllergens is the controlled vocabulary (Malaysia/Codex major allergens).
var KnownAllergens = map[string]bool{
	"peanuts": true, "tree_nuts": true, "milk": true, "egg": true, "soy": true, "wheat_gluten": true,
	"fish": true, "crustaceans": true, "molluscs": true, "sesame": true, "sulphites": true, "celery": true, "mustard": true, "lupin": true,
}

func normalizeAllergens(in []string) ([]string, error) {
	seen := map[string]bool{}
	out := []string{}
	for _, a := range in {
		a = strings.ToLower(strings.TrimSpace(a))
		if !KnownAllergens[a] {
			return nil, httpx.BadRequest("unknown allergen: " + a)
		}
		if !seen[a] {
			seen[a] = true
			out = append(out, a)
		}
	}
	sort.Strings(out)
	return out, nil
}

// putAllergens records a merchant-verified allergen declaration. The caller's
// identity is stored as the verifier; status 'unknown' clears the declaration.
func (m *Module) putAllergens(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermMenuManage)
	if err != nil {
		return err
	}
	iid, err := httpx.ParseUUID(chi.URLParam(r, "id"), "item id")
	if err != nil {
		return err
	}
	var in struct {
		Status       string   `json:"status"`
		Allergens    []string `json:"allergens"`
		CrossContact []string `json:"cross_contact"`
		Ingredients  string   `json:"ingredients_text"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	switch in.Status {
	case "unknown", "declared", "not_declared":
	default:
		return httpx.BadRequest("status must be unknown, declared or not_declared")
	}
	al, err := normalizeAllergens(in.Allergens)
	if err != nil {
		return err
	}
	cc, err := normalizeAllergens(in.CrossContact)
	if err != nil {
		return err
	}
	if in.Status == "declared" && len(al) == 0 && len(cc) == 0 {
		return httpx.BadRequest("declared requires at least one allergen or cross-contact; use not_declared for none")
	}
	if in.Status != "declared" {
		al, cc = []string{}, []string{}
	}
	var it Item
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) error {
		var tag int64
		var verifier, at any
		if in.Status != "unknown" {
			verifier, at = id.UserID, "now"
		}
		ct, err := tx.Exec(r.Context(), `UPDATE menu_items SET allergen_status=$2, allergens=$3, cross_contact=$4, ingredients_text=$5,
			allergen_verified_by=$6, allergen_verified_at=CASE WHEN $7::text IS NULL THEN NULL ELSE now() END WHERE id=$1`,
			iid, in.Status, al, cc, in.Ingredients, verifier, at)
		if err != nil {
			return err
		}
		tag = ct.RowsAffected()
		if tag == 0 {
			return httpx.NotFound("item")
		}
		items, err := loadItems(r.Context(), tx, `WHERE i.id=$1`, iid)
		if err != nil {
			return err
		}
		it = items[0]
		return audit.Log(r.Context(), tx, id, id.MerchantID, audit.Entry{Action: "menu.item.allergens", EntityType: "menu_item", EntityID: iid.String(), After: it.Allergens})
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 200, it)
	return nil
}

func (m *Module) createVariant(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermMenuManage)
	if err != nil {
		return err
	}
	iid, err := httpx.ParseUUID(chi.URLParam(r, "id"), "item id")
	if err != nil {
		return err
	}
	var in struct {
		Name            string `json:"name"`
		PriceDeltaCents int64  `json:"price_delta_cents"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	if strings.TrimSpace(in.Name) == "" {
		return httpx.BadRequest("name required")
	}
	var v Variant
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) error {
		err := tx.QueryRow(r.Context(), `INSERT INTO menu_variants(merchant_id,item_id,name,price_delta_cents) VALUES($1,$2,$3,$4) RETURNING id,name,price_delta_cents,active`,
			id.MerchantID, iid, in.Name, in.PriceDeltaCents).Scan(&v.ID, &v.Name, &v.PriceDeltaCents, &v.Active)
		if db.IsFK(err) {
			return httpx.NotFound("item")
		}
		return err
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 201, v)
	return nil
}

func (m *Module) listGroups(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermMenuView)
	if err != nil {
		return err
	}
	out := []ModifierGroup{}
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `SELECT id,name,min_select,max_select FROM modifier_groups ORDER BY name`)
		if err != nil {
			return err
		}
		idx := map[uuid.UUID]int{}
		for rows.Next() {
			var g ModifierGroup
			if err := rows.Scan(&g.ID, &g.Name, &g.MinSelect, &g.MaxSelect); err != nil {
				rows.Close()
				return err
			}
			g.Modifiers = []Modifier{}
			idx[g.ID] = len(out)
			out = append(out, g)
		}
		rows.Close()
		mr, err := tx.Query(r.Context(), `SELECT group_id,id,name,price_delta_cents,active FROM modifiers ORDER BY name`)
		if err != nil {
			return err
		}
		defer mr.Close()
		for mr.Next() {
			var gid uuid.UUID
			var md Modifier
			if err := mr.Scan(&gid, &md.ID, &md.Name, &md.PriceDeltaCents, &md.Active); err != nil {
				return err
			}
			out[idx[gid]].Modifiers = append(out[idx[gid]].Modifiers, md)
		}
		return mr.Err()
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 200, out)
	return nil
}

func (m *Module) createGroup(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermMenuManage)
	if err != nil {
		return err
	}
	var in struct {
		Name      string `json:"name"`
		MinSelect int    `json:"min_select"`
		MaxSelect int    `json:"max_select"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	if in.MaxSelect == 0 {
		in.MaxSelect = 1
	}
	if strings.TrimSpace(in.Name) == "" || in.MinSelect < 0 || in.MaxSelect < in.MinSelect {
		return httpx.BadRequest("name required; need 0 <= min_select <= max_select")
	}
	g := ModifierGroup{Name: in.Name, MinSelect: in.MinSelect, MaxSelect: in.MaxSelect, Modifiers: []Modifier{}}
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) error {
		return tx.QueryRow(r.Context(), `INSERT INTO modifier_groups(merchant_id,name,min_select,max_select) VALUES($1,$2,$3,$4) RETURNING id`, id.MerchantID, in.Name, in.MinSelect, in.MaxSelect).Scan(&g.ID)
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 201, g)
	return nil
}

func (m *Module) createModifier(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermMenuManage)
	if err != nil {
		return err
	}
	gid, err := httpx.ParseUUID(chi.URLParam(r, "id"), "group id")
	if err != nil {
		return err
	}
	var in struct {
		Name            string `json:"name"`
		PriceDeltaCents int64  `json:"price_delta_cents"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	if strings.TrimSpace(in.Name) == "" {
		return httpx.BadRequest("name required")
	}
	var md Modifier
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) error {
		err := tx.QueryRow(r.Context(), `INSERT INTO modifiers(merchant_id,group_id,name,price_delta_cents) VALUES($1,$2,$3,$4) RETURNING id,name,price_delta_cents,active`,
			id.MerchantID, gid, in.Name, in.PriceDeltaCents).Scan(&md.ID, &md.Name, &md.PriceDeltaCents, &md.Active)
		if db.IsFK(err) {
			return httpx.NotFound("modifier group")
		}
		return err
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 201, md)
	return nil
}

func (m *Module) putItemGroups(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermMenuManage)
	if err != nil {
		return err
	}
	iid, err := httpx.ParseUUID(chi.URLParam(r, "id"), "item id")
	if err != nil {
		return err
	}
	var in struct {
		GroupIDs []uuid.UUID `json:"group_ids"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) error {
		var ok bool
		if err := tx.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM menu_items WHERE id=$1)`, iid).Scan(&ok); err != nil || !ok {
			return httpx.NotFound("item")
		}
		if _, err := tx.Exec(r.Context(), `DELETE FROM item_modifier_groups WHERE item_id=$1`, iid); err != nil {
			return err
		}
		for _, g := range in.GroupIDs {
			if _, err := tx.Exec(r.Context(), `INSERT INTO item_modifier_groups(merchant_id,item_id,group_id) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, id.MerchantID, iid, g); err != nil {
				if db.IsFK(err) {
					return httpx.BadRequest("unknown modifier group")
				}
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 200, map[string]any{"ok": true})
	return nil
}

func (m *Module) putBranchItem(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermMenuManage)
	if err != nil {
		return err
	}
	bid, err := httpx.ParseUUID(chi.URLParam(r, "id"), "branch id")
	if err != nil {
		return err
	}
	iid, err := httpx.ParseUUID(chi.URLParam(r, "itemId"), "item id")
	if err != nil {
		return err
	}
	if !id.CanBranch(bid) {
		return httpx.Forbidden("no access to this branch")
	}
	var in struct {
		PriceCents *int64 `json:"price_cents"`
		Available  *bool  `json:"available"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	if in.PriceCents != nil && *in.PriceCents < 0 {
		return httpx.BadRequest("price must be non-negative")
	}
	avail := true
	if in.Available != nil {
		avail = *in.Available
	}
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) error {
		_, err := tx.Exec(r.Context(), `INSERT INTO branch_items(merchant_id,branch_id,item_id,price_cents,available) VALUES($1,$2,$3,$4,$5)
			ON CONFLICT (branch_id,item_id) DO UPDATE SET price_cents=EXCLUDED.price_cents, available=EXCLUDED.available`, id.MerchantID, bid, iid, in.PriceCents, avail)
		if db.IsFK(err) {
			return httpx.NotFound("branch or item")
		}
		if err != nil {
			return err
		}
		return audit.Log(r.Context(), tx, id, id.MerchantID, audit.Entry{Action: "menu.branch_item.set", EntityType: "menu_item", EntityID: iid.String(), After: map[string]any{"branch_id": bid, "price_cents": in.PriceCents, "available": avail}})
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 200, map[string]any{"ok": true})
	return nil
}

// BranchMenu is what POS/QR clients render: items resolved for one branch.
type BranchMenu struct {
	Categories []Category `json:"categories"`
	Items      []Item     `json:"items"`
	Version    string     `json:"version"`
}

func (m *Module) branchMenu(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermMenuView)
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
	var out *BranchMenu
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) (e error) {
		out, e = m.LoadBranchMenu(r.Context(), tx, bid)
		return
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 200, out)
	return nil
}

// LoadBranchMenu resolves the menu for one branch (prices, availability). Must run in a tenant tx.
func (m *Module) LoadBranchMenu(ctx context.Context, tx pgx.Tx, bid uuid.UUID) (*BranchMenu, error) {
	out := &BranchMenu{Categories: []Category{}}
	err := func() error {
		cr, err := tx.Query(ctx, `SELECT id,name,sort,active FROM menu_categories WHERE active ORDER BY sort,name`)
		if err != nil {
			return err
		}
		for cr.Next() {
			var c Category
			if err := cr.Scan(&c.ID, &c.Name, &c.Sort, &c.Active); err != nil {
				cr.Close()
				return err
			}
			out.Categories = append(out.Categories, c)
		}
		cr.Close()
		items, err := loadItems(ctx, tx, `WHERE i.active`)
		if err != nil {
			return err
		}
		ov := map[uuid.UUID]struct {
			price *int64
			avail bool
		}{}
		br, err := tx.Query(ctx, `SELECT item_id,price_cents,available FROM branch_items WHERE branch_id=$1`, bid)
		if err != nil {
			return err
		}
		for br.Next() {
			var iid uuid.UUID
			var p *int64
			var a bool
			if err := br.Scan(&iid, &p, &a); err != nil {
				br.Close()
				return err
			}
			ov[iid] = struct {
				price *int64
				avail bool
			}{p, a}
		}
		br.Close()
		out.Items = make([]Item, 0, len(items))
		for _, it := range items {
			price, avail := it.BasePriceCents, true
			if o, ok := ov[it.ID]; ok {
				avail = o.avail
				if o.price != nil {
					price = *o.price
				}
			}
			it.PriceCents, it.Available = &price, &avail
			out.Items = append(out.Items, it)
		}
		return nil
	}()
	if err != nil {
		return nil, err
	}
	out.Version = Version(out.Items)
	return out, nil
}

// Version is a stable short hash of everything that affects ordering
// (prices, availability, variant/modifier prices), so offline clients can
// detect menu drift cheaply.
func Version(items []Item) string {
	h := sha256.New()
	for _, it := range items {
		fmt.Fprintf(h, "%s|%d|", it.ID, it.BasePriceCents)
		if it.PriceCents != nil {
			fmt.Fprintf(h, "%d|", *it.PriceCents)
		}
		if it.Available != nil {
			fmt.Fprintf(h, "%t|", *it.Available)
		}
		for _, v := range it.Variants {
			fmt.Fprintf(h, "v%s:%d:%t|", v.ID, v.PriceDeltaCents, v.Active)
		}
		for _, g := range it.Groups {
			for _, m := range g.Modifiers {
				fmt.Fprintf(h, "m%s:%d:%t|", m.ID, m.PriceDeltaCents, m.Active)
			}
		}
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

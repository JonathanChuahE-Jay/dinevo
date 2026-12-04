// Package admin is the Super Admin API (platform staff only): merchant
// approval/suspension, plans and platform-wide audit.
package admin

import (
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/dinevo/restaurant-os/api/internal/audit"
	"github.com/dinevo/restaurant-os/api/internal/db"
	"github.com/dinevo/restaurant-os/api/internal/httpx"
)

type Module struct{ DB *db.DB }

func (m *Module) Routes(r chi.Router) {
	h := func(f func(http.ResponseWriter, *http.Request) error) http.Handler { return httpx.Handler(f) }
	r.Method("GET", "/admin/merchants", h(m.list))
	r.Method("POST", "/admin/merchants/{id}/status", h(m.setStatus))
	r.Method("POST", "/admin/merchants/{id}/plan", h(m.setPlan))
	r.Method("GET", "/admin/plans", h(m.plans))
	r.Method("GET", "/admin/audit", h(m.audit))
}

func requireAdmin(r *http.Request) (*httpx.Identity, error) {
	id, err := httpx.Require(r)
	if err != nil {
		return nil, err
	}
	if !id.PlatformAdmin {
		return nil, httpx.Forbidden("platform admin only")
	}
	return id, nil
}

func (m *Module) list(w http.ResponseWriter, r *http.Request) error {
	if _, err := requireAdmin(r); err != nil {
		return err
	}
	type row struct {
		ID        uuid.UUID `json:"id"`
		Name      string    `json:"name"`
		Slug      string    `json:"slug"`
		Status    string    `json:"status"`
		Plan      string    `json:"plan_code"`
		Branches  int       `json:"branches"`
		CreatedAt time.Time `json:"created_at"`
	}
	out := []row{}
	err := m.DB.PlatformTx(r.Context(), func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `SELECT m.id,m.name,m.slug,m.status,m.plan_code,(SELECT count(*) FROM branches b WHERE b.merchant_id=m.id),m.created_at
			FROM merchants m WHERE ($1='' OR m.status=$1) ORDER BY m.created_at DESC LIMIT 500`, r.URL.Query().Get("status"))
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var x row
			if err := rows.Scan(&x.ID, &x.Name, &x.Slug, &x.Status, &x.Plan, &x.Branches, &x.CreatedAt); err != nil {
				return err
			}
			out = append(out, x)
		}
		return rows.Err()
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 200, out)
	return nil
}

func (m *Module) setStatus(w http.ResponseWriter, r *http.Request) error {
	id, err := requireAdmin(r)
	if err != nil {
		return err
	}
	mid, err := httpx.ParseUUID(chi.URLParam(r, "id"), "merchant id")
	if err != nil {
		return err
	}
	var in struct {
		Status string `json:"status"`
		Reason string `json:"reason"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	if in.Status != "active" && in.Status != "suspended" {
		return httpx.BadRequest("status must be active or suspended")
	}
	err = m.DB.PlatformTx(r.Context(), func(tx pgx.Tx) error {
		var before string
		if err := tx.QueryRow(r.Context(), `SELECT status FROM merchants WHERE id=$1 FOR UPDATE`, mid).Scan(&before); err != nil {
			return httpx.NotFound("merchant")
		}
		if _, err := tx.Exec(r.Context(), `UPDATE merchants SET status=$2 WHERE id=$1`, mid, in.Status); err != nil {
			return err
		}
		if in.Status == "suspended" { // end live sessions immediately
			if _, err := tx.Exec(r.Context(), `UPDATE refresh_tokens SET revoked_at=now() WHERE revoked_at IS NULL AND membership_id IN (SELECT id FROM memberships WHERE merchant_id=$1)`, mid); err != nil {
				return err
			}
		}
		return audit.Log(r.Context(), tx, id, mid, audit.Entry{Action: "admin.merchant.status", EntityType: "merchant", EntityID: mid.String(),
			Before: map[string]any{"status": before}, After: map[string]any{"status": in.Status}, Meta: map[string]any{"reason": in.Reason}})
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 200, map[string]any{"ok": true})
	return nil
}

func (m *Module) setPlan(w http.ResponseWriter, r *http.Request) error {
	id, err := requireAdmin(r)
	if err != nil {
		return err
	}
	mid, err := httpx.ParseUUID(chi.URLParam(r, "id"), "merchant id")
	if err != nil {
		return err
	}
	var in struct {
		PlanCode string `json:"plan_code"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	err = m.DB.PlatformTx(r.Context(), func(tx pgx.Tx) error {
		tag, err := tx.Exec(r.Context(), `UPDATE merchants SET plan_code=$2 WHERE id=$1`, mid, in.PlanCode)
		if db.IsFK(err) {
			return httpx.BadRequest("unknown plan")
		}
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return httpx.NotFound("merchant")
		}
		return audit.Log(r.Context(), tx, id, mid, audit.Entry{Action: "admin.merchant.plan", EntityType: "merchant", EntityID: mid.String(), After: in})
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 200, map[string]any{"ok": true})
	return nil
}

func (m *Module) plans(w http.ResponseWriter, r *http.Request) error {
	if _, err := requireAdmin(r); err != nil {
		return err
	}
	type row struct {
		Code     string   `json:"code"`
		Name     string   `json:"name"`
		Price    int64    `json:"monthly_price_cents"`
		Branches int      `json:"max_branches"`
		Modules  []string `json:"modules"`
	}
	out := []row{}
	err := m.DB.PlatformTx(r.Context(), func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `SELECT code,name,monthly_price_cents,max_branches,modules FROM plans ORDER BY monthly_price_cents`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var x row
			if err := rows.Scan(&x.Code, &x.Name, &x.Price, &x.Branches, &x.Modules); err != nil {
				return err
			}
			out = append(out, x)
		}
		return rows.Err()
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 200, out)
	return nil
}

func (m *Module) audit(w http.ResponseWriter, r *http.Request) error {
	if _, err := requireAdmin(r); err != nil {
		return err
	}
	type row struct {
		ID         int64      `json:"id"`
		MerchantID *uuid.UUID `json:"merchant_id"`
		Action     string     `json:"action"`
		EntityType string     `json:"entity_type"`
		EntityID   string     `json:"entity_id"`
		Actor      *uuid.UUID `json:"actor_user_id"`
		At         time.Time  `json:"created_at"`
	}
	out := []row{}
	err := m.DB.PlatformTx(r.Context(), func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `SELECT id,merchant_id,action,entity_type,entity_id,actor_user_id,created_at FROM audit_log ORDER BY id DESC LIMIT 200`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var x row
			if err := rows.Scan(&x.ID, &x.MerchantID, &x.Action, &x.EntityType, &x.EntityID, &x.Actor, &x.At); err != nil {
				return err
			}
			out = append(out, x)
		}
		return rows.Err()
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 200, out)
	return nil
}

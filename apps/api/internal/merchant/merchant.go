// Package merchant manages the merchant profile, branches, staff, floor plan,
// stations, printers and exposes the audit log.
package merchant

import (
	"context"
	"encoding/json"
	"errors"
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
)

type Module struct {
	DB *db.DB
}

func (m *Module) Routes(r chi.Router) {
	h := func(f func(http.ResponseWriter, *http.Request) error) http.Handler { return httpx.Handler(f) }
	r.Method("GET", "/merchant", h(m.getMerchant))
	r.Method("PATCH", "/merchant", h(m.patchMerchant))
	r.Method("GET", "/branches", h(m.listBranches))
	r.Method("POST", "/branches", h(m.createBranch))
	r.Method("PATCH", "/branches/{id}", h(m.patchBranch))
	r.Method("GET", "/roles", h(m.listRoles))
	r.Method("GET", "/staff", h(m.listStaff))
	r.Method("POST", "/staff", h(m.createStaff))
	r.Method("PATCH", "/staff/{id}", h(m.patchStaff))
	r.Method("GET", "/branches/{id}/tables", h(m.listTables))
	r.Method("POST", "/branches/{id}/tables", h(m.createTable))
	r.Method("PATCH", "/tables/{id}", h(m.patchTable))
	r.Method("POST", "/tables/{id}/rotate-qr", h(m.rotateQR))
	r.Method("GET", "/branches/{id}/stations", h(m.listStations))
	r.Method("POST", "/branches/{id}/stations", h(m.createStation))
	r.Method("GET", "/branches/{id}/printers", h(m.listPrinters))
	r.Method("POST", "/branches/{id}/printers", h(m.createPrinter))
	r.Method("GET", "/audit", h(m.listAudit))
}

// ---- merchant ----

type MerchantDTO struct {
	ID       uuid.UUID `json:"id"`
	Name     string    `json:"name"`
	Slug     string    `json:"slug"`
	Status   string    `json:"status"`
	PlanCode string    `json:"plan_code"`
}

func (m *Module) getMerchant(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r)
	if err != nil {
		return err
	}
	var out MerchantDTO
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) error {
		return tx.QueryRow(r.Context(), `SELECT id,name,slug,status,plan_code FROM merchants WHERE id=$1`, id.MerchantID).
			Scan(&out.ID, &out.Name, &out.Slug, &out.Status, &out.PlanCode)
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 200, out)
	return nil
}

func (m *Module) patchMerchant(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermMerchantManage)
	if err != nil {
		return err
	}
	var in struct {
		Name string `json:"name"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	if strings.TrimSpace(in.Name) == "" {
		return httpx.BadRequest("name required")
	}
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) error {
		if _, err := tx.Exec(r.Context(), `UPDATE merchants SET name=$2 WHERE id=$1`, id.MerchantID, in.Name); err != nil {
			return err
		}
		return audit.Log(r.Context(), tx, id, id.MerchantID, audit.Entry{Action: "merchant.update", EntityType: "merchant", EntityID: id.MerchantID.String(), After: in})
	})
	if err != nil {
		return err
	}
	return m.getMerchant(w, r)
}

// ---- branches ----

type Branch struct {
	ID               uuid.UUID       `json:"id"`
	Name             string          `json:"name"`
	Address          string          `json:"address"`
	Timezone         string          `json:"timezone"`
	Currency         string          `json:"currency"`
	OpeningHours     json.RawMessage `json:"opening_hours"`
	TaxRateBps       int             `json:"tax_rate_bps"`
	ServiceChargeBps int             `json:"service_charge_bps"`
	TaxInclusive     bool            `json:"tax_inclusive"`
	TaxLabel         string          `json:"tax_label"`
	RoundingEnabled  bool            `json:"rounding_enabled"`
	Active           bool            `json:"active"`
}

const branchCols = `id,name,address,timezone,currency,opening_hours,tax_rate_bps,service_charge_bps,tax_inclusive,tax_label,rounding_enabled,active`

func scanBranch(row pgx.Row) (Branch, error) {
	var b Branch
	err := row.Scan(&b.ID, &b.Name, &b.Address, &b.Timezone, &b.Currency, &b.OpeningHours, &b.TaxRateBps, &b.ServiceChargeBps, &b.TaxInclusive, &b.TaxLabel, &b.RoundingEnabled, &b.Active)
	return b, err
}

func (m *Module) listBranches(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r)
	if err != nil {
		return err
	}
	out := []Branch{}
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `SELECT `+branchCols+` FROM branches WHERE ($1::uuid IS NULL OR id=$1) ORDER BY created_at`, id.BranchID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			b, err := scanBranch(rows)
			if err != nil {
				return err
			}
			out = append(out, b)
		}
		return rows.Err()
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 200, out)
	return nil
}

type branchIn struct {
	Name             *string          `json:"name"`
	Address          *string          `json:"address"`
	Timezone         *string          `json:"timezone"`
	OpeningHours     *json.RawMessage `json:"opening_hours"`
	TaxRateBps       *int             `json:"tax_rate_bps"`
	ServiceChargeBps *int             `json:"service_charge_bps"`
	TaxInclusive     *bool            `json:"tax_inclusive"`
	TaxLabel         *string          `json:"tax_label"`
	RoundingEnabled  *bool            `json:"rounding_enabled"`
	Active           *bool            `json:"active"`
}

func (in branchIn) validate() error {
	if in.TaxRateBps != nil && (*in.TaxRateBps < 0 || *in.TaxRateBps > 10000) {
		return httpx.BadRequest("tax_rate_bps must be 0..10000")
	}
	if in.ServiceChargeBps != nil && (*in.ServiceChargeBps < 0 || *in.ServiceChargeBps > 10000) {
		return httpx.BadRequest("service_charge_bps must be 0..10000")
	}
	if in.Timezone != nil {
		if _, err := time.LoadLocation(*in.Timezone); err != nil {
			return httpx.BadRequest("unknown timezone")
		}
	}
	if in.Name != nil && strings.TrimSpace(*in.Name) == "" {
		return httpx.BadRequest("name required")
	}
	return nil
}

func (m *Module) createBranch(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermBranchManage)
	if err != nil {
		return err
	}
	if id.BranchID != nil {
		return httpx.Forbidden("branch-scoped users cannot create branches")
	}
	var in branchIn
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	if in.Name == nil {
		return httpx.BadRequest("name required")
	}
	if err := in.validate(); err != nil {
		return err
	}
	var out Branch
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) error {
		// plan limit
		var n, limit int
		if err := tx.QueryRow(r.Context(), `SELECT count(*) FROM branches WHERE active`).Scan(&n); err != nil {
			return err
		}
		if err := tx.QueryRow(r.Context(), `SELECT p.max_branches FROM merchants m JOIN plans p ON p.code=m.plan_code WHERE m.id=$1`, id.MerchantID).Scan(&limit); err != nil {
			return err
		}
		if n >= limit {
			return httpx.Err(402, "plan_limit", "branch limit of your plan reached").With("limit", limit)
		}
		bid := uuid.New()
		if _, err := tx.Exec(r.Context(), `INSERT INTO branches(id,merchant_id,name) VALUES($1,$2,$3)`, bid, id.MerchantID, *in.Name); err != nil {
			return err
		}
		if out, err = m.applyBranch(r.Context(), tx, bid, in); err != nil {
			return err
		}
		return audit.Log(r.Context(), tx, id, id.MerchantID, audit.Entry{Action: "branch.create", EntityType: "branch", EntityID: bid.String(), After: out})
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 201, out)
	return nil
}

func (m *Module) applyBranch(ctx context.Context, tx pgx.Tx, bid uuid.UUID, in branchIn) (Branch, error) {
	var oh any
	if in.OpeningHours != nil {
		oh = []byte(*in.OpeningHours)
	}
	return scanBranch(tx.QueryRow(ctx, `UPDATE branches SET
		name=coalesce($2,name), address=coalesce($3,address), timezone=coalesce($4,timezone),
		opening_hours=coalesce($5::jsonb,opening_hours), tax_rate_bps=coalesce($6,tax_rate_bps),
		service_charge_bps=coalesce($7,service_charge_bps), tax_inclusive=coalesce($8,tax_inclusive),
		tax_label=coalesce($9,tax_label), rounding_enabled=coalesce($10,rounding_enabled), active=coalesce($11,active)
		WHERE id=$1 RETURNING `+branchCols, bid, in.Name, in.Address, in.Timezone, oh, in.TaxRateBps, in.ServiceChargeBps, in.TaxInclusive, in.TaxLabel, in.RoundingEnabled, in.Active))
}

func (m *Module) patchBranch(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermBranchManage)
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
	var in branchIn
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	if err := in.validate(); err != nil {
		return err
	}
	var out Branch
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) error {
		before, err := scanBranch(tx.QueryRow(r.Context(), `SELECT `+branchCols+` FROM branches WHERE id=$1 FOR UPDATE`, bid))
		if errors.Is(err, pgx.ErrNoRows) {
			return httpx.NotFound("branch")
		}
		if err != nil {
			return err
		}
		if out, err = m.applyBranch(r.Context(), tx, bid, in); err != nil {
			return err
		}
		return audit.Log(r.Context(), tx, id, id.MerchantID, audit.Entry{Action: "branch.update", EntityType: "branch", EntityID: bid.String(), Before: before, After: out})
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 200, out)
	return nil
}

// ---- roles & staff ----

func (m *Module) listRoles(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermStaffManage)
	if err != nil {
		return err
	}
	type role struct {
		ID          uuid.UUID `json:"id"`
		Name        string    `json:"name"`
		Permissions []string  `json:"permissions"`
	}
	out := []role{}
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `SELECT id,name,permissions FROM roles ORDER BY name`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var x role
			if err := rows.Scan(&x.ID, &x.Name, &x.Permissions); err != nil {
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

type Staff struct {
	MembershipID uuid.UUID  `json:"membership_id"`
	UserID       uuid.UUID  `json:"user_id"`
	Name         string     `json:"name"`
	Email        string     `json:"email"`
	Role         string     `json:"role"`
	BranchID     *uuid.UUID `json:"branch_id,omitempty"`
	StaffCode    *string    `json:"staff_code,omitempty"`
	HasPIN       bool       `json:"has_pin"`
	Active       bool       `json:"active"`
}

func (m *Module) listStaff(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermStaffManage)
	if err != nil {
		return err
	}
	out := []Staff{}
	err = m.DB.PlatformTx(r.Context(), func(tx pgx.Tx) error { // users table is global; filter explicitly
		rows, err := tx.Query(r.Context(), `SELECT m.id,u.id,u.name,u.email,r.name,m.branch_id,m.staff_code,m.pin_hash IS NOT NULL,m.active
			FROM memberships m JOIN users u ON u.id=m.user_id JOIN roles r ON r.id=m.role_id
			WHERE m.merchant_id=$1 ORDER BY u.name`, id.MerchantID)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var s Staff
			if err := rows.Scan(&s.MembershipID, &s.UserID, &s.Name, &s.Email, &s.Role, &s.BranchID, &s.StaffCode, &s.HasPIN, &s.Active); err != nil {
				return err
			}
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

func validPIN(p string) bool {
	if len(p) < 4 || len(p) > 8 {
		return false
	}
	_, err := strconv.Atoi(p)
	return err == nil
}

func (m *Module) createStaff(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermStaffManage)
	if err != nil {
		return err
	}
	var in struct {
		Name      string     `json:"name"`
		Email     string     `json:"email"`
		Password  string     `json:"password"`
		Role      string     `json:"role"`
		BranchID  *uuid.UUID `json:"branch_id"`
		StaffCode *string    `json:"staff_code"`
		PIN       *string    `json:"pin"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	in.Email = strings.ToLower(strings.TrimSpace(in.Email))
	if !strings.Contains(in.Email, "@") || strings.TrimSpace(in.Name) == "" {
		return httpx.BadRequest("name and valid email required")
	}
	if in.Role == "owner" && !id.Can("*") {
		return httpx.Forbidden("only owners can create owners")
	}
	if in.PIN != nil && !validPIN(*in.PIN) {
		return httpx.BadRequest("pin must be 4-8 digits")
	}
	if in.PIN != nil && (in.StaffCode == nil || *in.StaffCode == "") {
		return httpx.BadRequest("staff_code required with pin")
	}
	if in.BranchID != nil && !id.CanBranch(*in.BranchID) {
		return httpx.Forbidden("no access to this branch")
	}
	if id.BranchID != nil && in.BranchID == nil {
		return httpx.Forbidden("branch-scoped users must assign a branch")
	}
	var pinHash *string
	if in.PIN != nil {
		h, err := auth.HashSecret(*in.PIN)
		if err != nil {
			return err
		}
		pinHash = &h
	}
	var out Staff
	err = m.DB.PlatformTx(r.Context(), func(tx pgx.Tx) error {
		ctx := r.Context()
		var maxStaff, active int
		if err := tx.QueryRow(ctx, `SELECT p.max_staff,(SELECT count(*) FROM memberships WHERE merchant_id=m.id AND active) FROM merchants m JOIN plans p ON p.code=m.plan_code WHERE m.id=$1`, id.MerchantID).Scan(&maxStaff, &active); err != nil {
			return err
		}
		if active >= maxStaff {
			return httpx.Err(402, "plan_limit", "staff limit of your plan reached").With("limit", maxStaff)
		}
		var roleID uuid.UUID
		if err := tx.QueryRow(ctx, `SELECT id FROM roles WHERE merchant_id=$1 AND name=$2`, id.MerchantID, in.Role).Scan(&roleID); err != nil {
			return httpx.BadRequest("unknown role")
		}
		if in.BranchID != nil {
			var ok bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM branches WHERE id=$1 AND merchant_id=$2)`, *in.BranchID, id.MerchantID).Scan(&ok); err != nil || !ok {
				return httpx.BadRequest("unknown branch")
			}
		}
		var uid uuid.UUID
		err := tx.QueryRow(ctx, `SELECT id FROM users WHERE lower(email)=$1`, in.Email).Scan(&uid)
		switch {
		case errors.Is(err, pgx.ErrNoRows):
			if len(in.Password) < 8 {
				return httpx.BadRequest("password (min 8 chars) required for a new user")
			}
			h, err := auth.HashSecret(in.Password)
			if err != nil {
				return err
			}
			if err := tx.QueryRow(ctx, `INSERT INTO users(email,name,password_hash) VALUES($1,$2,$3) RETURNING id`, in.Email, in.Name, h).Scan(&uid); err != nil {
				return err
			}
		case err != nil:
			return err
		}
		var mid uuid.UUID
		err = tx.QueryRow(ctx, `INSERT INTO memberships(merchant_id,user_id,role_id,branch_id,staff_code,pin_hash) VALUES($1,$2,$3,$4,$5,$6) RETURNING id`,
			id.MerchantID, uid, roleID, in.BranchID, in.StaffCode, pinHash).Scan(&mid)
		if db.IsUnique(err) {
			return httpx.Conflict("duplicate", "this person already has that role/branch, or the staff code is in use")
		}
		if err != nil {
			return err
		}
		out = Staff{MembershipID: mid, UserID: uid, Name: in.Name, Email: in.Email, Role: in.Role, BranchID: in.BranchID, StaffCode: in.StaffCode, HasPIN: pinHash != nil, Active: true}
		return audit.Log(ctx, tx, id, id.MerchantID, audit.Entry{Action: "staff.create", EntityType: "membership", EntityID: mid.String(), After: out})
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 201, out)
	return nil
}

func (m *Module) patchStaff(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermStaffManage)
	if err != nil {
		return err
	}
	mid, err := httpx.ParseUUID(chi.URLParam(r, "id"), "membership id")
	if err != nil {
		return err
	}
	var in struct {
		Active    *bool   `json:"active"`
		PIN       *string `json:"pin"`
		StaffCode *string `json:"staff_code"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	if in.PIN != nil && !validPIN(*in.PIN) {
		return httpx.BadRequest("pin must be 4-8 digits")
	}
	var pinHash *string
	if in.PIN != nil {
		h, err := auth.HashSecret(*in.PIN)
		if err != nil {
			return err
		}
		pinHash = &h
	}
	if in.Active != nil && !*in.Active && mid == id.MembershipID {
		return httpx.BadRequest("you cannot deactivate your own membership")
	}
	err = m.DB.PlatformTx(r.Context(), func(tx pgx.Tx) error {
		ctx := r.Context()
		var role string
		var branch *uuid.UUID
		if err := tx.QueryRow(ctx, `SELECT r.name, m.branch_id FROM memberships m JOIN roles r ON r.id=m.role_id WHERE m.id=$1 AND m.merchant_id=$2`, mid, id.MerchantID).Scan(&role, &branch); err != nil {
			return httpx.NotFound("staff")
		}
		if role == "owner" && !id.Can("*") {
			return httpx.Forbidden("only owners can modify owners")
		}
		if branch != nil && !id.CanBranch(*branch) || (branch == nil && id.BranchID != nil) {
			return httpx.Forbidden("no access to this staff member")
		}
		_, err := tx.Exec(ctx, `UPDATE memberships SET active=coalesce($3,active), pin_hash=coalesce($4,pin_hash),
			staff_code=coalesce($5,staff_code), pin_failed=0, pin_locked_until=NULL WHERE id=$1 AND merchant_id=$2`, mid, id.MerchantID, in.Active, pinHash, in.StaffCode)
		if db.IsUnique(err) {
			return httpx.Conflict("duplicate", "staff code in use")
		}
		if err != nil {
			return err
		}
		if in.Active != nil && !*in.Active {
			if _, err := tx.Exec(ctx, `UPDATE refresh_tokens SET revoked_at=now() WHERE membership_id=$1 AND revoked_at IS NULL`, mid); err != nil {
				return err
			}
		}
		return audit.Log(ctx, tx, id, id.MerchantID, audit.Entry{Action: "staff.update", EntityType: "membership", EntityID: mid.String(),
			Meta: map[string]any{"active": in.Active, "pin_changed": in.PIN != nil, "staff_code": in.StaffCode}})
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 200, map[string]any{"ok": true})
	return nil
}

// ---- tables / stations / printers ----

func (m *Module) branchParam(r *http.Request, id *httpx.Identity) (uuid.UUID, error) {
	bid, err := httpx.ParseUUID(chi.URLParam(r, "id"), "branch id")
	if err != nil {
		return bid, err
	}
	if !id.CanBranch(bid) {
		return bid, httpx.Forbidden("no access to this branch")
	}
	return bid, nil
}

func (m *Module) listRows(w http.ResponseWriter, r *http.Request, perm string, query string, scan func(pgx.Rows) (any, error)) error {
	id, err := httpx.RequireTenant(r, perm)
	if err != nil {
		return err
	}
	bid, err := m.branchParam(r, id)
	if err != nil {
		return err
	}
	out := []any{}
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), query, bid)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			v, err := scan(rows)
			if err != nil {
				return err
			}
			out = append(out, v)
		}
		return rows.Err()
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 200, out)
	return nil
}

type Table struct {
	ID     uuid.UUID `json:"id"`
	Name   string    `json:"name"`
	Area   string    `json:"area"`
	Seats  int       `json:"seats"`
	PosX   int       `json:"pos_x"`
	PosY   int       `json:"pos_y"`
	Active bool      `json:"active"`
	// QRToken identifies the table in its printed QR code (/t/<token>). It only opens a table session; it
	// grants no staff access. Visible to staff who can manage the branch (to print stickers) and to the
	// POS/QR flows; rotate it if a sticker leaks.
	QRToken string `json:"qr_token,omitempty"`
}

func (m *Module) listTables(w http.ResponseWriter, r *http.Request) error {
	return m.listRows(w, r, auth.PermOrderView, `SELECT id,name,area,seats,pos_x,pos_y,active,qr_token FROM dining_tables WHERE branch_id=$1 ORDER BY area,name`,
		func(rows pgx.Rows) (any, error) {
			var t Table
			err := rows.Scan(&t.ID, &t.Name, &t.Area, &t.Seats, &t.PosX, &t.PosY, &t.Active, &t.QRToken)
			return t, err
		})
}

func (m *Module) createTable(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermBranchManage)
	if err != nil {
		return err
	}
	bid, err := m.branchParam(r, id)
	if err != nil {
		return err
	}
	var in struct {
		Name  string `json:"name"`
		Area  string `json:"area"`
		Seats int    `json:"seats"`
		PosX  int    `json:"pos_x"`
		PosY  int    `json:"pos_y"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	if strings.TrimSpace(in.Name) == "" {
		return httpx.BadRequest("name required")
	}
	if in.Seats == 0 {
		in.Seats = 2
	}
	if in.Area == "" {
		in.Area = "Main"
	}
	var t Table
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) error {
		err := tx.QueryRow(r.Context(), `INSERT INTO dining_tables(merchant_id,branch_id,name,area,seats,pos_x,pos_y) VALUES($1,$2,$3,$4,$5,$6,$7)
			RETURNING id,name,area,seats,pos_x,pos_y,active,qr_token`, id.MerchantID, bid, in.Name, in.Area, in.Seats, in.PosX, in.PosY).
			Scan(&t.ID, &t.Name, &t.Area, &t.Seats, &t.PosX, &t.PosY, &t.Active, &t.QRToken)
		if db.IsUnique(err) {
			return httpx.Conflict("duplicate", "table name already used in this branch")
		}
		if db.IsFK(err) || db.IsCheck(err) {
			return httpx.BadRequest("invalid branch or seats")
		}
		return err
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 201, t)
	return nil
}

func (m *Module) patchTable(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermBranchManage)
	if err != nil {
		return err
	}
	tid, err := httpx.ParseUUID(chi.URLParam(r, "id"), "table id")
	if err != nil {
		return err
	}
	var in struct {
		Name   *string `json:"name"`
		Area   *string `json:"area"`
		Seats  *int    `json:"seats"`
		PosX   *int    `json:"pos_x"`
		PosY   *int    `json:"pos_y"`
		Active *bool   `json:"active"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	var t Table
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) error {
		var bid uuid.UUID
		if err := tx.QueryRow(r.Context(), `SELECT branch_id FROM dining_tables WHERE id=$1`, tid).Scan(&bid); err != nil {
			return httpx.NotFound("table")
		}
		if !id.CanBranch(bid) {
			return httpx.Forbidden("no access to this branch")
		}
		err := tx.QueryRow(r.Context(), `UPDATE dining_tables SET name=coalesce($2,name),area=coalesce($3,area),seats=coalesce($4,seats),
			pos_x=coalesce($5,pos_x),pos_y=coalesce($6,pos_y),active=coalesce($7,active) WHERE id=$1 RETURNING id,name,area,seats,pos_x,pos_y,active,qr_token`,
			tid, in.Name, in.Area, in.Seats, in.PosX, in.PosY, in.Active).Scan(&t.ID, &t.Name, &t.Area, &t.Seats, &t.PosX, &t.PosY, &t.Active, &t.QRToken)
		if db.IsUnique(err) {
			return httpx.Conflict("duplicate", "table name already used in this branch")
		}
		return err
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 200, t)
	return nil
}

type Station struct {
	ID     uuid.UUID `json:"id"`
	Name   string    `json:"name"`
	Active bool      `json:"active"`
}

func (m *Module) listStations(w http.ResponseWriter, r *http.Request) error {
	return m.listRows(w, r, auth.PermMenuView, `SELECT id,name,active FROM stations WHERE branch_id=$1 ORDER BY name`,
		func(rows pgx.Rows) (any, error) {
			var s Station
			err := rows.Scan(&s.ID, &s.Name, &s.Active)
			return s, err
		})
}

func (m *Module) createStation(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermBranchManage)
	if err != nil {
		return err
	}
	bid, err := m.branchParam(r, id)
	if err != nil {
		return err
	}
	var in struct {
		Name string `json:"name"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	if strings.TrimSpace(in.Name) == "" {
		return httpx.BadRequest("name required")
	}
	var s Station
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) error {
		err := tx.QueryRow(r.Context(), `INSERT INTO stations(merchant_id,branch_id,name) VALUES($1,$2,$3) RETURNING id,name,active`, id.MerchantID, bid, in.Name).Scan(&s.ID, &s.Name, &s.Active)
		if db.IsUnique(err) {
			return httpx.Conflict("duplicate", "station name already used")
		}
		if db.IsFK(err) {
			return httpx.BadRequest("unknown branch")
		}
		return err
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 201, s)
	return nil
}

type Printer struct {
	ID         uuid.UUID `json:"id"`
	Name       string    `json:"name"`
	Kind       string    `json:"kind"`
	Host       string    `json:"host"`
	Port       int       `json:"port"`
	PaperWidth int       `json:"paper_width"`
	Active     bool      `json:"active"`
}

func (m *Module) listPrinters(w http.ResponseWriter, r *http.Request) error {
	return m.listRows(w, r, auth.PermPrinters, `SELECT id,name,kind,host,port,paper_width,active FROM printers WHERE branch_id=$1 ORDER BY name`,
		func(rows pgx.Rows) (any, error) {
			var p Printer
			err := rows.Scan(&p.ID, &p.Name, &p.Kind, &p.Host, &p.Port, &p.PaperWidth, &p.Active)
			return p, err
		})
}

func (m *Module) createPrinter(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermPrinters)
	if err != nil {
		return err
	}
	bid, err := m.branchParam(r, id)
	if err != nil {
		return err
	}
	var in Printer
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	if in.Kind == "" {
		in.Kind = "receipt"
	}
	if in.Port == 0 {
		in.Port = 9100
	}
	if in.PaperWidth == 0 {
		in.PaperWidth = 48
	}
	if strings.TrimSpace(in.Name) == "" || (in.Kind != "receipt" && in.Kind != "kitchen") {
		return httpx.BadRequest("name and kind (receipt|kitchen) required")
	}
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) error {
		err := tx.QueryRow(r.Context(), `INSERT INTO printers(merchant_id,branch_id,name,kind,host,port,paper_width) VALUES($1,$2,$3,$4,$5,$6,$7) RETURNING id,active`,
			id.MerchantID, bid, in.Name, in.Kind, in.Host, in.Port, in.PaperWidth).Scan(&in.ID, &in.Active)
		if db.IsFK(err) {
			return httpx.BadRequest("unknown branch")
		}
		return err
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 201, in)
	return nil
}

// ---- audit viewer ----

func (m *Module) listAudit(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermAuditView)
	if err != nil {
		return err
	}
	limit := 100
	if v, _ := strconv.Atoi(r.URL.Query().Get("limit")); v > 0 && v <= 500 {
		limit = v
	}
	type entry struct {
		ID         int64           `json:"id"`
		Action     string          `json:"action"`
		EntityType string          `json:"entity_type"`
		EntityID   string          `json:"entity_id"`
		Actor      *uuid.UUID      `json:"actor_user_id"`
		Before     json.RawMessage `json:"before,omitempty"`
		After      json.RawMessage `json:"after,omitempty"`
		Meta       json.RawMessage `json:"meta"`
		At         time.Time       `json:"created_at"`
	}
	out := []entry{}
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `SELECT id,action,entity_type,entity_id,actor_user_id,before,after,meta,created_at FROM audit_log
			WHERE ($1='' OR entity_type=$1) ORDER BY id DESC LIMIT $2`, r.URL.Query().Get("entity_type"), limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var e entry
			if err := rows.Scan(&e.ID, &e.Action, &e.EntityType, &e.EntityID, &e.Actor, &e.Before, &e.After, &e.Meta, &e.At); err != nil {
				return err
			}
			out = append(out, e)
		}
		return rows.Err()
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 200, out)
	return nil
}

// rotateQR issues a new QR token for a table (old stickers stop working) and ends any open table session.
func (m *Module) rotateQR(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermBranchManage)
	if err != nil {
		return err
	}
	tid, err := httpx.ParseUUID(chi.URLParam(r, "id"), "table id")
	if err != nil {
		return err
	}
	var tok string
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) error {
		var bid uuid.UUID
		if err := tx.QueryRow(r.Context(), `SELECT branch_id FROM dining_tables WHERE id=$1`, tid).Scan(&bid); err != nil {
			return httpx.NotFound("table")
		}
		if !id.CanBranch(bid) {
			return httpx.Forbidden("no access to this branch")
		}
		if err := tx.QueryRow(r.Context(), `UPDATE dining_tables SET qr_token=substr(replace(gen_random_uuid()::text || gen_random_uuid()::text, '-', ''), 1, 24) WHERE id=$1 RETURNING qr_token`, tid).Scan(&tok); err != nil {
			return err
		}
		if _, err := tx.Exec(r.Context(), `UPDATE table_sessions SET status='closed',closed_at=now() WHERE table_id=$1 AND status='open'`, tid); err != nil {
			return err
		}
		return audit.Log(r.Context(), tx, id, id.MerchantID, audit.Entry{Action: "table.rotate_qr", EntityType: "table", EntityID: tid.String()})
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 200, map[string]any{"qr_token": tok})
	return nil
}

// Package billing implements subscription plans, add-on entitlements, usage limits,
// platform commissions, settlements and gateway reconciliation.
//
// Money rules:
//   - commission is computed once per online order (unique), on the amount actually paid
//     through a gateway, and reversed proportionally on refunds;
//   - a settlement is an immutable snapshot of one merchant+period: gross online money
//     collected on the merchant's behalf, minus refunds, commission and subscription fees;
//   - invoices are numbered, one per merchant per month, and cannot be edited or deleted;
//   - reconciliation compares gateway reports with booked payments and flags differences
//     instead of silently adjusting anything.
package billing

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/dinevo/restaurant-os/api/internal/audit"
	"github.com/dinevo/restaurant-os/api/internal/auth"
	"github.com/dinevo/restaurant-os/api/internal/clock"
	"github.com/dinevo/restaurant-os/api/internal/db"
	"github.com/dinevo/restaurant-os/api/internal/httpx"
	"github.com/dinevo/restaurant-os/api/internal/order"
	"github.com/dinevo/restaurant-os/api/internal/payment"
	"github.com/dinevo/restaurant-os/api/internal/web"
)

type Module struct {
	DB  *db.DB
	Now func() time.Time
}

func New(d *db.DB) *Module { return &Module{DB: d, Now: time.Now} }

func (m *Module) Routes(r chi.Router) {
	rt := web.Rt{R: r, D: m.DB}
	// merchant
	rt.Tenant("GET", "/billing", auth.PermBilling, 200, m.mine)
	rt.Tenant("GET", "/billing/invoices", auth.PermBilling, 200, m.myInvoices)
	rt.Tenant("GET", "/billing/settlements", auth.PermFinance, 200, m.mySettlements)
	rt.Tenant("GET", "/billing/commissions", auth.PermFinance, 200, m.myCommissions)
	// platform admin
	rt.Admin("GET", "/admin/addons", 200, m.adminAddons)
	rt.Admin("POST", "/admin/merchants/{id}/addons", 200, m.adminSetAddon)
	rt.Admin("POST", "/admin/merchants/{id}/commission", 200, m.adminSetCommission)
	rt.Admin("POST", "/admin/billing/run", 200, m.adminRunBilling)
	rt.Admin("POST", "/admin/settlements/run", 200, m.adminRunSettlements)
	rt.Admin("POST", "/admin/settlements/{id}/paid", 200, m.adminMarkPaid)
	rt.Admin("GET", "/admin/settlements", 200, m.adminSettlements)
	rt.Admin("POST", "/admin/reconcile", 200, m.adminReconcile)
	rt.Admin("GET", "/admin/reconcile", 200, m.adminReconcileReport)
}

// ---- entitlements ----

type Entitlements struct {
	Plan          string     `json:"plan"`
	Modules       []string   `json:"modules"`
	MaxBranches   int        `json:"max_branches"`
	MaxStaff      int        `json:"max_staff"`
	CommissionBps int        `json:"commission_bps"`
	Active        bool       `json:"active"`
	TrialEndsAt   *time.Time `json:"trial_ends_at,omitempty"`
}

// Has reports whether a module (e.g. "ai") is included in the plan or an active add-on.
func (e Entitlements) Has(module string) bool {
	if !e.Active {
		return false
	}
	for _, x := range e.Modules {
		if x == module {
			return true
		}
	}
	return false
}

// Load computes a merchant's effective entitlements. Works in tenant or platform tx.
func Load(ctx context.Context, tx pgx.Tx, merchant uuid.UUID) (Entitlements, error) {
	var e Entitlements
	var override *int
	var status string
	err := tx.QueryRow(ctx, `SELECT m.plan_code,p.modules,p.max_branches,p.max_staff,p.commission_bps,m.commission_bps_override,m.status,m.trial_ends_at
		FROM merchants m JOIN plans p ON p.code=m.plan_code WHERE m.id=$1`, merchant).Scan(&e.Plan, &e.Modules, &e.MaxBranches, &e.MaxStaff, &e.CommissionBps, &override, &status, &e.TrialEndsAt)
	if err != nil {
		return e, err
	}
	e.Active = status == "active"
	if override != nil {
		e.CommissionBps = *override
	}
	rows, err := tx.Query(ctx, `SELECT a.modules FROM merchant_addons ma JOIN addons a ON a.code=ma.addon_code WHERE ma.merchant_id=$1 AND ma.active`, merchant)
	if err != nil {
		return e, err
	}
	defer rows.Close()
	for rows.Next() {
		var mods []string
		if err := rows.Scan(&mods); err != nil {
			return e, err
		}
		e.Modules = append(e.Modules, mods...)
	}
	return e, rows.Err()
}

// RequireModule is a guard for module-gated routes.
func RequireModule(ctx context.Context, tx pgx.Tx, merchant uuid.UUID, module string) error {
	e, err := Load(ctx, tx, merchant)
	if err != nil {
		return err
	}
	if !e.Has(module) {
		return httpx.Err(402, "module_not_included", "your plan does not include "+module).With("module", module)
	}
	return nil
}

func (m *Module) mine(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	e, err := Load(r.Context(), tx, id.MerchantID)
	if err != nil {
		return nil, err
	}
	var staff, branches int
	_ = tx.QueryRow(r.Context(), `SELECT count(*) FROM memberships WHERE active`).Scan(&staff)
	_ = tx.QueryRow(r.Context(), `SELECT count(*) FROM branches WHERE active`).Scan(&branches)
	return map[string]any{"entitlements": e, "usage": map[string]int{"staff": staff, "branches": branches}}, nil
}

func (m *Module) myInvoices(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rows, err := tx.Query(r.Context(), `SELECT id,number,period_start::text,period_end::text,subtotal_cents,tax_cents,total_cents,status,lines FROM invoices ORDER BY period_start DESC LIMIT 36`)
	if err != nil {
		return nil, err
	}
	type row struct {
		ID       uuid.UUID `json:"id"`
		Number   string    `json:"number"`
		From     string    `json:"period_start"`
		To       string    `json:"period_end"`
		Subtotal int64     `json:"subtotal_cents"`
		Tax      int64     `json:"tax_cents"`
		Total    int64     `json:"total_cents"`
		Status   string    `json:"status"`
		Lines    []byte    `json:"lines"`
	}
	return web.Collect(rows, func(rs pgx.Rows) (row, error) {
		var x row
		err := rs.Scan(&x.ID, &x.Number, &x.From, &x.To, &x.Subtotal, &x.Tax, &x.Total, &x.Status, &x.Lines)
		return x, err
	})
}

func (m *Module) mySettlements(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rows, err := tx.Query(r.Context(), `SELECT id,period_start::text,period_end::text,gross_online_cents,refunds_cents,commission_cents,subscription_cents,net_payout_cents,other_online_cents,reward_net_cents,status,payout_ref FROM settlements ORDER BY period_start DESC LIMIT 36`)
	if err != nil {
		return nil, err
	}
	return web.Collect(rows, scanSettlement)
}

type Settlement struct {
	ID           uuid.UUID `json:"id"`
	MerchantID   uuid.UUID `json:"merchant_id,omitempty"`
	From         string    `json:"period_start"`
	To           string    `json:"period_end"`
	Gross        int64     `json:"gross_online_cents"`
	Refunds      int64     `json:"refunds_cents"`
	Commission   int64     `json:"commission_cents"`
	Subscription int64     `json:"subscription_cents"`
	Net          int64     `json:"net_payout_cents"`
	Other        int64     `json:"other_online_cents"`
	RewardNet    int64     `json:"reward_net_cents"`
	Status       string    `json:"status"`
	PayoutRef    string    `json:"payout_ref"`
}

func scanSettlement(rs pgx.Rows) (Settlement, error) {
	var x Settlement
	err := rs.Scan(&x.ID, &x.From, &x.To, &x.Gross, &x.Refunds, &x.Commission, &x.Subscription, &x.Net, &x.Other, &x.RewardNet, &x.Status, &x.PayoutRef)
	return x, err
}

func (m *Module) myCommissions(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rows, err := tx.Query(r.Context(), `SELECT order_id,base_cents,rate_bps,commission_cents,reversed_cents,settlement_id IS NOT NULL,created_at FROM commissions ORDER BY created_at DESC LIMIT 200`)
	if err != nil {
		return nil, err
	}
	type row struct {
		OrderID    uuid.UUID `json:"order_id"`
		Base       int64     `json:"base_cents"`
		RateBps    int       `json:"rate_bps"`
		Commission int64     `json:"commission_cents"`
		Reversed   int64     `json:"reversed_cents"`
		Settled    bool      `json:"settled"`
		At         time.Time `json:"created_at"`
	}
	return web.Collect(rows, func(rs pgx.Rows) (row, error) {
		var x row
		err := rs.Scan(&x.OrderID, &x.Base, &x.RateBps, &x.Commission, &x.Reversed, &x.Settled, &x.At)
		return x, err
	})
}

// ---- commission hooks (order lifecycle) ----

// OnPaid books commission for an ONLINE (qr/app/web) order once, on gateway-paid money only.
// Wired into order.Hooks.OnPaid together with loyalty.
func OnPaid(ctx context.Context, tx pgx.Tx, merchant uuid.UUID, o *order.Order) error {
	if o.Source == "pos" || o.Source == "" {
		return nil // counter sales: merchant keeps everything
	}
	e, err := Load(ctx, tx, merchant)
	if err != nil || e.CommissionBps == 0 {
		return err
	}
	var base int64
	if err := tx.QueryRow(ctx, `SELECT coalesce(sum(amount_cents),0) FROM payments WHERE order_id=$1 AND status='captured' AND method IN ('card','duitnow_qr','ewallet','fpx')`, o.ID).Scan(&base); err != nil {
		return err
	}
	if base == 0 {
		return nil
	}
	c := base * int64(e.CommissionBps) / 10000
	_, err = tx.Exec(ctx, `SELECT record_commission($1,$2,$3,$4,$5)`, merchant, o.ID, base, e.CommissionBps, c)
	return err
}

// OnRefund reverses commission in proportion to refunded gateway money (see reverse_commission).
func OnRefund(ctx context.Context, tx pgx.Tx, merchant uuid.UUID, o *order.Order, refundCents int64) error {
	_, err := tx.Exec(ctx, `SELECT reverse_commission($1,$2)`, merchant, o.ID)
	return err
}

// ---- invoices & settlements (platform) ----

func monthBounds(t time.Time) (time.Time, time.Time) {
	start := time.Date(t.Year(), t.Month(), 1, 0, 0, 0, 0, time.UTC)
	return start, start.AddDate(0, 1, -1)
}

type invoiceLine struct {
	Description string `json:"description"`
	Cents       int64  `json:"cents"`
}

// RunBilling creates one invoice per active merchant for the month containing `month` (idempotent).
// Subscription = plan price + active add-ons; SST on the platform's own fee is added at taxBps.
func (m *Module) RunBilling(ctx context.Context, month time.Time, taxBps int) (created int, err error) {
	start, end := monthBounds(month)
	err = m.DB.PlatformTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT m.id,p.name,p.monthly_price_cents FROM merchants m JOIN plans p ON p.code=m.plan_code WHERE m.status='active' AND (m.trial_ends_at IS NULL OR m.trial_ends_at < $1::date + 31)`, start)
		if err != nil {
			return err
		}
		type mm struct {
			id    uuid.UUID
			plan  string
			price int64
		}
		var ms []mm
		for rows.Next() {
			var x mm
			if err := rows.Scan(&x.id, &x.plan, &x.price); err != nil {
				rows.Close()
				return err
			}
			ms = append(ms, x)
		}
		rows.Close()
		for _, x := range ms {
			lines := []invoiceLine{{Description: "Plan: " + x.plan, Cents: x.price}}
			ar, err := tx.Query(ctx, `SELECT a.name,a.monthly_price_cents FROM merchant_addons ma JOIN addons a ON a.code=ma.addon_code WHERE ma.merchant_id=$1 AND ma.active`, x.id)
			if err != nil {
				return err
			}
			for ar.Next() {
				var l invoiceLine
				if err := ar.Scan(&l.Description, &l.Cents); err != nil {
					ar.Close()
					return err
				}
				l.Description = "Add-on: " + l.Description
				lines = append(lines, l)
			}
			ar.Close()
			var sub int64
			for _, l := range lines {
				sub += l.Cents
			}
			if sub == 0 {
				continue
			}
			tax := sub * int64(taxBps) / 10000
			number := fmt.Sprintf("INV-%s-%s", start.Format("200601"), x.id.String()[:8])
			j := jsonLines(lines)
			tag, err := tx.Exec(ctx, `INSERT INTO invoices(merchant_id,period_start,period_end,number,subtotal_cents,tax_cents,total_cents,lines) VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT (merchant_id,period_start) DO NOTHING`,
				x.id, start, end, number, sub, tax, sub+tax, j)
			if err != nil {
				return err
			}
			if tag.RowsAffected() > 0 {
				created++
			}
		}
		return nil
	})
	return created, err
}

// RunSettlements snapshots online money for each merchant for [from,to] and unsettled commissions (idempotent per period).
// Payouts net out: gross gateway collections - gateway refunds - commission(+reversals) - open subscription invoices.
func (m *Module) RunSettlements(ctx context.Context, from, to time.Time) (created int, err error) {
	err = m.DB.PlatformTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT merchant_id FROM payments WHERE status='captured' AND method IN ('card','duitnow_qr','ewallet','fpx') AND captured_at >= $1::date AND captured_at < ($2::date + 1)::timestamp AT TIME ZONE current_setting('TimeZone')
			UNION SELECT merchant_id FROM ledger_entries WHERE entry_type IN ('gift_card_sale','subscription_sale','surplus_sale','surplus_refund','catering_deposit','catering_refund','deposit','deposit_refund') AND created_at >= $1::date AND created_at < ($2::date + 1)::timestamp AT TIME ZONE current_setting('TimeZone')
			UNION SELECT issuer_merchant_id FROM reward_cross WHERE settlement_id IS NULL UNION SELECT redeemer_merchant_id FROM reward_cross WHERE settlement_id IS NULL`, from, to)
		if err != nil {
			return err
		}
		var ids []uuid.UUID
		for rows.Next() {
			var u uuid.UUID
			if err := rows.Scan(&u); err != nil {
				rows.Close()
				return err
			}
			ids = append(ids, u)
		}
		rows.Close()
		// Only merchants without a settlement for this exact period can be settled now.
		creatable := map[uuid.UUID]bool{}
		var todo []uuid.UUID
		for _, mid := range ids {
			var exists bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM settlements WHERE merchant_id=$1 AND period_start=$2 AND period_end=$3)`, mid, from, to).Scan(&exists); err != nil {
				return err
			}
			if !exists && !creatable[mid] {
				creatable[mid] = true
				todo = append(todo, mid)
			}
		}
		ids = todo
		// Snapshot the cross-merchant reward rows ONCE for this run. Every row in the snapshot is netted into
		// exactly two settlements (issuer debit, redeemer credit) and stamped after both exist, so the two
		// sides always agree to the sen. Rows created mid-run wait for the next run.
		type xrow struct {
			id               int64
			issuer, redeemer uuid.UUID
			value            int64
		}
		var snap []xrow
		xr, err := tx.Query(ctx, `SELECT id,issuer_merchant_id,redeemer_merchant_id,value_cents FROM reward_cross WHERE settlement_id IS NULL AND created_at < ($1::date + 1)::timestamp AT TIME ZONE current_setting('TimeZone') ORDER BY id FOR UPDATE`, to)
		if err != nil {
			return err
		}
		rewardByMerchant := map[uuid.UUID]int64{}
		for xr.Next() {
			var x xrow
			if err := xr.Scan(&x.id, &x.issuer, &x.redeemer, &x.value); err != nil {
				xr.Close()
				return err
			}
			if !creatable[x.issuer] || !creatable[x.redeemer] {
				continue // both sides must be settled together, otherwise one side would be counted twice or never
			}
			snap = append(snap, x)
			rewardByMerchant[x.redeemer] += x.value
			rewardByMerchant[x.issuer] -= x.value
		}
		xr.Close()
		first := map[uuid.UUID]uuid.UUID{} // merchant -> the settlement that carries its reward net
		for _, mid := range ids {
			var gross, refunds int64
			if err := tx.QueryRow(ctx, `SELECT coalesce(sum(amount_cents),0) FROM payments WHERE merchant_id=$1 AND status='captured' AND method IN ('card','duitnow_qr','ewallet','fpx') AND captured_at >= $2::date AND captured_at < ($3::date + 1)::timestamp AT TIME ZONE current_setting('TimeZone')`, mid, from, to).Scan(&gross); err != nil {
				return err
			}
			if err := tx.QueryRow(ctx, `SELECT coalesce(sum(r.amount_cents),0) FROM refunds r JOIN payments p ON p.id=r.payment_id WHERE r.merchant_id=$1 AND p.method IN ('card','duitnow_qr','ewallet','fpx') AND r.created_at >= $2::date AND r.created_at < ($3::date + 1)::timestamp AT TIME ZONE current_setting('TimeZone')`, mid, from, to).Scan(&refunds); err != nil {
				return err
			}
			var comm int64
			if err := tx.QueryRow(ctx, `SELECT coalesce(sum(commission_cents - reversed_cents),0) FROM commissions WHERE merchant_id=$1 AND settlement_id IS NULL`, mid).Scan(&comm); err != nil {
				return err
			}
			var sub int64
			if err := tx.QueryRow(ctx, `SELECT coalesce(sum(total_cents),0) FROM invoices WHERE merchant_id=$1 AND status='open' AND period_start <= $2`, mid, to).Scan(&sub); err != nil {
				return err
			}
			// Other online money collected for the merchant: gift cards, meal subscriptions, surplus food, catering
			// and reservation deposits (refunds are negative ledger rows).
			var other int64
			if err := tx.QueryRow(ctx, `SELECT coalesce(sum(amount_cents),0) FROM ledger_entries WHERE merchant_id=$1 AND entry_type IN ('gift_card_sale','subscription_sale','surplus_sale','surplus_refund','catering_deposit','catering_refund','deposit','deposit_refund')
				AND created_at >= $2::date AND created_at < ($3::date + 1)::timestamp AT TIME ZONE current_setting('TimeZone')`, mid, from, to).Scan(&other); err != nil {
				return err
			}
			// Cross-merchant platform rewards (from the run snapshot): +credit when this merchant honoured others'
			// points, -debit for its own points redeemed elsewhere.
			rewardNet := rewardByMerchant[mid]
			if gross == 0 && refunds == 0 && other == 0 && rewardNet == 0 && comm == 0 && sub == 0 {
				continue // nothing to settle for this merchant
			}
			net := gross - refunds + other + rewardNet - comm - sub
			var sid uuid.UUID
			err := tx.QueryRow(ctx, `INSERT INTO settlements(merchant_id,period_start,period_end,gross_online_cents,refunds_cents,commission_cents,subscription_cents,net_payout_cents,other_online_cents,reward_net_cents)
				VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) ON CONFLICT (merchant_id,period_start,period_end) DO NOTHING RETURNING id`, mid, from, to, gross, refunds, comm, sub, net, other, rewardNet).Scan(&sid)
			if errors.Is(err, pgx.ErrNoRows) {
				continue // already settled for this period
			}
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE commissions SET settlement_id=$2 WHERE merchant_id=$1 AND settlement_id IS NULL`, mid, sid); err != nil {
				return err
			}
			first[mid] = sid
			if _, err := tx.Exec(ctx, `UPDATE invoices SET status='paid',paid_at=now() WHERE merchant_id=$1 AND status='open' AND period_start <= $2`, mid, to); err != nil {
				return err
			}
			created++
		}
		// Stamp the snapshot rows with the REDEEMER's settlement (each row belongs to exactly one settlement id for audit;
		// the issuer's debit is the same row seen from the other side).
		for _, x := range snap {
			sid, ok := first[x.redeemer]
			if !ok {
				sid, ok = first[x.issuer]
			}
			if !ok {
				continue // neither party was in this run's list; keep unsettled
			}
			if _, err := tx.Exec(ctx, `UPDATE reward_cross SET settlement_id=$2 WHERE id=$1`, x.id, sid); err != nil {
				return err
			}
		}
		return nil
	})
	return created, err
}

// ---- admin endpoints ----

func (m *Module) adminAddons(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rows, err := tx.Query(r.Context(), `SELECT code,name,monthly_price_cents,modules FROM addons ORDER BY code`)
	if err != nil {
		return nil, err
	}
	type row struct {
		Code    string   `json:"code"`
		Name    string   `json:"name"`
		Price   int64    `json:"monthly_price_cents"`
		Modules []string `json:"modules"`
	}
	return web.Collect(rows, func(rs pgx.Rows) (row, error) {
		var x row
		err := rs.Scan(&x.Code, &x.Name, &x.Price, &x.Modules)
		return x, err
	})
}

func (m *Module) adminSetAddon(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	mid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var in struct {
		Code   string `json:"code"`
		Active bool   `json:"active"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	_, err = tx.Exec(r.Context(), `INSERT INTO merchant_addons(merchant_id,addon_code,active) VALUES($1,$2,$3) ON CONFLICT (merchant_id,addon_code) DO UPDATE SET active=$3`, mid, in.Code, in.Active)
	if db.IsFK(err) {
		return nil, httpx.BadRequest("unknown merchant or add-on")
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true}, audit.Log(r.Context(), tx, id, mid, audit.Entry{Action: "admin.addon", EntityType: "merchant", EntityID: mid.String(), After: in})
}

func (m *Module) adminSetCommission(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	mid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var in struct {
		Bps *int `json:"commission_bps"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	if in.Bps != nil && (*in.Bps < 0 || *in.Bps > 3000) {
		return nil, httpx.BadRequest("commission must be 0-3000 bps (0-30%)")
	}
	tag, err := tx.Exec(r.Context(), `UPDATE merchants SET commission_bps_override=$2 WHERE id=$1`, mid, in.Bps)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, httpx.NotFound("merchant")
	}
	return map[string]any{"ok": true}, audit.Log(r.Context(), tx, id, mid, audit.Entry{Action: "admin.commission", EntityType: "merchant", EntityID: mid.String(), After: in})
}

func (m *Module) adminRunBilling(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	var in struct {
		Month  string `json:"month"` // YYYY-MM
		TaxBps int    `json:"tax_bps"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	t, err := time.Parse("2006-01", in.Month)
	if err != nil || in.TaxBps < 0 || in.TaxBps > 2500 {
		return nil, httpx.BadRequest("month YYYY-MM and tax_bps 0-2500 required")
	}
	// RunBilling opens its own transaction; this handler's tx is unused (read-only admin context).
	n, err := m.RunBilling(r.Context(), t, in.TaxBps)
	return map[string]any{"invoices_created": n}, err
}

func (m *Module) adminRunSettlements(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	var in struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	f, e1 := clock.ParseDate(in.From)
	t, e2 := clock.ParseDate(in.To)
	if e1 != nil || e2 != nil || t.Before(f) || t.Sub(f) > 93*24*time.Hour {
		return nil, httpx.BadRequest("from/to dates (YYYY-MM-DD, max 93 days) required")
	}
	n, err := m.RunSettlements(r.Context(), f, t)
	return map[string]any{"settlements_created": n}, err
}

func (m *Module) adminSettlements(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rows, err := tx.Query(r.Context(), `SELECT id,period_start::text,period_end::text,gross_online_cents,refunds_cents,commission_cents,subscription_cents,net_payout_cents,other_online_cents,reward_net_cents,status,payout_ref,merchant_id FROM settlements ORDER BY created_at DESC LIMIT 200`)
	if err != nil {
		return nil, err
	}
	return web.Collect(rows, func(rs pgx.Rows) (Settlement, error) {
		var x Settlement
		err := rs.Scan(&x.ID, &x.From, &x.To, &x.Gross, &x.Refunds, &x.Commission, &x.Subscription, &x.Net, &x.Other, &x.RewardNet, &x.Status, &x.PayoutRef, &x.MerchantID)
		return x, err
	})
}

func (m *Module) adminMarkPaid(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	sid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var in struct {
		Ref string `json:"payout_ref"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	if in.Ref == "" {
		return nil, httpx.BadRequest("payout_ref (bank transfer reference) required")
	}
	var status string
	var mid uuid.UUID
	if err := tx.QueryRow(r.Context(), `SELECT status,merchant_id FROM settlements WHERE id=$1 FOR UPDATE`, sid).Scan(&status, &mid); err != nil {
		return nil, httpx.NotFound("settlement")
	}
	if status == "paid" {
		return map[string]any{"ok": true}, nil
	}
	if _, err := tx.Exec(r.Context(), `UPDATE settlements SET status='paid',paid_at=now(),payout_ref=$2 WHERE id=$1`, sid, in.Ref); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true}, audit.Log(r.Context(), tx, id, mid, audit.Entry{Action: "admin.settlement.paid", EntityType: "settlement", EntityID: sid.String(), Meta: map[string]any{"ref": in.Ref}})
}

// ---- reconciliation ----

type Report struct {
	Provider    string `json:"provider"`
	ProviderRef string `json:"provider_ref"`
	AmountCents int64  `json:"amount_cents"`
	Kind        string `json:"kind"` // charge | refund
}

// Reconcile loads a gateway settlement report and matches charges to captured payments by provider_ref.
func (m *Module) Reconcile(ctx context.Context, day time.Time, reports []Report) (matched, unmatched, mismatched int, err error) {
	err = m.DB.PlatformTx(ctx, func(tx pgx.Tx) error {
		for _, rp := range reports {
			if rp.Kind != "charge" && rp.Kind != "refund" {
				continue
			}
			status := "unmatched"
			var pid *uuid.UUID
			if rp.Kind == "charge" {
				var id uuid.UUID
				var amt int64
				err := tx.QueryRow(ctx, `SELECT id,amount_cents FROM payments WHERE provider=$1 AND provider_ref=$2 AND status='captured'`, rp.Provider, rp.ProviderRef).Scan(&id, &amt)
				if err == nil {
					pid = &id
					status = "matched"
					if amt != rp.AmountCents {
						status = "amount_mismatch"
					}
				} else if !errors.Is(err, pgx.ErrNoRows) {
					return err
				}
			} else {
				var amt int64
				err := tx.QueryRow(ctx, `SELECT amount_cents FROM refunds WHERE provider_ref=$1`, rp.ProviderRef).Scan(&amt)
				if err == nil {
					status = "matched"
					if amt != rp.AmountCents {
						status = "amount_mismatch"
					}
				} else if !errors.Is(err, pgx.ErrNoRows) {
					return err
				}
			}
			if _, err := tx.Exec(ctx, `INSERT INTO gateway_reports(provider,report_date,provider_ref,amount_cents,kind,matched_payment_id,status) VALUES($1,$2,$3,$4,$5,$6,$7)
				ON CONFLICT (provider,provider_ref,kind) DO UPDATE SET status=$7,matched_payment_id=$6,amount_cents=$4`, rp.Provider, day, rp.ProviderRef, rp.AmountCents, rp.Kind, pid, status); err != nil {
				return err
			}
			switch status {
			case "matched":
				matched++
			case "amount_mismatch":
				mismatched++
			default:
				unmatched++
			}
		}
		return nil
	})
	return
}

func (m *Module) adminReconcile(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	var in struct {
		Date    string   `json:"date"`
		Reports []Report `json:"reports"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	d, err := clock.ParseDate(in.Date)
	if err != nil || len(in.Reports) == 0 || len(in.Reports) > 5000 {
		return nil, httpx.BadRequest("date and 1-5000 reports required")
	}
	a, b, c, err := m.Reconcile(r.Context(), d, in.Reports)
	return map[string]any{"matched": a, "unmatched": b, "amount_mismatch": c}, err
}

// adminReconcileReport also lists booked gateway payments the provider never reported (money we think we have but provider doesn't).
func (m *Module) adminReconcileReport(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	day := r.URL.Query().Get("date")
	if _, err := clock.ParseDate(day); err != nil {
		return nil, httpx.BadRequest("date=YYYY-MM-DD required")
	}
	rows, err := tx.Query(r.Context(), `SELECT p.id,p.provider,p.provider_ref,p.amount_cents,p.merchant_id FROM payments p
		WHERE p.status='captured' AND p.method IN ('card','duitnow_qr','ewallet','fpx') AND p.captured_at::date=$1::date
		AND NOT EXISTS (SELECT 1 FROM gateway_reports g WHERE g.matched_payment_id=p.id)`, day)
	if err != nil {
		return nil, err
	}
	type row struct {
		PaymentID   uuid.UUID `json:"payment_id"`
		Provider    string    `json:"provider"`
		ProviderRef string    `json:"provider_ref"`
		Amount      int64     `json:"amount_cents"`
		MerchantID  uuid.UUID `json:"merchant_id"`
	}
	missing, err := web.Collect(rows, func(rs pgx.Rows) (row, error) {
		var x row
		err := rs.Scan(&x.PaymentID, &x.Provider, &x.ProviderRef, &x.Amount, &x.MerchantID)
		return x, err
	})
	if err != nil {
		return nil, err
	}
	rows2, err := tx.Query(r.Context(), `SELECT provider,provider_ref,amount_cents,kind,status FROM gateway_reports WHERE report_date=$1::date AND status<>'matched' ORDER BY id`, day)
	if err != nil {
		return nil, err
	}
	type bad struct {
		Provider, ProviderRef, Kind, Status string
		Amount                              int64
	}
	var flagged []map[string]any
	for rows2.Next() {
		var b bad
		if err := rows2.Scan(&b.Provider, &b.ProviderRef, &b.Amount, &b.Kind, &b.Status); err != nil {
			rows2.Close()
			return nil, err
		}
		flagged = append(flagged, map[string]any{"provider": b.Provider, "provider_ref": b.ProviderRef, "amount_cents": b.Amount, "kind": b.Kind, "status": b.Status})
	}
	rows2.Close()
	if flagged == nil {
		flagged = []map[string]any{}
	}
	return map[string]any{"booked_but_not_reported": missing, "reported_but_unmatched_or_mismatched": flagged}, nil
}

var _ = payment.OnlineMethods

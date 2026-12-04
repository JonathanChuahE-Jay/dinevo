package stored

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/dinevo/restaurant-os/api/internal/audit"
	"github.com/dinevo/restaurant-os/api/internal/auth"
	"github.com/dinevo/restaurant-os/api/internal/db"
	"github.com/dinevo/restaurant-os/api/internal/httpx"
	"github.com/dinevo/restaurant-os/api/internal/payment"
	"github.com/dinevo/restaurant-os/api/internal/web"
)

// Meal subscriptions: a customer pays a monthly price for N meal credits, each worth up to a maximum
// value. A credit is redeemed at the till against an order (a 'subscription' tender capped at the
// plan's max meal value). Credits expire at period end (no rollover) and renewals are charged
// through the gateway; failed renewals move the subscription to past_due and then cancel.

func (m *Module) SubRoutes(r chi.Router) {
	rt := web.Rt{R: r, D: m.DB}
	sub := rt.With("subscriptions")
	sub.Tenant("GET", "/subscription-plans", auth.PermSubManage, 200, m.listPlans)
	sub.Tenant("POST", "/subscription-plans", auth.PermSubManage, 201, m.createPlan)
	sub.Tenant("PATCH", "/subscription-plans/{id}", auth.PermSubManage, 200, m.patchPlan)
	sub.Tenant("GET", "/subscriptions", auth.PermSubManage, 200, m.listSubs)
	sub.Tenant("POST", "/orders/{id}/redeem-subscription", auth.PermSubRedeem, 200, m.redeemSubStaff)
	rt.Public("GET", "/public/restaurants/{id}/subscription-plans", 200, m.publicPlans)
	rt.Public("POST", "/public/subscription-plans/{id}/subscribe", 201, m.subscribe)
	rt.Customer("GET", "/customer/subscriptions", 200, m.mySubs)
	rt.Customer("POST", "/customer/subscriptions/{id}/redeem-token", 200, m.redeemToken)
	rt.Customer("POST", "/customer/subscriptions/{id}/cancel", 200, m.cancelSub)
}

type Plan struct {
	ID           uuid.UUID `json:"id"`
	Name         string    `json:"name"`
	PriceCents   int64     `json:"price_cents"`
	Meals        int       `json:"meals_per_period"`
	MaxMealCents int64     `json:"max_meal_value_cents"`
	PeriodDays   int       `json:"period_days"`
	Active       bool      `json:"active"`
}

func (m *Module) listPlans(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rows, err := tx.Query(r.Context(), `SELECT id,name,price_cents,meals_per_period,max_meal_value_cents,period_days,active FROM subscription_plans ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	return web.Collect(rows, func(rs pgx.Rows) (Plan, error) {
		var p Plan
		err := rs.Scan(&p.ID, &p.Name, &p.PriceCents, &p.Meals, &p.MaxMealCents, &p.PeriodDays, &p.Active)
		return p, err
	})
}

func (m *Module) createPlan(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	var in Plan
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	if in.PeriodDays == 0 {
		in.PeriodDays = 30
	}
	if strings.TrimSpace(in.Name) == "" || in.PriceCents <= 0 || in.Meals <= 0 || in.MaxMealCents <= 0 || in.PeriodDays < 7 || in.PeriodDays > 366 {
		return nil, httpx.BadRequest("name, price, meals, max meal value and period (7-366 days) are required")
	}
	// Guard against a plan that loses money by construction: a full redemption must not exceed 3x the price.
	if int64(in.Meals)*in.MaxMealCents > in.PriceCents*3 {
		return nil, httpx.BadRequest("meals x max meal value is more than 3x the price; this plan would lose money")
	}
	err := tx.QueryRow(r.Context(), `INSERT INTO subscription_plans(merchant_id,name,price_cents,meals_per_period,max_meal_value_cents,period_days) VALUES($1,$2,$3,$4,$5,$6) RETURNING id,active`,
		id.MerchantID, in.Name, in.PriceCents, in.Meals, in.MaxMealCents, in.PeriodDays).Scan(&in.ID, &in.Active)
	if err != nil {
		return nil, err
	}
	return in, audit.Log(r.Context(), tx, id, id.MerchantID, audit.Entry{Action: "subplan.create", EntityType: "subscription_plan", EntityID: in.ID.String(), After: in})
}

func (m *Module) patchPlan(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	pid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var in struct {
		Active *bool `json:"active"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	// Price/meal terms are immutable once sold: create a new plan instead.
	tag, err := tx.Exec(r.Context(), `UPDATE subscription_plans SET active=coalesce($2,active) WHERE id=$1`, pid, in.Active)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, httpx.NotFound("plan")
	}
	return map[string]any{"ok": true}, nil
}

func (m *Module) publicPlans(r *http.Request, ptx pgx.Tx) (any, error) {
	bid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var merchant uuid.UUID
	if err := ptx.QueryRow(r.Context(), `SELECT b.merchant_id FROM branches b JOIN merchants mc ON mc.id=b.merchant_id JOIN merchant_profiles p ON p.merchant_id=mc.id WHERE b.id=$1 AND mc.status='active' AND p.listed AND merchant_has_module(mc.id,'subscriptions')`, bid).Scan(&merchant); err != nil {
		return nil, httpx.NotFound("restaurant")
	}
	var out []Plan
	err = m.DB.Tenant(r.Context(), merchant, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `SELECT id,name,price_cents,meals_per_period,max_meal_value_cents,period_days,active FROM subscription_plans WHERE active ORDER BY price_cents`)
		if err != nil {
			return err
		}
		out, err = web.Collect(rows, func(rs pgx.Rows) (Plan, error) {
			var p Plan
			err := rs.Scan(&p.ID, &p.Name, &p.PriceCents, &p.Meals, &p.MaxMealCents, &p.PeriodDays, &p.Active)
			return p, err
		})
		return err
	})
	if out == nil {
		out = []Plan{}
	}
	return out, err
}

// ---- subscribe ----

func (m *Module) subscribe(r *http.Request, ptx pgx.Tx) (any, error) {
	cid := httpx.IdentityFrom(r.Context())
	if cid == nil || cid.CustomerID == uuid.Nil {
		return nil, httpx.Unauthorized("log in to subscribe")
	}
	pid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var in struct {
		ID        uuid.UUID `json:"id"` // client-generated idempotency id
		Method    string    `json:"method"`
		Reference string    `json:"reference"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	if in.ID == uuid.Nil {
		return nil, httpx.BadRequest("subscription id (client generated uuid) is required")
	}
	var merchant uuid.UUID
	if err := ptx.QueryRow(r.Context(), `SELECT sp.merchant_id FROM subscription_plans sp JOIN merchants mc ON mc.id=sp.merchant_id WHERE sp.id=$1 AND sp.active AND mc.status='active' AND merchant_has_module(mc.id,'subscriptions')`, pid).Scan(&merchant); err != nil {
		return nil, httpx.NotFound("plan")
	}
	var out map[string]any
	err = m.DB.Tenant(r.Context(), merchant, func(tx pgx.Tx) error {
		var existing uuid.UUID
		if err := tx.QueryRow(r.Context(), `SELECT id FROM subscriptions WHERE id=$1`, in.ID).Scan(&existing); err == nil {
			out = map[string]any{"id": existing, "replayed": true}
			return nil
		}
		var p Plan
		if err := tx.QueryRow(r.Context(), `SELECT id,name,price_cents,meals_per_period,max_meal_value_cents,period_days,active FROM subscription_plans WHERE id=$1 AND active`, pid).Scan(&p.ID, &p.Name, &p.PriceCents, &p.Meals, &p.MaxMealCents, &p.PeriodDays, &p.Active); err != nil {
			return httpx.NotFound("plan")
		}
		var dup bool
		if err := tx.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM subscriptions WHERE plan_id=$1 AND customer_id=$2 AND status IN ('active','past_due'))`, pid, cid.CustomerID).Scan(&dup); err != nil {
			return err
		}
		if dup {
			return httpx.Conflict("already_subscribed", "you already have this subscription")
		}
		ref, err := m.Payments.Providers.ChargeOnline(r.Context(), in.Method, p.PriceCents, in.ID.String(), in.Reference)
		if err != nil {
			return err
		}
		now := time.Now()
		end := now.AddDate(0, 0, p.PeriodDays)
		if _, err := tx.Exec(r.Context(), `INSERT INTO subscriptions(id,merchant_id,plan_id,customer_id,credits,period_start,period_end,method,payment_ref,next_charge_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$7)`,
			in.ID, merchant, pid, cid.CustomerID, p.Meals, now, end, in.Method, ref); err != nil {
			if db.IsUnique(err) {
				return httpx.Conflict("already_subscribed", "you already have this subscription")
			}
			return err
		}
		if _, err := tx.Exec(r.Context(), `INSERT INTO subscription_events(merchant_id,subscription_id,kind,credits,amount_cents,memo) VALUES($1,$2,'charge',$3,$4,$5)`, merchant, in.ID, p.Meals, p.PriceCents, "initial "+ref); err != nil {
			return err
		}
		if err := payment.BookLedger(r.Context(), tx, merchant, "subscription_sale", in.Method, p.PriceCents, "subscription "+in.ID.String()); err != nil {
			return err
		}
		out = map[string]any{"id": in.ID, "credits": p.Meals, "period_end": end}
		return nil
	})
	return out, err
}

type Sub struct {
	ID         uuid.UUID `json:"id"`
	MerchantID uuid.UUID `json:"merchant_id,omitempty"`
	Restaurant string    `json:"restaurant,omitempty"`
	Plan       string    `json:"plan"`
	Status     string    `json:"status"`
	Credits    int       `json:"credits"`
	MaxMeal    int64     `json:"max_meal_value_cents"`
	PeriodEnd  time.Time `json:"period_end"`
}

func (m *Module) mySubs(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rows, err := tx.Query(r.Context(), `SELECT s.id,s.merchant_id,mc.name,sp.name,s.status,s.credits,sp.max_meal_value_cents,s.period_end FROM subscriptions s JOIN subscription_plans sp ON sp.id=s.plan_id JOIN merchants mc ON mc.id=s.merchant_id WHERE s.customer_id=$1 ORDER BY s.created_at DESC`, id.CustomerID)
	if err != nil {
		return nil, err
	}
	return web.Collect(rows, func(rs pgx.Rows) (Sub, error) {
		var x Sub
		err := rs.Scan(&x.ID, &x.MerchantID, &x.Restaurant, &x.Plan, &x.Status, &x.Credits, &x.MaxMeal, &x.PeriodEnd)
		return x, err
	})
}

func (m *Module) listSubs(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rows, err := tx.Query(r.Context(), `SELECT s.id,sp.name,s.status,s.credits,sp.max_meal_value_cents,s.period_end FROM subscriptions s JOIN subscription_plans sp ON sp.id=s.plan_id ORDER BY s.created_at DESC LIMIT 300`)
	if err != nil {
		return nil, err
	}
	return web.Collect(rows, func(rs pgx.Rows) (Sub, error) {
		var x Sub
		err := rs.Scan(&x.ID, &x.Plan, &x.Status, &x.Credits, &x.MaxMeal, &x.PeriodEnd)
		return x, err
	})
}

// redeemToken proves the customer is present: a 2-minute single-use code shown to the cashier.
func (m *Module) redeemToken(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	sid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var merchant uuid.UUID
	var status string
	var credits int
	if err := tx.QueryRow(r.Context(), `SELECT merchant_id,status,credits FROM subscriptions WHERE id=$1 AND customer_id=$2`, sid, id.CustomerID).Scan(&merchant, &status, &credits); err != nil {
		return nil, httpx.NotFound("subscription")
	}
	if status != "active" || credits <= 0 {
		return nil, httpx.Conflict("no_credits", "this subscription has no meal credits available")
	}
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	tok := strings.ToUpper(hex.EncodeToString(b))
	// redeem_tokens is tenant-scoped; the platform role bypasses RLS and writes with the merchant id explicitly.
	if _, err := tx.Exec(r.Context(), `INSERT INTO redeem_tokens(token,merchant_id,subscription_id,expires_at) VALUES($1,$2,$3,now()+interval '2 minutes')`, tok, merchant, sid); err != nil {
		return nil, err
	}
	return map[string]any{"code": tok, "expires_in_seconds": 120}, nil
}

func (m *Module) redeemSubStaff(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	oid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var in struct {
		ID   uuid.UUID `json:"id"`
		Code string    `json:"code"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	if in.ID == uuid.Nil {
		return nil, httpx.BadRequest("redemption id (client generated uuid) is required")
	}
	key := "subred:" + id.UserID.String()
	if m.redeem.Locked(key) {
		return nil, httpx.Err(429, "rate_limited", "too many failed attempts, try again later")
	}
	o, err := m.Orders.Get(r.Context(), tx, oid, true)
	if err != nil {
		return nil, err
	}
	if !id.CanBranch(o.BranchID) {
		return nil, httpx.Forbidden("no access to this branch")
	}
	// Replay of the same redemption.
	var prev int64
	if err := tx.QueryRow(r.Context(), `SELECT amount_cents FROM subscription_events WHERE payment_id=$1 AND kind='redeem'`, in.ID).Scan(&prev); err == nil {
		return map[string]any{"redeemed_cents": prev, "replayed": true}, nil
	}
	var sid uuid.UUID
	var used *time.Time
	var exp time.Time
	if err := tx.QueryRow(r.Context(), `SELECT subscription_id,expires_at,used_at FROM redeem_tokens WHERE token=upper($1) FOR UPDATE`, strings.TrimSpace(in.Code)).Scan(&sid, &exp, &used); err != nil {
		m.redeem.Fail(key)
		return nil, httpx.NotFound("redemption code")
	}
	if used != nil || time.Now().After(exp) {
		m.redeem.Fail(key)
		return nil, httpx.Conflict("code_expired", "this code has already been used or has expired")
	}
	var credits int
	var status string
	var custID uuid.UUID
	var maxMeal int64
	var periodEnd time.Time
	if err := tx.QueryRow(r.Context(), `SELECT s.credits,s.status,s.customer_id,sp.max_meal_value_cents,s.period_end FROM subscriptions s JOIN subscription_plans sp ON sp.id=s.plan_id WHERE s.id=$1 FOR UPDATE OF s`, sid).Scan(&credits, &status, &custID, &maxMeal, &periodEnd); err != nil {
		return nil, err
	}
	if status != "active" || credits <= 0 || time.Now().After(periodEnd) {
		return nil, httpx.Conflict("no_credits", "this subscription has no meal credits available")
	}
	due := o.TotalCents - (o.PaidCents - o.RefundedCents)
	amt := maxMeal
	if due < amt {
		amt = due
	}
	if amt <= 0 {
		return nil, httpx.Conflict("nothing_to_redeem", "the order is already paid")
	}
	if _, err := tx.Exec(r.Context(), `UPDATE subscriptions SET credits=credits-1 WHERE id=$1`, sid); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(r.Context(), `UPDATE redeem_tokens SET used_at=now() WHERE token=upper($1)`, strings.TrimSpace(in.Code)); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(r.Context(), `INSERT INTO subscription_events(merchant_id,subscription_id,kind,credits,amount_cents,order_id,payment_id) VALUES($1,$2,'redeem',-1,$3,$4,$5)`, id.MerchantID, sid, amt, oid, in.ID); err != nil {
		return nil, err
	}
	if _, _, err := m.Payments.TakeInternal(r.Context(), tx, id, oid, payment.TakeInput{ID: in.ID, Method: "subscription", AmountCents: amt, Reference: "SUB-" + sid.String()[:8]}); err != nil {
		return nil, err
	}
	return map[string]any{"redeemed_cents": amt, "credits_left": credits - 1, "customer_pays_cents": due - amt}, nil
}

func (m *Module) cancelSub(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	sid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var merchant uuid.UUID
	var status string
	if err := tx.QueryRow(r.Context(), `SELECT merchant_id,status FROM subscriptions WHERE id=$1 AND customer_id=$2 FOR UPDATE`, sid, id.CustomerID).Scan(&merchant, &status); err != nil {
		return nil, httpx.NotFound("subscription")
	}
	if status == "cancelled" {
		return map[string]any{"ok": true}, nil
	}
	// Cancelling stops renewals; the current paid period stays usable until it ends (no pro-rata refund).
	if _, err := tx.Exec(r.Context(), `UPDATE subscriptions SET status='cancelled',cancelled_at=now(),next_charge_at=NULL WHERE id=$1`, sid); err != nil {
		return nil, err
	}
	_, err = tx.Exec(r.Context(), `INSERT INTO subscription_events(merchant_id,subscription_id,kind,memo) VALUES($1,$2,'cancel','customer cancelled')`, merchant, sid)
	return map[string]any{"ok": true, "note": "Your remaining meals can be used until the end of the paid period."}, err
}

// RestoreCredit gives a credit back when a subscription tender is refunded in full.
func RestoreCredit(ctx context.Context, tx pgx.Tx, merchant, paymentID uuid.UUID, amount int64) error {
	var sid uuid.UUID
	var orig int64
	err := tx.QueryRow(ctx, `SELECT subscription_id,amount_cents FROM subscription_events WHERE payment_id=$1 AND kind='redeem'`, paymentID).Scan(&sid, &orig)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var refunded int64
	if err := tx.QueryRow(ctx, `SELECT refunded_cents FROM payments WHERE id=$1`, paymentID).Scan(&refunded); err != nil {
		return err
	}
	if refunded < orig {
		return nil // partial refund: the credit stays used
	}
	var already bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM subscription_events WHERE payment_id=$1 AND kind='reverse')`, paymentID).Scan(&already); err != nil {
		return err
	}
	if already {
		return nil
	}
	if _, err := tx.Exec(ctx, `UPDATE subscriptions SET credits=credits+1 WHERE id=$1 AND status='active' AND period_end>now()`, sid); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `INSERT INTO subscription_events(merchant_id,subscription_id,kind,credits,order_id,payment_id,memo) VALUES($1,$2,'reverse',1,NULL,$3,'meal refunded')`, merchant, sid, paymentID)
	return err
}

// RenewDue charges due renewals (daily worker). Idempotent per period via the charge idempotency id.
func (m *Module) RenewDue(ctx context.Context) (renewed, failed int, err error) {
	type due struct {
		id, merchant uuid.UUID
		method       string
		price        int64
		meals, days  int
		attempts     int
		periodEnd    time.Time
	}
	var ds []due
	err = m.DB.PlatformTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT s.id,s.merchant_id,s.method,sp.price_cents,sp.meals_per_period,sp.period_days,s.failed_attempts,s.period_end
			FROM subscriptions s JOIN subscription_plans sp ON sp.id=s.plan_id WHERE s.status IN ('active','past_due') AND s.next_charge_at <= now() ORDER BY s.next_charge_at LIMIT 200 FOR UPDATE OF s SKIP LOCKED`)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var d due
			if err := rows.Scan(&d.id, &d.merchant, &d.method, &d.price, &d.meals, &d.days, &d.attempts, &d.periodEnd); err != nil {
				return err
			}
			ds = append(ds, d)
		}
		return rows.Err()
	})
	if err != nil {
		return
	}
	for _, d := range ds {
		// Idempotency id is unique per subscription period so a crashed run cannot double charge.
		key := uuid.NewSHA1(d.id, []byte(d.periodEnd.UTC().Format(time.RFC3339))).String()
		ref, cerr := m.Payments.Providers.ChargeOnline(ctx, d.method, d.price, key, "renewal")
		e := m.DB.Tenant(ctx, d.merchant, func(tx pgx.Tx) error {
			if cerr != nil {
				n := d.attempts + 1
				status := "past_due"
				if n >= 3 {
					status = "cancelled"
				}
				if _, err := tx.Exec(ctx, `UPDATE subscriptions SET failed_attempts=$2,status=$3,next_charge_at=CASE WHEN $3='cancelled' THEN NULL ELSE now()+interval '1 day' END WHERE id=$1`, d.id, n, status); err != nil {
					return err
				}
				_, err := tx.Exec(ctx, `INSERT INTO subscription_events(merchant_id,subscription_id,kind,memo) VALUES($1,$2,'fail',$3)`, d.merchant, d.id, cerr.Error())
				return err
			}
			start := d.periodEnd
			if start.Before(time.Now()) {
				start = time.Now()
			}
			end := start.AddDate(0, 0, d.days)
			// Unused credits do not roll over.
			if _, err := tx.Exec(ctx, `UPDATE subscriptions SET credits=$2,period_start=$3,period_end=$4,next_charge_at=$4,failed_attempts=0,status='active',payment_ref=$5 WHERE id=$1`, d.id, d.meals, start, end, ref); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO subscription_events(merchant_id,subscription_id,kind,credits,amount_cents,memo) VALUES($1,$2,'renew',$3,$4,$5)`, d.merchant, d.id, d.meals, d.price, ref); err != nil {
				return err
			}
			return payment.BookLedger(ctx, tx, d.merchant, "subscription_sale", d.method, d.price, "renewal "+d.id.String())
		})
		if e != nil {
			err = e
			continue
		}
		if cerr != nil {
			failed++
		} else {
			renewed++
		}
	}
	return
}

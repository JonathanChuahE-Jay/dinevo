// Package loyalty implements merchant-specific points, stamps, vouchers and referrals.
//
// Financial rules:
//   - points are earned only on fully paid orders and only on the amount actually paid
//     in money (points/voucher tenders earn nothing), once per order (unique index);
//   - refunds reverse earned points proportionally, never below zero;
//   - redemption is a real tender (method 'points') on the order, so it flows through the
//     payment/refund ledger and is auditable; each redemption is unique per payment;
//   - the loyalty ledger is append-only.
package loyalty

import (
	"context"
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
	"github.com/dinevo/restaurant-os/api/internal/notify"
	"github.com/dinevo/restaurant-os/api/internal/order"
	"github.com/dinevo/restaurant-os/api/internal/payment"
	"github.com/dinevo/restaurant-os/api/internal/web"
)

type Module struct {
	DB       *db.DB
	Orders   *order.Service
	Payments *payment.Service
}

type Program struct {
	Enabled                 bool    `json:"enabled"`
	PointsPerRM             float64 `json:"points_per_rm"`
	PointValueCents         float64 `json:"point_value_cents"`
	StampMinSpendCents      int64   `json:"stamp_min_spend_cents"`
	StampTarget             int     `json:"stamp_target"`
	StampRewardVoucherCents int64   `json:"stamp_reward_voucher_cents"`
	ReferralBonusPoints     int     `json:"referral_bonus_points"`
	PlatformRewards         bool    `json:"platform_rewards"`
}

func (m *Module) Routes(r chi.Router) {
	rt := web.Rt{R: r, D: m.DB}.With("loyalty")
	rt.Tenant("GET", "/loyalty/program", auth.PermMarketing, 200, m.getProgram)
	rt.Tenant("PUT", "/loyalty/program", auth.PermMarketing, 200, m.putProgram)
	rt.Tenant("GET", "/loyalty/members", auth.PermMarketing, 200, m.members)
	rt.Tenant("POST", "/loyalty/members/{id}/adjust", auth.PermMarketing, 200, m.adjust)
	rt.Tenant("GET", "/vouchers", auth.PermMarketing, 200, m.listVouchers)
	rt.Tenant("POST", "/vouchers", auth.PermMarketing, 201, m.createVoucher)
	rt.Tenant("PATCH", "/vouchers/{id}", auth.PermMarketing, 200, m.patchVoucher)
	// cashier: attach a customer to an order and redeem
	rt.Tenant("POST", "/orders/{id}/customer", auth.PermOrderCreate, 200, m.attachCustomer)
	rt.Tenant("POST", "/orders/{id}/redeem-points", auth.PermPaymentTake, 200, m.redeemPointsStaff)
	rt.Tenant("POST", "/orders/{id}/apply-voucher", auth.PermDiscount, 200, m.applyVoucherStaff)
	// customer
	rt.Customer("GET", "/customer/loyalty", 200, m.myAccounts)
	rt.Customer("GET", "/customer/vouchers", 200, m.myVouchers)
	rt.Customer("GET", "/customer/referral", 200, m.myReferral)
	rt.Customer("POST", "/customer/referral/claim", 200, m.claimReferral)
}

func (m *Module) loadProgram(ctx context.Context, tx pgx.Tx, merchant uuid.UUID) (Program, error) {
	var p Program
	err := tx.QueryRow(ctx, `SELECT enabled,points_per_rm::float8,point_value_cents::float8,stamp_min_spend_cents,stamp_target,stamp_reward_voucher_cents,referral_bonus_points,platform_rewards FROM loyalty_programs WHERE merchant_id=$1`, merchant).
		Scan(&p.Enabled, &p.PointsPerRM, &p.PointValueCents, &p.StampMinSpendCents, &p.StampTarget, &p.StampRewardVoucherCents, &p.ReferralBonusPoints, &p.PlatformRewards)
	if errors.Is(err, pgx.ErrNoRows) {
		return Program{PointsPerRM: 1, PointValueCents: 1}, nil
	}
	return p, err
}

func (m *Module) getProgram(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	return m.loadProgram(r.Context(), tx, id.MerchantID)
}

func (m *Module) putProgram(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	var in Program
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	if in.PointsPerRM < 0 || in.PointsPerRM > 100 || in.PointValueCents < 0 || in.PointValueCents > 1000 || in.StampTarget < 0 || in.StampTarget > 50 ||
		in.StampMinSpendCents < 0 || in.StampRewardVoucherCents < 0 || in.ReferralBonusPoints < 0 {
		return nil, httpx.BadRequest("invalid loyalty settings")
	}
	// Guard against a configuration that mints money: 1 RM spent must never redeem for more than 1 RM.
	if in.PointsPerRM*in.PointValueCents > 100 {
		return nil, httpx.BadRequest("points earned per RM are worth more than the RM spent; lower points_per_rm or point_value_cents")
	}
	_, err := tx.Exec(r.Context(), `INSERT INTO loyalty_programs(merchant_id,enabled,points_per_rm,point_value_cents,stamp_min_spend_cents,stamp_target,stamp_reward_voucher_cents,referral_bonus_points,platform_rewards)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT (merchant_id) DO UPDATE SET enabled=$2,points_per_rm=$3,point_value_cents=$4,stamp_min_spend_cents=$5,stamp_target=$6,stamp_reward_voucher_cents=$7,referral_bonus_points=$8,platform_rewards=$9`,
		id.MerchantID, in.Enabled, in.PointsPerRM, in.PointValueCents, in.StampMinSpendCents, in.StampTarget, in.StampRewardVoucherCents, in.ReferralBonusPoints, in.PlatformRewards)
	if err != nil {
		return nil, err
	}
	return in, audit.Log(r.Context(), tx, id, id.MerchantID, audit.Entry{Action: "loyalty.program", EntityType: "loyalty_program", EntityID: id.MerchantID.String(), After: in})
}

// account returns (creating if needed) the loyalty account for a customer at a merchant.
func account(ctx context.Context, tx pgx.Tx, merchant, customer uuid.UUID) (uuid.UUID, error) {
	var id uuid.UUID
	err := tx.QueryRow(ctx, `INSERT INTO loyalty_accounts(merchant_id,customer_id) VALUES($1,$2) ON CONFLICT (merchant_id,customer_id) DO UPDATE SET merchant_id=EXCLUDED.merchant_id RETURNING id`, merchant, customer).Scan(&id)
	return id, err
}

// ---- hooks (wired into the order service) ----

// OnPaid awards points/stamps once per order.
func (m *Module) OnPaid(ctx context.Context, tx pgx.Tx, merchant uuid.UUID, o *order.Order) error {
	if o.CustomerID == nil {
		return nil
	}
	p, err := m.loadProgram(ctx, tx, merchant)
	if err != nil || !p.Enabled {
		return err
	}
	// Earn on money actually paid (exclude points/voucher/gift-card tenders).
	var cash int64
	if err := tx.QueryRow(ctx, `SELECT coalesce(sum(amount_cents - refunded_cents),0) FROM payments WHERE order_id=$1 AND status='captured' AND method NOT IN ('points','voucher','gift_card','platform_points','subscription')`, o.ID).Scan(&cash); err != nil {
		return err
	}
	acct, err := account(ctx, tx, merchant, *o.CustomerID)
	if err != nil {
		return err
	}
	pts := int64(float64(cash) / 100 * p.PointsPerRM)
	if pts > 0 {
		tag, err := tx.Exec(ctx, `INSERT INTO loyalty_ledger(merchant_id,account_id,kind,points,order_id,memo) VALUES($1,$2,'earn',$3,$4,'order paid') ON CONFLICT DO NOTHING`, merchant, acct, pts, o.ID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() > 0 {
			if _, err := tx.Exec(ctx, `UPDATE loyalty_accounts SET points=points+$2, lifetime_spend_cents=lifetime_spend_cents+$3, last_order_at=now() WHERE id=$1`, acct, pts, cash); err != nil {
				return err
			}
		}
	}
	if p.StampTarget > 0 && cash >= p.StampMinSpendCents {
		tag, err := tx.Exec(ctx, `INSERT INTO loyalty_ledger(merchant_id,account_id,kind,points,stamps,order_id,memo) VALUES($1,$2,'stamp',0,1,$3,'stamp') ON CONFLICT DO NOTHING`, merchant, acct, o.ID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() > 0 {
			var stamps int
			if err := tx.QueryRow(ctx, `UPDATE loyalty_accounts SET stamps=stamps+1 WHERE id=$1 RETURNING stamps`, acct).Scan(&stamps); err != nil {
				return err
			}
			if stamps >= p.StampTarget {
				if _, err := tx.Exec(ctx, `UPDATE loyalty_accounts SET stamps=stamps-$2 WHERE id=$1`, acct, p.StampTarget); err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, `INSERT INTO loyalty_ledger(merchant_id,account_id,kind,points,stamps,order_id,memo) VALUES($1,$2,'stamp_reward',0,$3,$4,'card complete')`, merchant, acct, -p.StampTarget, o.ID); err != nil {
					return err
				}
				if p.StampRewardVoucherCents > 0 {
					if _, err := tx.Exec(ctx, `INSERT INTO vouchers(merchant_id,code,description,kind,value,max_uses,customer_id,expires_at) VALUES($1,$2,'Loyalty card reward','fixed',$3,1,$4,now()+interval '90 days')`,
						merchant, "STAMP-"+strings.ToUpper(strings.ReplaceAll(uuid.NewString()[:8], "-", "")), p.StampRewardVoucherCents, *o.CustomerID); err != nil {
						return err
					}
					mid := merchant
					_ = notify.EnqueueBest(ctx, tx, &mid, *o.CustomerID, "service", "loyalty.reward", map[string]any{"voucher_cents": p.StampRewardVoucherCents}, "stampreward-"+o.ID.String())
				}
			}
		}
	}
	// Referral bonus once the referred customer's first paid order lands.
	if p.ReferralBonusPoints > 0 {
		var referrer uuid.UUID
		var rewarded bool
		err := tx.QueryRow(ctx, `SELECT referrer_id,rewarded FROM referrals WHERE merchant_id=$1 AND referred_id=$2 FOR UPDATE`, merchant, *o.CustomerID).Scan(&referrer, &rewarded)
		if err == nil && !rewarded {
			ra, err := account(ctx, tx, merchant, referrer)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO loyalty_ledger(merchant_id,account_id,kind,points,order_id,memo) VALUES($1,$2,'referral',$3,NULL,'referral bonus')`, merchant, ra, p.ReferralBonusPoints); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE loyalty_accounts SET points=points+$2 WHERE id=$1`, ra, p.ReferralBonusPoints); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `UPDATE referrals SET rewarded=true WHERE merchant_id=$1 AND referred_id=$2`, merchant, *o.CustomerID); err != nil {
				return err
			}
		}
	}
	mid := merchant
	return notify.EnqueueBest(ctx, tx, &mid, *o.CustomerID, "service", "order.receipt", map[string]any{"order_id": o.ID, "total_cents": o.TotalCents}, "receipt-"+o.ID.String())
}

// OnRefund reverses earned points proportionally to the refunded share of money paid.
func (m *Module) OnRefund(ctx context.Context, tx pgx.Tx, merchant uuid.UUID, o *order.Order, refundCents int64) error {
	if o.CustomerID == nil {
		return nil
	}
	var acct uuid.UUID
	var earned int64
	err := tx.QueryRow(ctx, `SELECT l.account_id,l.points FROM loyalty_ledger l WHERE l.order_id=$1 AND l.kind='earn'`, o.ID).Scan(&acct, &earned)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	var cashPaid, alreadyReversed int64
	if err := tx.QueryRow(ctx, `SELECT coalesce(sum(amount_cents),0) FROM payments WHERE order_id=$1 AND status='captured' AND method NOT IN ('points','voucher','gift_card','platform_points','subscription')`, o.ID).Scan(&cashPaid); err != nil {
		return err
	}
	if err := tx.QueryRow(ctx, `SELECT coalesce(-sum(points),0) FROM loyalty_ledger WHERE order_id=$1 AND kind='reverse'`, o.ID).Scan(&alreadyReversed); err != nil {
		return err
	}
	if cashPaid == 0 {
		return nil
	}
	rev := earned * refundCents / cashPaid
	if rev+alreadyReversed > earned {
		rev = earned - alreadyReversed
	}
	if rev <= 0 {
		return nil
	}
	// Never drive a balance negative: take only what the member still has.
	var bal int64
	if err := tx.QueryRow(ctx, `SELECT points FROM loyalty_accounts WHERE id=$1 FOR UPDATE`, acct).Scan(&bal); err != nil {
		return err
	}
	if rev > bal {
		rev = bal
	}
	if rev == 0 {
		return nil
	}
	if _, err := tx.Exec(ctx, `INSERT INTO loyalty_ledger(merchant_id,account_id,kind,points,order_id,memo) VALUES($1,$2,'reverse',$3,$4,'refund')`, merchant, acct, -rev, o.ID); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `UPDATE loyalty_accounts SET points=points-$2 WHERE id=$1`, acct, rev)
	return err
}

// ---- staff endpoints ----

func (m *Module) members(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	// Merchants see only members' loyalty balances and display names, never contact details.
	rows, err := tx.Query(r.Context(), `SELECT a.id,a.customer_id,a.points,a.stamps,a.tier,a.lifetime_spend_cents,a.last_order_at FROM loyalty_accounts a ORDER BY a.lifetime_spend_cents DESC LIMIT 200`)
	if err != nil {
		return nil, err
	}
	type row struct {
		ID         uuid.UUID  `json:"id"`
		CustomerID uuid.UUID  `json:"customer_id"`
		Points     int64      `json:"points"`
		Stamps     int        `json:"stamps"`
		Tier       string     `json:"tier"`
		Lifetime   int64      `json:"lifetime_spend_cents"`
		LastOrder  *time.Time `json:"last_order_at"`
	}
	return web.Collect(rows, func(rs pgx.Rows) (row, error) {
		var x row
		err := rs.Scan(&x.ID, &x.CustomerID, &x.Points, &x.Stamps, &x.Tier, &x.Lifetime, &x.LastOrder)
		return x, err
	})
}

func (m *Module) adjust(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	aid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var in struct {
		Points int64  `json:"points"`
		Reason string `json:"reason"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	if in.Points == 0 || strings.TrimSpace(in.Reason) == "" || in.Points > 100000 || in.Points < -100000 {
		return nil, httpx.BadRequest("a non-zero points change (max 100000) and a reason are required")
	}
	var bal int64
	if err := tx.QueryRow(r.Context(), `SELECT points FROM loyalty_accounts WHERE id=$1 FOR UPDATE`, aid).Scan(&bal); err != nil {
		return nil, httpx.NotFound("member")
	}
	if bal+in.Points < 0 {
		return nil, httpx.Conflict("insufficient_points", "balance cannot go below zero")
	}
	if _, err := tx.Exec(r.Context(), `INSERT INTO loyalty_ledger(merchant_id,account_id,kind,points,memo) VALUES($1,$2,'adjust',$3,$4)`, id.MerchantID, aid, in.Points, in.Reason); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(r.Context(), `UPDATE loyalty_accounts SET points=points+$2 WHERE id=$1`, aid, in.Points); err != nil {
		return nil, err
	}
	return map[string]any{"points": bal + in.Points}, audit.Log(r.Context(), tx, id, id.MerchantID, audit.Entry{Action: "loyalty.adjust", EntityType: "loyalty_account", EntityID: aid.String(), Meta: map[string]any{"points": in.Points, "reason": in.Reason}})
}

// ---- vouchers ----

type Voucher struct {
	ID               uuid.UUID  `json:"id"`
	Code             string     `json:"code"`
	Description      string     `json:"description"`
	Kind             string     `json:"kind"`
	Value            int64      `json:"value"`
	MinSpendCents    int64      `json:"min_spend_cents"`
	MaxUses          *int       `json:"max_uses"`
	UsedCount        int        `json:"used_count"`
	PerCustomerLimit int        `json:"per_customer_limit"`
	CustomerID       *uuid.UUID `json:"customer_id,omitempty"`
	StartsAt         *time.Time `json:"starts_at"`
	ExpiresAt        *time.Time `json:"expires_at"`
	Active           bool       `json:"active"`
}

const vCols = `id,code,description,kind,value,min_spend_cents,max_uses,used_count,per_customer_limit,customer_id,starts_at,expires_at,active`

func scanVoucher(row pgx.Row) (Voucher, error) {
	var v Voucher
	err := row.Scan(&v.ID, &v.Code, &v.Description, &v.Kind, &v.Value, &v.MinSpendCents, &v.MaxUses, &v.UsedCount, &v.PerCustomerLimit, &v.CustomerID, &v.StartsAt, &v.ExpiresAt, &v.Active)
	return v, err
}

func (m *Module) listVouchers(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rows, err := tx.Query(r.Context(), `SELECT `+vCols+` FROM vouchers ORDER BY created_at DESC LIMIT 300`)
	if err != nil {
		return nil, err
	}
	return web.Collect(rows, func(rs pgx.Rows) (Voucher, error) { return scanVoucher(rs) })
}

func (m *Module) createVoucher(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	var in Voucher
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	in.Code = strings.ToUpper(strings.TrimSpace(in.Code))
	if in.Code == "" || len(in.Code) > 40 || (in.Kind != "percent" && in.Kind != "fixed") || in.Value <= 0 || (in.Kind == "percent" && in.Value > 10000) || in.MinSpendCents < 0 {
		return nil, httpx.BadRequest("code, kind (percent|fixed) and a positive value are required")
	}
	if in.PerCustomerLimit <= 0 {
		in.PerCustomerLimit = 1
	}
	v, err := scanVoucher(tx.QueryRow(r.Context(), `INSERT INTO vouchers(merchant_id,code,description,kind,value,min_spend_cents,max_uses,per_customer_limit,customer_id,starts_at,expires_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) RETURNING `+vCols, id.MerchantID, in.Code, in.Description, in.Kind, in.Value, in.MinSpendCents, in.MaxUses, in.PerCustomerLimit, in.CustomerID, in.StartsAt, in.ExpiresAt))
	if db.IsUnique(err) {
		return nil, httpx.Conflict("duplicate", "that voucher code already exists")
	}
	if err != nil {
		return nil, err
	}
	return v, audit.Log(r.Context(), tx, id, id.MerchantID, audit.Entry{Action: "voucher.create", EntityType: "voucher", EntityID: v.ID.String(), After: v})
}

func (m *Module) patchVoucher(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	vid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var in struct {
		Active *bool `json:"active"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	v, err := scanVoucher(tx.QueryRow(r.Context(), `UPDATE vouchers SET active=coalesce($2,active) WHERE id=$1 RETURNING `+vCols, vid, in.Active))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.NotFound("voucher")
	}
	return v, err
}

// ApplyVoucher validates a voucher for an order and records the redemption + order discount.
func (m *Module) ApplyVoucher(ctx context.Context, tx pgx.Tx, id *httpx.Identity, ord *order.Order, code string) (int64, error) {
	code = strings.ToUpper(strings.TrimSpace(code))
	v, err := scanVoucher(tx.QueryRow(ctx, `SELECT `+vCols+` FROM vouchers WHERE code=$1 FOR UPDATE`, code))
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, httpx.NotFound("voucher")
	}
	if err != nil {
		return 0, err
	}
	var already bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM voucher_redemptions WHERE order_id=$1)`, ord.ID).Scan(&already); err != nil {
		return 0, err
	}
	if already {
		return 0, httpx.Conflict("voucher_already_applied", "a voucher is already applied to this order")
	}
	now := time.Now()
	switch {
	case !v.Active:
		return 0, httpx.Conflict("voucher_inactive", "this voucher is not active")
	case v.StartsAt != nil && now.Before(*v.StartsAt):
		return 0, httpx.Conflict("voucher_not_started", "this voucher is not valid yet")
	case v.ExpiresAt != nil && now.After(*v.ExpiresAt):
		return 0, httpx.Conflict("voucher_expired", "this voucher has expired")
	case v.MaxUses != nil && v.UsedCount >= *v.MaxUses:
		return 0, httpx.Conflict("voucher_used_up", "this voucher has been fully used")
	case ord.SubtotalCents < v.MinSpendCents:
		return 0, httpx.Conflict("min_spend", "the order is below this voucher's minimum spend").With("min_spend_cents", v.MinSpendCents)
	case v.CustomerID != nil && (ord.CustomerID == nil || *ord.CustomerID != *v.CustomerID):
		return 0, httpx.Conflict("voucher_personal", "this voucher belongs to another customer")
	}
	if ord.CustomerID != nil {
		var used int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM voucher_redemptions WHERE voucher_id=$1 AND customer_id=$2`, v.ID, *ord.CustomerID).Scan(&used); err != nil {
			return 0, err
		}
		if used >= v.PerCustomerLimit {
			return 0, httpx.Conflict("voucher_limit", "you have already used this voucher")
		}
	}
	var pct int
	var fixed int64
	if v.Kind == "percent" {
		pct = int(v.Value)
	} else {
		fixed = v.Value
	}
	n, err := m.Orders.SetDiscount(ctx, tx, httpx.SystemIdentity(id.MerchantID, auth.PermDiscount), ord.ID, pct, fixed, "voucher "+v.Code)
	if err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO voucher_redemptions(merchant_id,voucher_id,customer_id,order_id,discount_cents) VALUES($1,$2,$3,$4,$5)`, id.MerchantID, v.ID, ord.CustomerID, ord.ID, n.DiscountCents); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, `UPDATE vouchers SET used_count=used_count+1 WHERE id=$1`, v.ID); err != nil {
		return 0, err
	}
	return n.DiscountCents, nil
}

func (m *Module) attachCustomer(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	oid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var in struct {
		CustomerID uuid.UUID `json:"customer_id"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	o, err := m.Orders.Get(r.Context(), tx, oid, true)
	if err != nil {
		return nil, err
	}
	if !id.CanBranch(o.BranchID) {
		return nil, httpx.Forbidden("no access to this branch")
	}
	if order.Terminal(o.Status) || o.PaidCents > 0 {
		return nil, httpx.Conflict("order_locked", "customer must be attached before payment")
	}
	// The customer table is global; confirm the customer exists via the platform pool.
	var ok bool
	if err := tx.QueryRow(r.Context(), `SELECT customer_active($1)`, in.CustomerID).Scan(&ok); err != nil || !ok {
		return nil, httpx.NotFound("customer")
	}
	if _, err := tx.Exec(r.Context(), `UPDATE orders SET customer_id=$2 WHERE id=$1`, oid, in.CustomerID); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true}, nil
}

func (m *Module) applyVoucherStaff(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	oid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var in struct {
		Code string `json:"code"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	o, err := m.Orders.Get(r.Context(), tx, oid, true)
	if err != nil {
		return nil, err
	}
	if !id.CanBranch(o.BranchID) {
		return nil, httpx.Forbidden("no access to this branch")
	}
	d, err := m.ApplyVoucher(r.Context(), tx, id, o, in.Code)
	if err != nil {
		return nil, err
	}
	return map[string]any{"discount_cents": d}, nil
}

// RedeemPoints turns points into a tender on the order. points<=0 means "as many as useful".
func (m *Module) RedeemPoints(ctx context.Context, tx pgx.Tx, id *httpx.Identity, ord *order.Order, points int64, paymentID uuid.UUID) (int64, error) {
	if ord.CustomerID == nil {
		return 0, httpx.Conflict("no_customer", "attach a customer to the order first")
	}
	p, err := m.loadProgram(ctx, tx, id.MerchantID)
	if err != nil {
		return 0, err
	}
	if !p.Enabled || p.PointValueCents <= 0 {
		return 0, httpx.Conflict("loyalty_off", "points redemption is not available")
	}
	acct, err := account(ctx, tx, id.MerchantID, *ord.CustomerID)
	if err != nil {
		return 0, err
	}
	var bal int64
	if err := tx.QueryRow(ctx, `SELECT points FROM loyalty_accounts WHERE id=$1 FOR UPDATE`, acct).Scan(&bal); err != nil {
		return 0, err
	}
	balance := ord.TotalCents - (ord.PaidCents - ord.RefundedCents)
	maxPts := int64(float64(balance) / p.PointValueCents)
	if points <= 0 || points > maxPts {
		points = maxPts
	}
	if points > bal {
		points = bal
	}
	value := int64(float64(points) * p.PointValueCents)
	if points <= 0 || value <= 0 {
		return 0, httpx.Conflict("nothing_to_redeem", "no points available to redeem on this order")
	}
	// Idempotent per payment id: the ledger unique index makes replays harmless.
	tag, err := tx.Exec(ctx, `INSERT INTO loyalty_ledger(merchant_id,account_id,kind,points,order_id,payment_id,memo) VALUES($1,$2,'redeem',$3,$4,$5,'redeemed on order') ON CONFLICT DO NOTHING`, id.MerchantID, acct, -points, ord.ID, paymentID)
	if err != nil {
		return 0, err
	}
	if tag.RowsAffected() == 0 {
		return value, nil
	}
	if _, err := tx.Exec(ctx, `UPDATE loyalty_accounts SET points=points-$2 WHERE id=$1`, acct, points); err != nil {
		return 0, err
	}
	if _, _, err := m.Payments.TakeInternal(ctx, tx, id, ord.ID, payment.TakeInput{ID: paymentID, Method: "points", AmountCents: value, Reference: "points"}); err != nil {
		return 0, err
	}
	return value, nil
}

func (m *Module) redeemPointsStaff(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	oid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var in struct {
		ID     uuid.UUID `json:"id"`
		Points int64     `json:"points"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	if in.ID == uuid.Nil {
		return nil, httpx.BadRequest("redemption id (client generated uuid) is required")
	}
	o, err := m.Orders.Get(r.Context(), tx, oid, true)
	if err != nil {
		return nil, err
	}
	if !id.CanBranch(o.BranchID) {
		return nil, httpx.Forbidden("no access to this branch")
	}
	v, err := m.RedeemPoints(r.Context(), tx, id, o, in.Points, in.ID)
	return map[string]any{"value_cents": v}, err
}

// ---- customer endpoints (platform tx; filter by customer id) ----

func (m *Module) myAccounts(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rows, err := tx.Query(r.Context(), `SELECT a.merchant_id,mc.name,a.points,a.stamps,a.tier,coalesce(p.stamp_target,0),coalesce(p.point_value_cents,1)::float8
		FROM loyalty_accounts a JOIN merchants mc ON mc.id=a.merchant_id LEFT JOIN loyalty_programs p ON p.merchant_id=a.merchant_id WHERE a.customer_id=$1 ORDER BY a.last_order_at DESC NULLS LAST`, id.CustomerID)
	if err != nil {
		return nil, err
	}
	type row struct {
		MerchantID  uuid.UUID `json:"merchant_id"`
		Restaurant  string    `json:"restaurant"`
		Points      int64     `json:"points"`
		Stamps      int       `json:"stamps"`
		Tier        string    `json:"tier"`
		StampTarget int       `json:"stamp_target"`
		PointValue  float64   `json:"point_value_cents"`
	}
	return web.Collect(rows, func(rs pgx.Rows) (row, error) {
		var x row
		err := rs.Scan(&x.MerchantID, &x.Restaurant, &x.Points, &x.Stamps, &x.Tier, &x.StampTarget, &x.PointValue)
		return x, err
	})
}

func (m *Module) myVouchers(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rows, err := tx.Query(r.Context(), `SELECT v.code,v.description,v.kind,v.value,v.min_spend_cents,v.expires_at,mc.name FROM vouchers v JOIN merchants mc ON mc.id=v.merchant_id
		WHERE v.customer_id=$1 AND v.active AND (v.expires_at IS NULL OR v.expires_at>now()) AND (v.max_uses IS NULL OR v.used_count<v.max_uses) ORDER BY v.expires_at NULLS LAST`, id.CustomerID)
	if err != nil {
		return nil, err
	}
	type row struct {
		Code, Description, Kind string
		Value, MinSpend         int64
		ExpiresAt               *time.Time
		Restaurant              string
	}
	type out struct {
		Code        string     `json:"code"`
		Description string     `json:"description"`
		Kind        string     `json:"kind"`
		Value       int64      `json:"value"`
		MinSpend    int64      `json:"min_spend_cents"`
		ExpiresAt   *time.Time `json:"expires_at"`
		Restaurant  string     `json:"restaurant"`
	}
	return web.Collect(rows, func(rs pgx.Rows) (out, error) {
		var x out
		err := rs.Scan(&x.Code, &x.Description, &x.Kind, &x.Value, &x.MinSpend, &x.ExpiresAt, &x.Restaurant)
		return x, err
	})
}

func (m *Module) myReferral(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	var code string
	err := tx.QueryRow(r.Context(), `SELECT referral_code FROM customers WHERE id=$1`, id.CustomerID).Scan(&code)
	return map[string]any{"code": code}, err
}

// claimReferral links a new customer to the referrer for one merchant (reward is paid on first paid order).
func (m *Module) claimReferral(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	var in struct {
		Code       string    `json:"code"`
		MerchantID uuid.UUID `json:"merchant_id"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	var referrer uuid.UUID
	if err := tx.QueryRow(r.Context(), `SELECT id FROM customers WHERE referral_code=$1 AND status='active'`, strings.TrimSpace(in.Code)).Scan(&referrer); err != nil {
		return nil, httpx.NotFound("referral code")
	}
	if referrer == id.CustomerID {
		return nil, httpx.BadRequest("you cannot refer yourself")
	}
	// Only brand-new customers (no prior orders anywhere) can be referred.
	var hasOrders bool
	if err := tx.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM orders WHERE customer_id=$1)`, id.CustomerID).Scan(&hasOrders); err != nil {
		return nil, err
	}
	if hasOrders {
		return nil, httpx.Conflict("not_new", "referrals are only for new customers")
	}
	_, err := tx.Exec(r.Context(), `INSERT INTO referrals(merchant_id,referrer_id,referred_id) VALUES($1,$2,$3)`, in.MerchantID, referrer, id.CustomerID)
	if db.IsUnique(err) {
		return nil, httpx.Conflict("already_referred", "you already used a referral code here")
	}
	if db.IsFK(err) {
		return nil, httpx.NotFound("restaurant")
	}
	return map[string]any{"ok": true}, err
}

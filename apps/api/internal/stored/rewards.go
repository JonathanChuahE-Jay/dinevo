package stored

import (
	"context"
	"net/http"
	"strings"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/dinevo/restaurant-os/api/internal/audit"
	"github.com/dinevo/restaurant-os/api/internal/auth"
	"github.com/dinevo/restaurant-os/api/internal/httpx"
	"github.com/dinevo/restaurant-os/api/internal/order"
	"github.com/dinevo/restaurant-os/api/internal/payment"
	"github.com/dinevo/restaurant-os/api/internal/web"
)

// Platform-wide rewards. A customer earns "platform points" at participating restaurants
// (loyalty_programs.platform_rewards) and can spend them at ANY participating restaurant.
//
// Who pays: points remember their ISSUER. When redeemed at a different restaurant, the redeemer
// gives the customer a discount (tender 'platform_points') and records a reward_cross row: the
// issuer owes the redeemer that value. Settlements net these amounts (credit for redeemers, debit
// for issuers). Points are only spent from the issuers' balances oldest-issuer-first and the
// platform never creates value out of thin air: earn rate x point value is capped at 100% of spend.

func (m *Module) RewardRoutes(r chi.Router) {
	rt := web.Rt{R: r, D: m.DB}
	rt.Customer("GET", "/customer/platform-points", 200, m.myPoints)
	rt.Tenant("POST", "/orders/{id}/redeem-platform-points", auth.PermPaymentTake, 200, m.redeemStaff2)
	rt.Admin("GET", "/admin/rewards", 200, m.adminRewards)
	rt.Admin("PUT", "/admin/rewards", 200, m.adminSetRewards)
}

type RewardSettings struct {
	PointsPerRM     float64 `json:"points_per_rm"`
	PointValueCents float64 `json:"point_value_cents"`
}

func (m *Module) adminRewards(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	var s RewardSettings
	err := tx.QueryRow(r.Context(), `SELECT points_per_rm::float8,point_value_cents::float8 FROM platform_settings`).Scan(&s.PointsPerRM, &s.PointValueCents)
	if err != nil {
		return nil, err
	}
	var owed []map[string]any
	rows, err := tx.Query(r.Context(), `SELECT issuer_merchant_id,redeemer_merchant_id,sum(value_cents) FROM reward_cross WHERE settlement_id IS NULL GROUP BY 1,2`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var a, b uuid.UUID
		var v int64
		if err := rows.Scan(&a, &b, &v); err != nil {
			rows.Close()
			return nil, err
		}
		owed = append(owed, map[string]any{"issuer": a, "redeemer": b, "unsettled_cents": v})
	}
	rows.Close()
	if owed == nil {
		owed = []map[string]any{}
	}
	return map[string]any{"settings": s, "unsettled": owed}, nil
}

func (m *Module) adminSetRewards(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	var in RewardSettings
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	if in.PointsPerRM < 0 || in.PointValueCents < 0 || in.PointsPerRM*in.PointValueCents > 100 {
		return nil, httpx.BadRequest("points earned per RM must never be worth more than the RM spent")
	}
	if _, err := tx.Exec(r.Context(), `UPDATE platform_settings SET points_per_rm=$1,point_value_cents=$2`, in.PointsPerRM, in.PointValueCents); err != nil {
		return nil, err
	}
	return in, audit.Log(r.Context(), tx, id, uuid.Nil, audit.Entry{Action: "admin.rewards.settings", EntityType: "platform", EntityID: "rewards", After: in})
}

// EarnPlatform credits points for a paid order at a participating restaurant (definer function does the work).
func EarnPlatform(ctx context.Context, tx pgx.Tx, merchant uuid.UUID, o *order.Order) error {
	if o.CustomerID == nil {
		return nil
	}
	var money int64
	if err := tx.QueryRow(ctx, `SELECT coalesce(sum(amount_cents-refunded_cents),0) FROM payments WHERE order_id=$1 AND status='captured' AND method NOT IN ('points','voucher','gift_card','platform_points','subscription')`, o.ID).Scan(&money); err != nil {
		return err
	}
	var pts int64
	return tx.QueryRow(ctx, `SELECT platform_earn($1,$2,$3,$4)`, merchant, *o.CustomerID, o.ID, money).Scan(&pts)
}

func (m *Module) myPoints(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	var v float64
	if err := tx.QueryRow(r.Context(), `SELECT point_value_cents::float8 FROM platform_settings`).Scan(&v); err != nil {
		return nil, err
	}
	var total int64
	if err := tx.QueryRow(r.Context(), `SELECT coalesce(sum(points),0) FROM platform_points WHERE customer_id=$1`, id.CustomerID).Scan(&total); err != nil {
		return nil, err
	}
	return map[string]any{"points": total, "value_cents": int64(float64(total) * v), "point_value_cents": v}, nil
}

// RedeemPlatform spends a customer's platform points on an order at a participating restaurant.
func (m *Module) RedeemPlatform(ctx context.Context, tx pgx.Tx, id *httpx.Identity, ord *order.Order, points int64, paymentID uuid.UUID) (int64, error) {
	if ord.CustomerID == nil {
		return 0, httpx.Conflict("no_customer", "attach a customer to the order first")
	}
	due := ord.TotalCents - (ord.PaidCents - ord.RefundedCents)
	var value int64
	if err := tx.QueryRow(ctx, `SELECT platform_redeem($1,$2,$3,$4,$5,$6)`, id.MerchantID, *ord.CustomerID, ord.ID, paymentID, points, due).Scan(&value); err != nil {
		if strings.Contains(err.Error(), "not_participating") {
			return 0, httpx.Conflict("not_participating", "this restaurant does not accept platform points")
		}
		return 0, err
	}
	if value <= 0 {
		return 0, httpx.Conflict("nothing_to_redeem", "no platform points available for this order")
	}
	// Replays find the tender already booked; TakeInput is idempotent on the payment id.
	if _, _, err := m.Payments.TakeInternal(ctx, tx, id, ord.ID, payment.TakeInput{ID: paymentID, Method: "platform_points", AmountCents: value, Reference: "PP"}); err != nil {
		return 0, err
	}
	return value, nil
}

func (m *Module) redeemStaff2(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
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
	v, err := m.RedeemPlatform(ctx(r), tx, id, o, in.Points, in.ID)
	return map[string]any{"value_cents": v}, err
}

func ctx(r *http.Request) context.Context { return r.Context() }

// RestorePlatform reverses platform-point redemptions when the platform_points tender is refunded.
func RestorePlatform(c context.Context, tx pgx.Tx, merchant, paymentID uuid.UUID, amount int64) error {
	_, err := tx.Exec(c, `SELECT platform_restore($1,$2,$3)`, merchant, paymentID, amount)
	return err
}

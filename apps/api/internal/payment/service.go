package payment

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/dinevo/restaurant-os/api/internal/audit"
	"github.com/dinevo/restaurant-os/api/internal/auth"
	"github.com/dinevo/restaurant-os/api/internal/db"
	"github.com/dinevo/restaurant-os/api/internal/httpx"
	"github.com/dinevo/restaurant-os/api/internal/order"
)

type Service struct {
	DB        *db.DB
	Orders    *order.Service
	Providers *Registry
	// OnInternalRefund restores the value of a refunded non-gateway tender (points, gift card,
	// subscription credit). It runs in the refund transaction; an error aborts the refund.
	OnInternalRefund func(ctx context.Context, tx pgx.Tx, merchant uuid.UUID, method string, paymentID uuid.UUID, amountCents int64) error
}

type Payment struct {
	ID            uuid.UUID  `json:"id"`
	OrderID       uuid.UUID  `json:"order_id"`
	Method        string     `json:"method"`
	Provider      string     `json:"provider"`
	ProviderRef   string     `json:"provider_ref"`
	AmountCents   int64      `json:"amount_cents"`
	TenderedCents *int64     `json:"tendered_cents,omitempty"`
	ChangeCents   int64      `json:"change_cents"`
	RefundedCents int64      `json:"refunded_cents"`
	Status        string     `json:"status"`
	Failure       string     `json:"failure_reason,omitempty"`
	CreatedAt     time.Time  `json:"created_at"`
	CapturedAt    *time.Time `json:"captured_at,omitempty"`
}

const payCols = `id,order_id,method,provider,provider_ref,amount_cents,tendered_cents,change_cents,refunded_cents,status,failure_reason,created_at,captured_at`

func scanPayment(row pgx.Row) (Payment, error) {
	var p Payment
	err := row.Scan(&p.ID, &p.OrderID, &p.Method, &p.Provider, &p.ProviderRef, &p.AmountCents, &p.TenderedCents, &p.ChangeCents, &p.RefundedCents, &p.Status, &p.Failure, &p.CreatedAt, &p.CapturedAt)
	return p, err
}

type TakeInput struct {
	ID            uuid.UUID `json:"id"`
	Method        string    `json:"method"`
	AmountCents   int64     `json:"amount_cents"`
	TenderedCents *int64    `json:"tendered_cents"`
	Reference     string    `json:"reference"`
}

// currentShift finds the shift to book against: the actor's open shift at the
// branch, else the order's own shift.
func currentShift(ctx context.Context, tx pgx.Tx, branch uuid.UUID, membership uuid.UUID, orderShift *uuid.UUID) *uuid.UUID {
	var sid uuid.UUID
	if err := tx.QueryRow(ctx, `SELECT id FROM shifts WHERE branch_id=$1 AND opened_by=$2 AND status='open'`, branch, membership).Scan(&sid); err == nil {
		return &sid
	}
	return orderShift
}

// Take records a payment against an order. Safe to retry: the payment id is
// client generated, and a repeat returns the stored result. Offline replays
// accept money that was physically taken even if it now exceeds the balance
// (the order is flagged for review instead of rejecting the cash).
func (s *Service) Take(ctx context.Context, tx pgx.Tx, id *httpx.Identity, orderID uuid.UUID, in TakeInput, offline bool) (*Payment, *order.Order, error) {
	if InternalMethods[in.Method] {
		return nil, nil, httpx.BadRequest("unknown payment method")
	}
	return s.take(ctx, tx, id, orderID, in, offline)
}

// TakeInternal books a points/voucher/gift-card tender. Trusted callers only.
func (s *Service) TakeInternal(ctx context.Context, tx pgx.Tx, id *httpx.Identity, orderID uuid.UUID, in TakeInput) (*Payment, *order.Order, error) {
	if !InternalMethods[in.Method] {
		return nil, nil, httpx.BadRequest("not an internal tender")
	}
	return s.take(ctx, tx, id, orderID, in, false)
}

func (s *Service) take(ctx context.Context, tx pgx.Tx, id *httpx.Identity, orderID uuid.UUID, in TakeInput, offline bool) (*Payment, *order.Order, error) {
	if !id.Can(auth.PermPaymentTake) {
		return nil, nil, httpx.Forbidden("missing permission payment.take")
	}
	if in.ID == uuid.Nil {
		return nil, nil, httpx.BadRequest("payment id (client generated uuid) is required")
	}
	if !Methods[in.Method] && !InternalMethods[in.Method] {
		return nil, nil, httpx.BadRequest("unknown payment method")
	}
	if in.AmountCents <= 0 {
		return nil, nil, httpx.BadRequest("amount_cents must be positive")
	}
	o, err := s.Orders.Get(ctx, tx, orderID, true) // row lock serialises concurrent payments
	if err != nil {
		return nil, nil, err
	}
	if !id.CanBranch(o.BranchID) {
		return nil, nil, httpx.Forbidden("no access to this branch")
	}
	// Replay?
	existing, err := scanPayment(tx.QueryRow(ctx, `SELECT `+payCols+` FROM payments WHERE id=$1`, in.ID))
	if err == nil {
		if existing.OrderID != orderID {
			return nil, nil, httpx.Conflict("payment_id_reused", "payment id already used for another order")
		}
		return &existing, o, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, err
	}
	if o.Status == order.StDraft || order.Terminal(o.Status) {
		return nil, nil, httpx.Conflict("order_not_payable", "order is "+o.Status)
	}
	balance := o.TotalCents - (o.PaidCents - o.RefundedCents)
	review := false
	if in.AmountCents > balance {
		if !offline {
			return nil, nil, httpx.Conflict("overpayment", "amount exceeds the balance due").With("balance_cents", balance)
		}
		review = true
	}
	var change int64
	if in.Method == "cash" {
		if in.TenderedCents != nil {
			if *in.TenderedCents < in.AmountCents {
				return nil, nil, httpx.BadRequest("tendered cash is less than the amount")
			}
			change = *in.TenderedCents - in.AmountCents
		}
	} else {
		in.TenderedCents = nil
	}
	prov := s.Providers.For(in.Method)
	res, perr := prov.Charge(ctx, ChargeRequest{PaymentID: in.ID.String(), Method: in.Method, AmountCents: in.AmountCents, Reference: strings.TrimSpace(in.Reference)})
	if perr != nil {
		return nil, nil, httpx.Err(502, "provider_unavailable", "payment provider is unavailable; nothing was charged")
	}
	shift := currentShift(ctx, tx, o.BranchID, id.MembershipID, nil)
	status := "captured"
	if !res.Captured {
		status = "failed"
	}
	var capturedAt any
	if res.Captured {
		capturedAt = time.Now()
	}
	_, err = tx.Exec(ctx, `INSERT INTO payments(id,merchant_id,branch_id,order_id,shift_id,method,provider,provider_ref,amount_cents,tendered_cents,change_cents,status,failure_reason,created_by,captured_at)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`,
		in.ID, id.MerchantID, o.BranchID, orderID, shift, in.Method, prov.Name(), res.ProviderRef, in.AmountCents, in.TenderedCents, change, status, res.Failure, httpx.MemberOrNil(id), capturedAt)
	if db.IsUnique(err) {
		return nil, nil, httpx.Conflict("duplicate_payment", "payment id already exists")
	}
	if err != nil {
		return nil, nil, err
	}
	if res.Captured {
		if _, err := tx.Exec(ctx, `INSERT INTO ledger_entries(merchant_id,branch_id,shift_id,order_id,payment_id,entry_type,method,amount_cents,currency,created_by)
			VALUES($1,$2,$3,$4,$5,'payment',$6,$7,$8,$9)`, id.MerchantID, o.BranchID, shift, orderID, in.ID, in.Method, in.AmountCents, o.Currency, httpx.MemberOrNil(id)); err != nil {
			return nil, nil, err
		}
		if _, err := tx.Exec(ctx, `UPDATE orders SET paid_cents=paid_cents+$2, needs_review=needs_review OR $3, version=version+1 WHERE id=$1`, orderID, in.AmountCents, review); err != nil {
			return nil, nil, err
		}
		if err := s.Orders.AfterPayment(ctx, tx, id, orderID); err != nil {
			return nil, nil, err
		}
	}
	p, err := scanPayment(tx.QueryRow(ctx, `SELECT `+payCols+` FROM payments WHERE id=$1`, in.ID))
	if err != nil {
		return nil, nil, err
	}
	o, err = s.Orders.Get(ctx, tx, orderID, false)
	return &p, o, err
}

type RefundInput struct {
	ID          uuid.UUID `json:"id"`
	AmountCents int64     `json:"amount_cents"`
	Reason      string    `json:"reason"`
}

type Refund struct {
	ID          uuid.UUID `json:"id"`
	PaymentID   uuid.UUID `json:"payment_id"`
	OrderID     uuid.UUID `json:"order_id"`
	AmountCents int64     `json:"amount_cents"`
	Reason      string    `json:"reason"`
	CreatedAt   time.Time `json:"created_at"`
}

// RefundPayment refunds part or all of a captured payment. Requires
// payment.refund and a reason; idempotent on the refund id.
func (s *Service) RefundPayment(ctx context.Context, tx pgx.Tx, id *httpx.Identity, paymentID uuid.UUID, in RefundInput) (*Refund, *order.Order, error) {
	if !id.Can(auth.PermPaymentRefund) {
		return nil, nil, httpx.Forbidden("missing permission payment.refund")
	}
	if in.ID == uuid.Nil {
		return nil, nil, httpx.BadRequest("refund id (client generated uuid) is required")
	}
	if strings.TrimSpace(in.Reason) == "" {
		return nil, nil, httpx.BadRequest("a reason is required")
	}
	if in.AmountCents <= 0 {
		return nil, nil, httpx.BadRequest("amount_cents must be positive")
	}
	var orderID uuid.UUID
	if err := tx.QueryRow(ctx, `SELECT order_id FROM payments WHERE id=$1`, paymentID).Scan(&orderID); err != nil {
		return nil, nil, httpx.NotFound("payment")
	}
	o, err := s.Orders.Get(ctx, tx, orderID, true)
	if err != nil {
		return nil, nil, err
	}
	if !id.CanBranch(o.BranchID) {
		return nil, nil, httpx.Forbidden("no access to this branch")
	}
	var ex Refund
	err = tx.QueryRow(ctx, `SELECT id,payment_id,order_id,amount_cents,reason,created_at FROM refunds WHERE id=$1`, in.ID).Scan(&ex.ID, &ex.PaymentID, &ex.OrderID, &ex.AmountCents, &ex.Reason, &ex.CreatedAt)
	if err == nil {
		if ex.PaymentID != paymentID {
			return nil, nil, httpx.Conflict("refund_id_reused", "refund id already used")
		}
		return &ex, o, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, err
	}
	var method, providerName, providerRef, status string
	var amount, refunded int64
	if err := tx.QueryRow(ctx, `SELECT method,provider,provider_ref,status,amount_cents,refunded_cents FROM payments WHERE id=$1 FOR UPDATE`, paymentID).
		Scan(&method, &providerName, &providerRef, &status, &amount, &refunded); err != nil {
		return nil, nil, err
	}
	if status != "captured" {
		return nil, nil, httpx.Conflict("not_refundable", "payment was not captured")
	}
	if in.AmountCents > amount-refunded {
		return nil, nil, httpx.Conflict("refund_too_large", "refund exceeds the remaining refundable amount").With("refundable_cents", amount-refunded)
	}
	prov := s.Providers.For(method)
	pref, perr := prov.Refund(ctx, RefundRequest{PaymentID: paymentID.String(), RefundID: in.ID.String(), ProviderRef: providerRef, AmountCents: in.AmountCents})
	if perr != nil {
		return nil, nil, httpx.Err(502, "provider_unavailable", "payment provider is unavailable; nothing was refunded")
	}
	shift := currentShift(ctx, tx, o.BranchID, id.MembershipID, nil)
	if _, err := tx.Exec(ctx, `INSERT INTO refunds(id,merchant_id,payment_id,order_id,shift_id,amount_cents,reason,provider_ref,created_by) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		in.ID, id.MerchantID, paymentID, orderID, shift, in.AmountCents, in.Reason, pref, httpx.MemberOrNil(id)); err != nil {
		return nil, nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE payments SET refunded_cents=refunded_cents+$2 WHERE id=$1`, paymentID, in.AmountCents); err != nil {
		return nil, nil, err
	}
	if InternalMethods[method] && s.OnInternalRefund != nil {
		if err := s.OnInternalRefund(ctx, tx, id.MerchantID, method, paymentID, in.AmountCents); err != nil {
			return nil, nil, err
		}
	}
	if _, err := tx.Exec(ctx, `INSERT INTO ledger_entries(merchant_id,branch_id,shift_id,order_id,payment_id,refund_id,entry_type,method,amount_cents,currency,memo,created_by)
		VALUES($1,$2,$3,$4,$5,$6,'refund',$7,$8,$9,$10,$11)`, id.MerchantID, o.BranchID, shift, orderID, paymentID, in.ID, method, -in.AmountCents, o.Currency, in.Reason, httpx.MemberOrNil(id)); err != nil {
		return nil, nil, err
	}
	if _, err := tx.Exec(ctx, `UPDATE orders SET refunded_cents=refunded_cents+$2, version=version+1 WHERE id=$1`, orderID, in.AmountCents); err != nil {
		return nil, nil, err
	}
	if err := audit.Log(ctx, tx, id, id.MerchantID, audit.Entry{Action: "payment.refund", EntityType: "payment", EntityID: paymentID.String(),
		Meta: map[string]any{"refund_id": in.ID, "order_id": orderID, "amount_cents": in.AmountCents, "reason": in.Reason, "method": method}}); err != nil {
		return nil, nil, err
	}
	if s.Orders.Hooks != nil && s.Orders.Hooks.OnRefund != nil {
		ro, err := s.Orders.Get(ctx, tx, orderID, false)
		if err != nil {
			return nil, nil, err
		}
		if err := s.Orders.Hooks.OnRefund(ctx, tx, id.MerchantID, ro, in.AmountCents); err != nil {
			return nil, nil, err
		}
	}
	if err := s.Orders.AfterPayment(ctx, tx, id, orderID); err != nil {
		return nil, nil, err
	}
	out := Refund{ID: in.ID, PaymentID: paymentID, OrderID: orderID, AmountCents: in.AmountCents, Reason: in.Reason, CreatedAt: time.Now()}
	o, err = s.Orders.Get(ctx, tx, orderID, false)
	return &out, o, err
}

func (s *Service) ListForOrder(ctx context.Context, tx pgx.Tx, orderID uuid.UUID) ([]Payment, error) {
	rows, err := tx.Query(ctx, `SELECT `+payCols+` FROM payments WHERE order_id=$1 ORDER BY created_at`, orderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Payment{}
	for rows.Next() {
		p, err := scanPayment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

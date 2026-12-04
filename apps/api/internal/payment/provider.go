// Package payment takes payments and refunds behind a swappable provider
// interface, and books every movement of money into the append-only ledger.
package payment

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/dinevo/restaurant-os/api/internal/httpx"
)

// Method values accepted by the API.
var Methods = map[string]bool{"cash": true, "card": true, "duitnow_qr": true, "ewallet": true, "fpx": true, "other": true}

// InternalMethods are tenders created only by trusted server flows (loyalty points,
// vouchers, gift cards). They can never be submitted through the public payment API.
var InternalMethods = map[string]bool{"points": true, "voucher": true, "gift_card": true, "platform_points": true, "subscription": true}

// OnlineMethods are the methods a customer may pay with through a real gateway.
var OnlineMethods = map[string]bool{"card": true, "duitnow_qr": true, "ewallet": true, "fpx": true}

type ChargeRequest struct {
	PaymentID   string
	Method      string
	AmountCents int64
	Reference   string // customer-facing/terminal reference supplied by the cashier
}

type ChargeResult struct {
	Captured    bool
	ProviderRef string
	Failure     string
}

type RefundRequest struct {
	PaymentID   string
	RefundID    string
	ProviderRef string
	AmountCents int64
}

// Provider is implemented per payment gateway. Real Malaysian providers
// (DuitNow QR, FPX, card/e-wallet acquirers) plug in here once eligibility
// and commercial terms are confirmed; see docs/integrations.md.
type Provider interface {
	Name() string
	Charge(ctx context.Context, r ChargeRequest) (ChargeResult, error)
	Refund(ctx context.Context, r RefundRequest) (string, error)
}

// Manual records money that was handled outside the system (cash, or an
// external terminal the cashier confirmed by hand).
type Manual struct{}

func (Manual) Name() string { return "manual" }
func (Manual) Charge(_ context.Context, r ChargeRequest) (ChargeResult, error) {
	return ChargeResult{Captured: true, ProviderRef: r.Reference}, nil
}
func (Manual) Refund(_ context.Context, r RefundRequest) (string, error) { return r.ProviderRef, nil }

// Mock is the test gateway: reference "decline" is declined, "error" simulates
// a provider outage, everything else is captured.
type Mock struct{}

func (Mock) Name() string { return "mock" }
func (Mock) Charge(_ context.Context, r ChargeRequest) (ChargeResult, error) {
	switch r.Reference {
	case "decline":
		return ChargeResult{Failure: "card declined"}, nil
	case "error":
		return ChargeResult{}, fmt.Errorf("mock provider unavailable")
	}
	return ChargeResult{Captured: true, ProviderRef: "mock_" + r.PaymentID[:8]}, nil
}
func (Mock) Refund(_ context.Context, r RefundRequest) (string, error) {
	return "mockrf_" + r.RefundID[:8], nil
}

// Registry maps a payment method to a provider.
type Registry struct {
	byMethod map[string]Provider
}

func DefaultRegistry(useMock bool) *Registry {
	r := &Registry{byMethod: map[string]Provider{}}
	for m := range Methods {
		r.byMethod[m] = Manual{}
	}
	if useMock {
		for _, m := range []string{"card", "duitnow_qr", "ewallet", "fpx"} {
			r.byMethod[m] = Mock{}
		}
	}
	return r
}

func (r *Registry) For(method string) Provider {
	if InternalMethods[method] {
		return Internal{}
	}
	return r.byMethod[method]
}

// IsGateway reports whether the method is backed by a real/mock gateway (not a
// cashier's manual confirmation). Customer-initiated payments require this, so a
// customer can never "pay" by a method nobody verified.
func (r *Registry) IsGateway(method string) bool {
	p := r.byMethod[method]
	if p == nil {
		return false
	}
	_, manual := p.(Manual)
	return !manual
}

// Register installs a provider for methods (e.g. a live DuitNow/FPX gateway).
func (r *Registry) Register(p Provider, methods ...string) {
	for _, m := range methods {
		r.byMethod[m] = p
	}
}

// Internal books non-gateway tenders (points, vouchers, gift cards) as captured.
type Internal struct{}

func (Internal) Name() string { return "internal" }
func (Internal) Charge(_ context.Context, r ChargeRequest) (ChargeResult, error) {
	return ChargeResult{Captured: true, ProviderRef: r.Reference}, nil
}
func (Internal) Refund(_ context.Context, r RefundRequest) (string, error) { return r.ProviderRef, nil }

// ChargeOnline charges a customer through a gateway for money that is not an order payment
// (gift cards, subscriptions, surplus food, catering deposits). The reference/id doubles as
// the provider idempotency key so a retried request cannot double charge.
func (r *Registry) ChargeOnline(ctx context.Context, method string, amountCents int64, idempotencyID, reference string) (string, error) {
	if !OnlineMethods[method] || !r.IsGateway(method) {
		return "", httpx.BadRequest("choose an online payment method")
	}
	if amountCents <= 0 {
		return "", httpx.BadRequest("amount must be positive")
	}
	res, err := r.For(method).Charge(ctx, ChargeRequest{PaymentID: idempotencyID, Method: method, AmountCents: amountCents, Reference: reference})
	if err != nil {
		return "", httpx.Err(502, "provider_unavailable", "payment provider is unavailable; nothing was charged")
	}
	if !res.Captured {
		return "", httpx.Err(402, "payment_declined", "the payment was declined: "+res.Failure)
	}
	return res.ProviderRef, nil
}

// RefundOnline returns money to a customer through the gateway that took it.
func (r *Registry) RefundOnline(ctx context.Context, method, paymentID, refundID, providerRef string, amountCents int64) (string, error) {
	p := r.byMethod[method]
	if p == nil {
		return "", fmt.Errorf("no provider for %s", method)
	}
	return p.Refund(ctx, RefundRequest{PaymentID: paymentID, RefundID: refundID, ProviderRef: providerRef, AmountCents: amountCents})
}

// BookLedger records a non-order money movement against the merchant's first active branch.
// amountCents is signed: money in is positive, refunds negative.
func BookLedger(ctx context.Context, tx pgx.Tx, merchant uuid.UUID, entryType, method string, amountCents int64, memo string) error {
	_, err := tx.Exec(ctx, `INSERT INTO ledger_entries(merchant_id,branch_id,entry_type,method,amount_cents,memo)
		SELECT $1,(SELECT id FROM branches WHERE merchant_id=$1 AND active ORDER BY created_at LIMIT 1),$2,$3,$4,$5`, merchant, entryType, method, amountCents, memo)
	return err
}

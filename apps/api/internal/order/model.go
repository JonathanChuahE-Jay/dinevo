// Package order owns the order lifecycle: creation with server-side pricing,
// the status state machine, line operations, discounts and cancellation.
package order

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

const (
	StDraft     = "draft"
	StPlaced    = "placed"
	StAccepted  = "accepted"
	StPreparing = "preparing"
	StReady     = "ready"
	StServed    = "served"
	StCompleted = "completed"
	StCancelled = "cancelled"
	StVoid      = "void"
)

// transitions is the complete, explicit state machine.
var transitions = map[string][]string{
	StDraft: {StPlaced, StCancelled},
	// Serving straight from placed/accepted/preparing lets counter-service venues without a kitchen screen finish orders.
	StPlaced:    {StAccepted, StPreparing, StReady, StServed, StCancelled, StVoid},
	StAccepted:  {StPreparing, StReady, StServed, StCancelled, StVoid},
	StPreparing: {StReady, StServed, StCancelled, StVoid},
	StReady:     {StPreparing, StServed, StCompleted, StVoid},
	StServed:    {StCompleted, StVoid},
	StCompleted: {StVoid},
}

func CanTransition(from, to string) bool {
	for _, t := range transitions[from] {
		if t == to {
			return true
		}
	}
	return false
}

// Terminal reports whether no further edits are allowed.
func Terminal(status string) bool {
	return status == StCompleted || status == StCancelled || status == StVoid
}

type LineInput struct {
	ID                     uuid.UUID   `json:"id"`
	ItemID                 uuid.UUID   `json:"item_id"`
	VariantID              *uuid.UUID  `json:"variant_id"`
	ModifierIDs            []uuid.UUID `json:"modifier_ids"`
	Qty                    int         `json:"qty"`
	Note                   string      `json:"note"`
	ExpectedUnitPriceCents *int64      `json:"expected_unit_price_cents"`
}

type CreateInput struct {
	ID                 uuid.UUID   `json:"id"`
	BranchID           uuid.UUID   `json:"branch_id"`
	Type               string      `json:"type"`
	TableID            *uuid.UUID  `json:"table_id"`
	Lines              []LineInput `json:"lines"`
	Note               string      `json:"note"`
	CustomerName       string      `json:"customer_name"`
	LocalRef           string      `json:"local_ref"`
	ClientCreatedAt    *time.Time  `json:"client_created_at"`
	Place              bool        `json:"place"`
	DiscountPercentBps int         `json:"discount_percent_bps"`
	DiscountFixedCents int64       `json:"discount_fixed_cents"`
	DiscountNote       string      `json:"discount_note"`
	// Server-set only (never decoded from client JSON).
	CustomerID *uuid.UUID `json:"-"`
	Source     string     `json:"-"`
}

type Line struct {
	ID             uuid.UUID       `json:"id"`
	ItemID         uuid.UUID       `json:"item_id"`
	VariantID      *uuid.UUID      `json:"variant_id,omitempty"`
	Name           string          `json:"name"`
	VariantName    string          `json:"variant_name"`
	Modifiers      json.RawMessage `json:"modifiers"`
	UnitPriceCents int64           `json:"unit_price_cents"`
	Qty            int             `json:"qty"`
	LineTotalCents int64           `json:"line_total_cents"`
	Note           string          `json:"note"`
	StationID      *uuid.UUID      `json:"station_id,omitempty"`
	Status         string          `json:"status"`
	FiredAt        *time.Time      `json:"fired_at,omitempty"`
	ReadyAt        *time.Time      `json:"ready_at,omitempty"`
}

type ModifierSnap struct {
	ID              uuid.UUID `json:"id"`
	Name            string    `json:"name"`
	PriceDeltaCents int64     `json:"price_delta_cents"`
}

type Order struct {
	ID                 uuid.UUID  `json:"id"`
	BranchID           uuid.UUID  `json:"branch_id"`
	OrderNo            *int       `json:"order_no,omitempty"`
	BusinessDay        string     `json:"business_day"`
	LocalRef           string     `json:"local_ref,omitempty"`
	Type               string     `json:"type"`
	TableID            *uuid.UUID `json:"table_id,omitempty"`
	TableName          *string    `json:"table_name,omitempty"`
	Status             string     `json:"status"`
	Currency           string     `json:"currency"`
	SubtotalCents      int64      `json:"subtotal_cents"`
	DiscountCents      int64      `json:"discount_cents"`
	ServiceChargeCents int64      `json:"service_charge_cents"`
	TaxCents           int64      `json:"tax_cents"`
	RoundingCents      int64      `json:"rounding_cents"`
	TotalCents         int64      `json:"total_cents"`
	PaidCents          int64      `json:"paid_cents"`
	RefundedCents      int64      `json:"refunded_cents"`
	BalanceCents       int64      `json:"balance_cents"`
	TaxRateBps         int        `json:"tax_rate_bps"`
	ServiceChargeBps   int        `json:"service_charge_bps"`
	TaxInclusive       bool       `json:"tax_inclusive"`
	DiscountPercentBps int        `json:"discount_percent_bps"`
	DiscountFixedCents int64      `json:"discount_fixed_cents"`
	DiscountNote       string     `json:"discount_note"`
	CustomerName       string     `json:"customer_name"`
	Note               string     `json:"note"`
	NeedsReview        bool       `json:"needs_review"`
	CustomerID         *uuid.UUID `json:"customer_id,omitempty"`
	Source             string     `json:"source"`
	Version            int        `json:"version"`
	CreatedAt          time.Time  `json:"created_at"`
	PlacedAt           *time.Time `json:"placed_at,omitempty"`
	CompletedAt        *time.Time `json:"completed_at,omitempty"`
	CancelReason       string     `json:"cancel_reason,omitempty"`
	Lines              []Line     `json:"lines"`
	// unexported working state
	rounding bool
}

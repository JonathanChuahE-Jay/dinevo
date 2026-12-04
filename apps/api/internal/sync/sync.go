// Package sync replays operations the POS recorded while offline.
//
// Conflict policy (documented in docs/architecture.md):
//   - Everything is idempotent on client-generated UUIDs: replaying a batch
//     any number of times produces the same server state.
//   - Server wins on menu and price: lines are re-priced from the live menu.
//     If the cashier saw a different price, or an item/modifier became
//     unavailable, the order is accepted anyway (the customer already ate and
//     paid) but flagged needs_review for a manager.
//   - Client wins on money already taken: a payment recorded offline is always
//     booked, even if it now exceeds the balance; the order is flagged.
//   - Each operation commits independently, so one bad operation never blocks
//     the rest of the batch. Operations are applied in order; later operations
//     on an order whose creation failed are reported as failed.
package sync

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/dinevo/restaurant-os/api/internal/auth"
	"github.com/dinevo/restaurant-os/api/internal/db"
	"github.com/dinevo/restaurant-os/api/internal/httpx"
	"github.com/dinevo/restaurant-os/api/internal/order"
	"github.com/dinevo/restaurant-os/api/internal/payment"
)

type Module struct {
	DB       *db.DB
	Orders   *order.Service
	Payments *payment.Service
}

func (m *Module) Routes(r chi.Router) {
	r.Method("POST", "/sync", httpx.Handler(m.handle))
}

type Op struct {
	ID      uuid.UUID       `json:"id"`   // client op id (for the result mapping)
	Type    string          `json:"type"` // order.create | order.add_lines | order.place | order.status | payment.take | payment.refund
	Payload json.RawMessage `json:"payload"`
}

type Result struct {
	ID      uuid.UUID `json:"id"`
	Status  string    `json:"status"` // ok | error
	Code    string    `json:"code,omitempty"`
	Message string    `json:"message,omitempty"`
	Retry   bool      `json:"retry,omitempty"` // transient: keep in the outbox
	Review  bool      `json:"needs_review,omitempty"`
}

const maxOps = 200

func (m *Module) handle(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r)
	if err != nil {
		return err
	}
	var in struct {
		Ops []Op `json:"ops"`
	}
	if err := httpx.Decode(r, &in); err != nil {
		return err
	}
	if len(in.Ops) > maxOps {
		return httpx.BadRequest("too many operations in one batch")
	}
	results := make([]Result, 0, len(in.Ops))
	for _, op := range in.Ops {
		results = append(results, m.apply(r.Context(), id, op))
	}
	httpx.JSON(w, 200, map[string]any{"results": results})
	return nil
}

func (m *Module) apply(ctx context.Context, id *httpx.Identity, op Op) Result {
	res := Result{ID: op.ID, Status: "ok"}
	err := m.DB.Tenant(ctx, id.MerchantID, func(tx pgx.Tx) error {
		o := order.Opts{Offline: true}
		strict := func(v any) error {
			dec := json.NewDecoder(bytesReader(op.Payload))
			dec.DisallowUnknownFields()
			if err := dec.Decode(v); err != nil {
				return httpx.BadRequest("invalid payload: " + err.Error())
			}
			return nil
		}
		switch op.Type {
		case "order.create":
			var p order.CreateInput
			if err := strict(&p); err != nil {
				return err
			}
			ord, _, err := m.Orders.Create(ctx, tx, id, p, o)
			if err == nil && ord != nil {
				res.Review = ord.NeedsReview
			}
			return err
		case "order.add_lines":
			var p struct {
				OrderID uuid.UUID         `json:"order_id"`
				Lines   []order.LineInput `json:"lines"`
			}
			if err := strict(&p); err != nil {
				return err
			}
			ord, err := m.Orders.AddLines(ctx, tx, id, p.OrderID, p.Lines, o)
			if err == nil {
				res.Review = ord.NeedsReview
			}
			return err
		case "order.place":
			var p struct {
				OrderID uuid.UUID `json:"order_id"`
			}
			if err := strict(&p); err != nil {
				return err
			}
			_, err := m.Orders.Place(ctx, tx, id, p.OrderID)
			return err
		case "order.status":
			var p struct {
				OrderID uuid.UUID `json:"order_id"`
				Status  string    `json:"status"`
				Reason  string    `json:"reason"`
			}
			if err := strict(&p); err != nil {
				return err
			}
			_, err := m.Orders.Transition(ctx, tx, id, p.OrderID, p.Status, p.Reason)
			return err
		case "payment.take":
			var p struct {
				OrderID uuid.UUID `json:"order_id"`
				payment.TakeInput
			}
			if err := strict(&p); err != nil {
				return err
			}
			_, ord, err := m.Payments.Take(ctx, tx, id, p.OrderID, p.TakeInput, true)
			if err == nil && ord != nil {
				res.Review = ord.NeedsReview
			}
			return err
		case "payment.refund":
			var p struct {
				PaymentID uuid.UUID `json:"payment_id"`
				payment.RefundInput
			}
			if err := strict(&p); err != nil {
				return err
			}
			_, _, err := m.Payments.RefundPayment(ctx, tx, id, p.PaymentID, p.RefundInput)
			return err
		default:
			return httpx.BadRequest("unknown operation type " + op.Type)
		}
	})
	if err != nil {
		res.Status = "error"
		if he, ok := err.(*httpx.Error); ok {
			res.Code, res.Message = he.Code, he.Message
			res.Retry = he.Status >= 500
		} else {
			res.Code, res.Message, res.Retry = "internal", "temporary failure", true
		}
	}
	return res
}

var _ = auth.PermOrderCreate

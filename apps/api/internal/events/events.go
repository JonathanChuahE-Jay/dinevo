// Package events publishes change notifications through Postgres NOTIFY.
// pg_notify inside a transaction is delivered only on commit, so listeners
// never see changes that were rolled back.
package events

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const Channel = "restaurant_events"

type Event struct {
	MerchantID uuid.UUID `json:"m"`
	BranchID   uuid.UUID `json:"b"`
	Kind       string    `json:"k"` // order.created, order.updated, line.updated, menu.updated ...
	OrderID    uuid.UUID `json:"o,omitempty"`
}

func Notify(ctx context.Context, tx pgx.Tx, e Event) error {
	b, _ := json.Marshal(e)
	_, err := tx.Exec(ctx, `SELECT pg_notify($1, $2)`, Channel, string(b))
	return err
}

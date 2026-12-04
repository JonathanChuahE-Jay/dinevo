// Package audit writes the append-only audit trail inside the caller's transaction.
package audit

import (
	"context"
	"encoding/json"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/dinevo/restaurant-os/api/internal/httpx"
)

type Entry struct {
	Action     string
	EntityType string
	EntityID   string
	Before     any
	After      any
	Meta       map[string]any
}

// Log writes an audit row in the same transaction as the change it describes.
func Log(ctx context.Context, tx pgx.Tx, id *httpx.Identity, merchantID uuid.UUID, e Entry) error {
	var actor, mem any
	if id != nil {
		actor = id.UserID
		if id.MembershipID != uuid.Nil {
			mem = id.MembershipID
		}
	}
	meta := e.Meta
	if meta == nil {
		meta = map[string]any{}
	}
	mj, _ := json.Marshal(meta)
	_, err := tx.Exec(ctx, `INSERT INTO audit_log(merchant_id, actor_user_id, actor_membership_id, action, entity_type, entity_id, before, after, meta)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`,
		nullUUID(merchantID), actor, mem, e.Action, e.EntityType, e.EntityID, jsonOrNil(e.Before), jsonOrNil(e.After), mj)
	return err
}

func nullUUID(u uuid.UUID) any {
	if u == uuid.Nil {
		return nil
	}
	return u
}

func jsonOrNil(v any) any {
	if v == nil {
		return nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	return b
}

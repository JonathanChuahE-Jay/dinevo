// Package notify queues customer notifications and delivers them through
// pluggable channel senders. Rules enforced here, not in callers:
//   - marketing messages are only sent with a current explicit consent record
//     (per merchant, per channel); service messages (order/reservation updates)
//     are allowed but still honour an explicit opt-out of that channel;
//   - every notification can carry a dedupe key, so retries never double-send;
//   - delivery is retried with back-off and failures are recorded, never lost.
package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/dinevo/restaurant-os/api/internal/db"
)

type Message struct {
	ID         int64
	MerchantID *uuid.UUID
	CustomerID uuid.UUID
	Channel    string
	Purpose    string
	Template   string
	Payload    map[string]any
	// Resolved at send time:
	Email, Phone string
	PushTokens   []string
	Name         string
}

// Sender delivers one message over one channel.
type Sender interface {
	Channel() string
	Send(ctx context.Context, m Message) error
}

// ErrPermanent marks failures that must not be retried (invalid address, etc.).
var ErrPermanent = errors.New("permanent delivery failure")

type Service struct {
	DB      *db.DB
	Senders map[string]Sender
	Now     func() time.Time
}

func New(d *db.DB, senders ...Sender) *Service {
	s := &Service{DB: d, Senders: map[string]Sender{}, Now: time.Now}
	for _, x := range senders {
		s.Senders[x.Channel()] = x
	}
	return s
}

// Consented reports the latest consent decision via a SECURITY DEFINER function (the
// tenant DB role cannot read the global consent table). With no record, service
// messages default to allowed and marketing to NOT allowed.
func Consented(ctx context.Context, tx pgx.Tx, customerID uuid.UUID, merchantID *uuid.UUID, channel, purpose string) (bool, error) {
	var ok bool
	err := tx.QueryRow(ctx, `SELECT consent_allowed($1,$2,$3,$4)`, customerID, merchantID, channel, purpose).Scan(&ok)
	return ok, err
}

// Enqueue stores a notification for later delivery inside the caller's transaction.
// It silently skips (recording status=skipped) when consent forbids it.
func Enqueue(ctx context.Context, tx pgx.Tx, merchantID *uuid.UUID, customerID uuid.UUID, channel, purpose, template string, payload map[string]any, dedupeKey string) error {
	ok, err := Consented(ctx, tx, customerID, merchantID, channel, purpose)
	if err != nil {
		return err
	}
	status := "pending"
	if !ok {
		status = "skipped"
	}
	pj, _ := json.Marshal(payload)
	var dk any
	if dedupeKey != "" {
		dk = dedupeKey
	}
	_, err = tx.Exec(ctx, `INSERT INTO notifications(merchant_id,customer_id,channel,purpose,template,payload,dedupe_key,status)
		VALUES($1,$2,$3,$4,$5,$6,$7,$8) ON CONFLICT DO NOTHING`, merchantID, customerID, channel, purpose, template, pj, dk, status)
	return err
}

// EnqueueBest queues on the best channel the customer can receive on (push, then email).
func EnqueueBest(ctx context.Context, tx pgx.Tx, merchantID *uuid.UUID, customerID uuid.UUID, purpose, template string, payload map[string]any, dedupeKey string) error {
	var ch *string
	if err := tx.QueryRow(ctx, `SELECT best_channel($1)`, customerID).Scan(&ch); err != nil {
		return err
	}
	if ch == nil {
		return nil
	}
	return Enqueue(ctx, tx, merchantID, customerID, *ch, purpose, template, payload, dedupeKey)
}

// RunOnce delivers due notifications. Returns the number attempted.
func (s *Service) RunOnce(ctx context.Context, limit int) (int, error) {
	type row struct {
		id       int64
		m        Message
		payload  []byte
		attempts int
	}
	var batch []row
	err := s.DB.PlatformTx(ctx, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `SELECT n.id,n.merchant_id,n.customer_id,n.channel,n.purpose,n.template,n.payload,n.attempts,coalesce(c.email,''),coalesce(c.phone,''),c.name,
			coalesce((SELECT array_agg(token) FROM push_tokens p WHERE p.customer_id=n.customer_id),'{}')
			FROM notifications n JOIN customers c ON c.id=n.customer_id
			WHERE n.status='pending' AND n.available_at<=now() ORDER BY n.id LIMIT $1 FOR UPDATE OF n SKIP LOCKED`, limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.id, &r.m.MerchantID, &r.m.CustomerID, &r.m.Channel, &r.m.Purpose, &r.m.Template, &r.payload, &r.attempts, &r.m.Email, &r.m.Phone, &r.m.Name, &r.m.PushTokens); err != nil {
				return err
			}
			r.m.ID = r.id
			_ = json.Unmarshal(r.payload, &r.m.Payload)
			batch = append(batch, r)
		}
		return rows.Err()
	})
	if err != nil {
		return 0, err
	}
	for _, r := range batch {
		sender := s.Senders[r.m.Channel]
		var serr error
		if sender == nil {
			serr = fmt.Errorf("%w: no sender for channel %s", ErrPermanent, r.m.Channel)
		} else {
			// Re-check consent immediately before sending (a customer may opt out while queued).
			var ok bool
			_ = s.DB.PlatformTx(ctx, func(tx pgx.Tx) (e error) {
				ok, e = Consented(ctx, tx, r.m.CustomerID, r.m.MerchantID, r.m.Channel, r.m.Purpose)
				return
			})
			if !ok {
				_, _ = s.DB.Platform.Exec(ctx, `UPDATE notifications SET status='skipped' WHERE id=$1`, r.id)
				continue
			}
			serr = sender.Send(ctx, r.m)
		}
		switch {
		case serr == nil:
			_, _ = s.DB.Platform.Exec(ctx, `UPDATE notifications SET status='sent',sent_at=now(),attempts=attempts+1 WHERE id=$1`, r.id)
		case errors.Is(serr, ErrPermanent) || r.attempts+1 >= 5:
			_, _ = s.DB.Platform.Exec(ctx, `UPDATE notifications SET status='failed',attempts=attempts+1,last_error=$2 WHERE id=$1`, r.id, serr.Error())
		default:
			backoff := time.Duration(1<<uint(r.attempts)) * time.Minute
			_, _ = s.DB.Platform.Exec(ctx, `UPDATE notifications SET attempts=attempts+1,last_error=$2,available_at=$3 WHERE id=$1`, r.id, serr.Error(), s.Now().Add(backoff))
		}
	}
	return len(batch), nil
}

// Run delivers notifications until ctx ends.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTicker(5 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			if _, err := s.RunOnce(ctx, 50); err != nil {
				slog.Error("notify run", "err", err)
			}
		}
	}
}

// ---- senders ----

// Log writes messages to the log. Used in development and as the default until
// real providers (SMTP, Expo push, WhatsApp Cloud API) are configured.
type Log struct{ Chan string }

func (l Log) Channel() string { return l.Chan }
func (l Log) Send(_ context.Context, m Message) error {
	slog.Info("notification", "channel", m.Channel, "to", m.CustomerID, "template", m.Template, "payload", m.Payload)
	return nil
}

// Recorder keeps sent messages in memory (tests).
type Recorder struct {
	Chan string
	Sent []Message
}

func (r *Recorder) Channel() string { return r.Chan }
func (r *Recorder) Send(_ context.Context, m Message) error {
	r.Sent = append(r.Sent, m)
	return nil
}

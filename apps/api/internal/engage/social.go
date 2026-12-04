package engage

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/dinevo/restaurant-os/api/internal/audit"
	"github.com/dinevo/restaurant-os/api/internal/db"
	"github.com/dinevo/restaurant-os/api/internal/httpx"
	"github.com/dinevo/restaurant-os/api/internal/notify"
	"github.com/dinevo/restaurant-os/api/internal/web"
)

// ---- reviews ----
// A review requires a verified, completed order of the same customer at that restaurant (one per order).

type Review struct {
	ID        uuid.UUID `json:"id"`
	Rating    int       `json:"rating"`
	Body      string    `json:"body"`
	Reply     string    `json:"reply"`
	Author    string    `json:"author"`
	Status    string    `json:"status,omitempty"`
	Flagged   bool      `json:"flagged,omitempty"`
	CreatedAt time.Time `json:"created_at"`
}

func firstName(n string) string {
	n = strings.TrimSpace(n)
	if n == "" {
		return "Guest"
	}
	return strings.Fields(n)[0]
}

func (m *Module) createReview(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	var in struct {
		OrderID uuid.UUID `json:"order_id"`
		Rating  int       `json:"rating"`
		Body    string    `json:"body"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	if in.Rating < 1 || in.Rating > 5 || len(in.Body) > 2000 {
		return nil, httpx.BadRequest("rating 1-5 required; body max 2000 chars")
	}
	var merchant, branch uuid.UUID
	var status string
	err := tx.QueryRow(r.Context(), `SELECT merchant_id,branch_id,status FROM orders WHERE id=$1 AND customer_id=$2`, in.OrderID, id.CustomerID).Scan(&merchant, &branch, &status)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, httpx.Forbidden("you can only review restaurants you have ordered from")
	}
	if err != nil {
		return nil, err
	}
	if status != "completed" {
		return nil, httpx.Conflict("order_not_completed", "you can review once your order is complete")
	}
	var rv Review
	err = tx.QueryRow(r.Context(), `INSERT INTO reviews(merchant_id,branch_id,customer_id,order_id,rating,body) VALUES($1,$2,$3,$4,$5,$6) RETURNING id,rating,body,reply,created_at`,
		merchant, branch, id.CustomerID, in.OrderID, in.Rating, in.Body).Scan(&rv.ID, &rv.Rating, &rv.Body, &rv.Reply, &rv.CreatedAt)
	if db.IsUnique(err) {
		return nil, httpx.Conflict("already_reviewed", "you already reviewed this order")
	}
	return rv, err
}

func (m *Module) publicReviews(r *http.Request, tx pgx.Tx) (any, error) {
	bid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	rows, err := tx.Query(r.Context(), `SELECT rv.id,rv.rating,rv.body,rv.reply,c.name,rv.created_at FROM reviews rv JOIN customers c ON c.id=rv.customer_id
		JOIN branches b ON b.merchant_id=rv.merchant_id AND b.id=$1 WHERE rv.status='published' ORDER BY rv.created_at DESC LIMIT 50`, bid)
	if err != nil {
		return nil, err
	}
	return web.Collect(rows, func(rs pgx.Rows) (Review, error) {
		var x Review
		var name string
		err := rs.Scan(&x.ID, &x.Rating, &x.Body, &x.Reply, &name, &x.CreatedAt)
		x.Author = firstName(name) // only a first name is ever shown publicly
		return x, err
	})
}

func (m *Module) listReviews(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rows, err := tx.Query(r.Context(), `SELECT id,rating,body,reply,status,flagged,created_at FROM reviews ORDER BY created_at DESC LIMIT 200`)
	if err != nil {
		return nil, err
	}
	return web.Collect(rows, func(rs pgx.Rows) (Review, error) {
		var x Review
		err := rs.Scan(&x.ID, &x.Rating, &x.Body, &x.Reply, &x.Status, &x.Flagged, &x.CreatedAt)
		return x, err
	})
}

func (m *Module) replyReview(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var in struct {
		Reply string `json:"reply"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	if strings.TrimSpace(in.Reply) == "" || len(in.Reply) > 1000 {
		return nil, httpx.BadRequest("reply required (max 1000 chars)")
	}
	tag, err := tx.Exec(r.Context(), `UPDATE reviews SET reply=$2,replied_at=now() WHERE id=$1`, rid, in.Reply)
	if err != nil {
		return nil, err
	}
	if tag.RowsAffected() == 0 {
		return nil, httpx.NotFound("review")
	}
	return map[string]any{"ok": true}, nil
}

// hideReview: merchants cannot silently delete bad reviews; hiding requires a reason and is audited,
// and the platform can see/override it.
func (m *Module) hideReview(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var in struct {
		Reason string `json:"reason"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	var flagged bool
	if err := tx.QueryRow(r.Context(), `SELECT flagged FROM reviews WHERE id=$1`, rid).Scan(&flagged); err != nil {
		return nil, httpx.NotFound("review")
	}
	if !flagged {
		return nil, httpx.Conflict("not_flagged", "only reviews flagged as abusive can be hidden; report it to the platform")
	}
	if strings.TrimSpace(in.Reason) == "" {
		return nil, httpx.BadRequest("a reason is required")
	}
	if _, err := tx.Exec(r.Context(), `UPDATE reviews SET status='hidden' WHERE id=$1`, rid); err != nil {
		return nil, err
	}
	return map[string]any{"ok": true}, audit.Log(r.Context(), tx, id, id.MerchantID, audit.Entry{Action: "review.hide", EntityType: "review", EntityID: rid.String(), Meta: map[string]any{"reason": in.Reason}})
}

// flagReview lets anyone logged in mark a review for moderation (platform admin decides).
func (m *Module) flagReview(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	_, err = tx.Exec(r.Context(), `UPDATE reviews SET flagged=true WHERE id=$1`, rid)
	return map[string]any{"ok": true}, err
}

// ---- favourites ----

func (m *Module) myFavourites(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rows, err := tx.Query(r.Context(), `SELECT f.merchant_id,m.name FROM favourites f JOIN merchants m ON m.id=f.merchant_id WHERE f.customer_id=$1 ORDER BY f.created_at DESC`, id.CustomerID)
	if err != nil {
		return nil, err
	}
	type row struct {
		MerchantID uuid.UUID `json:"merchant_id"`
		Name       string    `json:"name"`
	}
	return web.Collect(rows, func(rs pgx.Rows) (row, error) {
		var x row
		err := rs.Scan(&x.MerchantID, &x.Name)
		return x, err
	})
}

func (m *Module) addFavourite(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	mid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	_, err = tx.Exec(r.Context(), `INSERT INTO favourites(customer_id,merchant_id) VALUES($1,$2) ON CONFLICT DO NOTHING`, id.CustomerID, mid)
	if db.IsFK(err) {
		return nil, httpx.NotFound("restaurant")
	}
	return map[string]any{"ok": true}, err
}

func (m *Module) removeFavourite(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	mid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	_, err = tx.Exec(r.Context(), `DELETE FROM favourites WHERE customer_id=$1 AND merchant_id=$2`, id.CustomerID, mid)
	return map[string]any{"ok": true}, err
}

// ---- messaging ----

type Conversation struct {
	ID         uuid.UUID `json:"id"`
	MerchantID uuid.UUID `json:"merchant_id"`
	Restaurant string    `json:"restaurant,omitempty"`
	Customer   string    `json:"customer,omitempty"`
	CustomerID uuid.UUID `json:"customer_id,omitempty"`
	Subject    string    `json:"subject"`
	Status     string    `json:"status"`
	Unread     int       `json:"unread"`
	LastAt     time.Time `json:"last_message_at"`
}

type Message struct {
	ID     int64     `json:"id"`
	Sender string    `json:"sender_kind"`
	Body   string    `json:"body"`
	At     time.Time `json:"created_at"`
}

const maxMessagesPerMinute = 10

func (m *Module) startConversation(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	var in struct {
		MerchantID uuid.UUID  `json:"merchant_id"`
		BranchID   *uuid.UUID `json:"branch_id"`
		Subject    string     `json:"subject"`
		Body       string     `json:"body"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	in.Body = strings.TrimSpace(in.Body)
	if in.Body == "" || len(in.Body) > 4000 || len(in.Subject) > 200 {
		return nil, httpx.BadRequest("message body required (max 4000 chars)")
	}
	var ok bool
	if err := tx.QueryRow(r.Context(), `SELECT EXISTS(SELECT 1 FROM merchants WHERE id=$1 AND status='active')`, in.MerchantID).Scan(&ok); err != nil || !ok {
		return nil, httpx.NotFound("restaurant")
	}
	var cid uuid.UUID
	// Reuse the open thread with this restaurant.
	err := tx.QueryRow(r.Context(), `SELECT id FROM conversations WHERE merchant_id=$1 AND customer_id=$2 AND status='open' ORDER BY last_message_at DESC LIMIT 1`, in.MerchantID, id.CustomerID).Scan(&cid)
	if errors.Is(err, pgx.ErrNoRows) {
		err = tx.QueryRow(r.Context(), `INSERT INTO conversations(merchant_id,customer_id,branch_id,subject) VALUES($1,$2,$3,$4) RETURNING id`, in.MerchantID, id.CustomerID, in.BranchID, in.Subject).Scan(&cid)
	}
	if err != nil {
		return nil, err
	}
	if err := m.addMessage(r, tx, in.MerchantID, cid, "customer", id.CustomerID, in.Body); err != nil {
		return nil, err
	}
	return map[string]any{"conversation_id": cid}, nil
}

func (m *Module) addMessage(r *http.Request, tx pgx.Tx, merchant, conv uuid.UUID, kind string, sender uuid.UUID, body string) error {
	var recent int
	if err := tx.QueryRow(r.Context(), `SELECT count(*) FROM messages WHERE conversation_id=$1 AND sender_kind=$2 AND created_at > now() - interval '1 minute'`, conv, kind).Scan(&recent); err != nil {
		return err
	}
	if recent >= maxMessagesPerMinute {
		return httpx.Err(429, "rate_limited", "you are sending messages too quickly")
	}
	var sid any
	if sender != uuid.Nil {
		sid = sender
	}
	if _, err := tx.Exec(r.Context(), `INSERT INTO messages(merchant_id,conversation_id,sender_kind,sender_id,body) VALUES($1,$2,$3,$4,$5)`, merchant, conv, kind, sid, body); err != nil {
		return err
	}
	col := "unread_merchant"
	if kind == "staff" {
		col = "unread_customer"
	}
	_, err := tx.Exec(r.Context(), `UPDATE conversations SET last_message_at=now(), `+col+`=`+col+`+1 WHERE id=$1`, conv)
	return err
}

func (m *Module) myConversations(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rows, err := tx.Query(r.Context(), `SELECT c.id,c.merchant_id,mc.name,c.subject,c.status,c.unread_customer,c.last_message_at FROM conversations c JOIN merchants mc ON mc.id=c.merchant_id WHERE c.customer_id=$1 ORDER BY c.last_message_at DESC LIMIT 100`, id.CustomerID)
	if err != nil {
		return nil, err
	}
	return web.Collect(rows, func(rs pgx.Rows) (Conversation, error) {
		var x Conversation
		err := rs.Scan(&x.ID, &x.MerchantID, &x.Restaurant, &x.Subject, &x.Status, &x.Unread, &x.LastAt)
		return x, err
	})
}

func messagesOf(r *http.Request, tx pgx.Tx, conv uuid.UUID) ([]Message, error) {
	rows, err := tx.Query(r.Context(), `SELECT id,sender_kind,body,created_at FROM messages WHERE conversation_id=$1 ORDER BY id LIMIT 500`, conv)
	if err != nil {
		return nil, err
	}
	return web.Collect(rows, func(rs pgx.Rows) (Message, error) {
		var x Message
		err := rs.Scan(&x.ID, &x.Sender, &x.Body, &x.At)
		return x, err
	})
}

func (m *Module) myConversation(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	cid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var owner uuid.UUID
	if err := tx.QueryRow(r.Context(), `SELECT customer_id FROM conversations WHERE id=$1`, cid).Scan(&owner); err != nil || owner != id.CustomerID {
		return nil, httpx.NotFound("conversation")
	}
	if _, err := tx.Exec(r.Context(), `UPDATE conversations SET unread_customer=0 WHERE id=$1`, cid); err != nil {
		return nil, err
	}
	return messagesOf(r, tx, cid)
}

func (m *Module) customerSend(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	cid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var in struct {
		Body string `json:"body"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	in.Body = strings.TrimSpace(in.Body)
	if in.Body == "" || len(in.Body) > 4000 {
		return nil, httpx.BadRequest("message body required (max 4000 chars)")
	}
	var owner, merchant uuid.UUID
	if err := tx.QueryRow(r.Context(), `SELECT customer_id,merchant_id FROM conversations WHERE id=$1`, cid).Scan(&owner, &merchant); err != nil || owner != id.CustomerID {
		return nil, httpx.NotFound("conversation")
	}
	return map[string]any{"ok": true}, m.addMessage(r, tx, merchant, cid, "customer", id.CustomerID, in.Body)
}

func (m *Module) staffConversations(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	rows, err := tx.Query(r.Context(), `SELECT id,customer_id,subject,status,unread_merchant,last_message_at FROM conversations ORDER BY unread_merchant DESC, last_message_at DESC LIMIT 200`)
	if err != nil {
		return nil, err
	}
	list, err := web.Collect(rows, func(rs pgx.Rows) (Conversation, error) {
		var x Conversation
		err := rs.Scan(&x.ID, &x.CustomerID, &x.Subject, &x.Status, &x.Unread, &x.LastAt)
		return x, err
	})
	if err != nil {
		return nil, err
	}
	// Display name only (no contact details) from the global customers table.
	ids := make([]uuid.UUID, len(list))
	for i, c := range list {
		ids[i] = c.CustomerID
	}
	names := map[uuid.UUID]string{}
	nr, err := m.DB.Platform.Query(r.Context(), `SELECT id,name FROM customers WHERE id=ANY($1)`, ids)
	if err == nil {
		defer nr.Close()
		for nr.Next() {
			var cid uuid.UUID
			var n string
			if nr.Scan(&cid, &n) == nil {
				names[cid] = firstName(n)
			}
		}
	}
	for i := range list {
		list[i].Customer = names[list[i].CustomerID]
		list[i].CustomerID = uuid.Nil
	}
	return list, nil
}

func (m *Module) staffConversation(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	cid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var ok bool
	if err := tx.QueryRow(r.Context(), `SELECT true FROM conversations WHERE id=$1`, cid).Scan(&ok); err != nil {
		return nil, httpx.NotFound("conversation")
	}
	if _, err := tx.Exec(r.Context(), `UPDATE conversations SET unread_merchant=0 WHERE id=$1`, cid); err != nil {
		return nil, err
	}
	return messagesOf(r, tx, cid)
}

func (m *Module) staffSend(r *http.Request, tx pgx.Tx, id *httpx.Identity) (any, error) {
	cid, err := web.ID(r, "id")
	if err != nil {
		return nil, err
	}
	var in struct {
		Body string `json:"body"`
	}
	if err := web.Decode(r, &in); err != nil {
		return nil, err
	}
	in.Body = strings.TrimSpace(in.Body)
	if in.Body == "" || len(in.Body) > 4000 {
		return nil, httpx.BadRequest("message body required (max 4000 chars)")
	}
	var customer uuid.UUID
	if err := tx.QueryRow(r.Context(), `SELECT customer_id FROM conversations WHERE id=$1`, cid).Scan(&customer); err != nil {
		return nil, httpx.NotFound("conversation")
	}
	if err := m.addMessage(r, tx, id.MerchantID, cid, "staff", id.UserID, in.Body); err != nil {
		return nil, err
	}
	mid := id.MerchantID
	// A direct reply to the customer's own question is a service message.
	return map[string]any{"ok": true}, notify.EnqueueBest(r.Context(), tx, &mid, customer, "service", "message.reply", map[string]any{"conversation_id": cid}, "")
}

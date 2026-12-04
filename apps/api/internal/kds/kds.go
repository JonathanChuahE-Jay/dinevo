// Package kds serves the kitchen board and pushes live updates over WebSocket.
//
// Updates flow: order/payment code calls events.Notify inside its transaction
// (delivered on commit) -> Hub listens on Postgres -> fan-out to WebSocket
// clients filtered by merchant and branch. Clients re-fetch the board on any
// event, so a missed message can never leave the screen wrong; they also
// re-fetch on reconnect. To scale past one API instance, Postgres NOTIFY
// already reaches every instance; no extra broker is needed until volume demands it.
package kds

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"github.com/jackc/pgx/v5"

	"github.com/dinevo/restaurant-os/api/internal/auth"
	"github.com/dinevo/restaurant-os/api/internal/db"
	"github.com/dinevo/restaurant-os/api/internal/events"
	"github.com/dinevo/restaurant-os/api/internal/httpx"
)

type client struct {
	merchant, branch uuid.UUID
	send             chan []byte
}

type Hub struct {
	DB      *db.DB
	Origins []string // allowed WebSocket origins; empty = same-origin only

	mu      sync.Mutex
	clients map[*client]struct{}
}

func NewHub(d *db.DB, origins []string) *Hub {
	return &Hub{DB: d, Origins: origins, clients: map[*client]struct{}{}}
}

// Run listens for notifications until ctx ends, reconnecting on failure.
func (h *Hub) Run(ctx context.Context) {
	for ctx.Err() == nil {
		if err := h.listen(ctx); err != nil && ctx.Err() == nil {
			slog.Error("kds listener failed; retrying", "err", err)
			select {
			case <-ctx.Done():
			case <-time.After(2 * time.Second):
			}
		}
	}
}

func (h *Hub) listen(ctx context.Context) error {
	conn, err := h.DB.Platform.Acquire(ctx)
	if err != nil {
		return err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, `LISTEN `+events.Channel); err != nil {
		return err
	}
	for {
		n, err := conn.Conn().WaitForNotification(ctx)
		if err != nil {
			return err
		}
		var e events.Event
		if json.Unmarshal([]byte(n.Payload), &e) != nil {
			continue
		}
		h.broadcast(e, []byte(n.Payload))
	}
}

func (h *Hub) broadcast(e events.Event, msg []byte) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for c := range h.clients {
		if c.merchant != e.MerchantID || c.branch != e.BranchID {
			continue
		}
		select {
		case c.send <- msg:
		default: // slow client: it will resync on its next ping/reconnect
		}
	}
}

func (h *Hub) add(c *client)    { h.mu.Lock(); h.clients[c] = struct{}{}; h.mu.Unlock() }
func (h *Hub) remove(c *client) { h.mu.Lock(); delete(h.clients, c); h.mu.Unlock() }

// ---- HTTP ----

type Module struct {
	DB  *db.DB
	Hub *Hub
}

// RoutesAt mounts the routes under a prefix. The WebSocket route is kept out of
// request-timeout middleware by the caller.
func (m *Module) RoutesAt(r chi.Router, prefix string) {
	r.Method("GET", prefix+"/branches/{id}/kds", httpx.Handler(m.board))
	r.Method("GET", prefix+"/branches/{id}/ws", httpx.Handler(m.ws))
}

type Ticket struct {
	OrderID  uuid.UUID `json:"order_id"`
	OrderNo  *int      `json:"order_no"`
	LocalRef string    `json:"local_ref,omitempty"`
	Type     string    `json:"type"`
	Table    *string   `json:"table"`
	Status   string    `json:"status"`
	Note     string    `json:"note"`
	PlacedAt time.Time `json:"placed_at"`
	AgeSecs  int       `json:"age_seconds"`
	Lines    []TLine   `json:"lines"`
}

type TLine struct {
	ID        uuid.UUID       `json:"id"`
	Name      string          `json:"name"`
	Variant   string          `json:"variant_name"`
	Modifiers json.RawMessage `json:"modifiers"`
	Qty       int             `json:"qty"`
	Note      string          `json:"note"`
	StationID *uuid.UUID      `json:"station_id"`
	Status    string          `json:"status"`
	FiredAt   *time.Time      `json:"fired_at"`
}

func (m *Module) board(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermKDS)
	if err != nil {
		return err
	}
	bid, err := httpx.ParseUUID(chi.URLParam(r, "id"), "branch id")
	if err != nil {
		return err
	}
	if !id.CanBranch(bid) {
		return httpx.Forbidden("no access to this branch")
	}
	var station *uuid.UUID
	if s := r.URL.Query().Get("station"); s != "" {
		u, err := httpx.ParseUUID(s, "station")
		if err != nil {
			return err
		}
		station = &u
	}
	showReady := r.URL.Query().Get("include_ready") == "true"
	out := []*Ticket{}
	err = m.DB.Tenant(r.Context(), id.MerchantID, func(tx pgx.Tx) error {
		rows, err := tx.Query(r.Context(), `SELECT o.id,o.order_no,o.local_ref,o.type,t.name,o.status,o.note,coalesce(o.placed_at,o.created_at),
				l.id,l.name,l.variant_name,l.modifiers,l.qty,l.note,l.station_id,l.status,l.fired_at
			FROM orders o JOIN order_lines l ON l.order_id=o.id LEFT JOIN dining_tables t ON t.id=o.table_id
			WHERE o.branch_id=$1 AND o.status IN ('placed','accepted','preparing','ready')
			  AND (l.status IN ('pending','preparing') OR ($2 AND l.status='ready'))
			ORDER BY coalesce(o.placed_at,o.created_at), o.id, l.created_at`, bid, showReady)
		if err != nil {
			return err
		}
		defer rows.Close()
		idx := map[uuid.UUID]*Ticket{}
		for rows.Next() {
			var tk Ticket
			var l TLine
			if err := rows.Scan(&tk.OrderID, &tk.OrderNo, &tk.LocalRef, &tk.Type, &tk.Table, &tk.Status, &tk.Note, &tk.PlacedAt,
				&l.ID, &l.Name, &l.Variant, &l.Modifiers, &l.Qty, &l.Note, &l.StationID, &l.Status, &l.FiredAt); err != nil {
				return err
			}
			if station != nil && (l.StationID == nil || *l.StationID != *station) {
				continue
			}
			t, ok := idx[tk.OrderID]
			if !ok {
				tk.AgeSecs = int(time.Since(tk.PlacedAt).Seconds())
				tk.Lines = []TLine{}
				t = &tk
				idx[tk.OrderID] = t
				out = append(out, t)
			}
			t.Lines = append(t.Lines, l)
		}
		return rows.Err()
	})
	if err != nil {
		return err
	}
	httpx.JSON(w, 200, out)
	return nil
}

var upgrader = websocket.Upgrader{ReadBufferSize: 1024, WriteBufferSize: 4096}

func (m *Module) ws(w http.ResponseWriter, r *http.Request) error {
	id, err := httpx.RequireTenant(r, auth.PermOrderView)
	if err != nil {
		return err
	}
	bid, err := httpx.ParseUUID(chi.URLParam(r, "id"), "branch id")
	if err != nil {
		return err
	}
	if !id.CanBranch(bid) {
		return httpx.Forbidden("no access to this branch")
	}
	up := upgrader
	up.CheckOrigin = func(r *http.Request) bool {
		o := r.Header.Get("Origin")
		if o == "" {
			return true // non-browser clients
		}
		for _, a := range m.Hub.Origins {
			if a == o || a == "*" {
				return true
			}
		}
		return false
	}
	conn, err := up.Upgrade(w, r, nil)
	if err != nil {
		return nil // Upgrade already replied
	}
	c := &client{merchant: id.MerchantID, branch: bid, send: make(chan []byte, 64)}
	m.Hub.add(c)
	defer m.Hub.remove(c)
	defer conn.Close()

	done := make(chan struct{})
	go func() { // reader: handles pongs and close
		defer close(done)
		conn.SetReadLimit(512)
		_ = conn.SetReadDeadline(time.Now().Add(60 * time.Second))
		conn.SetPongHandler(func(string) error { return conn.SetReadDeadline(time.Now().Add(60 * time.Second)) })
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()
	_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"k":"hello"}`))
	tick := time.NewTicker(25 * time.Second)
	defer tick.Stop()
	for {
		select {
		case msg := <-c.send:
			_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := conn.WriteMessage(websocket.TextMessage, msg); err != nil {
				return nil
			}
		case <-tick.C:
			_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return nil
			}
		case <-done:
			return nil
		case <-r.Context().Done():
			return nil
		}
	}
}

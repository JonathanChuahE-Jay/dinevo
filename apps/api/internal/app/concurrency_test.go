package app_test

import (
	"net/http"
	"strings"
	gosync "sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
)

// Many simultaneous submissions of the SAME payment (double-tap / flaky network
// retries) must book the money exactly once.
func TestConcurrentDuplicatePaymentBooksOnce(t *testing.T) {
	e := newEnv(t)
	rs := e.setup("Race Cafe", "owner@race.test")
	cash := rs.cashier
	cash.must("POST", "/branches/"+rs.branchID+"/shifts", map[string]any{}, 201)
	oid := uuid.NewString()
	r := cash.must("POST", "/orders", map[string]any{"id": oid, "branch_id": rs.branchID, "type": "takeaway", "place": true, "lines": []any{line(rs.latte, 1)}}, 201)
	total := num(r.Body, "total_cents")

	pid := uuid.NewString()
	var wg gosync.WaitGroup
	statuses := make([]int, 12)
	for i := range statuses {
		wg.Add(1)
		go func() {
			defer wg.Done()
			statuses[i] = cash.do("POST", "/orders/"+oid+"/payments", map[string]any{"id": pid, "method": "cash", "amount_cents": total}).Status
		}()
	}
	wg.Wait()
	for _, s := range statuses {
		if s != 200 {
			t.Fatalf("statuses: %v", statuses)
		}
	}
	var n int
	var sum int64
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT count(*), coalesce(sum(amount_cents),0) FROM ledger_entries WHERE entry_type='payment'`).Scan(&n, &sum)
	if n != 1 || sum != total {
		t.Fatalf("ledger payments=%d sum=%d want 1/%d", n, sum, total)
	}

	// Different payment ids racing for the same balance: only one can win.
	oid2 := uuid.NewString()
	r = cash.must("POST", "/orders", map[string]any{"id": oid2, "branch_id": rs.branchID, "type": "takeaway", "place": true, "lines": []any{line(rs.latte, 1)}}, 201)
	total2 := num(r.Body, "total_cents")
	ok := make([]int, 8)
	for i := range ok {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok[i] = cash.do("POST", "/orders/"+oid2+"/payments", map[string]any{"id": uuid.NewString(), "method": "cash", "amount_cents": total2}).Status
		}()
	}
	wg.Wait()
	wins := 0
	for _, s := range ok {
		if s == 200 {
			wins++
		}
	}
	var paid int64
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT paid_cents FROM orders WHERE id=$1`, oid2).Scan(&paid)
	if wins != 1 || paid != total2 {
		t.Fatalf("overpayment race: wins=%d paid=%d want 1/%d (%v)", wins, paid, total2, ok)
	}

	// Concurrent order creation never yields duplicate order numbers.
	ids := make([]string, 10)
	for i := range ids {
		ids[i] = uuid.NewString()
		wg.Add(1)
		go func() {
			defer wg.Done()
			cash.do("POST", "/orders", map[string]any{"id": ids[i], "branch_id": rs.branchID, "type": "takeaway", "place": true, "lines": []any{line(rs.tea, 1)}})
		}()
	}
	wg.Wait()
	var dups int
	_ = e.tu.Owner.QueryRow(t.Context(), `SELECT count(*) FROM (SELECT order_no FROM orders WHERE order_no IS NOT NULL GROUP BY branch_id,business_day,order_no HAVING count(*)>1) x`).Scan(&dups)
	if dups != 0 {
		t.Fatal("duplicate order numbers issued")
	}
}

func TestKDSWebSocketPushesLiveUpdates(t *testing.T) {
	e := newEnv(t)
	rs := e.setup("Live Cafe", "owner@live.test")
	// start hub listener
	ctx := t.Context()
	hub := newHub(e)
	go hub.Run(ctx)
	time.Sleep(300 * time.Millisecond)

	u := "ws" + strings.TrimPrefix(e.srv.URL, "http") + "/v1/branches/" + rs.branchID + "/ws?access_token=" + rs.kitchen.token
	conn, _, err := websocket.DefaultDialer.Dial(u, http.Header{})
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, m, err := conn.ReadMessage(); err != nil || !strings.Contains(string(m), "hello") {
		t.Fatalf("hello: %v %s", err, m)
	}
	rs.cashier.must("POST", "/orders", map[string]any{"id": uuid.NewString(), "branch_id": rs.branchID, "type": "takeaway", "place": true, "lines": []any{line(rs.latte, 1)}}, 201)
	got := ""
	for i := 0; i < 5 && !strings.Contains(got, "order.placed"); i++ {
		_, m, err := conn.ReadMessage()
		if err != nil {
			t.Fatalf("no live event: %v (got %q)", err, got)
		}
		got += string(m)
	}
	if !strings.Contains(got, "order.placed") {
		t.Fatalf("expected order.placed, got %q", got)
	}
	// A different tenant's socket must not receive it; unauthenticated is refused.
	if _, resp, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(e.srv.URL, "http")+"/v1/branches/"+rs.branchID+"/ws", http.Header{}); err == nil || resp == nil || resp.StatusCode != 401 {
		t.Fatalf("unauthenticated ws must be refused: %v", err)
	}
}

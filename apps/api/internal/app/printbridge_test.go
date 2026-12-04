package app_test

import (
	"bytes"
	"io"
	"net"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

// End-to-end: an order is paid, a receipt is queued, the real print-bridge binary polls the API and writes the
// ESC/POS bytes to a (fake) network printer on a raw TCP socket, then reports success.
func TestPrintBridgeDeliversReceiptToNetworkPrinter(t *testing.T) {
	bin := os.Getenv("PRINT_BRIDGE_BIN")
	if bin == "" {
		t.Skip("set PRINT_BRIDGE_BIN to the built tools/print-bridge binary")
	}
	e := newEnv(t)
	rs := e.setup("Print Cafe", "owner@print.test")
	// A fake printer: accept one connection and capture everything written.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	got := make(chan []byte, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
		b, _ := io.ReadAll(c)
		got <- b
	}()
	port := ln.Addr().(*net.TCPAddr).Port
	rs.owner.must("POST", "/branches/"+rs.branchID+"/printers", map[string]any{"name": "Till", "kind": "receipt", "host": "127.0.0.1", "port": port, "paper_width": 48}, 201)
	rs.cashier.must("POST", "/branches/"+rs.branchID+"/shifts", map[string]any{}, 201)
	oid := uuid.NewString()
	o := rs.cashier.must("POST", "/orders", map[string]any{"id": oid, "branch_id": rs.branchID, "type": "takeaway", "place": true, "lines": []any{line(rs.latte, 1)}}, 201)
	rs.cashier.must("POST", "/orders/"+oid+"/payments", map[string]any{"id": uuid.NewString(), "method": "cash", "amount_cents": num(o.Body, "total_cents")}, 200)
	rs.cashier.must("POST", "/orders/"+oid+"/print?kind=receipt", nil, 202)
	rs.cashier.expectErr("POST", "/orders/"+oid+"/print?kind=kitchen", nil, 409, "no_printer")
	// Printing needs printer.manage to poll the queue: cashiers are refused.
	rs.cashier.expectErr("GET", "/branches/"+rs.branchID+"/print-jobs/pending", nil, 403, "forbidden")

	cmd := exec.Command(bin)
	cmd.Env = append(os.Environ(), "PRINT_API="+e.srv.URL, "PRINT_TOKEN="+rs.owner.token, "PRINT_BRANCH="+rs.branchID)
	logs := &syncBuf{}
	cmd.Stdout, cmd.Stderr = logs, logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _, _ = cmd.Process.Wait() }()
	select {
	case b := <-got:
		if len(b) < 10 || b[0] != 0x1b || b[1] != 0x40 || !bytes.Contains(b, []byte("TOTAL")) || !bytes.Contains(b, []byte("Print Cafe")) {
			t.Fatalf("printer received unexpected bytes: %q", b)
		}
		if !bytes.Contains(b, []byte{0x1d, 0x56, 0x42}) {
			t.Fatal("receipt must end with a cut command")
		}
	case <-time.After(15 * time.Second):
		t.Fatalf("printer never received the job; bridge log:\n%s", logs.String())
	}
	deadline := time.Now().Add(8 * time.Second)
	for {
		var status string
		_ = e.tu.Owner.QueryRow(t.Context(), `SELECT status FROM print_jobs`).Scan(&status)
		if status == "printed" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("job status %q, want printed; log:\n%s", status, logs.String())
		}
		time.Sleep(200 * time.Millisecond)
	}
	if strings.Contains(logs.String(), "failed") {
		t.Fatalf("bridge reported failure: %s", logs.String())
	}
}

// syncBuf is a bytes.Buffer safe for the child process's output goroutine to write while the test reads.
type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) { s.mu.Lock(); defer s.mu.Unlock(); return s.b.Write(p) }
func (s *syncBuf) String() string              { s.mu.Lock(); defer s.mu.Unlock(); return s.b.String() }

package app_test

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/dinevo/restaurant-os/api/internal/clock"
)

// Money booked at 00:30 Malaysian time (still the previous day in UTC) must belong to the NEW local
// business day in settlements, ledger exports and reports. This guards against the UTC/local mix-up that
// only shows up for a few hours each day.
func TestBusinessDayBoundaryIsLocalNotUTC(t *testing.T) {
	e := newEnv(t)
	adm := e.admin()
	rs := e.setup("Midnight Cafe", "owner@midnight.test")
	// Two card payments: 23:30 on local day D and 00:30 on local day D+1.
	d := clock.StartOfToday().AddDate(0, 0, -3)
	late := time.Date(d.Year(), d.Month(), d.Day(), 23, 30, 0, 0, clock.Loc)
	early := late.Add(time.Hour)
	mk := func(at time.Time) {
		oid := uuid.New()
		_, err := e.tu.Owner.Exec(t.Context(), `INSERT INTO orders(id,merchant_id,branch_id,business_day,type,status,subtotal_cents,total_cents,paid_cents,source,order_no) VALUES($1,$2,$3,$4::date,'takeaway','completed',1000,1000,1000,'qr',$5)`,
			oid, rs.merchantID, rs.branchID, at.In(clock.Loc).Format("2006-01-02"), at.Unix()%100000)
		if err != nil {
			t.Fatal(err)
		}
		pid := uuid.New()
		if _, err := e.tu.Owner.Exec(t.Context(), `INSERT INTO payments(id,merchant_id,branch_id,order_id,method,provider,provider_ref,amount_cents,status,captured_at,created_at) VALUES($1,$2,$3,$4,'card','mock','r',1000,'captured',$5,$5)`,
			pid, rs.merchantID, rs.branchID, oid, at); err != nil {
			t.Fatal(err)
		}
		if _, err := e.tu.Owner.Exec(t.Context(), `INSERT INTO ledger_entries(merchant_id,branch_id,order_id,payment_id,entry_type,method,amount_cents,created_at) VALUES($1,$2,$3,$4,'payment','card',1000,$5)`,
			rs.merchantID, rs.branchID, oid, pid, at); err != nil {
			t.Fatal(err)
		}
	}
	mk(late)
	mk(early)
	day1 := late.Format("2006-01-02")
	day2 := early.Format("2006-01-02")
	if day1 == day2 {
		t.Fatal("test setup: payments must straddle local midnight")
	}
	gross := func(from, to string) int64 {
		var g int64
		a := newApp(e)
		_ = a
		r := adm.must("POST", "/admin/settlements/run", map[string]any{"from": from, "to": to}, 200)
		_ = r
		_ = e.tu.Owner.QueryRow(t.Context(), `SELECT coalesce(sum(gross_online_cents),0) FROM settlements WHERE period_start=$1::date AND period_end=$2::date`, from, to).Scan(&g)
		return g
	}
	if g := gross(day1, day1); g != 1000 {
		t.Fatalf("local day %s must contain only the 23:30 payment, got %d", day1, g)
	}
	if g := gross(day2, day2); g != 1000 {
		t.Fatalf("local day %s must contain only the 00:30 payment, got %d", day2, g)
	}
	// Ledger export by local day.
	r := rs.owner.must("GET", "/reports/ledger?from="+day2+"&to="+day2, nil, 200)
	if len(jsonArr(r.Raw)) != 1 {
		t.Fatalf("ledger for %s: %s", day2, r.Raw)
	}
	r = rs.owner.must("GET", "/reports/ledger?from="+day1+"&to="+day2, nil, 200)
	if len(jsonArr(r.Raw)) != 2 || !strings.Contains(string(r.Raw), "payment") {
		t.Fatalf("ledger range: %s", r.Raw)
	}
	// Past-date rule for e-invoice uses the business date: yesterday is accepted, today is not.
	rs.owner.must("PUT", "/einvoice/settings", map[string]any{"enabled": true, "tin": "C1", "brn": "B1", "msic_code": "56101", "legal_name": "X", "address": "Y", "consolidated_b2c": true}, 200)
	rs.owner.expectErr("POST", "/einvoice/consolidate", map[string]any{"day": clock.Today()}, 400, "bad_request")
	rs.owner.must("POST", "/einvoice/consolidate", map[string]any{"day": day1}, 201)
}

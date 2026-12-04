// Package clock fixes the platform's business timezone. Dates that mean "a business day" (settlement
// periods, report ranges, e-invoice days) are interpreted in this zone, never in the server's or UTC,
// so behaviour is identical on a laptop, in CI and in a UTC container.
package clock

import (
	"os"
	"time"
)

// Loc is the platform timezone (default Asia/Kuala_Lumpur; override with PLATFORM_TIMEZONE).
var Loc = load()

func load() *time.Location {
	name := os.Getenv("PLATFORM_TIMEZONE")
	if name == "" {
		name = "Asia/Kuala_Lumpur"
	}
	if l, err := time.LoadLocation(name); err == nil {
		return l
	}
	return time.FixedZone("MYT", 8*3600) // Malaysia has no DST; safe fallback when tzdata is missing
}

// Name is the IANA name for SQL AT TIME ZONE / session settings.
func Name() string { return Loc.String() }

// Now is the current time in the platform zone.
func Now() time.Time { return time.Now().In(Loc) }

// Today is the current business date (YYYY-MM-DD) in the platform zone.
func Today() string { return Now().Format("2006-01-02") }

// ParseDate parses YYYY-MM-DD as local midnight in the platform zone.
func ParseDate(s string) (time.Time, error) { return time.ParseInLocation("2006-01-02", s, Loc) }

// StartOfToday is local midnight today in the platform zone.
func StartOfToday() time.Time {
	n := Now()
	return time.Date(n.Year(), n.Month(), n.Day(), 0, 0, 0, 0, Loc)
}

package auth

import (
	"net"
	"net/http"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/dinevo/restaurant-os/api/internal/httpx"
)

type pgxTx = pgx.Tx

func nilIfZero(id *httpx.Identity) any {
	if id.MembershipID == uuid.Nil {
		return nil
	}
	return id.MembershipID
}

// clientIP uses the socket peer address. Behind a trusted reverse proxy, set the
// proxy to overwrite X-Real-IP and run chi's RealIP middleware in front of this.
func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

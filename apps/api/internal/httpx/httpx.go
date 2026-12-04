// Package httpx has JSON helpers, typed errors and request-scoped identity.
package httpx

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"

	"github.com/google/uuid"
)

// Error is a client-visible failure.
type Error struct {
	Status  int            `json:"-"`
	Code    string         `json:"code"`
	Message string         `json:"message"`
	Details map[string]any `json:"details,omitempty"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

func Err(status int, code, msg string) *Error {
	return &Error{Status: status, Code: code, Message: msg}
}
func BadRequest(msg string) *Error     { return Err(400, "bad_request", msg) }
func NotFound(what string) *Error      { return Err(404, "not_found", what+" not found") }
func Conflict(code, msg string) *Error { return Err(409, code, msg) }
func Forbidden(msg string) *Error      { return Err(403, "forbidden", msg) }
func Unauthorized(msg string) *Error   { return Err(401, "unauthorized", msg) }

func (e *Error) With(k string, v any) *Error {
	c := *e
	c.Details = map[string]any{}
	for kk, vv := range e.Details {
		c.Details[kk] = vv
	}
	c.Details[k] = v
	return &c
}

// Identity is the authenticated principal for a request.
type Identity struct {
	UserID        uuid.UUID
	MerchantID    uuid.UUID
	MembershipID  uuid.UUID
	BranchID      *uuid.UUID // nil = all branches
	Role          string
	Perms         map[string]bool
	PlatformAdmin bool
	CustomerID    uuid.UUID // set for end-customer tokens
	System        bool      // synthetic identity for public/QR flows (no staff member)
}

func (i *Identity) Can(p string) bool { return i != nil && (i.Perms[p] || i.Perms["*"]) }

// CanBranch reports whether the identity may act in the branch.
func (i *Identity) CanBranch(b uuid.UUID) bool {
	return i != nil && (i.BranchID == nil || *i.BranchID == b)
}

type ctxKey int

const identKey ctxKey = 1

func WithIdentity(ctx context.Context, id *Identity) context.Context {
	return context.WithValue(ctx, identKey, id)
}

func IdentityFrom(ctx context.Context) *Identity {
	id, _ := ctx.Value(identKey).(*Identity)
	return id
}

// Handler is an error-returning http handler.
type Handler func(w http.ResponseWriter, r *http.Request) error

func (h Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if err := h(w, r); err != nil {
		WriteError(w, r, err)
	}
}

func WriteError(w http.ResponseWriter, r *http.Request, err error) {
	var he *Error
	if !errors.As(err, &he) {
		slog.ErrorContext(r.Context(), "internal error", "err", err, "path", r.URL.Path)
		he = Err(500, "internal", "internal server error")
	}
	JSON(w, he.Status, map[string]any{"error": he})
}

func JSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}

// Decode reads a JSON body with a size cap and rejects unknown fields.
func Decode(r *http.Request, dst any) error {
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return BadRequest("invalid JSON body: " + err.Error())
	}
	return nil
}

// Require returns the identity or a 401, and checks permissions.
func Require(r *http.Request, perms ...string) (*Identity, error) {
	id := IdentityFrom(r.Context())
	if id == nil {
		return nil, Unauthorized("authentication required")
	}
	for _, p := range perms {
		if !id.Can(p) {
			return nil, Forbidden("missing permission " + p)
		}
	}
	return id, nil
}

// RequireTenant is Require + a tenant (non platform-admin-only) identity.
func RequireTenant(r *http.Request, perms ...string) (*Identity, error) {
	id, err := Require(r, perms...)
	if err != nil {
		return nil, err
	}
	if id.MerchantID == uuid.Nil {
		return nil, Forbidden("merchant context required")
	}
	return id, nil
}

func ParseUUID(s, what string) (uuid.UUID, error) {
	u, err := uuid.Parse(s)
	if err != nil {
		return uuid.Nil, BadRequest("invalid " + what)
	}
	return u, nil
}

// MemberOrNil returns the membership id for FK columns, or NULL for system actors.
func MemberOrNil(i *Identity) any {
	if i == nil || i.MembershipID == uuid.Nil {
		return nil
	}
	return i.MembershipID
}

// SystemIdentity builds a synthetic tenant identity for customer-originated flows
// (QR ordering, online payments). Permissions are limited to what the flow needs.
func SystemIdentity(merchant uuid.UUID, perms ...string) *Identity {
	p := map[string]bool{}
	for _, x := range perms {
		p[x] = true
	}
	return &Identity{MerchantID: merchant, Perms: p, System: true}
}

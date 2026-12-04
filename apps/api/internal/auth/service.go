// Package auth implements identity: signup, password/PIN login, JWT access
// tokens, rotating refresh tokens with reuse detection, and role switching.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/argon2"

	"github.com/dinevo/restaurant-os/api/internal/audit"
	"github.com/dinevo/restaurant-os/api/internal/db"
	"github.com/dinevo/restaurant-os/api/internal/httpx"
)

type Service struct {
	DB          *db.DB
	Secret      []byte
	AccessTTL   time.Duration
	RefreshTTL  time.Duration
	AutoApprove bool
	Now         func() time.Time
}

func New(d *db.DB, secret string, access, refresh time.Duration, autoApprove bool) *Service {
	return &Service{DB: d, Secret: []byte(secret), AccessTTL: access, RefreshTTL: refresh, AutoApprove: autoApprove, Now: time.Now}
}

// ---- password hashing (argon2id) ----

func HashSecret(s string) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	h := argon2.IDKey([]byte(s), salt, 2, 32*1024, 2, 32)
	return fmt.Sprintf("$argon2id$%s$%s", base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(h)), nil
}

func VerifySecret(s, enc string) bool {
	p := strings.Split(enc, "$")
	if len(p) != 4 || p[1] != "argon2id" {
		return false
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(p[2])
	want, err2 := base64.RawStdEncoding.DecodeString(p[3])
	if err1 != nil || err2 != nil {
		return false
	}
	got := argon2.IDKey([]byte(s), salt, 2, 32*1024, 2, 32)
	return subtle.ConstantTimeCompare(got, want) == 1
}

// dummy hash so unknown users cost the same as wrong passwords.
var dummyHash, _ = HashSecret("not-a-real-password")

// ---- tokens ----

type Claims struct {
	MembershipID string `json:"mid,omitempty"`
	MerchantID   string `json:"m,omitempty"`
	jwt.RegisteredClaims
}

type Tokens struct {
	AccessToken  string    `json:"access_token"`
	RefreshToken string    `json:"refresh_token"`
	ExpiresAt    time.Time `json:"expires_at"`
}

func (s *Service) signAccess(userID, membershipID, merchantID uuid.UUID) (string, time.Time, error) {
	exp := s.Now().Add(s.AccessTTL)
	c := Claims{RegisteredClaims: jwt.RegisteredClaims{Subject: userID.String(), ExpiresAt: jwt.NewNumericDate(exp), IssuedAt: jwt.NewNumericDate(s.Now())}}
	if membershipID != uuid.Nil {
		c.MembershipID = membershipID.String()
		c.MerchantID = merchantID.String()
	}
	t, err := jwt.NewWithClaims(jwt.SigningMethodHS256, c).SignedString(s.Secret)
	return t, exp, err
}

func hashToken(t string) string { h := sha256.Sum256([]byte(t)); return hex.EncodeToString(h[:]) }

func newOpaque() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func (s *Service) issue(ctx context.Context, tx pgx.Tx, userID, membershipID, merchantID, family uuid.UUID) (*Tokens, error) {
	access, exp, err := s.signAccess(userID, membershipID, merchantID)
	if err != nil {
		return nil, err
	}
	refresh, err := newOpaque()
	if err != nil {
		return nil, err
	}
	var mid any
	if membershipID != uuid.Nil {
		mid = membershipID
	}
	if _, err := tx.Exec(ctx, `INSERT INTO refresh_tokens(user_id, membership_id, family_id, token_hash, expires_at) VALUES($1,$2,$3,$4,$5)`,
		userID, mid, family, hashToken(refresh), s.Now().Add(s.RefreshTTL)); err != nil {
		return nil, err
	}
	return &Tokens{AccessToken: access, RefreshToken: refresh, ExpiresAt: exp}, nil
}

// ---- signup ----

var slugRe = regexp.MustCompile(`[^a-z0-9]+`)

func Slugify(s string) string {
	s = strings.Trim(slugRe.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if s == "" {
		s = "restaurant"
	}
	return s
}

type SignupInput struct {
	MerchantName string `json:"merchant_name"`
	OwnerName    string `json:"owner_name"`
	Email        string `json:"email"`
	Password     string `json:"password"`
	BranchName   string `json:"branch_name"`
}

type MerchantSummary struct {
	ID     uuid.UUID `json:"id"`
	Name   string    `json:"name"`
	Status string    `json:"status"`
}

// Signup creates a merchant, system roles, first branch and the owner account.
// Merchants start 'pending' (Super Admin approval) unless AUTO_APPROVE_MERCHANTS is set.
func (s *Service) Signup(ctx context.Context, in SignupInput) (*MerchantSummary, error) {
	in.Email = strings.ToLower(strings.TrimSpace(in.Email))
	if len(strings.TrimSpace(in.MerchantName)) < 2 || len(strings.TrimSpace(in.OwnerName)) < 1 || !strings.Contains(in.Email, "@") {
		return nil, httpx.BadRequest("merchant_name, owner_name and a valid email are required")
	}
	if len(in.Password) < 8 {
		return nil, httpx.BadRequest("password must be at least 8 characters")
	}
	if in.BranchName == "" {
		in.BranchName = "Main branch"
	}
	hash, err := HashSecret(in.Password)
	if err != nil {
		return nil, err
	}
	status := "pending"
	if s.AutoApprove {
		status = "active"
	}
	var out MerchantSummary
	err = s.DB.PlatformTx(ctx, func(tx pgx.Tx) error {
		slug := Slugify(in.MerchantName)
		for i := 0; ; i++ {
			cand := slug
			if i > 0 {
				cand = fmt.Sprintf("%s-%d", slug, i+1)
			}
			var exists bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM merchants WHERE slug=$1)`, cand).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				slug = cand
				break
			}
		}
		var mid uuid.UUID
		if err := tx.QueryRow(ctx, `INSERT INTO merchants(name, slug, status) VALUES($1,$2,$3) RETURNING id`, in.MerchantName, slug, status).Scan(&mid); err != nil {
			return err
		}
		roleIDs := map[string]uuid.UUID{}
		for name, perms := range SystemRoles {
			var rid uuid.UUID
			if err := tx.QueryRow(ctx, `INSERT INTO roles(merchant_id,name,permissions,is_system) VALUES($1,$2,$3,true) RETURNING id`, mid, name, perms).Scan(&rid); err != nil {
				return err
			}
			roleIDs[name] = rid
		}
		var branchID uuid.UUID
		if err := tx.QueryRow(ctx, `INSERT INTO branches(merchant_id,name) VALUES($1,$2) RETURNING id`, mid, in.BranchName).Scan(&branchID); err != nil {
			return err
		}
		var uid uuid.UUID
		err := tx.QueryRow(ctx, `INSERT INTO users(email,name,password_hash) VALUES($1,$2,$3) RETURNING id`, in.Email, in.OwnerName, hash).Scan(&uid)
		if db.IsUnique(err) {
			// Existing user: they must prove ownership of the account by logging in; do not attach silently.
			return httpx.Conflict("email_taken", "an account with this email already exists; log in and create the restaurant from your account")
		}
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO memberships(merchant_id,user_id,role_id) VALUES($1,$2,$3)`, mid, uid, roleIDs["owner"]); err != nil {
			return err
		}
		out = MerchantSummary{ID: mid, Name: in.MerchantName, Status: status}
		return audit.Log(ctx, tx, &httpx.Identity{UserID: uid}, mid, audit.Entry{Action: "merchant.signup", EntityType: "merchant", EntityID: mid.String(), After: out})
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// ---- login ----

type Membership struct {
	ID           uuid.UUID  `json:"id"`
	MerchantID   uuid.UUID  `json:"merchant_id"`
	MerchantName string     `json:"merchant_name"`
	BranchID     *uuid.UUID `json:"branch_id,omitempty"`
	Role         string     `json:"role"`
}

type LoginResult struct {
	Tokens      *Tokens      `json:"tokens"`
	User        UserInfo     `json:"user"`
	Memberships []Membership `json:"memberships"`
	Active      *Membership  `json:"active,omitempty"`
}

type UserInfo struct {
	ID            uuid.UUID `json:"id"`
	Name          string    `json:"name"`
	Email         string    `json:"email"`
	PlatformAdmin bool      `json:"platform_admin"`
}

var errBadCreds = httpx.Unauthorized("invalid credentials")

func (s *Service) memberships(ctx context.Context, q interface {
	Query(context.Context, string, ...any) (pgx.Rows, error)
}, userID uuid.UUID) ([]Membership, error) {
	rows, err := q.Query(ctx, `SELECT m.id, m.merchant_id, mc.name, m.branch_id, r.name
		FROM memberships m JOIN merchants mc ON mc.id=m.merchant_id JOIN roles r ON r.id=m.role_id
		WHERE m.user_id=$1 AND m.active AND mc.status='active' ORDER BY mc.name, r.name`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Membership{} // never nil: a nil slice serialises as JSON null and breaks clients that read .length
	for rows.Next() {
		var m Membership
		if err := rows.Scan(&m.ID, &m.MerchantID, &m.MerchantName, &m.BranchID, &m.Role); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// Login authenticates by email+password. If the user has exactly one membership
// the token is scoped to it; otherwise the client picks one with SwitchContext.
func (s *Service) Login(ctx context.Context, email, password string) (*LoginResult, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	var res *LoginResult
	err := s.DB.PlatformTx(ctx, func(tx pgx.Tx) error {
		var u UserInfo
		var hash, status string
		err := tx.QueryRow(ctx, `SELECT id, name, email, password_hash, status, is_platform_admin FROM users WHERE lower(email)=$1`, email).
			Scan(&u.ID, &u.Name, &u.Email, &hash, &status, &u.PlatformAdmin)
		if errors.Is(err, pgx.ErrNoRows) {
			VerifySecret(password, dummyHash)
			return errBadCreds
		}
		if err != nil {
			return err
		}
		if !VerifySecret(password, hash) || status != "active" {
			return errBadCreds
		}
		ms, err := s.memberships(ctx, tx, u.ID)
		if err != nil {
			return err
		}
		var active *Membership
		var mid, merchant uuid.UUID
		if len(ms) == 1 {
			active = &ms[0]
			mid, merchant = active.ID, active.MerchantID
		}
		tk, err := s.issue(ctx, tx, u.ID, mid, merchant, uuid.New())
		if err != nil {
			return err
		}
		res = &LoginResult{Tokens: tk, User: u, Memberships: ms, Active: active}
		return nil
	})
	return res, err
}

const (
	pinMaxFails = 5
	pinLockFor  = 5 * time.Minute
)

// PinLogin signs a cashier in on a shared device: merchant slug + staff code + PIN.
func (s *Service) PinLogin(ctx context.Context, merchantSlug, staffCode, pin string) (*LoginResult, error) {
	var res *LoginResult
	// The failure counter must persist even when we return an error, so it is
	// written in its own transaction.
	var memID uuid.UUID
	var userID uuid.UUID
	var merchantID uuid.UUID
	var hash *string
	var lockedUntil *time.Time
	err := s.DB.Platform.QueryRow(ctx, `SELECT m.id, m.user_id, m.merchant_id, m.pin_hash, m.pin_locked_until
		FROM memberships m JOIN merchants mc ON mc.id=m.merchant_id
		WHERE mc.slug=$1 AND m.staff_code=$2 AND m.active AND mc.status='active'`, merchantSlug, staffCode).
		Scan(&memID, &userID, &merchantID, &hash, &lockedUntil)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && hash == nil) {
		VerifySecret(pin, dummyHash)
		return nil, errBadCreds
	}
	if err != nil {
		return nil, err
	}
	if lockedUntil != nil && lockedUntil.After(s.Now()) {
		return nil, httpx.Err(429, "pin_locked", "too many attempts; try again later")
	}
	if !VerifySecret(pin, *hash) {
		_, _ = s.DB.Platform.Exec(ctx, `UPDATE memberships SET
			pin_locked_until = CASE WHEN pin_failed+1 >= $2 THEN $3::timestamptz ELSE pin_locked_until END,
			pin_failed = CASE WHEN pin_failed+1 >= $2 THEN 0 ELSE pin_failed+1 END WHERE id=$1`, memID, pinMaxFails, s.Now().Add(pinLockFor))
		return nil, errBadCreds
	}
	err = s.DB.PlatformTx(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE memberships SET pin_failed=0, pin_locked_until=NULL WHERE id=$1`, memID); err != nil {
			return err
		}
		var u UserInfo
		if err := tx.QueryRow(ctx, `SELECT id,name,email,is_platform_admin FROM users WHERE id=$1 AND status='active'`, userID).Scan(&u.ID, &u.Name, &u.Email, &u.PlatformAdmin); err != nil {
			return errBadCreds
		}
		ms, err := s.memberships(ctx, tx, userID)
		if err != nil {
			return err
		}
		var active *Membership
		for i := range ms {
			if ms[i].ID == memID {
				active = &ms[i]
			}
		}
		if active == nil {
			return errBadCreds
		}
		tk, err := s.issue(ctx, tx, userID, memID, merchantID, uuid.New())
		if err != nil {
			return err
		}
		res = &LoginResult{Tokens: tk, User: u, Memberships: ms, Active: active}
		return nil
	})
	return res, err
}

// SwitchContext re-issues tokens scoped to another membership of the same user.
func (s *Service) SwitchContext(ctx context.Context, userID, membershipID uuid.UUID) (*LoginResult, error) {
	var res *LoginResult
	err := s.DB.PlatformTx(ctx, func(tx pgx.Tx) error {
		ms, err := s.memberships(ctx, tx, userID)
		if err != nil {
			return err
		}
		var active *Membership
		for i := range ms {
			if ms[i].ID == membershipID {
				active = &ms[i]
			}
		}
		if active == nil {
			return httpx.Forbidden("not a member of that context")
		}
		var u UserInfo
		if err := tx.QueryRow(ctx, `SELECT id,name,email,is_platform_admin FROM users WHERE id=$1`, userID).Scan(&u.ID, &u.Name, &u.Email, &u.PlatformAdmin); err != nil {
			return err
		}
		tk, err := s.issue(ctx, tx, userID, active.ID, active.MerchantID, uuid.New())
		if err != nil {
			return err
		}
		res = &LoginResult{Tokens: tk, User: u, Memberships: ms, Active: active}
		return nil
	})
	return res, err
}

// Refresh rotates a refresh token. Presenting an already-used token revokes the
// whole family (theft detection).
func (s *Service) Refresh(ctx context.Context, token string) (*Tokens, error) {
	var tk *Tokens
	var reuse bool
	err := s.DB.PlatformTx(ctx, func(tx pgx.Tx) error {
		var id, userID, family uuid.UUID
		var mid *uuid.UUID
		var expires time.Time
		var used, revoked *time.Time
		err := tx.QueryRow(ctx, `SELECT id, user_id, membership_id, family_id, expires_at, used_at, revoked_at
			FROM refresh_tokens WHERE token_hash=$1 FOR UPDATE`, hashToken(token)).Scan(&id, &userID, &mid, &family, &expires, &used, &revoked)
		if errors.Is(err, pgx.ErrNoRows) {
			return errBadCreds
		}
		if err != nil {
			return err
		}
		if revoked != nil || expires.Before(s.Now()) {
			return errBadCreds
		}
		if used != nil {
			reuse = true
			return nil
		}
		var merchant uuid.UUID
		var membership uuid.UUID
		if mid != nil {
			membership = *mid
			// Membership must still be active with an active merchant.
			err := tx.QueryRow(ctx, `SELECT m.merchant_id FROM memberships m JOIN merchants mc ON mc.id=m.merchant_id
				JOIN users u ON u.id=m.user_id WHERE m.id=$1 AND m.active AND mc.status='active' AND u.status='active'`, membership).Scan(&merchant)
			if err != nil {
				return errBadCreds
			}
		} else if err := tx.QueryRow(ctx, `SELECT id FROM users WHERE id=$1 AND status='active'`, userID).Scan(&userID); err != nil {
			return errBadCreds
		}
		if _, err := tx.Exec(ctx, `UPDATE refresh_tokens SET used_at=now() WHERE id=$1`, id); err != nil {
			return err
		}
		tk, err = s.issue(ctx, tx, userID, membership, merchant, family)
		return err
	})
	if err != nil {
		return nil, err
	}
	if reuse {
		// Outside the failed tx so the revocation persists.
		_, _ = s.DB.Platform.Exec(ctx, `UPDATE refresh_tokens SET revoked_at=now() WHERE family_id=(SELECT family_id FROM refresh_tokens WHERE token_hash=$1)`, hashToken(token))
		return nil, errBadCreds
	}
	return tk, nil
}

func (s *Service) Logout(ctx context.Context, token string) error {
	_, err := s.DB.Platform.Exec(ctx, `UPDATE refresh_tokens SET revoked_at=now() WHERE family_id=(SELECT family_id FROM refresh_tokens WHERE token_hash=$1)`, hashToken(token))
	return err
}

// ---- middleware ----

// Authenticate verifies the bearer token and loads the live membership,
// role permissions and merchant status, so suspensions take effect immediately.
func (s *Service) Authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := r.Header.Get("Authorization")
		tok := strings.TrimPrefix(h, "Bearer ")
		if tok == "" || tok == h {
			// WebSocket browsers cannot set headers; allow ?access_token= for ws only.
			if r.Header.Get("Upgrade") == "websocket" {
				tok = r.URL.Query().Get("access_token")
			}
		}
		if tok == "" {
			next.ServeHTTP(w, r)
			return
		}
		// Customer tokens and merchant API keys have their own authenticators; skip them here.
		if strings.HasPrefix(tok, "ros_") || isCustomerToken(tok, s.Secret) {
			next.ServeHTTP(w, r)
			return
		}
		id, err := s.Verify(r.Context(), tok)
		if err != nil {
			httpx.WriteError(w, r, err)
			return
		}
		next.ServeHTTP(w, r.WithContext(httpx.WithIdentity(r.Context(), id)))
	})
}

func (s *Service) Verify(ctx context.Context, tok string) (*httpx.Identity, error) {
	var c Claims
	t, err := jwt.ParseWithClaims(tok, &c, func(t *jwt.Token) (any, error) { return s.Secret, nil },
		jwt.WithValidMethods([]string{"HS256"}), jwt.WithTimeFunc(s.Now))
	if err != nil || !t.Valid {
		return nil, httpx.Unauthorized("invalid or expired token")
	}
	uid, err := uuid.Parse(c.Subject)
	if err != nil {
		return nil, httpx.Unauthorized("invalid token")
	}
	id := &httpx.Identity{UserID: uid, Perms: map[string]bool{}}
	var admin bool
	var status string
	if err := s.DB.Platform.QueryRow(ctx, `SELECT is_platform_admin, status FROM users WHERE id=$1`, uid).Scan(&admin, &status); err != nil || status != "active" {
		return nil, httpx.Unauthorized("account unavailable")
	}
	id.PlatformAdmin = admin
	if c.MembershipID == "" {
		return id, nil
	}
	mid, err := uuid.Parse(c.MembershipID)
	if err != nil {
		return nil, httpx.Unauthorized("invalid token")
	}
	var perms []string
	var branch *uuid.UUID
	err = s.DB.Platform.QueryRow(ctx, `SELECT m.merchant_id, m.branch_id, r.name, r.permissions
		FROM memberships m JOIN roles r ON r.id=m.role_id JOIN merchants mc ON mc.id=m.merchant_id
		WHERE m.id=$1 AND m.user_id=$2 AND m.active AND mc.status='active'`, mid, uid).Scan(&id.MerchantID, &branch, &id.Role, &perms)
	if err != nil {
		return nil, httpx.Unauthorized("membership no longer active")
	}
	id.MembershipID, id.BranchID = mid, branch
	for _, p := range perms {
		id.Perms[p] = true
	}
	return id, nil
}

// isCustomerToken reports whether tok is a validly signed token of kind "customer".
func isCustomerToken(tok string, secret []byte) bool {
	var c struct {
		Kind string `json:"kind"`
		jwt.RegisteredClaims
	}
	t, err := jwt.ParseWithClaims(tok, &c, func(*jwt.Token) (any, error) { return secret, nil }, jwt.WithValidMethods([]string{"HS256"}))
	return err == nil && t.Valid && c.Kind == "customer"
}

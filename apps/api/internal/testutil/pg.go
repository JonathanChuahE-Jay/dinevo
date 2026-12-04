// Package testutil starts a throw-away embedded Postgres for integration tests
// (no Docker required) and provisions a migrated database per test package.
package testutil

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	epg "github.com/fergusstrange/embedded-postgres"
	"github.com/jackc/pgx/v5"

	"github.com/dinevo/restaurant-os/api/internal/config"
	"github.com/dinevo/restaurant-os/api/internal/db"
	"github.com/dinevo/restaurant-os/api/internal/migrate"
)

const (
	AppPass      = "app_pw"
	PlatformPass = "plat_pw"
)

var (
	once    sync.Once
	pgPort  uint32
	pgErr   error
	pg      *epg.EmbeddedPostgres
	dbCount int
	mu      sync.Mutex
)

func freePort() uint32 {
	l, _ := net.Listen("tcp", "127.0.0.1:0")
	defer l.Close()
	return uint32(l.Addr().(*net.TCPAddr).Port)
}

func start() {
	pgPort = freePort()
	cache := filepath.Join(os.TempDir(), "restaurant-os-epg-cache")
	run, _ := os.MkdirTemp("", "epg-run-")
	pg = epg.NewDatabase(epg.DefaultConfig().
		Port(pgPort).
		RuntimePath(run).
		BinariesPath(filepath.Join(cache, "bin")).
		CachePath(cache).
		Username("postgres").Password("postgres").
		StartTimeout(60 * time.Second).
		Logger(nil))
	pgErr = pg.Start()
}

// Stop shuts the embedded server down; call from TestMain.
func Stop() {
	if pg != nil {
		_ = pg.Stop()
	}
}

// Env is a freshly migrated database with both pools open.
type Env struct {
	DB       *db.DB
	OwnerURL string
	Owner    *pgx.Conn
}

// New creates an isolated, migrated database. Tests in different packages can
// run in parallel because each gets its own embedded server process.
func New(t testing.TB) *Env {
	t.Helper()
	once.Do(start)
	if pgErr != nil {
		t.Fatalf("embedded postgres: %v", pgErr)
	}
	mu.Lock()
	dbCount++
	name := fmt.Sprintf("t%d_%d", os.Getpid(), dbCount)
	mu.Unlock()
	ctx := context.Background()
	admin := fmt.Sprintf("postgres://postgres:postgres@127.0.0.1:%d/postgres?sslmode=disable", pgPort)
	ac, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ac.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	ac.Close(ctx)
	owner := fmt.Sprintf("postgres://postgres:postgres@127.0.0.1:%d/%s?sslmode=disable", pgPort, name)
	if err := migrate.Bootstrap(ctx, owner, AppPass, PlatformPass); err != nil {
		t.Fatal(err)
	}
	if err := migrate.Up(ctx, owner); err != nil {
		t.Fatal(err)
	}
	appURL, _ := config.WithUser(owner, "restaurant_app", AppPass)
	platURL, _ := config.WithUser(owner, "restaurant_platform", PlatformPass)
	d, err := db.Open(ctx, appURL, platURL)
	if err != nil {
		t.Fatal(err)
	}
	oc, err := pgx.Connect(ctx, owner)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close(); oc.Close(ctx) })
	return &Env{DB: d, OwnerURL: owner, Owner: oc}
}

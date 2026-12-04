// Command devdb runs a local embedded PostgreSQL for development when Docker
// is not available. Data persists in $PGDATA_DIR (default ~/.cache/restaurant-os-pg).
// PostgreSQL requires a POSIX filesystem, so do not point this at a Windows
// drive mounted into WSL (/mnt/c, /mnt/e ...).
//
//	go run ./cmd/devdb      # listens on localhost:5432 (override with PGPORT)
package main

import (
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"syscall"

	epg "github.com/fergusstrange/embedded-postgres"
)

func main() {
	port := uint32(5432)
	if p, err := strconv.Atoi(os.Getenv("PGPORT")); err == nil {
		port = uint32(p)
	}
	root := os.Getenv("PGDATA_DIR")
	if root == "" {
		home, _ := os.UserHomeDir()
		root = filepath.Join(home, ".cache", "restaurant-os-pg")
	}
	db := epg.NewDatabase(epg.DefaultConfig().
		Port(port).Username("postgres").Password("postgres").Database("restaurant_os").
		DataPath(filepath.Join(root, "data")).RuntimePath(filepath.Join(root, "run")).
		BinariesPath(filepath.Join(root, "bin")).CachePath(filepath.Join(root, "cache")))
	if err := db.Start(); err != nil {
		fmt.Fprintln(os.Stderr, "start postgres:", err)
		os.Exit(1)
	}
	fmt.Printf("postgres ready: postgres://postgres:postgres@localhost:%d/restaurant_os?sslmode=disable\n", port)
	c := make(chan os.Signal, 1)
	signal.Notify(c, os.Interrupt, syscall.SIGTERM)
	<-c
	_ = db.Stop()
}

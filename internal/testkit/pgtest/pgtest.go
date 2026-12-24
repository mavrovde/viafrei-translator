//go:build integration

// Package pgtest gives the integration tests their database: a throwaway
// PostGIS migrated by the pinned viafrei-database image (database.pin), which
// scripts/integration.sh starts and names in PGTEST_OWNER_URL. The packages
// run one after the other (go test -p 1) and share it.
package pgtest

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
)

// EnvURL names the owner's URL of the test database. A test fails without it:
// a skipped integration test reads as a passed one.
const EnvURL = "PGTEST_OWNER_URL"

// SetupBound bounds a package's setup.
const SetupBound = time.Minute

// DB is the test database.
type DB struct{ OwnerURL string }

// Seeded is the test database with the owner's statements in seed run on it.
func Seeded(ctx context.Context, seed string) (*DB, error) {
	d := &DB{OwnerURL: os.Getenv(EnvURL)}
	if d.OwnerURL == "" {
		return nil, errors.New(EnvURL + " is not set: run scripts/integration.sh")
	}
	c, err := d.Owner(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = c.Close(ctx) }()
	if seed != "" {
		if _, err := c.Exec(ctx, seed); err != nil {
			return nil, err
		}
	}
	return d, nil
}

// Owner connects as the database's owner.
func (d *DB) Owner(ctx context.Context) (*pgx.Conn, error) { return pgx.Connect(ctx, d.OwnerURL) }

// Stop leaves the database to scripts/integration.sh, which removes it.
func (d *DB) Stop() {
	// Nothing to do: the script removes the container.
}

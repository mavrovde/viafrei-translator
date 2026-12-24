//go:build integration

package translatestore_test

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-translator/internal/adapters/translatestore"
	"github.com/mavrovde/viafrei-translator/internal/runtime/config"
	"github.com/mavrovde/viafrei-translator/internal/testkit/pgtest"
)

// writerRole is the translation cache's writer role the database image
// creates; the tests give it a fixed password, the same in every package
// that sets it, since a role is the cluster's.
const writerRole, writerPassword = "viafrei_translate", "translate-test-only"

var db *pgtest.DB

func TestMain(m *testing.M) {
	ctx, cancel := context.WithTimeout(context.Background(), pgtest.SetupBound)
	var err error
	db, err = pgtest.Seeded(ctx, "")
	if err == nil {
		err = password(ctx)
	}
	cancel()
	if err != nil {
		fmt.Fprintln(os.Stderr, "integration tests need a container runtime:", err)
		if db != nil {
			db.Stop()
		}
		os.Exit(1)
	}
	code := m.Run()
	db.Stop()
	os.Exit(code)
}

func password(ctx context.Context) error {
	c, err := db.Owner(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = c.Close(ctx) }()
	_, err = c.Exec(ctx, "alter role "+writerRole+" password '"+writerPassword+"'")
	return err
}

// writerURL is the writer role's URL on the test database, or on the
// database named instead.
func writerURL(t *testing.T, database string) string {
	t.Helper()
	u, err := url.Parse(db.OwnerURL)
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword(writerRole, writerPassword)
	if database != "" {
		u.Path = "/" + database
	}
	return u.String()
}

// configFor is the configuration of the writer at url.
func configFor(url string) *config.Config {
	cfg := config.Defaults()
	cfg.DB.URL = config.NewSecret(url)
	cfg.DB.WritePoolMax = 2
	return cfg
}

func open(t *testing.T) *translatestore.Store {
	t.Helper()
	pc, err := translatestore.PoolConfig(configFor(writerURL(t, "")))
	if err != nil {
		t.Fatal(err)
	}
	s := translatestore.Open(context.Background(), pc)
	t.Cleanup(s.Close)
	return s
}

func bounded(t *testing.T) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func key(n int) string { return fmt.Sprintf("%064x", n) }

const model = "api+opus-mt-de-fr@0123456789ab"

// A row is stored once, under its lock, as the writer role: a second fill
// sees it and stores nothing; a row whose lock another writer holds is
// skipped, its fill not run.
func TestARowIsStoredOnceUnderItsLock(t *testing.T) {
	ctx := bounded(t)
	s := open(t)
	if text, ok, err := s.Has(ctx, key(1), "fr", model); ok || text != "" || err != nil {
		t.Fatalf("an empty cache has %q %v %v", text, ok, err)
	}
	locked, err := s.Locked(ctx, key(1), "fr", model, func(have string, found bool) (string, bool) {
		if found || have != "" {
			t.Errorf("first fill sees %q %v", have, found)
		}
		return "Bouchon.", true
	})
	if !locked || err != nil {
		t.Fatalf("locked %v %v", locked, err)
	}
	if text, ok, err := s.Has(ctx, key(1), "fr", model); !ok || text != "Bouchon." || err != nil {
		t.Fatalf("stored %q %v %v", text, ok, err)
	}
	locked, err = s.Locked(ctx, key(1), "fr", model, func(have string, found bool) (string, bool) {
		if !found || have != "Bouchon." {
			t.Errorf("second fill sees %q %v", have, found)
		}
		return "", false
	})
	if !locked || err != nil {
		t.Fatalf("second %v %v", locked, err)
	}
}

func TestARowAnotherHoldsIsNotFilled(t *testing.T) {
	ctx := bounded(t)
	s := open(t)
	owner, err := pgx.Connect(ctx, db.OwnerURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = owner.Close(ctx) }()
	tx, err := owner.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `select pg_advisory_xact_lock(hashtextextended($1 || '|' || $2 || '|' || $3, 1031))`, key(2), "fr", model); err != nil {
		t.Fatal(err)
	}
	ran := false
	locked, err := s.Locked(ctx, key(2), "fr", model, func(string, bool) (string, bool) { ran = true; return "x", true })
	if locked || err != nil || ran {
		t.Fatalf("a held lock: locked %v %v, fill ran %v", locked, err, ran)
	}
}

// The touch moves only a row last used more than a day ago.
func TestTheTouchMovesOnlyADayOldRow(t *testing.T) {
	ctx := bounded(t)
	s := open(t)
	owner, err := pgx.Connect(ctx, db.OwnerURL)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = owner.Close(ctx) }()
	if _, err := owner.Exec(ctx, `insert into translation_cache (key, lang, model, text, created_at, last_used_at)
		values ($1, 'fr', $3, 'old', now() - interval '3 days', now() - interval '3 days'), ($2, 'fr', $3, 'new', now() - interval '1 hour', now() - interval '1 hour')`, key(3), key(4), model); err != nil {
		t.Fatal(err)
	}
	if err := s.Touch(ctx, "fr", model, []string{key(3), key(4)}); err != nil {
		t.Fatal(err)
	}
	var old, recent bool
	if err := owner.QueryRow(ctx, `select
		(select last_used_at > now() - interval '1 minute' from translation_cache where key = $1),
		(select last_used_at < now() - interval '30 minutes' from translation_cache where key = $2)`, key(3), key(4)).Scan(&old, &recent); err != nil {
		t.Fatal(err)
	}
	if !old || !recent {
		t.Errorf("touched: the old row %v, the recent one left %v", old, recent)
	}
}

// What the database refuses is the caller's error; a bad URL is refused
// without quoting it, and a database without the cache refuses the pool.
func TestTheWriterReportsWhatTheDatabaseRefuses(t *testing.T) {
	ctx := bounded(t)
	s := open(t)
	bad := "a\x00b"
	if _, _, err := s.Has(ctx, bad, "fr", model); err == nil {
		t.Error("has: no error")
	}
	if locked, err := s.Locked(ctx, bad, "fr", model, func(string, bool) (string, bool) { return "x", true }); locked || err == nil {
		t.Errorf("lock: %v %v", locked, err)
	}
	if locked, err := s.Locked(ctx, key(5), "fr", model, func(string, bool) (string, bool) { return "", true }); !locked || err == nil {
		t.Errorf("an empty text is refused by the cache's check: %v %v", locked, err)
	}
	if err := s.Touch(ctx, "fr", model, []string{bad}); err == nil {
		t.Error("touch: no error")
	}
	done, cancel := context.WithCancel(ctx)
	cancel()
	if locked, err := s.Locked(done, key(6), "fr", model, func(string, bool) (string, bool) { return "x", true }); locked || err == nil {
		t.Errorf("begin: %v %v", locked, err)
	}

	if _, err := translatestore.PoolConfig(configFor("postgres://w:hidden@%zz/db")); err == nil || strings.Contains(err.Error(), "hidden") {
		t.Errorf("a bad URL: %v", err)
	}
	pc, err := translatestore.PoolConfig(configFor(writerURL(t, "postgres")))
	if err != nil {
		t.Fatal(err)
	}
	other := translatestore.Open(ctx, pc)
	defer other.Close()
	if _, _, err := other.Has(ctx, key(1), "fr", model); err == nil {
		t.Error("a database without the cache: no error")
	}
}

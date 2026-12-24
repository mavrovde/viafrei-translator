// Package translatestore is the translation cache as its writer role
// reaches it: the background fill's check, its insert-once under a row's
// advisory lock, and the daily touch of the rows an answer read. It never
// runs on an answer's path; the answers read the cache through the
// read-only store.
package translatestore

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mavrovde/viafrei-api/internal/invariant"
	"github.com/mavrovde/viafrei-api/internal/runtime/config"
)

// The statements, prepared once per connection under their names (the
// pool's AfterConnect) and run by name.
const (
	hasName    = "api_translation_has"
	insertName = "api_translation_insert"
	touchName  = "api_translation_touch"
	lockName   = "api_translation_lock"

	// hasSQL: is the row (key, lang, model) there, and its text.
	hasSQL = `select text from translation_cache where key = $1 and lang = $2 and model = $3`
	// insertSQL stores a row once: two writers racing on one key store one
	// row, and a row is never rewritten.
	insertSQL = `insert into translation_cache (key, lang, model, text) values ($1, $2, $3, $4) on conflict do nothing`
	// touchSQL moves the last use of the rows an answer read to now, a row
	// used within the day left alone, so the retention window counts from
	// a real last use at one update a row a day.
	touchSQL = `update translation_cache set last_used_at = now() where lang = $1 and model = $2 and key = any($3::text[]) and last_used_at < now() - interval '1 day'`
	// lockSQL is one translation per row in flight across processes: a
	// transaction-scoped advisory lock on the row's identity, taken with
	// try, so a second writer skips instead of waiting; and, after it, the
	// row's text if another writer stored it meanwhile.
	lockSQL = `select pg_try_advisory_xact_lock(hashtextextended($1 || '|' || $2 || '|' || $3, 1031)) got,
       (select c.text from translation_cache c where c.key = $1 and c.lang = $2 and c.model = $3) have`
)

// Store is the writer's pool.
type Store struct {
	pool *pgxpool.Pool
}

// PoolConfig is the pool of the writer role (translation.writer_url and
// writer_pool_max). The error never quotes the URL.
func PoolConfig(cfg *config.Config) (*pgxpool.Config, error) {
	pc, err := pgxpool.ParseConfig(cfg.Translation.WriterURL.Reveal())
	if err != nil {
		return nil, errors.New("translatestore: translation.writer_url is not a valid connection URL")
	}
	pc.MaxConns = int32(cfg.Translation.WriterPoolMax) // #nosec G115 -- bounded 1..4 by the declaration
	pc.MinConns = 0
	pc.ConnConfig.ConnectTimeout = cfg.DB.ConnectTimeout
	pc.ConnConfig.RuntimeParams["application_name"] = cfg.DB.ApplicationName
	pc.AfterConnect = prepare
	return pc, nil
}

// prepare prepares the statements on a new connection.
func prepare(ctx context.Context, c *pgx.Conn) error {
	for _, st := range [][2]string{{hasName, hasSQL}, {insertName, insertSQL}, {touchName, touchSQL}, {lockName, lockSQL}} {
		if _, err := c.Prepare(ctx, st[0], st[1]); err != nil {
			return err
		}
	}
	return nil
}

// Open creates the pool; it does not connect.
func Open(ctx context.Context, pc *pgxpool.Config) *Store {
	// NewWithConfig does not connect; it fails only on bounds the
	// declaration never lets through.
	return &Store{pool: invariant.Must(pgxpool.NewWithConfig(ctx, pc))}
}

// Close closes the pool.
func (s *Store) Close() { s.pool.Close() }

// Has is the row's text, false when there is none.
func (s *Store) Has(ctx context.Context, key, lang, model string) (string, bool, error) {
	var text string
	err := s.pool.QueryRow(ctx, hasName, key, lang, model).Scan(&text)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	return text, err == nil, err
}

// Locked runs fill in one transaction under the row's advisory lock, taken
// with try; false, fill not run, when another writer holds it.
func (s *Store) Locked(ctx context.Context, key, lang, model string, fill func(have string, found bool) (string, bool)) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	var got bool
	var have *string
	if err := tx.QueryRow(ctx, lockName, key, lang, model).Scan(&got, &have); err != nil || !got {
		return false, err
	}
	text, ok := fill(deref(have), have != nil)
	if !ok {
		return true, nil
	}
	if _, err := tx.Exec(ctx, insertName, key, lang, model, text); err != nil {
		return true, err
	}
	return true, tx.Commit(ctx)
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// Touch moves the last use of the rows (lang, model, keys) to now.
func (s *Store) Touch(ctx context.Context, lang, model string, keys []string) error {
	_, err := s.pool.Exec(ctx, touchName, lang, model, keys)
	return err
}

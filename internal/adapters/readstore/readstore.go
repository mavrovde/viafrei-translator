// Package readstore reads what an answer and the fill need of the database:
// the stored translations, the nearest street of a point, and which words of a
// text are the name of a street or a place near it. It only reads: its sessions
// are read-only.
package readstore

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/mavrovde/viafrei-translator/internal/domain/translation"
	"github.com/mavrovde/viafrei-translator/internal/invariant"
	"github.com/mavrovde/viafrei-translator/internal/runtime/config"
)

// stmt is a statement, prepared once per connection under its name (the pool's
// AfterConnect) and run by name.
type stmt struct{ name, sql string }

var stmts = []stmt{translationRead, streetNearEach, namesNear}

// Store is the reading pool.
type Store struct{ pool *pgxpool.Pool }

// PoolConfig is the reading pool (db.url, db.read_pool_max). The error never
// quotes the URL.
func PoolConfig(cfg *config.Config) (*pgxpool.Config, error) {
	pc, err := pgxpool.ParseConfig(cfg.DB.URL.Reveal())
	if err != nil {
		return nil, errors.New("readstore: db.url is not a valid connection URL")
	}
	pc.MaxConns = int32(cfg.DB.ReadPoolMax) // #nosec G115 -- bounded by the declaration
	pc.MinConns = 0
	pc.ConnConfig.ConnectTimeout = cfg.DB.ConnectTimeout
	pc.ConnConfig.RuntimeParams["application_name"] = cfg.DB.ApplicationName
	pc.ConnConfig.RuntimeParams["default_transaction_read_only"] = "on"
	pc.AfterConnect = prepare
	return pc, nil
}

func prepare(ctx context.Context, c *pgx.Conn) error {
	for _, st := range stmts {
		if _, err := c.Prepare(ctx, st.name, st.sql); err != nil {
			return err
		}
	}
	return nil
}

// Open creates the pool; it does not connect.
func Open(ctx context.Context, pc *pgxpool.Config) *Store {
	return &Store{pool: invariant.Must(pgxpool.NewWithConfig(ctx, pc))}
}

// Close closes the pool.
func (s *Store) Close() { s.pool.Close() }

// Ping reports whether the database answers.
func (s *Store) Ping(ctx context.Context) error { return s.pool.Ping(ctx) }

// Connections are the pool's connections in use, and all of them.
func (s *Store) Connections() (used, open int32) {
	st := s.pool.Stat()
	return st.AcquiredConns(), st.TotalConns()
}

// pairs reads rows of two texts as a map.
func pairs(rows pgx.Rows, err error) (map[string]string, error) {
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	var k, v string
	_, err = pgx.ForEachRow(rows, []any{&k, &v}, func() error {
		out[k] = v
		return nil
	})
	return out, err
}

// translationRead is one answer's read of the translation cache: the cached
// translations of the sentences $3 in the language $1 under the model $2,
// by the cache's primary key, as the platform's place render reads them.
var translationRead = stmt{"translator_translation_read", `
select c.key, c.text
  from translation_cache c
 where c.lang = $1::text and c.model = $2::text and c.key = any((select $3::text[])::text[])`}

// Translations reads the cached translations of keys in lang under model.
func (s *Store) Translations(ctx context.Context, lang, model string, keys []string) (map[string]string, error) {
	return pairs(s.pool.Query(ctx, translationRead.name, lang, model, keys))
}

// streetNearEach is the nearest street of each of several road-message
// points, as the platform's road card reads it (STREET_NEAR_EACH_SQL): $1
// keys, $2 longitudes, $3 latitudes, $4 the most metres a street may lie
// from its point, each read through a sub-select so a custom plan sees no
// more of them than the generic one and the plan cache settles generic.
// The open OpenStreetMap addresses, spelled as the platform's
// live view over the base table (closed_at is null), whose partial index
// (osm_addresses_geom_gist) serves the nearest-neighbour order. A point with
// no street in reach has no row. ODbL: the statement reads the addresses
// and nothing else; the street only decides which words of a message's
// own text are masked, and is never part of an answer.
var streetNearEach = stmt{"translator_street_near_each", `
select q.key, a.street
  from unnest((select $1::text[]), (select $2::float8[]), (select $3::float8[])) as q(key, lon, lat)
  cross join lateral (
    select a.street
      from osm_addresses a
     where a.closed_at is null
       and a.street is not null
       and st_dwithin(a.geom, st_point(q.lon, q.lat)::geography, (select $4::float8))
     order by a.geom <-> st_point(q.lon, q.lat)::geography
     limit 1
  ) a`}

// StreetsNear reads the nearest street within maxM metres of each point,
// by its key; a point with none in reach is absent.
func (s *Store) StreetsNear(ctx context.Context, keys []string, at []translation.Point, maxM float64) (map[string]string, error) {
	lons, lats := make([]float64, len(at)), make([]float64, len(at))
	for i, p := range at {
		lons[i], lats[i] = p.Lon, p.Lat
	}
	return pairs(s.pool.Query(ctx, streetNearEach.name, keys, lons, lats, maxM))
}

// namesNear are those of the words $1 that are a street near the point ($3
// longitude, $4 latitude) or a quarter, a town or a station near it. The open
// OpenStreetMap addresses within $5 metres are read by their point
// (osm_addresses_geom_gist), the places within $6 by their name's search form,
// $2 (gazetteer_places_name_norm_btree). Each parameter is read through a
// sub-select, as streetNearEach reads its own. ODbL: the statement reads
// published names only to tell which words of a publisher's own text are
// names; none is part of an answer.
var namesNear = stmt{"translator_names_near", `
select a.street as name
  from osm_addresses a
 where a.closed_at is null
   and a.street = any((select $1::text[])::text[])
   and st_dwithin(a.geom, st_point((select $3::float8), (select $4::float8))::geography, (select $5::float8))
union
select g.name
  from gazetteer_places g
 where g.closed_at is null and g.geom is not null
   and g.kind in ('city', 'district', 'island', 'station')
   and g.name_norm = any((select $2::text[])::text[]) and g.name = any((select $1::text[])::text[])
   and st_dwithin(g.geom, st_point((select $3::float8), (select $4::float8))::geography, (select $6::float8))`}

// NamesNear are those of words that are the name of a street within streetM
// metres of at, or of a quarter, a town or a station within placeM.
func (s *Store) NamesNear(ctx context.Context, at translation.Point, words []string, streetM, placeM float64) ([]string, error) {
	folds := make([]string, len(words))
	for i, w := range words {
		folds[i] = NameFold(w)
	}
	rows, err := s.pool.Query(ctx, namesNear.name, words, folds, at.Lon, at.Lat, streetM, placeM)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

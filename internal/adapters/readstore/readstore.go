package store

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/mavrovde/viafrei-api/internal/domain/geo"
	"github.com/mavrovde/viafrei-api/internal/domain/places"
	"github.com/mavrovde/viafrei-api/internal/domain/roads"
	"github.com/mavrovde/viafrei-api/internal/domain/translation"
)

// translationRead is one answer's read of the translation cache: the cached
// translations of the sentences $3 in the language $1 under the model $2,
// by the cache's primary key, as the platform's place render reads them.
var translationRead = named("api_translation_read", `
select c.key, c.text
  from translation_cache c
 where c.lang = $1::text and c.model = $2::text and c.key = any((select $3::text[])::text[])`,
	"text", "text", "text[]")

// Translations reads the cached translations of keys in lang under model.
func (s *Store) Translations(ctx context.Context, lang, model string, keys []string) (map[string]string, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (map[string]string, error) {
		rows, _ := run(ctx, tx, translationRead, lang, model, keys)
		out := map[string]string{}
		var key, text string
		_, err := pgx.ForEachRow(rows, []any{&key, &text}, func() error {
			out[key] = text
			return nil
		})
		return out, err
	})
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
var streetNearEach = named("api_street_near_each", `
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
  ) a`,
	"text[]", "float8[]", "float8[]", "float8")

// StreetsNear reads the nearest street within maxM metres of each point,
// by its key; a point with none in reach is absent.
func (s *Store) StreetsNear(ctx context.Context, keys []string, at []geo.Point, maxM float64) (map[string]string, error) {
	lons, lats := make([]float64, len(at)), make([]float64, len(at))
	for i, p := range at {
		lons[i], lats[i] = p.Lon, p.Lat
	}
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) (map[string]string, error) {
		rows, _ := run(ctx, tx, streetNearEach, keys, lons, lats, maxM)
		out := map[string]string{}
		var key, street string
		_, err := pgx.ForEachRow(rows, []any{&key, &street}, func() error {
			out[key] = street
			return nil
		})
		return out, err
	})
}

// namesNear are those of the words $1 that are a street near the point ($3
// longitude, $4 latitude) or a quarter, a town or a station near it. The open
// OpenStreetMap addresses within $5 metres are read by their point
// (osm_addresses_geom_gist), the places within $6 by their name's search form,
// $2 (gazetteer_places_name_norm_btree). Each parameter is read through a
// sub-select, as streetNearEach reads its own. ODbL: the statement reads
// published names only to tell which words of a publisher's own text are
// names; none is part of an answer.
var namesNear = named("api_names_near", `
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
   and st_dwithin(g.geom, st_point((select $3::float8), (select $4::float8))::geography, (select $6::float8))`,
	"text[]", "text[]", "float8", "float8", "float8", "float8")

// NamesNear are those of words that are the name of a street within streetM
// metres of at, or of a quarter, a town or a station within placeM.
func (s *Store) NamesNear(ctx context.Context, at translation.Point, words []string, streetM, placeM float64) ([]string, error) {
	folds := make([]string, len(words))
	for i, w := range words {
		folds[i] = places.NameFold(w)
	}
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]string, error) {
		rows, _ := run(ctx, tx, namesNear, words, folds, at.Lon, at.Lat, streetM, placeM)
		return pgx.CollectRows(rows, pgx.RowTo[string])
	})
}

// newMessages are the traffic messages of the families $1 in force at $2, as
// an answer lists them (situationFilter's rules, no kind left out), that
// changed or came into force after $3, the newest first, at most $4: what
// may not be translated yet (#105 E1). The road operator's rows, whose words
// are never translated, are not read. It reads the open messages by their
// partial index (road_events, closed_at and deleted_at null) and a message's
// stored payload only for the rows it keeps.
var newMessages = opaqueNamed("api_new_messages", situationSelect("$2::timestamptz", `null::float8 x1, null::int x2`, 2,
	`from `+trafficEventsOf("", "$2::timestamptz")+` e
  where e.record_class = 'traffic_message' and e.withdrawn_at is null
    and e.source_ref = any($1)
    and `+eventPermitted+`
    and e.valid_from <= $2 and (e.valid_to is null or e.valid_to > $2)
    and greatest(e.changed_at, e.valid_from) > $3`, `greatest(e.changed_at, e.valid_from) desc, e.event_id`, `
  limit $4`), "text[]", "timestamptz", "timestamptz", "int8")

// NewMessages reads up to limit traffic messages of the families in force at
// now that changed or came into force after since, the newest first, each
// as an answer lists it.
func (s *Store) NewMessages(ctx context.Context, families []string, now, since time.Time, limit int) ([]roads.Situation, error) {
	return ReadValue(ctx, s, func(ctx context.Context, tx pgx.Tx) ([]roads.Situation, error) {
		rows, _ := run(ctx, tx, newMessages, families, now, since, limit)
		return pgx.CollectRows(rows, scanSituation)
	})
}

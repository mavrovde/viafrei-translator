//go:build integration

package readstore_test

import (
	"context"
	"fmt"
	"maps"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-translator/internal/adapters/readstore"
	"github.com/mavrovde/viafrei-translator/internal/domain/translation"
	"github.com/mavrovde/viafrei-translator/internal/runtime/config"
	"github.com/mavrovde/viafrei-translator/internal/testkit/pgtest"
)

// The role is the cluster's, so its test password is the one the other
// packages set.
const role, password = "viafrei_translate", "translate-test-only"

// The made-up map: near 50 N 8 E one open street, one closer but closed, and
// one 500 m on; a town 5 km away, one 50 km away and a junction, which is no
// place a text names.
const seed = `
insert into osm_addresses (osm_type, osm_id, street, house_number, postcode, street_norm, house_number_norm, geom, extract_date, closed_at) values
 ('node', 900001, 'Am Rosenhang', '1', '00000', 'amrosenhang', '1', st_point(8.0005, 50)::geography, current_date, null),
 ('node', 900002, 'Alter Weg', '1', '00000', 'alterweg', '1', st_point(8, 50)::geography, current_date, now()),
 ('node', 900003, 'Lange Zeile', '1', '00000', 'langezeile', '1', st_point(8.007, 50)::geography, current_date, null);
insert into gazetteer_places (kind, name, name_norm, geom, source_id, external_id, closed_at) values
 ('city', 'Hübingen', 'hubingen', st_point(8, 50.045)::geography, 'geonames', 'readstore-1', null),
 ('city', 'Weitfeld', 'weitfeld', st_point(8, 50.45)::geography, 'geonames', 'readstore-2', null),
 ('junction', 'Kreuz Probe', 'kreuz probe', st_point(8, 50)::geography, 'geonames', 'readstore-3', null);`

var db *pgtest.DB

func TestMain(m *testing.M) {
	ctx, cancel := context.WithTimeout(context.Background(), pgtest.SetupBound)
	var err error
	db, err = pgtest.Seeded(ctx, "alter role "+role+" password '"+password+"';"+seed)
	cancel()
	if err != nil {
		fmt.Fprintln(os.Stderr, "integration tests need a database:", err)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

func open(t *testing.T) (*readstore.Store, context.Context) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	u, err := url.Parse(db.OwnerURL)
	if err != nil {
		t.Fatal(err)
	}
	u.User = url.UserPassword(role, password)
	cfg := config.Defaults()
	cfg.DB.URL = config.NewSecret(u.String())
	pc, err := readstore.PoolConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	s := readstore.Open(ctx, pc)
	t.Cleanup(s.Close)
	return s, ctx
}

// owner runs a statement as the owner.
func owner(t *testing.T, ctx context.Context, sql string, args ...any) {
	t.Helper()
	c, err := db.Owner(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close(ctx) }()
	if _, err := c.Exec(ctx, sql, args...); err != nil {
		t.Fatal(err)
	}
}

// Every statement is prepared as the service's role against the pinned schema,
// the stored translations are read by language, model and key, and the session
// writes nothing.
func TestTheStoredTranslationsAreRead(t *testing.T) {
	s, ctx := open(t)
	if err := s.Ping(ctx); err != nil {
		t.Fatal(err)
	}
	key := strings.Repeat("a", 64)
	owner(t, ctx, `insert into translation_cache (key, lang, model, text) values ($1, 'fr', 'readstore-test', 'Bouchon.') on conflict do nothing`, key)
	got, err := s.Translations(ctx, "fr", "readstore-test", []string{key, strings.Repeat("b", 64)})
	if err != nil || len(got) != 1 || got[key] != "Bouchon." {
		t.Fatalf("%v %v", got, err)
	}
	if got, err := s.Translations(ctx, "en", "readstore-test", []string{key}); err != nil || len(got) != 0 {
		t.Fatalf("another language: %v %v", got, err)
	}
	if used, open := s.Connections(); used != 0 || open == 0 {
		t.Errorf("%d of %d connections used", used, open)
	}
}

// The nearest street within reach of each point is read, a closed address
// never; a point with none in reach is absent.
func TestTheNearestStreetIsRead(t *testing.T) {
	s, ctx := open(t)
	got, err := s.StreetsNear(ctx, []string{"0", "1", "2"}, []translation.Point{{Lat: 50, Lon: 8}, {Lat: 1, Lon: 1}, {Lat: 50, Lon: 8.0069}}, 150)
	if err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(got, map[string]string{"0": "Am Rosenhang", "2": "Lange Zeile"}) {
		t.Errorf("%v", got)
	}
}

// A word is a name only as the map writes it, a street within its reach and a
// place within its own; a junction is none.
func TestTheNamesNearAreRead(t *testing.T) {
	s, ctx := open(t)
	words := []string{"Am Rosenhang", "am rosenhang", "Alter Weg", "Lange Zeile", "Hübingen", "HÜBINGEN", "Weitfeld", "Kreuz Probe", "Baustelle"}
	for streetM, want := range map[float64][]string{100: {"Am Rosenhang", "Hübingen"}, 1000: {"Am Rosenhang", "Hübingen", "Lange Zeile"}} {
		got, err := s.NamesNear(ctx, translation.Point{Lat: 50, Lon: 8}, words, streetM, 10000)
		slices.Sort(got)
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("within %v m: %v %v", streetM, got, err)
		}
	}
}

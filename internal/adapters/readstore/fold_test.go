package readstore

import (
	"strings"
	"testing"

	"github.com/mavrovde/viafrei-translator/internal/runtime/config"
)

func TestANameIsFoldedAsTheDatabaseKeepsIt(t *testing.T) {
	for in, want := range map[string]string{
		"Köln-Ehrenfeld":     "koln ehrenfeld",
		"Große Straße (Süd)": "grosse strasse sud",
		"  Café  12 ":        "cafe 12",
		"---":                "",
	} {
		if got := NameFold(in); got != want {
			t.Errorf("%q folds to %q, not %q", in, got, want)
		}
	}
}

func TestThePoolReadsOnlyAndItsErrorQuotesNoURL(t *testing.T) {
	cfg := config.Defaults()
	cfg.DB.URL = config.NewSecret("postgres://u:hidden@localhost:1/d")
	pc, err := PoolConfig(cfg)
	if err != nil || pc.MaxConns != 4 || pc.ConnConfig.RuntimeParams["default_transaction_read_only"] != "on" || pc.AfterConnect == nil {
		t.Fatalf("%v", err)
	}
	cfg.DB.URL = config.NewSecret("postgres://u:hidden@localhost:port/d")
	if _, err := PoolConfig(cfg); err == nil || strings.Contains(err.Error(), "hidden") {
		t.Errorf("%v", err)
	}
	names := map[string]bool{}
	for _, st := range stmts {
		if names[st.name] || !strings.HasPrefix(st.name, "translator_") {
			t.Errorf("statement %q", st.name)
		}
		names[st.name] = true
	}
}

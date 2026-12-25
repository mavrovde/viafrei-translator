package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTheDefaultsAreValid(t *testing.T) {
	c, err := Load(nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.Server.ListenAddr != ":8080" || c.DB.WritePoolMax != 1 || c.Translation.Timeout != 1800*time.Millisecond || c.DB.URL.IsSet() {
		t.Errorf("%+v", c)
	}
	for _, s := range Settings() {
		if s.Desc == "" || strings.HasSuffix(s.Name, ".") {
			t.Errorf("%q has no name or description", s.Name)
		}
		if (s.Type == "number" || s.Type == "duration") && (s.Min == "" || s.Max == "" || s.Default == "") {
			t.Errorf("%s has no default or no bounds", s.Name)
		}
	}
}

func TestASettingIsReadFromItsVariable(t *testing.T) {
	c, err := Load([]string{"PATH=/bin", "VFTR_TRANSLATION_WORKERS=7", "VFTR_TRANSLATION_STATS_EVERY=0s", "VFTR_TRANSLATION_READ_ONLY=true",
		"VFTR_LOG_LEVEL=debug", "VFTR_TRANSLATION_TRANSLATOR_URL=http://models:8000", "VFTR_DB_URL=postgres://a:b@c/d"})
	if err != nil {
		t.Fatal(err)
	}
	tr := c.Translation
	if tr.Workers != 7 || tr.StatsEvery != 0 || !tr.ReadOnly || c.Log.Level != "debug" || tr.TranslatorURL != "http://models:8000" || c.DB.URL.Reveal() != "postgres://a:b@c/d" {
		t.Errorf("%+v", c)
	}
}

func TestEveryFaultIsNamedAtOnceAndNoSecretIsQuoted(t *testing.T) {
	for variable, says := range map[string]string{
		"VFTR_TRANSLATION_WORKERS=0":                   "VFTR_TRANSLATION_WORKERS: 0 is not within 1 and 32",
		"VFTR_TRANSLATION_WORKERS=33":                  "33 is not within",
		"VFTR_TRANSLATION_WORKERS=many":                "not a whole number",
		"VFTR_TRANSLATION_TIMEOUT=2s":                  "2s is not within 100ms and 1800ms",
		"VFTR_TRANSLATION_TIMEOUT=2":                   "not a duration",
		"VFTR_TRANSLATION_READ_ONLY=perhaps":           "neither true nor false",
		"VFTR_TRANSLATION_RUN_MOST=0":                  "0 is not within 1 and 10000",
		"VFTR_TRANSLATION_OFTEN_AFTER=-1":              "-1 is not within 0 and 100000",
		"VFTR_TRANSLATION_LENGTH_FACTOR=0.5":           "0.5 is not within 1 and 10",
		"VFTR_TRANSLATION_LENGTH_FACTOR=NaN":           "NaN is not within 1 and 10",
		"VFTR_TRANSLATION_LENGTH_FACTOR=two":           "not a number",
		"VFTR_TRANSLATION_LENGTH_EXTRA=1001":           "1001 is not within 0 and 1000",
		"VFTR_TRANSLATION_LONG_COOL=721h":              "is not within 1s and 720h",
		"VFTR_LOG_LEVEL=loud":                          "not one of: debug info warn error",
		"VFTR_TRANSLATION_TRANSLATOR_URL=models:8000":  "not an http or https URL",
		"VFTR_TRANSLATION_WORKER=3":                    "VFTR_TRANSLATION_WORKER names no setting",
		"VFTR_SERVER_OPS_ADDR=:8080":                   "server.ops_addr must differ",
		"VFTR_SERVER_WRITE_TIMEOUT=30s":                "server.write_timeout must be more",
		"VFTR_LIMITS_ANSWER_BUDGET=600ms":              "limits.answer_budget must be at most",
		"VFTR_TRANSLATION_TRANSLATOR_URL=http://m":     "translation.translator_url needs db.url",
		"VFTR_TRANSLATION_ASK_TIME=9s":                 "together must be less than 10s",
		"VFTR_TRANSLATION_DRAIN_TIMEOUT=1s":            "translation.drain_timeout must be at least",
		"VFTR_DB_URL_FILE=/nowhere/s3cret-looking-one": "VFTR_DB_URL_FILE cannot be read",
	} {
		_, err := Load([]string{variable})
		if err == nil || !strings.Contains(err.Error(), says) || strings.Contains(err.Error(), "s3cret") {
			t.Errorf("%s: %v", variable, err)
		}
	}
	_, err := Load([]string{"VFTR_LOG_LEVEL=loud", "VFTR_LOG_FORMAT=xml"})
	if err == nil || strings.Count(err.Error(), "not one of") != 2 {
		t.Errorf("both faults: %v", err)
	}
}

func TestASecretIsReadFromItsFileAndNeverShown(t *testing.T) {
	file := filepath.Join(t.TempDir(), "url")
	if err := os.WriteFile(file, []byte("postgres://u:hidden@h/d\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c, err := Load([]string{"VFTR_DB_URL_FILE=" + file})
	if err != nil || c.DB.URL.Reveal() != "postgres://u:hidden@h/d" {
		t.Fatalf("%v", err)
	}
	if show := c.Show(); strings.Contains(show, "hidden") || !strings.Contains(show, "VFTR_TRANSLATION_WORKERS=3\n") {
		t.Errorf("shown: %s", show)
	}
	if _, err := Load([]string{"VFTR_DB_URL_FILE=" + file, "VFTR_DB_URL=x"}); err == nil || !strings.Contains(err.Error(), "both set") {
		t.Errorf("both: %v", err)
	}
}

// TestTheReferenceIsTheDeclaration: docs/configuration.md is what the
// declaration says (make docs writes it).
func TestTheReferenceIsTheDeclaration(t *testing.T) {
	raw, err := os.ReadFile("../../../docs/configuration.md")
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != Docs() {
		t.Error("docs/configuration.md is not what the settings declare: run make docs")
	}
}

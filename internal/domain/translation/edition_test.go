package translation_test

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/mavrovde/viafrei-translator/internal/domain/translation"
)

func TestTheEditionNamesTheBuildAndTheTables(t *testing.T) {
	one := translation.Edition("0.1.0+abc")
	if len(one) != 16 || one != translation.Edition("0.1.0+abc") {
		t.Errorf("not one edition a build: %q", one)
	}
	if one == translation.Edition("0.1.1+abc") {
		t.Error("another build has the same edition")
	}
}

// TestTheModelServerServesTheServicesModels: models/models.json, from which the
// model server's image is built, pins exactly the models the service asks for,
// each at the revision, from the language and into the language it is asked for.
func TestTheModelServerServesTheServicesModels(t *testing.T) {
	raw, err := os.ReadFile("../../../models/models.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Models map[string]struct{ Revision, Src, Tgt string }
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	if len(file.Models) != len(translation.Models) {
		t.Errorf("the server is built from %d models, the service asks %d", len(file.Models), len(translation.Models))
	}
	for name, m := range translation.Models {
		if got := file.Models[name]; got.Revision != m.Revision || got.Src != m.Src || got.Tgt != m.Tgt {
			t.Errorf("%s: the server is built from %+v, the service asks %+v", name, got, m)
		}
	}
	for lang, route := range translation.Routes {
		for _, name := range route {
			if _, ok := translation.Models[name]; !ok {
				t.Errorf("%s goes through %s, which is no pinned model", lang, name)
			}
		}
	}
}

package translation_test

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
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

// TestTheSmokeAsksInTheServicesForms: models/smoke.py, which judges the model
// server's image, writes and reads the placeholders in the service's forms and
// in its order, so that it refuses what the service refuses and nothing else.
func TestTheSmokeAsksInTheServicesForms(t *testing.T) {
	raw, err := os.ReadFile("../../../models/smoke.py")
	if err != nil {
		t.Fatal(err)
	}
	_, table, _ := strings.Cut(string(raw), "FORMS = {\n")
	table, _, _ = strings.Cut(table, "\n}\n")
	rows := regexp.MustCompile(`(?m)^    "(\w+)": \("(.+)", r"(.+)"\),$`).FindAllStringSubmatch(table, -1)
	if len(rows) != len(translation.Forms) || len(rows) != strings.Count(table, "\n")+1 {
		t.Fatalf("the smoke has %d forms in %q, the service %d", len(rows), table, len(translation.Forms))
	}
	for i, f := range translation.Forms {
		name, one, read := rows[i][1], rows[i][2], regexp.MustCompile(rows[i][3])
		if name != f.Name || one != f.Encode("[1]") {
			t.Errorf("form %d: the smoke has %s written %s, the service %s written %s", i, name, one, f.Name, f.Encode("[1]"))
		}
		for _, answer := range []string{"a [1] b", "a [ 1 ] b", "{12}", "{ 3 }", "X4", "AX4", "X4b", "X1234", "# 5", "#5.", "#5a", "(6)", "{1234}"} {
			if got, want := read.ReplaceAllString(answer, "[$1]"), f.Decode(answer); got != want {
				t.Errorf("%s: the smoke reads %q as %q, the service as %q", name, answer, got, want)
			}
		}
	}
}

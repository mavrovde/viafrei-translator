// Package doclinks_test holds the documents to the repository: every link, heading, file and make target they name exists, and
// every project they link to is public.
package doclinks_test

import (
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const root = "../../.."

var public = []string{"viafrei-api", "viafrei-database", "viafrei-mcp", "viafrei-status", "viafrei-translator", "viafrei-web"}

var (
	fence   = regexp.MustCompile("(?ms)^```.*?^```")
	heading = regexp.MustCompile(`(?m)^#{1,6}\s+(.+?)\s*#*$`)
	link    = regexp.MustCompile(`\]\(([^)\s]+)\)`)
	project = regexp.MustCompile(`^https://github\.com/mavrovde/([\w.-]+)`)
	scheme  = regexp.MustCompile(`^[a-z]+:`)
	named   = regexp.MustCompile("`([\\w.-]+/[\\w./-]*)`")
	command = regexp.MustCompile("(?:`|(?m:^))make ([a-z][\\w-]*)")
	target  = regexp.MustCompile(`(?m)^([\w-]+):`)
	linked  = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	dropped = regexp.MustCompile(`[^\p{L}\p{N}_\- ]`)
)

// anchors are those GitHub gives a document; a repeated heading gets -1, -2 and so on.
func anchors(text string) map[string]bool {
	seen, out := map[string]int{}, map[string]bool{}
	for _, m := range heading.FindAllStringSubmatch(fence.ReplaceAllString(text, ""), -1) {
		s := strings.ToLower(linked.ReplaceAllString(m[1], "$1"))
		s = strings.ReplaceAll(dropped.ReplaceAllString(s, ""), " ", "-")
		id := s
		if n := seen[s]; n > 0 {
			id += "-" + strconv.Itoa(n)
		}
		seen[s]++
		out[id] = true
	}
	return out
}

// faults of one document. files holds every tracked path; read returns the text of one.
func faults(doc, text string, files map[string]bool, read func(string) string) []string {
	var out []string
	say := func(s string) { out = append(out, doc+": "+s) }
	dirs := map[string]bool{".": true}
	for f := range files {
		for d := path.Dir(f); d != "."; d = path.Dir(d) {
			dirs[d] = true
		}
	}
	prose := fence.ReplaceAllString(text, "")
	for _, m := range link.FindAllStringSubmatch(prose, -1) {
		if p := project.FindStringSubmatch(m[1]); p != nil && !slices.Contains(public, p[1]) {
			say("a link to a project that is not public: " + p[1])
		}
		if scheme.MatchString(m[1]) {
			continue
		}
		to, anchor, _ := strings.Cut(m[1], "#")
		at := doc
		if to != "" {
			at = path.Join(path.Dir(doc), to)
		}
		if !files[at] && !dirs[at] {
			say("no file for the link " + m[1])
		} else if anchor != "" && files[at] && !anchors(read(at))[anchor] {
			say("no heading for the link " + m[1])
		}
	}
	// A path counts as one of this repository when its first folder is.
	for _, m := range named.FindAllStringSubmatch(prose, -1) {
		first, _, _ := strings.Cut(m[1], "/")
		if at := path.Clean(m[1]); dirs[first] && !files[at] && !dirs[at] {
			say("no file " + m[1])
		}
	}
	targets := map[string]bool{}
	for _, m := range target.FindAllStringSubmatch(read("Makefile"), -1) {
		targets[m[1]] = true
	}
	for _, m := range command.FindAllStringSubmatch(text, -1) {
		if !targets[m[1]] {
			say("no target make " + m[1])
		}
	}
	return out
}

func repository(t *testing.T) (map[string]bool, func(string) string) {
	t.Helper()
	list, err := exec.Command("git", "-C", root, "ls-files").Output()
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]bool{}
	for f := range strings.FieldsSeq(string(list)) {
		files[f] = true
	}
	return files, func(name string) string {
		b, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
}

func TestTheDocumentsNameWhatExists(t *testing.T) {
	files, read := repository(t)
	docs := 0
	for f := range files {
		if !strings.HasSuffix(f, ".md") || f == "CHANGELOG.md" {
			continue
		}
		docs++
		for _, s := range faults(f, read(f), files, read) {
			t.Error(s)
		}
	}
	if docs < 5 {
		t.Fatalf("only %d documents read", docs)
	}
}

func TestAPlantedFaultIsFound(t *testing.T) {
	files, read := repository(t)
	for name, line := range map[string]string{
		"a dead link":                  "[x](docs/none.md)",
		"a dead heading":               "[x](docs/releasing.md#none)",
		"a dead heading of its own":    "[x](#none)",
		"a missing file":               "`docs/none.md`",
		"a missing target":             "`make none`",
		"a project that is not public": "[x](https://github.com/mavrovde/none)",
	} {
		if got := faults("README.md", read("README.md")+"\n"+line+"\n", files, read); len(got) != 1 {
			t.Errorf("%s: %q", name, got)
		}
	}
}

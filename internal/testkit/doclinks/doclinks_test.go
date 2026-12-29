// Package doclinks_test holds the documents to the repository: every link, heading, file and make target they name exists, and
// every project they name is public.
package doclinks_test

import (
	"net/url"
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

// The projects a stranger can see, and the images of this repository.
var public = []string{
	"viafrei-api", "viafrei-database", "viafrei-mcp", "viafrei-status", "viafrei-translator", "viafrei-web",
	"viafrei-translator-models", "viafrei-translator-service",
}

var (
	fence   = regexp.MustCompile("(?ms)^```.*?^```")
	heading = regexp.MustCompile(`(?m)^#{1,6}\s+(.+?)\s*#*$`)
	// A link in Markdown, with or without a title, in HTML, and the definition of a reference.
	link = regexp.MustCompile(`(?m)\]\(\s*<?([^)\s>]+)>?(?:\s+(?:"[^"]*"|'[^']*'))?\s*\)|<[a-zA-Z]+\b[^>]*?\s(?:href|src)=["']([^"']+)["']|^ {0,3}\[[^\]]+\]:\s+<?([^\s>]+)`)
	// A project, in an address, a short form or its bare name.
	project = regexp.MustCompile(`(?i)mavrovde(?:/|%2F)([\w.-]*\w)|\b(viafrei-[a-z][\w-]*\w)|\b(viafrei)#\d`)
	span    = regexp.MustCompile("`[^`\\n]+`")
	// A script that a command starts.
	script  = regexp.MustCompile("(?m)(?:^|[\\s`;|&(])(?:(?:bash|sh|node|python3)\\s+(?:-\\S+\\s+)*(?:\\./)?|\\./)([\\w.-]+/[\\w./-]*\\w)")
	id      = regexp.MustCompile(`(?i)<[a-z]+\b[^>]*?\s(?:id|name)=["']([^"']+)["']`)
	scheme  = regexp.MustCompile(`^[a-z]+:`)
	named   = regexp.MustCompile("`([\\w.-]+/[\\w./-]*)`")
	command = regexp.MustCompile("(?:`|(?m:^))make ([a-z][\\w-]*)")
	target  = regexp.MustCompile(`(?m)^([\w-]+):`)
	linked  = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
	dropped = regexp.MustCompile(`[^\p{L}\p{M}\p{N}_\- ]`)
)

// anchors are those GitHub gives a document; a repeated heading gets -1, -2 and so on.
func anchors(text string) map[string]bool {
	seen, out := map[string]int{}, map[string]bool{}
	for _, m := range heading.FindAllStringSubmatch(fence.ReplaceAllString(text, ""), -1) {
		s := strings.ToLower(linked.ReplaceAllString(m[1], "$1"))
		s = strings.ReplaceAll(dropped.ReplaceAllString(s, ""), " ", "-")
		name := s
		if n := seen[s]; n > 0 {
			name += "-" + strconv.Itoa(n)
		}
		seen[s]++
		out[name] = true
	}
	for _, m := range id.FindAllStringSubmatch(text, -1) {
		out[m[1]] = true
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
	names := map[string]bool{}
	for _, m := range project.FindAllStringSubmatch(text, -1) {
		name := strings.TrimSuffix(strings.TrimSuffix(strings.ToLower(m[1]+m[2]+m[3]), ".git"), ".wiki")
		if !names[name] && !slices.Contains(public, name) {
			say("a project that is not public: " + name)
		}
		names[name] = true
	}
	if doc == "CHANGELOG.md" {
		return out // history: its files may be gone
	}
	prose := fence.ReplaceAllString(text, "")
	for _, m := range link.FindAllStringSubmatch(prose, -1) {
		m[1] += m[2] + m[3]
		if scheme.MatchString(m[1]) {
			continue
		}
		to, anchor, _ := strings.Cut(m[1], "#")
		if plain, err := url.PathUnescape(anchor); err == nil {
			anchor = plain
		}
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
	code := strings.Join(append(fence.FindAllString(text, -1), span.FindAllString(prose, -1)...), "\n")
	for _, m := range script.FindAllStringSubmatch(code, -1) {
		first, _, _ := strings.Cut(m[1], "/")
		if at := path.Clean(m[1]); dirs[first] && !files[at] && !dirs[at] {
			say("no script " + m[1])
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
		if !strings.HasSuffix(f, ".md") {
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
		"a dead link":                   "[x](docs/none.md)",
		"a dead heading":                "[x](docs/releasing.md#none)",
		"a dead heading of its own":     "[x](#none)",
		"a missing file":                "`docs/none.md`",
		"a missing target":              "`make none`",
		"a dead link with a title":      "[x](docs/none.md \"none\")",
		"a dead link in HTML":           "<a href=\"docs/none.md\">x</a>",
		"a dead link of a reference":    "[x]: docs/none.md",
		"a missing script in a command": "`bash scripts/none.sh --all`",
		"a missing script in a block":   "```sh\nx=1 ./scripts/none.sh\n```",
		"a project that is not public":  "[x](https://github.com/mavrovde/none)",
		"its bare address":              "See https://github.com/mavrovde/none/issues.",
		"its short form":                "See mavrovde/none#1.",
		"its bare name":                 "See viafrei-none.",
		"its issue":                     "See viafrei#1.",
	} {
		if got := faults("README.md", read("README.md")+"\n"+line+"\n", files, read); len(got) != 1 {
			t.Errorf("%s: %q", name, got)
		}
	}
	if got := faults("CHANGELOG.md", "[x](none.md) viafrei-none", files, read); len(got) != 1 {
		t.Errorf("a name in the changelog: %q", got)
	}
}

func TestAnAnchorKeepsTheVariationSignOfAnEmoji(t *testing.T) {
	files, read := repository(t)
	if got := faults("README.md", "x", files, read); len(got) != 0 {
		t.Fatal(got)
	}
	has := anchors("# ⚖\uFE0F Data\n")
	if !has["\uFE0F-data"] || has["-data"] {
		t.Error(has)
	}
}

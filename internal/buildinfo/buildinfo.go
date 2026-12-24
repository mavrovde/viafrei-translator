// Package buildinfo carries the version facts of a build: the version and
// commit injected at build time with
// -ldflags "-X github.com/mavrovde/viafrei-translator/internal/buildinfo.version=...".
package buildinfo

// Set by the linker. The defaults describe a development build.
var (
	version = "0.1.0-dev"
	commit  = "unknown"
	date    = ""
)

// Info is what a build reports about itself.
type Info struct {
	Version string `json:"version"`
	Commit  string `json:"commit"`
	Date    string `json:"date,omitempty"`
}

// Get returns the build's facts.
func Get() Info { return Info{Version: version, Commit: commit, Date: date} }

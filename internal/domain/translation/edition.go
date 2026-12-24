package translation

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// Edition names what an answer depends on beside its request and the store:
// the reviewed tables, the pinned models and build, the version of the code.
// A client keeps answers under it and drops them when it changes; it reads
// nothing else from it.
func Edition(build string) string {
	h := sha256.New()
	part := func(s string) { fmt.Fprintf(h, "%d:%s", len(s), s) }
	part(build)
	for _, table := range []string{string(glossaryJSON), string(hoursJSON), string(phrasesJSON), string(roadtextJSON), placesFile, notPlacesFile, notNamesFile} {
		part(table)
	}
	for _, name := range slices.Sorted(maps.Keys(Models)) {
		part(name + "@" + Models[name].Revision)
	}
	for _, lang := range slices.Sorted(maps.Keys(Routes)) {
		part(lang + "=" + strings.Join(Routes[lang], ">"))
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
}

package answer

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"os"
	"slices"
	"sync"
	"testing"

	"github.com/mavrovde/viafrei-translator/internal/domain/translation"
)

// TestTheSentencesOfTheRecordedTexts: test/parity/answers/sentences.json holds
// each masked sentence the recorded texts ask of the model server, in any
// language, once. ctranslate2/compare.py gives them to two builds of
// CTranslate2. UPDATE_SENTENCES=1 writes the file anew.
func TestTheSentencesOfTheRecordedTexts(t *testing.T) {
	raw, err := os.ReadFile("../../../test/parity/answers/answers.json")
	if err != nil {
		t.Fatal(err)
	}
	var g struct {
		Texts []struct {
			Request struct {
				Text, Under, Kind string
				Lines             []string
				Names             translation.Row
			}
		}
	}
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	var (
		mu    sync.Mutex
		wg    sync.WaitGroup
		asked = map[string]bool{}
	)
	for lang := range translation.Routes {
		wg.Go(func() {
			fill := &fillFake{}
			s := translating(&cacheFake{}, fill)
			for _, c := range g.Texts {
				q := c.Request
				s.Translate(context.Background(), lang, []Text{{Text: q.Text, Lines: q.Lines, Under: q.Under, Kind: Kind(q.Kind), Row: q.Names}})
			}
			mu.Lock()
			defer mu.Unlock()
			for _, j := range fill.jobs {
				asked[j.Text] = true
			}
		})
	}
	wg.Wait()
	var got bytes.Buffer
	enc := json.NewEncoder(&got)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", " ")
	if err := enc.Encode(slices.Sorted(maps.Keys(asked))); err != nil {
		t.Fatal(err)
	}
	const file = "../../../test/parity/answers/sentences.json"
	if os.Getenv("UPDATE_SENTENCES") != "" {
		if err := os.WriteFile(file, got.Bytes(), 0o644); err != nil { //nolint:gosec // a file of the repository
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if len(asked) < 50 || !bytes.Equal(got.Bytes(), want) {
		t.Errorf("%d sentences are not those of %s: write it with UPDATE_SENTENCES=1", len(asked), file)
	}
}

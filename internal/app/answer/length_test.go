package answer

import (
	"context"
	"slices"
	"testing"

	"github.com/mavrovde/viafrei-translator/internal/domain/translation"
)

// A stored translation longer than its German text allows is not shown: the
// text stays German, asks nothing, and does not touch the row; the others of
// the answer are shown. The early request asks nothing for it either. Without
// the limit it is shown.
func TestAStoredTranslationFarLongerThanItsTextIsNotShown(t *testing.T) {
	const invented = "Rental and leasing services of other machinery and equipment for the works"
	texts := []Text{message("Dacharbeiten."), message("Baumfällung."), message("Dacharbeiten. Leitungsbruch.")}
	wrong, right := translation.Key("Dacharbeiten."), translation.Key("Baumfällung.")
	for _, k := range []struct {
		limit translation.Length
		shown bool
	}{
		{translation.Length{Factor: 2, Extra: 25}, false},
		{translation.Length{Factor: 2, Extra: 60}, true},
		{translation.Length{}, true},
	} {
		c := &cacheFake{rows: map[string]string{wrong: invented, right: "Tree felling."}}
		f := &fillFake{}
		s := translating(c, f)
		s.set.Length = k.limit
		a := s.Translate(context.Background(), "en", texts)
		if a[1].State != translation.Done || a[1].Text != "Tree felling." || (a[0].State == translation.Done) != k.shown || slices.Contains(f.touched, wrong) != k.shown {
			t.Fatalf("%+v: %+v, touched %v", k.limit, a, f.touched)
		}
		if !k.shown && (a[0].State != translation.None || a[0].Text != "" || a[0].Ticket != "" || a[2].State != translation.None || len(f.jobs) != 0) {
			t.Errorf("%+v: %+v, jobs %v", k.limit, a, f.jobs)
		}
		msgs, some := s.messages(context.Background(), texts)
		settled := map[string]bool{}
		jobs, err := s.earlyJobs(context.Background(), "en", texts, msgs, some, settled)
		if want := map[bool]int{false: 0, true: 1}[k.shown]; err != nil || len(jobs) != want || len(settled) != 1+want {
			t.Errorf("%+v: early jobs %v, settled %v, %v", k.limit, jobs, settled, err)
		}
	}
}

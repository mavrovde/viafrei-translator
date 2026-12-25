package translate_test

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/mavrovde/viafrei-translator/internal/app/translate"
	"github.com/mavrovde/viafrei-translator/internal/domain/translation"
)

// ranked is a job of a rank.
func ranked(lang, text string, r translation.Rank) translation.Job {
	j := job(lang, text)
	j.Rank = r
	return j
}

// held is a translator whose first call waits until open is closed.
func held() (s *stub, begun, open chan struct{}) {
	begun, open = make(chan struct{}), make(chan struct{})
	var once sync.Once
	return &stub{answer: func(m, x string) translation.Outcome {
		once.Do(func() { close(begun); <-open })
		return echo(m, x)
	}}, begun, open
}

// TestClosuresAndDangersAreTranslatedFirst: a waiting sentence of a higher
// rank goes before every one of a lower, whatever its model and age; within
// a rank the model just used is kept; and a sentence asked again at a higher
// rank rises to it.
func TestClosuresAndDangersAreTranslatedFirst(t *testing.T) {
	s, begun, open := held()
	set := settings
	set.MaxPending = 10
	q, _, _ := queue(t, newCache(), s, set)
	q.Enqueue(ranked("pl", "Eins.", translation.RankBeside))
	<-begun
	q.Enqueue(ranked("pl", "Titel.", translation.RankBeside))
	q.Enqueue(ranked("fr", "Ursache.", translation.RankBeside))
	q.Enqueue(ranked("nl", "Meldung.", translation.RankMessage))
	q.Enqueue(ranked("fr", "Sperrung.", translation.RankSafety))
	if got := q.Enqueue(ranked("fr", "Ursache.", translation.RankSafety)); got != translate.InFlight {
		t.Errorf("asked again: %s", got)
	}
	if got := q.Enqueue(ranked("fr", "Ursache.", translation.RankBeside)); got != translate.InFlight {
		t.Errorf("asked again lower: %s", got)
	}
	close(open)
	q.Drain(context.Background())
	want := []string{"opus-mt-de-pl:Eins.", "opus-mt-de-fr:Ursache.", "opus-mt-de-fr:Sperrung.", "opus-mt-de-nl:Meldung.", "opus-mt-de-pl:Titel."}
	if got := s.asked(); !slices.Equal(got, want) {
		t.Errorf("order %v, want %v", got, want)
	}
}

// TestAFullQueueMakesRoomForAClosure: where MaxPending wait, one of a higher
// rank takes the place of the newest of the lowest rank; one of the same or
// a lower rank is refused, and the sentence in flight is never taken out.
func TestAFullQueueMakesRoomForAClosure(t *testing.T) {
	s, begun, open := held()
	set := settings
	set.MaxPending = 3
	q, _, log := queue(t, newCache(), s, set)
	q.Enqueue(ranked("pl", "Eins.", translation.RankBeside))
	<-begun
	q.Enqueue(ranked("pl", "Alt.", translation.RankBeside))
	q.Enqueue(ranked("pl", "Neu.", translation.RankBeside))
	for _, c := range []struct {
		text string
		rank translation.Rank
		want translate.Result
	}{
		{"Noch.", translation.RankBeside, translate.Full},
		{"Sperrung.", translation.RankSafety, translate.Queued}, // for Neu.
		{"Meldung.", translation.RankMessage, translate.Queued}, // for Alt.
		{"Titel.", translation.RankBeside, translate.Full},
		{"Unfall.", translation.RankSafety, translate.Queued}, // for Meldung.
		{"Gefahr.", translation.RankSafety, translate.Full},
	} {
		if got := q.Enqueue(ranked("pl", c.text, c.rank)); got != c.want {
			t.Errorf("%s: %s, want %s", c.text, got, c.want)
		}
	}
	if n := q.Counts(); n.Displaced != 3 || n.Full != 3 || q.Pending() != 3 {
		t.Errorf("counts %+v, %d pending", n, q.Pending())
	}
	close(open)
	q.Drain(context.Background())
	if got := s.asked(); !slices.Equal(got, []string{"opus-mt-de-pl:Eins.", "opus-mt-de-pl:Sperrung.", "opus-mt-de-pl:Unfall."}) {
		t.Errorf("asked %v", got)
	}
	q.LogStats()
	if !strings.Contains(log.String(), "displaced=3") {
		t.Errorf("the stats line: %s", log)
	}
}

// TestTheOldestWaitingHasItsTurn: closures keep coming, one more for each the
// fill takes, and a full queue makes room for them; one in OldestEvery taken
// is the oldest waiting all the same, so a text of the lowest rank is
// translated. With no turn it would wait as long as they come.
func TestTheOldestWaitingHasItsTurn(t *testing.T) {
	for every, want := range map[int]int{3: 2, 4: 3, 0: -1} {
		s, begun, open := held()
		set := settings
		set.MaxPending, set.OldestEvery = 3, every
		q, _, _ := queue(t, newCache(), s, set)
		answer, n := s.answer, 0
		s.answer = func(m, x string) translation.Outcome {
			if n++; n > 1 && n < 12 {
				q.Enqueue(ranked("pl", "Sperrung "+strconv.Itoa(n)+".", translation.RankSafety))
			}
			return answer(m, x)
		}
		q.Enqueue(ranked("pl", "Eins.", translation.RankSafety))
		<-begun
		q.Enqueue(ranked("pl", "Titel.", translation.RankBeside))
		q.Enqueue(ranked("pl", "Sperrung.", translation.RankSafety))
		if got := q.Enqueue(ranked("pl", "Unfall.", translation.RankSafety)); every > 0 && got != translate.Full || every == 0 && got != translate.Queued {
			t.Errorf("every %d: a closure for the oldest's place: %s", every, got)
		}
		close(open)
		q.Drain(context.Background())
		if got := slices.Index(s.asked(), "opus-mt-de-pl:Titel."); got != want {
			t.Errorf("every %d: asked as number %d of %v, want %d", every, got, s.asked(), want)
		}
	}
}

// TestALanguageIsTakenInARun: while closures keep coming in two languages, the
// fill takes at most RunMost sentences of one before it goes to the other, a
// title of the language among them, so the translator reads a model in once a
// run; and without runs it changes the model with each closure.
func TestALanguageIsTakenInARun(t *testing.T) {
	for most, want := range map[int]struct {
		changes, title int
	}{
		0: {16, 16}, 1: {16, 16}, 4: {4, 3}, 100: {1, 3},
	} {
		s, begun, open := held()
		set := settings
		set.MaxPending, set.OldestEvery, set.RunMost = 40, 0, most
		if most > 1 {
			set.OldestEvery = 4
		}
		q, _, _ := queue(t, newCache(), s, set)
		q.Enqueue(ranked("pl", "Eins.", translation.RankSafety))
		<-begun
		q.Enqueue(ranked("pl", "Titel.", translation.RankBeside))
		for i := range 15 {
			// one of a language after one of the other, each more urgent
			rank := translation.RankSafety + translation.Rank(15-i)
			q.Enqueue(ranked([]string{"fr", "pl"}[i%2], "Sperrung "+strconv.Itoa(i)+".", rank))
		}
		close(open)
		q.Drain(context.Background())
		got, changes := s.asked(), 0
		for i := 1; i < len(got); i++ {
			if strings.Split(got[i], ":")[0] != strings.Split(got[i-1], ":")[0] {
				changes++
			}
		}
		if title := slices.Index(got, "opus-mt-de-pl:Titel."); len(got) != 17 || changes != want.changes || title != want.title {
			t.Errorf("at most %d in a row: %d changes, the title is number %d: %v, want %+v", most, changes, title, got, want)
		}
	}
}

// TestAFailureEndsTheRun: a model that stays loading, or a translator that does
// not take a language, holds the fill for one sentence of it and not for the
// run: the closures of the other languages, newer ones too, go before its next.
// Two failing languages do not take turns before a third; a title does not go
// before a closure of a failing one; and without runs the order stays the
// oldest's.
func TestAFailureEndsTheRun(t *testing.T) {
	for name, c := range map[string]struct {
		most   int
		reason translation.Reason
		want   []string
	}{
		"loading": {100, translation.Loading, []string{"pl:Eins", "nl:Eins", "fr:Eins", "fr:Zwei", "pl:Zwei", "nl:Zwei", "pl:Drei", "es:Titel"}},
		"down":    {100, translation.Unavailable, []string{"pl:Eins", "nl:Eins", "fr:Eins", "fr:Zwei", "pl:Zwei", "nl:Zwei", "pl:Drei", "es:Titel"}},
		"no runs": {0, translation.Loading, []string{"pl:Eins", "pl:Zwei", "pl:Drei", "nl:Eins", "nl:Zwei", "fr:Eins", "fr:Zwei", "es:Titel"}},
	} {
		t.Run(name, func(t *testing.T) {
			s, begun, open := held()
			echoes := s.answer
			s.answer = func(m, x string) translation.Outcome {
				got := echoes(m, x)
				if m != "opus-mt-de-fr" {
					return translation.Outcome{Reason: c.reason}
				}
				return got
			}
			set := settings
			set.MaxPending, set.CoolingMax, set.RunMost = 20, 20, c.most
			q, _, _ := queue(t, newCache(), s, set)
			q.Enqueue(ranked("pl", "Eins", translation.RankSafety))
			<-begun
			for _, j := range []string{"pl:Zwei", "pl:Drei", "nl:Eins", "nl:Zwei", "fr:Eins", "fr:Zwei"} {
				lang, text, _ := strings.Cut(j, ":")
				q.Enqueue(ranked(lang, text, translation.RankSafety))
			}
			q.Enqueue(ranked("es", "Titel", translation.RankBeside))
			close(open)
			q.Drain(context.Background())
			var got []string
			for _, a := range s.asked() {
				if a = strings.TrimPrefix(a, "opus-mt-de-"); len(got) == 0 || got[len(got)-1] != a {
					got = append(got, a)
				}
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("order %v, want %v", got, c.want)
			}
		})
	}
}

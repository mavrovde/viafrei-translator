package translate_test

import (
	"context"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-translator/internal/app/translate"
)

// TestALandedSentenceIsTold: a sentence stored, or found stored by another,
// has landed for every mark before it and none after; a sentence that failed
// has not; and a mark older than the memory is told so, for nothing says what
// landed since.
func TestALandedSentenceIsTold(t *testing.T) {
	c, s := newCache(), &stub{answer: echo}
	set := settings
	set.TouchedMax = 3
	q, _, _ := queue(t, c, s, set)
	one, two := job("en", "Eins."), job("en", "Zwei.")
	c.rows[row{two.Key, "en", model("en")}] = "two."
	start := q.Mark()
	if q.Landed(start, "en", []string{one.Key, two.Key}) {
		t.Error("landed before anything was asked")
	}
	q.Enqueue(one)
	q.Drain(context.Background())
	after := q.Mark()
	if !q.Landed(start, "en", []string{two.Key, one.Key}) || q.Landed(after, "en", []string{one.Key}) || q.Landed(start, "pl", []string{one.Key}) {
		t.Error("a sentence stored")
	}
	q.Enqueue(two)
	q.Drain(context.Background())
	if !q.Landed(after, "en", []string{two.Key}) {
		t.Error("a sentence another stored")
	}
	now := q.Mark()
	for _, x := range []string{"Drei.", "Vier.", "F\u00fcnf."} {
		q.Enqueue(job("en", x))
		q.Drain(context.Background())
	}
	if !q.Landed(start, "en", []string{"unknown"}) || !q.Landed(now, "en", []string{job("en", "F\u00fcnf.").Key}) || q.Landed(q.Mark(), "en", []string{one.Key}) {
		t.Error("over TouchedMax the memory starts again")
	}
}

// TestAVisitorsSentenceWaitsForTheOtherProcess: a row another process holds
// is asked for again until that one stored it, so this one's answers are told
// at once; the translator is asked nothing here.
func TestAVisitorsSentenceWaitsForTheOtherProcess(t *testing.T) {
	c, s := newCache(), &stub{answer: echo}
	c.lockedOut = true
	q, _, _ := queue(t, c, s, settings)
	j, polls := job("en", "Eins."), 0
	q.WithSleep(func(context.Context, time.Duration) {
		if polls++; polls == 2 {
			c.mu.Lock()
			c.rows[row{j.Key, "en", model("en")}] = "one."
			c.mu.Unlock()
		}
	})
	mark := q.Mark()
	if q.Enqueue(j) != translate.Queued {
		t.Fatal("not queued")
	}
	q.Drain(context.Background())
	if n := q.Counts(); !q.Landed(mark, "en", []string{j.Key}) || n.Skipped != 1 || n.Failed != 0 || len(s.asked()) != 0 || polls != 2 {
		t.Errorf("%+v, %d polls, asked %v", n, polls, s.asked())
	}
}

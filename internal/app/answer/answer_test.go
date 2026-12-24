package answer

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/mavrovde/viafrei-translator/internal/domain/translation"
)

// told is a sentence no table reads whole, so it needs the store.
const told = "Die Fahrbahn ist wegen eines umgestürzten Baumes kaum passierbar."

func message(text string) Text { return Text{Text: text, Kind: Message} }

func deadline(t *testing.T, d time.Duration) context.Context {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), d)
	t.Cleanup(cancel)
	return ctx
}

func gone() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

func TestAPendingTextLandsAndIsAnsweredTranslated(t *testing.T) {
	c, f := &cacheFake{rows: map[string]string{}}, &fillFake{landed: map[string]uint64{}, mark: 4}
	s := translating(c, f)
	first := s.Landings("")
	if !first.All || len(first.Tickets) != 0 {
		t.Fatalf("a first asking says all: %+v", first)
	}
	a := s.Translate(context.Background(), "fr", []Text{message(told), message(told)})
	if a[0].State != translation.Pending || a[0].Ticket == "" || a[0].Ticket != a[1].Ticket || len(f.jobs) != 2 || c.reads != 1 || s.Waiting() != 1 {
		t.Fatalf("%+v, %d jobs, %d reads", a, len(f.jobs), c.reads)
	}
	if got := s.Landings(first.Next); got.All || len(got.Tickets) != 0 {
		t.Fatalf("nothing landed yet: %+v", got)
	}
	key := f.jobs[0].Key
	c.rows[key], f.landed["fr|"+key] = "La chaussée est à peine praticable.", 5
	got := s.Landings(first.Next)
	if got.All || len(got.Tickets) != 1 || got.Tickets[0] != a[0].Ticket {
		t.Fatalf("landed: %+v", got)
	}
	if again := s.Landings(first.Next); len(again.Tickets) != 1 {
		t.Errorf("a second asker sees it too: %+v", again)
	}
	if after := s.Landings(got.Next); after.All || len(after.Tickets) != 0 || after.Next != got.Next {
		t.Errorf("it is told once a cursor: %+v", after)
	}
	a = s.Translate(context.Background(), "fr", []Text{message(told)})
	if a[0].State != translation.Done || a[0].Text != c.rows[key] || !a[0].Machine || a[0].Ticket != "" || len(f.touched) != 1 {
		t.Errorf("%+v, touched %v", a[0], f.touched)
	}
	if kept, hits, misses := s.PlanCounts(); kept != 1 || hits < 1 || hits+misses != 3 {
		t.Errorf("%d plans, %d hits, %d misses", kept, hits, misses)
	}
}

func TestATextNotPlannedInTimeIsPendingWithNoTicket(t *testing.T) {
	c, f := &cacheFake{}, &fillFake{}
	s := translating(c, f)
	ctx := deadline(t, 0)
	<-ctx.Done()
	a := s.Translate(ctx, "en", []Text{message(told), {Text: "", Kind: Message}})
	for _, one := range a {
		if one.State != translation.Pending || one.Ticket != "" || one.Lang != "en" {
			t.Errorf("%+v", one)
		}
	}
	if c.reads != 0 || len(f.jobs) != 0 {
		t.Errorf("%d reads, %d jobs", c.reads, len(f.jobs))
	}
}

func TestACallerThatWentAwayQueuesNothing(t *testing.T) {
	c, f := &cacheFake{}, &fillFake{}
	s, log := logged(c, f, testSettings, time.Now)
	ctx, cancel := context.WithCancel(context.Background())
	c.during, c.err = cancel, errors.New("cancelled")
	a := s.Translate(ctx, "en", []Text{message(told)})
	if a[0].State != translation.Pending || a[0].Ticket != "" || len(f.jobs) != 0 || !strings.Contains(log.String(), "translation_read_cancelled") {
		t.Errorf("%+v, %d jobs, %s", a[0], len(f.jobs), log)
	}
	if a = s.Translate(gone(), "en", []Text{message(told)}); a[0].Ticket != "" || c.reads != 1 {
		t.Errorf("%+v after %d reads", a[0], c.reads)
	}
	if len(s.readers.most()) != 0 {
		t.Error("a caller that went away counts as a reader")
	}
}

func TestAStoreThatCannotBeReadIsReadAsEmpty(t *testing.T) {
	c, f := &cacheFake{err: errors.New("down")}, &fillFake{}
	s, log := logged(c, f, testSettings, time.Now)
	a := s.Translate(context.Background(), "en", []Text{message(told)})
	if a[0].State != translation.Pending || a[0].Ticket == "" || len(f.jobs) != 1 || !strings.Contains(log.String(), "translation_read_failed") {
		t.Errorf("%+v %s", a[0], log)
	}
	if strings.Contains(log.String(), "Fahrbahn") {
		t.Errorf("the log quotes a text: %s", log)
	}
}

func TestWithoutAFillOnlyTheTablesTranslate(t *testing.T) {
	s := translating(&cacheFake{}, nil)
	a := s.Translate(context.Background(), "en", []Text{message(told), message("Stau."), {Text: "Rastatt", Kind: Sign}, {Kind: Message}})
	if a[0].State != translation.None || a[0].Ticket != "" || a[1].State != translation.Done || a[1].Machine || a[2].State != Names || a[3].State != Names {
		t.Errorf("%+v", a)
	}
	if got := s.Landings(s.Landings("").Next); got.All || len(got.Tickets) != 0 {
		t.Errorf("%+v", got)
	}
}

func TestASentenceWithTooManyPlaceholdersIsNeverAsked(t *testing.T) {
	var b strings.Builder
	b.WriteString("Gesperrt sind")
	for i := range translation.MaxSlots + 5 {
		b.WriteString(" die B" + strings.Repeat("1", 1+i%3) + string(rune('0'+i%10)) + " und")
	}
	f := &fillFake{}
	a := translating(&cacheFake{}, f).Translate(context.Background(), "en", []Text{message(b.String() + " Ähnliches.")})
	if a[0].State != translation.None || len(f.jobs) != 0 {
		t.Errorf("%+v, %d jobs", a[0], len(f.jobs))
	}
}

// The street near a point is read once for the first StreetReads texts that
// ask it, and names only a text whose row names neither road nor stretch.
func TestTheNearestStreetIsAskedOnceAndForFew(t *testing.T) {
	c, f := &cacheFake{streets: map[string]string{"1": "Am Rosenhang", "2": "Am Rosenhang"}}, &fillFake{}
	s := translating(c, f)
	at := &translation.Point{Lat: 50, Lon: 8}
	ask := func(row translation.Row) Text {
		return Text{Text: "Baum liegt auf Am Rosenhang quer.", Kind: Message, Row: row, Point: at, AskStreet: true}
	}
	msgs, _ := s.messages(context.Background(), []Text{{Text: "Stau.", Kind: Message, Point: at}, ask(translation.Row{}), ask(translation.Row{Road: "B7"}), ask(translation.Row{})})
	if len(c.asked) != 1 || strings.Join(c.asked[0], ",") != "1,2" || c.maxM != 150 {
		t.Errorf("asked %v within %v m", c.asked, c.maxM)
	}
	if msgs[1].Row.NearStreet != "Am Rosenhang" || msgs[2].Row.NearStreet != "" || msgs[3].Row.NearStreet != "" {
		t.Errorf("%+v", msgs)
	}
	for _, ctx := range []context.Context{context.Background(), gone()} {
		c.streetErr = errors.New("down")
		s, log := logged(c, f, testSettings, time.Now)
		if msgs, _ := s.messages(ctx, []Text{ask(translation.Row{})}); msgs[0].Row.NearStreet != "" || !strings.Contains(log.String(), "translation_street_read_") {
			t.Errorf("%+v %s", msgs, log)
		}
	}
}

// A plan is kept by everything it is made from, and the one unused for longest
// goes first.
func TestPlansAreKeptAndBounded(t *testing.T) {
	p := newPlans(2)
	get := func(text string, row translation.Row, lang string) *plan {
		one := Text{Text: text, Kind: Message, Row: row}
		m, _ := one.message()
		return p.of(lang, one, m)
	}
	a := get("Baum auf der B7.", translation.Row{}, "en")
	if get("Baum auf der B7.", translation.Row{}, "en") != a {
		t.Error("made twice")
	}
	if get("Baum auf der B7.", translation.Row{Road: "B7"}, "en") == a {
		t.Error("another row, the same plan")
	}
	get("Baum auf der B7.", translation.Row{}, "en") // used last
	get("Baum auf der B7.", translation.Row{}, "fr")
	if len(p.by) != 2 || p.order.Len() != 2 || get("Baum auf der B7.", translation.Row{}, "en") != a {
		t.Errorf("%d plans kept, or the one in use went", len(p.by))
	}
}

func TestAPanicOfAPlanReachesTheRequest(t *testing.T) {
	was := planMessage
	t.Cleanup(func() { planMessage = was })
	planMessage = func([]string, string, translation.NameSet) translation.Plan { panic("broken") }
	defer func() {
		if p := recover(); p != "broken" {
			t.Errorf("recovered %v", p)
		}
	}()
	translating(&cacheFake{}, &fillFake{}).Translate(context.Background(), "en", []Text{message(told), message("Zweiter Text.")})
}

func TestTicketsAreBoundedAndForgotten(t *testing.T) {
	now := time.Unix(1000, 0)
	f := &fillFake{landed: map[string]uint64{}}
	k := newTickets(TicketSettings{Max: 3, Page: 2, Hold: time.Minute}, f, func() time.Time { return now })
	start := k.since("").Next
	ids := []string{k.issue(1, "en", []string{"b", "a", "a"}), k.issue(1, "en", []string{"c"}), k.issue(1, "fr", []string{"a"})}
	if ids[0] != k.issue(1, "en", []string{"a", "b"}) || ids[0] == ids[2] {
		t.Error("a ticket is its wait")
	}
	f.landed["en|a"], f.landed["en|c"], f.landed["fr|a"] = 2, 2, 2
	first := k.since(start)
	rest := k.since(first.Next)
	if len(first.Tickets) != 2 || len(rest.Tickets) != 1 || first.All || rest.All {
		t.Fatalf("pages %+v %+v", first, rest)
	}
	for _, unknown := range []string{"", "x", "other-1", k.epoch + "-x", k.epoch + "-99"} {
		if got := k.since(unknown); !got.All || got.Next != rest.Next {
			t.Errorf("%q: %+v", unknown, got)
		}
	}
	now = now.Add(2 * time.Minute)
	if got := k.since(first.Next); !got.All {
		t.Errorf("a cursor before what was forgotten: %+v", got)
	}
	if got := k.since(rest.Next); got.All {
		t.Errorf("the newest cursor stays good: %+v", got)
	}
	k.issue(1, "en", []string{"1"})
	k.issue(1, "en", []string{"2"})
	k.issue(1, "en", []string{"3"})
	now = now.Add(2 * time.Minute)
	k.issue(1, "en", []string{"4"})
	if len(k.waiting) != 1 || k.since(rest.Next).All {
		t.Errorf("the lapsed go before the memory starts again: %d", len(k.waiting))
	}
	k.issue(1, "en", []string{"5"})
	k.issue(1, "en", []string{"6"})
	k.issue(1, "en", []string{"7"})
	if len(k.waiting) != 1 || !k.since(rest.Next).All {
		t.Errorf("a full memory starts again: %d", len(k.waiting))
	}
}

func TestEarlyHandsOverWhatIsMissingInTheLanguagesAskedMost(t *testing.T) {
	c, f := &cacheFake{rows: map[string]string{}}, &fillFake{}
	s := translating(c, f)
	ctx := context.Background()
	texts := []Text{message(told), message("Ein Rohrbruch überschwemmt den Gehweg."), message("Stau."), {Text: "Rastatt", Kind: Sign}}
	if err := s.Early(ctx, texts); err != nil || f.handOvers != 1 || len(f.early) != 0 {
		t.Fatalf("no reader yet: %v %d %v", err, f.handOvers, f.early)
	}
	for _, lang := range []string{"en", "tr", "tr", "fr", "fr", "fr"} {
		s.readers.asked(lang)
	}
	if err := s.Early(ctx, texts); err != nil || strings.Join(f.langs, ",") != "fr,tr" || len(f.early) != 4 {
		t.Fatalf("%v: %v, %d sentences", err, f.langs, len(f.early))
	}
	for _, j := range f.early {
		c.rows[j.Key] = "ok"
	}
	for range 2 { // the second time all is known to be held
		if err := s.Early(ctx, texts); err != nil || len(f.early) != 0 {
			t.Fatalf("%v: %d sentences", err, len(f.early))
		}
	}
	reads := c.reads
	if err := s.Early(ctx, texts); err != nil || c.reads != reads {
		t.Errorf("%v: %d more reads for what is held", err, c.reads-reads)
	}
	if err := s.Early(ctx, nil); err != nil || f.langs != nil {
		t.Errorf("no texts take back all: %v %v", err, f.langs)
	}
}

func TestEarlyThatFailsTakesBackWhatWasHandedOver(t *testing.T) {
	c, f := &cacheFake{err: errors.New("down")}, &fillFake{early: []translation.Job{{}}}
	s := translating(c, f)
	s.readers.asked("en")
	if err := s.Early(context.Background(), []Text{message(told)}); err == nil || f.handOvers != 1 || f.early != nil {
		t.Errorf("%v %d %v", err, f.handOvers, f.early)
	}
	c.err = nil
	ctx, cancel := context.WithCancel(context.Background())
	c.streets, c.onStreet = nil, cancel
	at := Text{Text: told, Kind: Message, Point: &translation.Point{Lat: 50, Lon: 8}, AskStreet: true}
	if err := s.Early(ctx, []Text{at}); err == nil || f.handOvers != 2 || f.early != nil {
		t.Errorf("ended while it planned: %v %d", err, f.handOvers)
	}
	off := testSettings
	off.Early.Languages = 0
	s, _ = logged(c, f, off, time.Now)
	s.readers.asked("en")
	if err := s.Early(context.Background(), []Text{message(told)}); err != nil || f.handOvers != 2 {
		t.Errorf("switched off: %v %d", err, f.handOvers)
	}
}

// A request waits for the one before it. When its time ends meanwhile, it must
// not take back what a newer request handed over.
func TestAnEarlyRequestThatWaitedTooLongChangesNothing(t *testing.T) {
	f := &fillFake{}
	s := translating(&cacheFake{}, f)
	s.readers.asked("en")
	ctx := deadline(t, 20*time.Millisecond)
	s.earlyMu.Lock()
	ended := make(chan error, 1)
	go func() { ended <- s.Early(ctx, []Text{message("Ein alter Text.")}) }()
	<-ctx.Done()
	newer := []translation.Job{{Key: "newer"}}
	f.early = newer
	s.earlyMu.Unlock()
	if err := <-ended; !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("%v", err)
	}
	if f.handOvers != 0 || len(f.early) != 1 || f.early[0].Key != "newer" {
		t.Errorf("it handed over %d times: %+v", f.handOvers, f.early)
	}
}

// Without a fill the store is read all the same: what it holds is shown, what
// it does not hold stays German, and nothing is touched or waited for.
func TestStoredTranslationsAreShownWithoutAFill(t *testing.T) {
	f := &fillFake{}
	translating(&cacheFake{}, f).Translate(context.Background(), "fr", []Text{message(told)})
	c := &cacheFake{rows: map[string]string{f.jobs[0].Key: "La chaussée est à peine praticable."}}
	a := translating(c, nil).Translate(context.Background(), "fr", []Text{message(told), message("Ein Rohrbruch überschwemmt den Gehweg.")})
	if a[0].State != translation.Done || a[0].Text != "La chaussée est à peine praticable." || !a[0].Machine {
		t.Errorf("held: %+v", a[0])
	}
	if a[1].State != translation.None || a[1].Ticket != "" || c.reads != 1 {
		t.Errorf("not held: %+v after %d reads", a[1], c.reads)
	}
}

func TestTheLanguagesFade(t *testing.T) {
	now := time.Unix(1000, 0)
	r := newReaders(EarlySettings{Languages: 2, Memory: time.Hour}, func() time.Time { return now })
	r.asked("en")
	r.asked("en")
	now = now.Add(2 * time.Hour)
	r.asked("tr")
	if got := strings.Join(r.most(), ","); got != "tr,en" {
		t.Errorf("%s", got)
	}
	now = now.Add(24 * time.Hour)
	if got := r.most(); len(got) != 0 {
		t.Errorf("a day later: %v", got)
	}
}

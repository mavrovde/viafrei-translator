package answer

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"strconv"
	"strings"
	"sync"
	"time"
)

// TicketSettings bound the memory of pending texts.
type TicketSettings struct {
	// Max is the most tickets remembered, Hold how long one is, Page the most
	// one asking for landings is answered.
	Max, Page int
	Hold      time.Duration
}

// Landings is what landed since a cursor: the tickets one of whose sentences
// the store holds now, and the cursor to ask with next. All says that every
// ticket given before counts as landed: the asker's cursor is not of this
// process's memory (a restart, or a memory that started again).
type Landings struct {
	Next    string
	All     bool
	Tickets []string
}

// ticket is one pending text: the sentences it waits for, since when the store
// lacked them, and until when it is remembered.
type ticket struct {
	mark  uint64
	lang  string
	keys  []string
	until time.Time
}

// landed is one ticket that landed, by its number in the order they did.
type landed struct {
	n     uint64
	id    string
	until time.Time
}

// tickets remembers the pending texts the answers showed, so that a client can
// ask which of its kept answers to tell anew. Nothing is watched: each asking
// looks the waiting tickets up in the fill (Fill.Landed).
type tickets struct {
	set   TicketSettings
	fill  Fill
	now   func() time.Time
	mu    sync.Mutex
	epoch string
	n     uint64
	// from is the number of the last landing forgotten.
	from    uint64
	waiting map[string]ticket
	log     []landed
}

func newTickets(set TicketSettings, fill Fill, now func() time.Time) *tickets {
	t := &tickets{set: set, fill: fill, now: now}
	t.restart()
	return t
}

// restart begins a new memory: every ticket given before counts as landed.
func (t *tickets) restart() {
	t.epoch, t.n, t.from, t.waiting, t.log = strings.ToLower(rand.Text()[:12]), 0, 0, map[string]ticket{}, nil
}

// issue is the ticket of a text that waits for keys in lang, which the store
// lacked at mark. The same wait has the same ticket.
func (t *tickets) issue(mark uint64, lang string, keys []string) string {
	keys = compact(keys)
	t.mu.Lock()
	defer t.mu.Unlock()
	id := t.idOf(mark, lang, keys)
	if _, known := t.waiting[id]; !known && len(t.waiting)+len(t.log) >= t.set.Max {
		t.expire()
		if len(t.waiting)+len(t.log) >= t.set.Max {
			t.restart()
			id = t.idOf(mark, lang, keys)
		}
	}
	t.waiting[id] = ticket{mark: mark, lang: lang, keys: keys, until: t.now().Add(t.set.Hold)}
	return id
}

// idOf names a wait within this memory. Under t.mu.
func (t *tickets) idOf(mark uint64, lang string, keys []string) string {
	h := sha256.Sum256([]byte(t.epoch + "|" + strconv.FormatUint(mark, 10) + "|" + lang + "|" + strings.Join(keys, "|")))
	return hex.EncodeToString(h[:12])
}

// expire forgets what is held no longer. Under t.mu.
func (t *tickets) expire() {
	now := t.now()
	for id, w := range t.waiting {
		if !w.until.After(now) {
			delete(t.waiting, id)
		}
	}
	for len(t.log) > 0 && !t.log[0].until.After(now) {
		t.from = t.log[0].n
		t.log = t.log[1:]
	}
}

func (t *tickets) cursor(n uint64) string { return t.epoch + "-" + strconv.FormatUint(n, 10) }

// since is what landed after the cursor.
func (t *tickets) since(cursor string) Landings {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.fill != nil {
		for id, w := range t.waiting {
			if t.fill.Landed(w.mark, w.lang, w.keys) {
				delete(t.waiting, id)
				t.n++
				t.log = append(t.log, landed{n: t.n, id: id, until: t.now().Add(t.set.Hold)})
			}
		}
	}
	t.expire()
	epoch, number, _ := strings.Cut(cursor, "-")
	after, err := strconv.ParseUint(number, 10, 64)
	if err != nil || epoch != t.epoch || after < t.from || after > t.n {
		return Landings{Next: t.cursor(t.n), All: true, Tickets: []string{}}
	}
	out := Landings{Next: cursor, Tickets: []string{}}
	for _, l := range t.log {
		if l.n > after {
			if len(out.Tickets) == t.set.Page {
				break
			}
			out.Tickets, out.Next = append(out.Tickets, l.id), t.cursor(l.n)
		}
	}
	return out
}

// Landings is what landed since cursor, an earlier answer's Next; an empty one
// begins.
func (s *Service) Landings(cursor string) Landings { return s.tickets.since(cursor) }

// Waiting is how many tickets are remembered.
func (s *Service) Waiting() int {
	s.tickets.mu.Lock()
	defer s.tickets.mu.Unlock()
	return len(s.tickets.waiting)
}

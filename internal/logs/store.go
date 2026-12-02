package logs

import (
	"sort"
	"sync"
	"time"
)

// Store keeps the most recent log entries in memory and fans new entries out
// to subscribers (UI live view, agents).
type Store struct {
	mu     sync.RWMutex
	buf    []Entry
	max    int
	nextID int64
	subs   map[chan []Entry]struct{}
	hook   func([]Entry)
}

// SetHook registers a function that receives every batch of added entries
// synchronously (used to persist the session to the archive).
func (s *Store) SetHook(h func([]Entry)) {
	s.mu.Lock()
	s.hook = h
	s.mu.Unlock()
}

// NewStore creates a store that keeps at most max entries.
func NewStore(max int) *Store {
	if max <= 0 {
		max = 200000
	}
	return &Store{max: max, nextID: 1, subs: map[chan []Entry]struct{}{}}
}

// Add appends entries, assigning IDs, and notifies subscribers.
func (s *Store) Add(entries ...Entry) {
	if len(entries) == 0 {
		return
	}
	s.mu.Lock()
	out := make([]Entry, len(entries))
	for i := range entries {
		e := entries[i]
		e.ID = s.nextID
		s.nextID++
		if e.Level == "" {
			e.Level = LevelInfo
		}
		if e.Time.IsZero() {
			e.Time = time.Now()
		}
		out[i] = e
	}
	s.buf = append(s.buf, out...)
	// Trim with some slack so we don't copy on every insert.
	if len(s.buf) > s.max+s.max/10 {
		n := make([]Entry, s.max, s.max+s.max/5)
		copy(n, s.buf[len(s.buf)-s.max:])
		s.buf = n
	}
	subs := make([]chan []Entry, 0, len(s.subs))
	for c := range s.subs {
		subs = append(subs, c)
	}
	hook := s.hook
	s.mu.Unlock()
	if hook != nil {
		hook(out)
	}
	for _, c := range subs {
		select {
		case c <- out:
		default: // slow subscriber: drop rather than block collectors
		}
	}
}

// Subscribe returns a channel receiving batches of newly added entries and a
// cancel function.
func (s *Store) Subscribe() (<-chan []Entry, func()) {
	c := make(chan []Entry, 256)
	s.mu.Lock()
	s.subs[c] = struct{}{}
	s.mu.Unlock()
	return c, func() {
		s.mu.Lock()
		delete(s.subs, c)
		s.mu.Unlock()
	}
}

// QueryResult is the outcome of Query.
type QueryResult struct {
	Entries []Entry `json:"entries"`
	Total   int     `json:"total"`   // number of matching entries
	HasMore bool    `json:"hasMore"` // older matches exist beyond offset+limit
}

// Query returns matching entries sorted by time (oldest first). Limit and
// offset count backwards from the newest entry, so offset=0, limit=100 means
// "the newest 100 matches".
func (s *Store) Query(f Filter) (QueryResult, error) {
	m, err := f.Compile()
	if err != nil {
		return QueryResult{}, err
	}
	s.mu.RLock()
	var matches []Entry
	for _, e := range s.buf {
		if m(e) {
			matches = append(matches, e)
		}
	}
	s.mu.RUnlock()
	sortEntries(matches)
	total := len(matches)
	limit := f.Limit
	if limit <= 0 {
		limit = total
	}
	end := total - f.Offset
	if end < 0 {
		end = 0
	}
	start := end - limit
	if start < 0 {
		start = 0
	}
	return QueryResult{Entries: matches[start:end], Total: total, HasMore: start > 0}, nil
}

// Context returns the entry with the given id plus up to before/after
// neighbouring entries from the same source.
func (s *Store) Context(id int64, before, after int) ([]Entry, bool) {
	s.mu.RLock()
	var target *Entry
	for i := range s.buf {
		if s.buf[i].ID == id {
			e := s.buf[i]
			target = &e
			break
		}
	}
	if target == nil {
		s.mu.RUnlock()
		return nil, false
	}
	var same []Entry
	for _, e := range s.buf {
		if e.Source == target.Source {
			same = append(same, e)
		}
	}
	s.mu.RUnlock()
	sortEntries(same)
	idx := 0
	for i, e := range same {
		if e.ID == id {
			idx = i
			break
		}
	}
	lo, hi := idx-before, idx+after+1
	if lo < 0 {
		lo = 0
	}
	if hi > len(same) {
		hi = len(same)
	}
	return same[lo:hi], true
}

// SourceStats aggregates counts for one source.
type SourceStats struct {
	Total    int            `json:"total"`
	ByLevel  map[string]int `json:"byLevel"`
	LastTime time.Time      `json:"lastTime"`
}

// Stats returns counts per source and level.
func (s *Store) Stats() map[string]*SourceStats {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := map[string]*SourceStats{}
	for _, e := range s.buf {
		st := out[e.Source]
		if st == nil {
			st = &SourceStats{ByLevel: map[string]int{}}
			out[e.Source] = st
		}
		st.Total++
		st.ByLevel[e.Level]++
		if e.Time.After(st.LastTime) {
			st.LastTime = e.Time
		}
	}
	return out
}

// RemoveSource drops all entries belonging to a source.
func (s *Store) RemoveSource(source string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := s.buf[:0]
	for _, e := range s.buf {
		if e.Source != source {
			kept = append(kept, e)
		}
	}
	// Clear the tail so dropped entries can be garbage collected.
	for i := len(kept); i < len(s.buf); i++ {
		s.buf[i] = Entry{}
	}
	s.buf = kept
}

// Len returns the number of stored entries.
func (s *Store) Len() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.buf)
}

func sortEntries(e []Entry) {
	sort.SliceStable(e, func(i, j int) bool {
		if e[i].Time.Equal(e[j].Time) {
			return e[i].ID < e[j].ID
		}
		return e[i].Time.Before(e[j].Time)
	})
}

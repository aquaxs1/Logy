// Package archive persists every Logy session to disk. On each start the
// previous session is compressed and kept for a configurable number of days,
// so the live view always starts fresh.
package archive

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/aquaxs1/logy/internal/logs"
)

// Kinds of archive files.
const (
	KindSession = "session" // everything shown live during one Logy run
	KindBefore  = "before"  // older lines found when Logy started
)

const nameLayout = "2006-01-02_15-04-05"

// Info describes one archived file.
type Info struct {
	ID      string            `json:"id"`
	Kind    string            `json:"kind"`
	Start   time.Time         `json:"start"`
	End     time.Time         `json:"end"`
	Entries int               `json:"entries"`
	Size    int64             `json:"size"`
	Sources map[string]int    `json:"sources"`
	Names   map[string]string `json:"names"`
	Current bool              `json:"current,omitempty"`
}

// Archive manages the archive directory and the writers of the running session.
type Archive struct {
	Dir       string
	Retention time.Duration
	Started   time.Time
	// LastEnd is the end of the previous session (zero if there was none).
	LastEnd time.Time

	session *writer
	before  *writer

	cacheMu sync.Mutex
	cacheID string
	cache   *logs.Store
}

// Open rotates previous sessions into the archive, removes expired files and
// opens the writers for the new session.
func Open(dir string, retentionDays int, now time.Time) (*Archive, error) {
	if retentionDays <= 0 {
		retentionDays = 30
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	a := &Archive{Dir: dir, Retention: time.Duration(retentionDays) * 24 * time.Hour, Started: now}
	a.rotate()
	a.prune(now)
	for _, inf := range a.List() {
		if inf.Kind == KindSession && inf.End.After(a.LastEnd) {
			a.LastEnd = inf.End
		}
	}
	stamp := now.Format(nameLayout)
	var err error
	if a.session, err = newWriter(filepath.Join(dir, stamp+"_"+KindSession+".jsonl")); err != nil {
		return nil, err
	}
	if a.before, err = newWriter(filepath.Join(dir, stamp+"_"+KindBefore+".jsonl")); err != nil {
		return nil, err
	}
	return a, nil
}

// WriteSession appends live entries to the current session file.
func (a *Archive) WriteSession(e []logs.Entry) { a.session.write(e) }

// WriteBefore stores entries that were already in the log files when Logy
// started. Entries already covered by the previous session are skipped.
func (a *Archive) WriteBefore(e []logs.Entry) {
	if !a.LastEnd.IsZero() {
		kept := e[:0:0]
		for _, x := range e {
			if x.Time.After(a.LastEnd) {
				kept = append(kept, x)
			}
		}
		e = kept
	}
	a.before.write(e)
}

// Close flushes the writers.
func (a *Archive) Close() {
	a.session.close()
	a.before.close()
}

// rotate compresses every plain .jsonl file left over from earlier runs.
func (a *Archive) rotate() {
	files, _ := filepath.Glob(filepath.Join(a.Dir, "*.jsonl"))
	for _, f := range files {
		if err := compress(f); err != nil {
			log.Printf("Archiv: %s konnte nicht komprimiert werden: %v", f, err)
		}
	}
}

func (a *Archive) prune(now time.Time) {
	for _, inf := range a.List() {
		if now.Sub(inf.End) > a.Retention {
			_ = a.Delete(inf.ID)
		}
	}
}

// compress turns name.jsonl into name.jsonl.gz plus name.meta.json.
func compress(path string) error {
	in, err := os.Open(path)
	if err != nil {
		return err
	}
	st, _ := in.Stat()
	base := strings.TrimSuffix(path, ".jsonl")
	meta := Info{Sources: map[string]int{}, Names: map[string]string{}}
	tmp := base + ".jsonl.gz.tmp"
	out, err := os.Create(tmp)
	if err != nil {
		in.Close()
		return err
	}
	gz := gzip.NewWriter(out)
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	for sc.Scan() {
		var e logs.Entry
		if json.Unmarshal(sc.Bytes(), &e) != nil {
			continue
		}
		meta.Entries++
		meta.Sources[e.Source]++
		meta.Names[e.Source] = e.SourceName
		if meta.Start.IsZero() || e.Time.Before(meta.Start) {
			meta.Start = e.Time
		}
		if e.Time.After(meta.End) {
			meta.End = e.Time
		}
		_, _ = gz.Write(sc.Bytes())
		_, _ = gz.Write([]byte{'\n'})
	}
	in.Close()
	if err := gz.Close(); err != nil {
		out.Close()
		return err
	}
	out.Close()
	if meta.Entries == 0 {
		os.Remove(tmp)
		return os.Remove(path)
	}
	// A session ends when its file was last written, even if the last entry is older.
	if st != nil && st.ModTime().After(meta.End) && strings.HasSuffix(base, KindSession) {
		meta.End = st.ModTime()
	}
	mb, _ := json.Marshal(meta)
	if err := os.WriteFile(base+".meta.json", mb, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, base+".jsonl.gz"); err != nil {
		return err
	}
	return os.Remove(path)
}

// List returns all archived files, newest first.
func (a *Archive) List() []Info {
	files, _ := filepath.Glob(filepath.Join(a.Dir, "*.jsonl.gz"))
	var out []Info
	for _, f := range files {
		id := strings.TrimSuffix(filepath.Base(f), ".jsonl.gz")
		var inf Info
		if b, err := os.ReadFile(filepath.Join(a.Dir, id+".meta.json")); err == nil {
			_ = json.Unmarshal(b, &inf)
		}
		inf.ID, inf.Kind = id, KindSession
		if strings.HasSuffix(id, "_"+KindBefore) {
			inf.Kind = KindBefore
		}
		// A session starts when Logy was opened (encoded in the file name).
		if inf.Kind == KindSession {
			if t, err := time.ParseInLocation(nameLayout, id[:min(len(id), len(nameLayout))], time.Local); err == nil {
				inf.Start = t
			}
		}
		if st, err := os.Stat(f); err == nil {
			inf.Size = st.Size()
			if inf.End.IsZero() {
				inf.End = st.ModTime()
			}
		}
		if inf.Start.IsZero() {
			if t, err := time.ParseInLocation(nameLayout, id[:min(len(id), len(nameLayout))], time.Local); err == nil {
				inf.Start = t
			}
		}
		out = append(out, inf)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID > out[j].ID })
	return out
}

var errBadID = errors.New("ungültige Archiv-ID")

func (a *Archive) path(id string) (string, error) {
	if id == "" || strings.ContainsAny(id, `/\.`) {
		return "", errBadID
	}
	return filepath.Join(a.Dir, id), nil
}

// Load returns a read-only store with the entries of an archived file. The
// most recently loaded archive is cached.
func (a *Archive) Load(id string) (*logs.Store, error) {
	a.cacheMu.Lock()
	defer a.cacheMu.Unlock()
	if a.cacheID == id && a.cache != nil {
		return a.cache, nil
	}
	p, err := a.path(id)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(p + ".jsonl.gz")
	if err != nil {
		return nil, fmt.Errorf("Archiv %s nicht gefunden", id)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	st := logs.NewStore(5_000_000)
	if err := readEntries(gz, st); err != nil {
		return nil, err
	}
	a.cacheID, a.cache = id, st
	return st, nil
}

func readEntries(r io.Reader, st *logs.Store) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	batch := make([]logs.Entry, 0, 1024)
	for sc.Scan() {
		var e logs.Entry
		if json.Unmarshal(sc.Bytes(), &e) == nil {
			batch = append(batch, e)
		}
		if len(batch) == cap(batch) {
			st.Add(batch...)
			batch = batch[:0]
		}
	}
	st.Add(batch...)
	return sc.Err()
}

// Delete removes an archived file.
func (a *Archive) Delete(id string) error {
	p, err := a.path(id)
	if err != nil {
		return err
	}
	a.cacheMu.Lock()
	if a.cacheID == id {
		a.cacheID, a.cache = "", nil
	}
	a.cacheMu.Unlock()
	err = os.Remove(p + ".jsonl.gz")
	_ = os.Remove(p + ".meta.json")
	return err
}

// writer appends JSON lines and flushes them regularly.
type writer struct {
	mu   sync.Mutex
	path string
	f    *os.File
	bw   *bufio.Writer
	t    *time.Ticker
	done chan struct{}
}

func newWriter(path string) (*writer, error) {
	w := &writer{path: path, t: time.NewTicker(2 * time.Second), done: make(chan struct{})}
	go func() {
		for {
			select {
			case <-w.t.C:
				w.mu.Lock()
				if w.bw != nil {
					_ = w.bw.Flush()
				}
				w.mu.Unlock()
			case <-w.done:
				return
			}
		}
	}()
	return w, nil
}

func (w *writer) write(entries []logs.Entry) {
	if len(entries) == 0 {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f == nil { // create lazily so empty sessions leave no files
		f, err := os.OpenFile(w.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			return
		}
		w.f, w.bw = f, bufio.NewWriterSize(f, 256*1024)
	}
	for _, e := range entries {
		b, err := json.Marshal(e)
		if err == nil {
			_, _ = w.bw.Write(append(b, '\n'))
		}
	}
}

func (w *writer) close() {
	w.t.Stop()
	close(w.done)
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.bw != nil {
		_ = w.bw.Flush()
		_ = w.f.Close()
		w.bw, w.f = nil, nil
		// The modification time marks the end of the session.
		now := time.Now()
		_ = os.Chtimes(w.path, now, now)
	}
}

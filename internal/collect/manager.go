// Package collect gathers log entries from application log files and the
// operating system's log facilities.
package collect

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"

	"github.com/aquaxs1/logy/internal/config"
	"github.com/aquaxs1/logy/internal/logs"
)

// SystemSourceID is the id of the operating system log source.
const SystemSourceID = "system"

// SourceInfo describes a source for the UI and agents.
type SourceInfo struct {
	config.Source
	System        bool     `json:"system"`
	ResolvedFiles []string `json:"resolvedFiles"`
	Available     bool     `json:"available"`
}

// Manager owns the configuration and the running collectors.
type Manager struct {
	store   *logs.Store
	cfgPath string

	mu      sync.Mutex
	cfg     config.Config
	ctx     context.Context
	cancels map[string]context.CancelFunc
}

// NewManager creates a manager for the given config.
func NewManager(store *logs.Store, cfgPath string, cfg config.Config) *Manager {
	return &Manager{store: store, cfgPath: cfgPath, cfg: cfg, cancels: map[string]context.CancelFunc{}}
}

// Config returns a copy of the current configuration.
func (m *Manager) Config() config.Config {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.cfg
	c.Sources = append([]config.Source(nil), m.cfg.Sources...)
	return c
}

// Start launches all collectors. They stop when ctx is cancelled.
func (m *Manager) Start(ctx context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ctx = ctx
	if m.cfg.SystemLogs {
		sctx, cancel := context.WithCancel(ctx)
		m.cancels[SystemSourceID] = cancel
		go runSystem(sctx, m.store)
	}
	for _, s := range m.cfg.Sources {
		if s.Enabled {
			m.startLocked(s)
		}
	}
}

func (m *Manager) startLocked(s config.Source) {
	if m.ctx == nil {
		return
	}
	if c, ok := m.cancels[s.ID]; ok {
		c()
	}
	ctx, cancel := context.WithCancel(m.ctx)
	m.cancels[s.ID] = cancel
	go newFileTailer(s, m.cfg.MaxFiles, m.store).run(ctx)
}

func (m *Manager) stopLocked(id string) {
	if c, ok := m.cancels[id]; ok {
		c()
		delete(m.cancels, id)
	}
}

// Sources lists all sources including the system source.
func (m *Manager) Sources() []SourceInfo {
	cfg := m.Config()
	var out []SourceInfo
	if cfg.SystemLogs {
		out = append(out, SourceInfo{
			Source: config.Source{ID: SystemSourceID, Name: SystemSourceName(), Enabled: true, Color: "#4f8cff"},
			System: true, Available: true,
		})
	}
	for _, s := range cfg.Sources {
		files := ResolvePaths(s.Paths, cfg.MaxFiles)
		out = append(out, SourceInfo{Source: s, ResolvedFiles: files, Available: len(files) > 0})
	}
	return out
}

// ErrNotFound is returned for unknown source ids.
var ErrNotFound = errors.New("Quelle nicht gefunden")

// AddSource registers a new application log source.
func (m *Manager) AddSource(s config.Source) (config.Source, error) {
	s.Name = strings.TrimSpace(s.Name)
	if s.Name == "" {
		return s, errors.New("Name fehlt")
	}
	s.Paths = cleanPaths(s.Paths)
	if len(s.Paths) == 0 {
		return s, errors.New("mindestens ein Pfad wird benötigt")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	base := config.MakeID(s.Name)
	id := base
	for i := 2; m.indexLocked(id) >= 0 || id == SystemSourceID; i++ {
		id = fmt.Sprintf("%s-%d", base, i)
	}
	s.ID = id
	if s.Color == "" {
		s.Color = pickColor(len(m.cfg.Sources))
	}
	s.Enabled = true
	m.cfg.Sources = append(m.cfg.Sources, s)
	if err := m.saveLocked(); err != nil {
		return s, err
	}
	m.startLocked(s)
	return s, nil
}

// UpdateSource replaces name, paths, colour and enabled state of a source.
func (m *Manager) UpdateSource(s config.Source) (config.Source, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := m.indexLocked(s.ID)
	if i < 0 {
		return s, ErrNotFound
	}
	cur := m.cfg.Sources[i]
	if n := strings.TrimSpace(s.Name); n != "" {
		cur.Name = n
	}
	if s.Paths != nil {
		cur.Paths = cleanPaths(s.Paths)
	}
	if s.Color != "" {
		cur.Color = s.Color
	}
	cur.Enabled = s.Enabled
	m.cfg.Sources[i] = cur
	if err := m.saveLocked(); err != nil {
		return cur, err
	}
	m.stopLocked(cur.ID)
	m.store.RemoveSource(cur.ID)
	if cur.Enabled {
		m.startLocked(cur)
	}
	return cur, nil
}

// RemoveSource deletes a source and its collected entries.
func (m *Manager) RemoveSource(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := m.indexLocked(id)
	if i < 0 {
		return ErrNotFound
	}
	m.cfg.Sources = append(m.cfg.Sources[:i], m.cfg.Sources[i+1:]...)
	m.stopLocked(id)
	m.store.RemoveSource(id)
	return m.saveLocked()
}

func (m *Manager) indexLocked(id string) int {
	for i, s := range m.cfg.Sources {
		if s.ID == id {
			return i
		}
	}
	return -1
}

func (m *Manager) saveLocked() error {
	if m.cfgPath == "" {
		return nil
	}
	if err := config.Save(m.cfgPath, m.cfg); err != nil {
		log.Printf("Konfiguration konnte nicht gespeichert werden: %v", err)
		return err
	}
	return nil
}

func cleanPaths(p []string) []string {
	var out []string
	for _, s := range p {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

var palette = []string{"#c678dd", "#e5c07b", "#56b6c2", "#d19a66", "#98c379", "#61afef", "#ef596f", "#a0a1a7"}

func pickColor(i int) string { return palette[i%len(palette)] }

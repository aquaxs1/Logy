// Package collect gathers log entries from application log files and the
// operating system's log facilities.
package collect

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/aquaxs1/logy/internal/apps"
	"github.com/aquaxs1/logy/internal/config"
	"github.com/aquaxs1/logy/internal/logs"
)

// SystemSourceID is the id of the operating system log source.
const SystemSourceID = "system"

// Source kinds.
const (
	KindSystem = "system" // OS logs
	KindAuto   = "auto"   // detected running application
	KindManual = "manual" // added by the user (app, folder or files)
	KindNet    = "network"
	KindLive   = "minecraft" // live data from the Logy Minecraft mod
)

// NetworkSourceID is the tab with connection events (see netmon).
const NetworkSourceID = "network"

// SourceInfo describes a source (tab) for the UI and agents.
type SourceInfo struct {
	ID            string   `json:"id"`
	Name          string   `json:"name"`
	Kind          string   `json:"kind"`
	Paths         []string `json:"paths"`
	Exe           string   `json:"exe,omitempty"`
	Color         string   `json:"color,omitempty"`
	Hint          string   `json:"hint,omitempty"`
	Enabled       bool     `json:"enabled"`
	Running       bool     `json:"running"`
	Available     bool     `json:"available"`
	ResolvedFiles []string `json:"resolvedFiles"`
	HasIcon       bool     `json:"hasIcon"`
	Entries       int      `json:"entries"`
}

// Sink routes collected entries: lines that existed before Logy started go
// to the archive ("before"), everything newer is shown live.
type Sink struct {
	Store  *logs.Store
	Before func([]logs.Entry)
	Start  time.Time
}

// Live adds entries that are new for sure (appended while Logy runs).
func (s *Sink) Live(e []logs.Entry) { s.Store.Add(e...) }

// Initial splits entries from a first read by their timestamp.
func (s *Sink) Initial(e []logs.Entry) {
	cut := s.Start.Add(-5 * time.Second)
	var live, old []logs.Entry
	for _, x := range e {
		if x.Time.Before(cut) {
			old = append(old, x)
		} else {
			live = append(live, x)
		}
	}
	if len(old) > 0 && s.Before != nil {
		s.Before(old)
	}
	s.Store.Add(live...)
}

type runtimeSource struct {
	info       SourceInfo
	cancel     context.CancelFunc
	lastSeen   time.Time
	discovered time.Time
}

// Manager owns the configuration, the running collectors and the list of
// sources (system, detected apps, manual sources).
type Manager struct {
	sink    *Sink
	store   *logs.Store
	cfgPath string
	iconDir string

	mu   sync.Mutex
	cfg  config.Config
	ctx  context.Context
	srcs map[string]*runtimeSource

	exeMu  sync.Mutex
	exeIDs map[string]string // lower-case exe path -> source id of detected apps

	instMu    sync.Mutex
	installed []apps.Installed
	instTime  time.Time
}

// NewManager creates a manager for the given config.
func NewManager(sink *Sink, cfgPath string, cfg config.Config) *Manager {
	return &Manager{sink: sink, store: sink.Store, cfgPath: cfgPath, cfg: cfg,
		iconDir: config.IconsDir(), srcs: map[string]*runtimeSource{}}
}

// Config returns a copy of the current configuration.
func (m *Manager) Config() config.Config {
	m.mu.Lock()
	defer m.mu.Unlock()
	c := m.cfg
	c.Sources = append([]config.Source(nil), m.cfg.Sources...)
	return c
}

// Start launches all collectors and the app detection. They stop when ctx is cancelled.
func (m *Manager) Start(ctx context.Context) {
	m.mu.Lock()
	m.ctx = ctx
	if m.cfg.SystemLogs {
		m.startSystemLocked()
	}
	if !m.cfg.NetworkOff {
		m.addNetworkLocked()
	}
	for _, s := range m.cfg.Sources {
		m.addManualLocked(s)
	}
	m.mu.Unlock()
	go m.detectLoop(ctx)
}

func (m *Manager) startSystemLocked() {
	if _, ok := m.srcs[SystemSourceID]; ok {
		return
	}
	sctx, cancel := context.WithCancel(m.ctx)
	m.srcs[SystemSourceID] = &runtimeSource{cancel: cancel, info: SourceInfo{
		ID: SystemSourceID, Name: SystemSourceName(), Kind: KindSystem, Enabled: true, Running: true, Available: true, Color: "#3b82f6"}}
	go runSystem(sctx, m.sink)
}

func (m *Manager) addNetworkLocked() {
	m.srcs[NetworkSourceID] = &runtimeSource{info: SourceInfo{ID: NetworkSourceID, Name: "Netzwerk", Kind: KindNet,
		Enabled: true, Running: true, Available: true, Color: "#14b8a6"}}
}

// SetLive shows or updates the live Minecraft tab (fed by the mod, no files).
// It replaces a file-based auto source with the same id to avoid duplicates.
func (m *Manager) SetLive(id, name string, active bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.srcs[id]
	if r == nil || r.info.Kind != KindLive {
		if r != nil && r.cancel != nil {
			r.cancel()
		}
		if r != nil && r.info.Kind == KindAuto {
			m.store.RemoveSource(id)
		}
		r = &runtimeSource{info: SourceInfo{ID: id, Name: name, Kind: KindLive, Enabled: true, Available: true, Color: "#62b47a"}}
		m.srcs[id] = r
	}
	r.info.Running = active
	r.lastSeen = time.Now()
}

func (m *Manager) addManualLocked(s config.Source) {
	if r, ok := m.srcs[s.ID]; ok && r.cancel != nil {
		r.cancel()
	}
	r := &runtimeSource{info: SourceInfo{ID: s.ID, Name: s.Name, Kind: KindManual, Paths: s.Paths, Exe: s.Exe,
		Color: s.Color, Hint: s.Hint, Enabled: s.Enabled}}
	m.srcs[s.ID] = r
	if s.Enabled {
		m.startTailLocked(r)
	}
}

func (m *Manager) startTailLocked(r *runtimeSource) {
	if m.ctx == nil || len(r.info.Paths) == 0 {
		return
	}
	if r.cancel != nil {
		r.cancel()
	}
	ctx, cancel := context.WithCancel(m.ctx)
	r.cancel = cancel
	src := config.Source{ID: r.info.ID, Name: r.info.Name, Paths: r.info.Paths}
	go newFileTailer(src, m.cfg.MaxFiles, m.sink).run(ctx)
}

func (m *Manager) detectLoop(ctx context.Context) {
	t := time.NewTicker(4 * time.Second)
	defer t.Stop()
	for {
		if m.Config().AutoDetect {
			m.detect()
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// detect synchronises auto sources with the currently running applications.
func (m *Manager) detect() {
	procs := apps.Running()
	now := time.Now()
	seen := map[string]bool{}
	for _, p := range procs {
		known, isKnown := apps.Match(p)
		exeKey := apps.Key(p.Exe)
		id, name, hint := exeKey, p.Name, ""
		var paths []string
		if isKnown {
			id, name, hint = known.ID, known.Name, known.Hint
			if runtime.GOOS == "windows" {
				paths = known.Windows
			} else {
				paths = known.Linux
			}
		}
		if id == SystemSourceID {
			id = "app-" + id
		}

		m.mu.Lock()
		// A manual source linked to this app takes precedence.
		if r := m.manualForLocked(id, exeKey); r != nil {
			r.info.Running, r.lastSeen = true, now
			m.mu.Unlock()
			m.rememberExe(p.Exe, r.info.ID)
			seen[r.info.ID] = true
			continue
		}
		r := m.srcs[id]
		if r != nil && r.info.Kind == KindLive {
			m.mu.Unlock()
			seen[id] = true
			continue // the mod delivers this app's logs live
		}
		needDiscover := r == nil || (len(r.info.Paths) == 0 && !isKnown && now.Sub(r.discovered) > time.Minute)
		if r != nil {
			r.info.Running, r.lastSeen = true, now
		}
		m.mu.Unlock()
		seen[id] = true
		if !needDiscover {
			continue
		}

		if !isKnown {
			paths = apps.DiscoverRunning(p) // may take a moment: outside the lock
		} else {
			for _, f := range p.OpenLogs {
				paths = append(paths, filepath.Join(filepath.Dir(f), "*"+filepath.Ext(f)))
			}
		}
		m.cacheIcon(id, p.IconSrc)
		m.rememberExe(p.Exe, id)

		m.mu.Lock()
		r = m.srcs[id]
		if r == nil {
			r = &runtimeSource{info: SourceInfo{ID: id, Name: name, Kind: KindAuto, Exe: exeKey, Hint: hint,
				Enabled: true, Color: pickColor(len(m.srcs))}}
			m.srcs[id] = r
			log.Printf("App erkannt: %s (%s), Log-Pfade: %v", name, p.Exe, paths)
		}
		r.info.Running, r.lastSeen, r.discovered = true, now, now
		if !equalStrings(r.info.Paths, paths) && len(paths) > 0 {
			r.info.Paths = paths
			m.startTailLocked(r)
		}
		m.mu.Unlock()
	}

	// Apps that are no longer running.
	stats := m.store.Stats()
	m.mu.Lock()
	for id, r := range m.srcs {
		if r.info.Kind == KindSystem || r.info.Kind == KindNet || r.info.Kind == KindLive || seen[id] {
			continue
		}
		if r.info.Running && now.Sub(r.lastSeen) > 8*time.Second {
			r.info.Running = false
		}
		// Forget closed auto apps that produced nothing in this session.
		if r.info.Kind == KindAuto && !r.info.Running && (stats[id] == nil || stats[id].Total == 0) &&
			now.Sub(r.lastSeen) > 30*time.Second {
			if r.cancel != nil {
				r.cancel()
			}
			delete(m.srcs, id)
		}
	}
	m.mu.Unlock()
}

func (m *Manager) rememberExe(exe, id string) {
	if exe == "" {
		return
	}
	m.exeMu.Lock()
	if m.exeIDs == nil {
		m.exeIDs = map[string]string{}
	}
	m.exeIDs[strings.ToLower(exe)] = id
	m.exeMu.Unlock()
}

// AppForExe maps a process to the tab of a detected app (for the traffic view).
func (m *Manager) AppForExe(pid int, exe string) (id, name string) {
	m.exeMu.Lock()
	id = m.exeIDs[strings.ToLower(exe)]
	m.exeMu.Unlock()
	if id != "" {
		m.mu.Lock()
		if r := m.srcs[id]; r != nil {
			name = r.info.Name
		}
		m.mu.Unlock()
		if name != "" {
			return id, name
		}
		id = ""
	}
	return "", apps.DisplayName(exe)
}

// EnsureSource adds a manual source unless one with the same first path exists.
func (m *Manager) EnsureSource(name string, paths []string) (config.Source, bool, error) {
	m.mu.Lock()
	for _, s := range m.cfg.Sources {
		for _, p := range s.Paths {
			for _, q := range paths {
				if strings.EqualFold(filepath.Clean(p), filepath.Clean(q)) {
					m.mu.Unlock()
					return s, false, nil
				}
			}
		}
	}
	m.mu.Unlock()
	s, err := m.AddSource(config.Source{Name: name, Paths: paths})
	return s, err == nil, err
}

// AddServerDir remembers a Minecraft server folder for the mod builder.
func (m *Manager) AddServerDir(dir string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, d := range m.cfg.ServerDirs {
		if strings.EqualFold(d, dir) {
			return
		}
	}
	m.cfg.ServerDirs = append(m.cfg.ServerDirs, dir)
	_ = m.saveLocked()
}

func (m *Manager) manualForLocked(id, exeKey string) *runtimeSource {
	for _, r := range m.srcs {
		if r.info.Kind == KindManual && (r.info.ID == id || (r.info.Exe != "" && r.info.Exe == exeKey)) {
			return r
		}
	}
	return nil
}

// IconPath returns the cached icon of a source.
func (m *Manager) IconPath(id string) (string, string, bool) {
	if strings.ContainsAny(id, `/\.`) {
		return "", "", false
	}
	for _, ext := range []string{".png", ".svg"} {
		p := filepath.Join(m.iconDir, id+ext)
		if _, err := os.Stat(p); err == nil {
			ct := "image/png"
			if ext == ".svg" {
				ct = "image/svg+xml"
			}
			return p, ct, true
		}
	}
	return "", "", false
}

// cacheIcon stores an application icon once (kept for archived sessions).
func (m *Manager) cacheIcon(id, src string) {
	if src == "" {
		return
	}
	if _, _, ok := m.IconPath(id); ok {
		return
	}
	data, ct, err := apps.Icon(src)
	if err != nil || len(data) == 0 {
		return
	}
	ext := ".png"
	if ct == "image/svg+xml" {
		ext = ".svg"
	}
	_ = os.MkdirAll(m.iconDir, 0o755)
	_ = os.WriteFile(filepath.Join(m.iconDir, id+ext), data, 0o644)
}

// Sources lists all sources: system first, then running apps, then the rest.
func (m *Manager) Sources() []SourceInfo {
	stats := m.store.Stats()
	m.mu.Lock()
	list := make([]SourceInfo, 0, len(m.srcs))
	maxFiles := m.cfg.MaxFiles
	for _, r := range m.srcs {
		list = append(list, r.info)
	}
	m.mu.Unlock()
	for i := range list {
		s := &list[i]
		if s.Kind != KindSystem && s.Kind != KindNet && s.Kind != KindLive {
			s.ResolvedFiles = ResolvePaths(s.Paths, maxFiles)
			s.Available = len(s.ResolvedFiles) > 0
		}
		if s.ResolvedFiles == nil {
			s.ResolvedFiles = []string{}
		}
		if s.Paths == nil {
			s.Paths = []string{}
		}
		if st := stats[s.ID]; st != nil {
			s.Entries = st.Total
		}
		_, _, s.HasIcon = m.IconPath(s.ID)
	}
	rank := func(s SourceInfo) int {
		switch {
		case s.Kind == KindSystem:
			return 0
		case s.Kind == KindLive && s.Running:
			return 1
		case s.Kind == KindNet:
			return 1
		case s.Running && s.Available:
			return 2
		case s.Running:
			return 3
		case s.Entries > 0:
			return 4
		default:
			return 5
		}
	}
	sort.SliceStable(list, func(i, j int) bool {
		ri, rj := rank(list[i]), rank(list[j])
		if ri != rj {
			return ri < rj
		}
		return strings.ToLower(list[i].Name) < strings.ToLower(list[j].Name)
	})
	return list
}

// ErrNotFound is returned for unknown source ids.
var ErrNotFound = errors.New("Quelle nicht gefunden")

// AddSource registers a manual source (app, folder or files).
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
	// Replace an auto source of the same app (the user corrects its paths).
	if r, ok := m.srcs[id]; ok && r.info.Kind == KindAuto {
		if s.Exe == "" {
			s.Exe = r.info.Exe
		}
		if r.cancel != nil {
			r.cancel()
		}
		delete(m.srcs, id)
	}
	for i := 2; m.srcs[id] != nil || m.indexLocked(id) >= 0 || id == SystemSourceID; i++ {
		id = fmt.Sprintf("%s-%d", base, i)
	}
	s.ID = id
	if s.Color == "" {
		s.Color = pickColor(len(m.srcs))
	}
	s.Enabled = true
	m.cfg.Sources = append(m.cfg.Sources, s)
	if err := m.saveLocked(); err != nil {
		return s, err
	}
	m.addManualLocked(s)
	return s, nil
}

// ConvertAuto turns a detected app into a manual source with new paths
// (used when the automatic detection found the wrong files or none).
func (m *Manager) ConvertAuto(id string, paths []string) (config.Source, error) {
	m.mu.Lock()
	r, ok := m.srcs[id]
	if !ok || r.info.Kind != KindAuto {
		m.mu.Unlock()
		return config.Source{}, ErrNotFound
	}
	s := config.Source{ID: id, Name: r.info.Name, Paths: cleanPaths(paths), Exe: r.info.Exe, Color: r.info.Color, Enabled: true}
	if len(s.Paths) == 0 {
		m.mu.Unlock()
		return s, errors.New("mindestens ein Pfad wird benötigt")
	}
	if r.cancel != nil {
		r.cancel()
	}
	delete(m.srcs, id)
	m.store.RemoveSource(id)
	m.cfg.Sources = append(m.cfg.Sources, s)
	err := m.saveLocked()
	m.addManualLocked(s)
	m.srcs[id].info.Running = r.info.Running
	m.mu.Unlock()
	return s, err
}

// UpdateSource replaces name, paths, colour and enabled state of a manual source.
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
	m.store.RemoveSource(cur.ID)
	running := m.srcs[cur.ID] != nil && m.srcs[cur.ID].info.Running
	m.addManualLocked(cur)
	m.srcs[cur.ID].info.Running = running
	return cur, nil
}

// RemoveSource deletes a manual source and its collected entries.
func (m *Manager) RemoveSource(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := m.indexLocked(id)
	if i < 0 {
		return ErrNotFound
	}
	m.cfg.Sources = append(m.cfg.Sources[:i], m.cfg.Sources[i+1:]...)
	if r, ok := m.srcs[id]; ok {
		if r.cancel != nil {
			r.cancel()
		}
		delete(m.srcs, id)
	}
	m.store.RemoveSource(id)
	return m.saveLocked()
}

// Settings are the user-changeable general options.
type Settings struct {
	ArchiveDays    int  `json:"archiveDays"`
	SystemLogs     bool `json:"systemLogs"`
	AutoDetect     bool `json:"autoDetect"`
	NetworkMonitor bool `json:"networkMonitor"`
}

// Settings returns the general options.
func (m *Manager) Settings() Settings {
	c := m.Config()
	return Settings{ArchiveDays: c.ArchiveDays, SystemLogs: c.SystemLogs, AutoDetect: c.AutoDetect, NetworkMonitor: !c.NetworkOff}
}

// SetSettings changes the general options and applies them immediately.
func (m *Manager) SetSettings(s Settings) (Settings, error) {
	if s.ArchiveDays < 1 || s.ArchiveDays > 3650 {
		return s, errors.New("Aufbewahrung muss zwischen 1 und 3650 Tagen liegen")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.cfg.ArchiveDays, m.cfg.AutoDetect = s.ArchiveDays, s.AutoDetect
	if m.cfg.NetworkOff == s.NetworkMonitor {
		m.cfg.NetworkOff = !s.NetworkMonitor
		if s.NetworkMonitor {
			m.addNetworkLocked()
		} else {
			delete(m.srcs, NetworkSourceID)
		}
	}
	if s.SystemLogs != m.cfg.SystemLogs {
		m.cfg.SystemLogs = s.SystemLogs
		if s.SystemLogs {
			m.startSystemLocked()
		} else if r, ok := m.srcs[SystemSourceID]; ok {
			r.cancel()
			delete(m.srcs, SystemSourceID)
		}
	}
	if !s.AutoDetect {
		for id, r := range m.srcs {
			if r.info.Kind == KindAuto {
				if r.cancel != nil {
					r.cancel()
				}
				delete(m.srcs, id)
			}
		}
	}
	return s, m.saveLocked()
}

// InstalledApps lists applications installed on this computer (cached).
func (m *Manager) InstalledApps() []apps.Installed {
	m.instMu.Lock()
	defer m.instMu.Unlock()
	if m.installed == nil || time.Since(m.instTime) > 5*time.Minute {
		list := apps.InstalledApps()
		sort.Slice(list, func(i, j int) bool { return strings.ToLower(list[i].Name) < strings.ToLower(list[j].Name) })
		// Make ids unique.
		seen := map[string]int{}
		for i := range list {
			if n := seen[list[i].ID]; n > 0 {
				list[i].ID = fmt.Sprintf("%s-%d", list[i].ID, n+1)
			}
			seen[list[i].ID]++
		}
		m.installed, m.instTime = list, time.Now()
	}
	return m.installed
}

func (m *Manager) installedByID(id string) (apps.Installed, bool) {
	for _, a := range m.InstalledApps() {
		if a.ID == id {
			return a, true
		}
	}
	return apps.Installed{}, false
}

// InstalledIcon returns the icon of an installed application.
func (m *Manager) InstalledIcon(id string) ([]byte, string, error) {
	a, ok := m.installedByID(id)
	if !ok {
		return nil, "", ErrNotFound
	}
	return apps.Icon(a.IconSrc)
}

// DiscoverInstalled searches log files of an installed application.
func (m *Manager) DiscoverInstalled(id string) (apps.Installed, []string, error) {
	a, ok := m.installedByID(id)
	if !ok {
		return a, nil, ErrNotFound
	}
	return a, apps.DiscoverInstalled(a), nil
}

// AddInstalled adds an installed application as manual source. If paths is
// empty, the automatically discovered paths are used.
func (m *Manager) AddInstalled(id string, paths []string) (config.Source, error) {
	a, found, err := m.DiscoverInstalled(id)
	if err != nil {
		return config.Source{}, err
	}
	if len(paths) == 0 {
		paths = found
	}
	if len(paths) == 0 {
		return config.Source{}, errors.New("keine Log-Dateien gefunden – bitte einen Ordner oder Dateien auswählen")
	}
	exe := ""
	if a.Exe != "" {
		exe = apps.Key(a.Exe)
	}
	s, err := m.AddSource(config.Source{Name: a.Name, Paths: paths, Exe: exe})
	if err == nil {
		m.cacheIcon(s.ID, a.IconSrc)
	}
	return s, err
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

func equalStrings(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

var palette = []string{"#8b5cf6", "#f59e0b", "#06b6d4", "#f97316", "#22c55e", "#3b82f6", "#ec4899", "#64748b"}

func pickColor(i int) string { return palette[i%len(palette)] }

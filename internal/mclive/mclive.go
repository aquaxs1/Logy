// Package mclive receives live data from the Logy Minecraft mod: session info
// (client/server, player, version, loader …), every game log line and the
// packets, and shows them in the "Minecraft" tab.
package mclive

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/aquaxs1/logy/internal/logs"
)

// SourceID is the tab that holds all live Minecraft data.
const SourceID = "minecraft"

// SourceName is its display name.
const SourceName = "Minecraft"

// Session is one running Minecraft client or server.
type Session struct {
	ID            string    `json:"id"`
	Side          string    `json:"side"` // client, server
	Player        string    `json:"player,omitempty"`
	Version       string    `json:"version"`
	Loader        string    `json:"loader"`
	LoaderVersion string    `json:"loaderVersion"`
	Mods          int       `json:"mods"`
	GameDir       string    `json:"gameDir"`
	Java          string    `json:"java"`
	OS            string    `json:"os"`
	PID           int64     `json:"pid"`
	Motd          string    `json:"motd,omitempty"`
	Port          string    `json:"port,omitempty"`
	World         string    `json:"world,omitempty"`
	Remote        string    `json:"remote"`
	Connections   int       `json:"connections"`
	Started       time.Time `json:"started"`
	LastSeen      time.Time `json:"lastSeen"`
	Active        bool      `json:"active"`
	Ended         time.Time `json:"ended,omitempty"`
	Lines         int       `json:"lines"`
	Packets       int       `json:"packets"`
	Actions       int       `json:"actions"`
	Errors        int       `json:"errors"`
	Label         string    `json:"label"`
	bye           bool
}

type sessionIn struct {
	Session
	StartedMS int64 `json:"started"`
}

type event struct {
	T      int64  `json:"t"`
	Level  string `json:"level"`
	Stream string `json:"stream"` // game, packets
	Thread string `json:"thread"`
	Logger string `json:"logger"`
	Dir    string `json:"dir"`
	Msg    string `json:"msg"`
}

type payload struct {
	Session sessionIn `json:"session"`
	Events  []event   `json:"events"`
	Bye     bool      `json:"bye"`
}

// Hub keeps the sessions and forwards events to the store.
type Hub struct {
	Store *logs.Store
	// OnChange is called when the first session appears or the last one ends.
	OnChange func(active bool, any bool)

	mu       sync.Mutex
	sessions map[string]*Session
}

// NewHub creates a hub and starts the watchdog that ends silent sessions.
func NewHub(store *logs.Store, onChange func(active, any bool)) *Hub {
	h := &Hub{Store: store, OnChange: onChange, sessions: map[string]*Session{}}
	go func() {
		for range time.Tick(5 * time.Second) {
			h.expire()
		}
	}()
	return h
}

// Label is the short name shown on cards and in the channel column.
func (s *Session) label() string {
	if s.Side == "server" {
		name := s.World
		if s.Motd != "" && !strings.EqualFold(s.Motd, "A Minecraft Server") {
			name = s.Motd
		}
		if name == "" {
			name = "Server"
		}
		return "Server " + name
	}
	if s.Player != "" {
		return "Client " + s.Player
	}
	return "Client"
}

// HandleEvents is the endpoint the mod posts to.
func (h *Hub) HandleEvents(w http.ResponseWriter, r *http.Request) {
	var p payload
	if err := json.NewDecoder(io.LimitReader(r.Body, 32<<20)).Decode(&p); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if p.Session.ID == "" {
		http.Error(w, "session id fehlt", http.StatusBadRequest)
		return
	}
	now := time.Now()
	h.mu.Lock()
	s := h.sessions[p.Session.ID]
	first := s == nil
	wasActive := h.activeLocked()
	if s == nil {
		s = &Session{ID: p.Session.ID}
		h.sessions[s.ID] = s
	}
	in := p.Session
	lines, packets, actions, errs, bye, ended := s.Lines, s.Packets, s.Actions, s.Errors, s.bye, s.Ended
	*s = in.Session
	s.Lines, s.Packets, s.Actions, s.Errors, s.bye, s.Ended = lines, packets, actions, errs, bye || p.Bye, ended
	if in.StartedMS > 0 {
		s.Started = time.UnixMilli(in.StartedMS)
	}
	// Nach der Abmeldung bleibt die Sitzung beendet (späte Nachzügler ignorieren).
	s.LastSeen, s.Active = now, !s.bye
	if p.Bye && s.Ended.IsZero() {
		s.Ended = now
	}
	s.Label = s.label()
	label := s.Label
	entries := make([]logs.Entry, 0, len(p.Events)+1)
	if first {
		entries = append(entries, logs.Entry{Time: s.Started, Source: SourceID, SourceName: SourceName, Channel: label + " · Sitzung",
			Level: logs.LevelInfo, Message: fmt.Sprintf("Sitzung gestartet: %s, Minecraft %s, %s %s, %d Mods, Java %s (%s)",
				label, s.Version, s.Loader, s.LoaderVersion, s.Mods, s.Java, s.GameDir)})
	}
	for _, e := range p.Events {
		ent := logs.Entry{Time: time.UnixMilli(e.T), Source: SourceID, SourceName: SourceName, Level: level(e.Level)}
		if e.T == 0 {
			ent.Time = now
		}
		switch e.Stream {
		case "actions":
			s.Actions++
			ent.Channel = label + " · Aktionen"
			ent.Message = e.Msg
		case "packets":
			// Kanal je Richtung: "… · C→S" (an den Server), "… · S→C" (vom Server).
			switch e.Dir {
			case "C→S", "S→C":
				s.Packets++
				ent.Channel = label + " · " + e.Dir
			default: // Verbindung, Statistik, Logy
				ent.Channel = label + " · Sitzung"
			}
			ent.Message = "[" + e.Dir + "] " + e.Msg
		default:
			s.Lines++
			ent.Channel = label + " · Spiel"
			ent.Message = "[" + e.Thread + "] " + shortLogger(e.Logger) + ": " + e.Msg
			if e.Logger == "" {
				ent.Message = "[" + e.Thread + "] " + e.Msg
			}
		}
		if ent.Level == logs.LevelError || ent.Level == logs.LevelFatal {
			s.Errors++
		}
		entries = append(entries, ent)
	}
	if p.Bye && !bye {
		entries = append(entries, logs.Entry{Time: now, Source: SourceID, SourceName: SourceName, Channel: label + " · Sitzung",
			Level: logs.LevelWarn, Message: "Sitzung beendet: " + label + " (" + now.Sub(s.Started).Round(time.Second).String() + ")"})
	}
	nowActive := h.activeLocked()
	h.mu.Unlock()
	h.Store.Add(entries...)
	if h.OnChange != nil && (first || wasActive != nowActive) {
		h.OnChange(nowActive, true)
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Hub) activeLocked() bool {
	for _, s := range h.sessions {
		if s.Active {
			return true
		}
	}
	return false
}

// expire ends sessions that stopped sending (game crashed or was killed).
func (h *Hub) expire() {
	now := time.Now()
	var ended []logs.Entry
	h.mu.Lock()
	wasActive := h.activeLocked()
	for _, s := range h.sessions {
		if s.Active && now.Sub(s.LastSeen) > 20*time.Second {
			s.Active, s.Ended = false, s.LastSeen
			ended = append(ended, logs.Entry{Time: now, Source: SourceID, SourceName: SourceName, Channel: s.Label + " · Sitzung",
				Level: logs.LevelError, Message: "Keine Verbindung mehr zu " + s.Label + " – Spiel beendet oder abgestürzt?"})
		}
	}
	nowActive := h.activeLocked()
	h.mu.Unlock()
	h.Store.Add(ended...)
	if h.OnChange != nil && wasActive != nowActive {
		h.OnChange(nowActive, true)
	}
}

// Sessions returns all sessions of this Logy run, active ones first.
func (h *Hub) Sessions() []Session {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]Session, 0, len(h.sessions))
	for _, s := range h.sessions {
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Active != out[j].Active {
			return out[i].Active
		}
		return out[i].Started.After(out[j].Started)
	})
	return out
}

func level(l string) string {
	switch strings.ToUpper(l) {
	case "FATAL":
		return logs.LevelFatal
	case "ERROR":
		return logs.LevelError
	case "WARN", "WARNING":
		return logs.LevelWarn
	case "DEBUG":
		return logs.LevelDebug
	case "TRACE":
		return logs.LevelTrace
	default:
		return logs.LevelInfo
	}
}

// shortLogger keeps the last part of a logger name ("net.minecraft.server.MinecraftServer" -> "MinecraftServer").
func shortLogger(n string) string {
	if i := strings.LastIndexAny(n, "./"); i >= 0 && i < len(n)-1 {
		return n[i+1:]
	}
	return n
}

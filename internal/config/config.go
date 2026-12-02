// Package config loads and saves Logy's settings (log sources, port, ...).
package config

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Source is an application whose log files Logy collects.
type Source struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Paths   []string `json:"paths"`
	Enabled bool     `json:"enabled"`
	Color   string   `json:"color,omitempty"`
	Hint    string   `json:"hint,omitempty"`
	// Exe links a manual source to a running application (executable key,
	// e.g. "robloxplayerbeta"); its paths then replace the automatic detection.
	Exe string `json:"exe,omitempty"`
}

// Config is the persisted configuration.
type Config struct {
	Version     int  `json:"version"`
	Port        int  `json:"port"`
	SystemLogs  bool `json:"systemLogs"`
	AutoDetect  bool `json:"autoDetect"`
	ArchiveDays int  `json:"archiveDays"`
	// NetworkOff disables the traffic monitor (connections per app).
	NetworkOff bool `json:"networkMonitorOff,omitempty"`
	// ServerDirs are Minecraft server folders known to the mod builder.
	ServerDirs []string `json:"minecraftServerDirs,omitempty"`
	MaxEntries int      `json:"maxEntries"`
	MaxFiles   int      `json:"maxFilesPerSource"`
	Sources    []Source `json:"sources"`
}

// DefaultPort is the port the web UI and agent API listen on.
const DefaultPort = 7878

// Dir returns Logy's config directory.
func Dir() string {
	d, err := os.UserConfigDir()
	if err != nil {
		d = "."
	}
	return filepath.Join(d, "Logy")
}

// DefaultPath returns the default config file location.
func DefaultPath() string { return filepath.Join(Dir(), "config.json") }

// ConfigVersion is the current config schema version.
const ConfigVersion = 2

// Default returns the configuration used on first start. Applications are
// detected automatically, so no sources are preconfigured.
func Default() Config {
	return Config{Version: ConfigVersion, Port: DefaultPort, SystemLogs: true, AutoDetect: true,
		ArchiveDays: 30, MaxEntries: 200000, MaxFiles: 5}
}

// IconsDir caches application icons.
func IconsDir() string { return filepath.Join(Dir(), "icons") }

// ArchiveDir holds archived sessions.
func ArchiveDir() string { return filepath.Join(Dir(), "archive") }

// Load reads the config file, creating it with defaults if it does not exist.
func Load(path string) (Config, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		c := Default()
		return c, Save(path, c)
	}
	if err != nil {
		return Config{}, err
	}
	c := Default()
	c.Sources = nil
	if err := json.Unmarshal(b, &c); err != nil {
		return Config{}, err
	}
	if c.Port == 0 {
		c.Port = DefaultPort
	}
	if c.MaxEntries <= 0 {
		c.MaxEntries = 200000
	}
	if c.MaxFiles <= 0 {
		c.MaxFiles = 5
	}
	if c.Version < 2 {
		// v0.1/v0.2 preconfigured Firefox, Roblox and Minecraft; they are now
		// detected automatically when running.
		kept := c.Sources[:0]
		for _, s := range c.Sources {
			if s.ID != "firefox" && s.ID != "roblox" && s.ID != "minecraft" {
				kept = append(kept, s)
			}
		}
		c.Sources = kept
		c.AutoDetect = true
		c.ArchiveDays = 30
		c.Version = ConfigVersion
		_ = Save(path, c)
	}
	if c.ArchiveDays <= 0 {
		c.ArchiveDays = 30
	}
	return c, nil
}

// Save writes the config file atomically.
func Save(path string, c Config) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

var winEnvRe = regexp.MustCompile(`%([A-Za-z0-9_()]+)%`)

// ExpandPath resolves ~, {LOGY}, %VAR% and $VAR in a path pattern.
func ExpandPath(p string) string {
	p = strings.TrimSpace(p)
	p = strings.ReplaceAll(p, "{LOGY}", Dir())
	if p == "~" || strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		if h, err := os.UserHomeDir(); err == nil {
			p = h + p[1:]
		}
	}
	p = winEnvRe.ReplaceAllStringFunc(p, func(m string) string {
		if v, ok := os.LookupEnv(m[1 : len(m)-1]); ok {
			return v
		}
		return m
	})
	if strings.Contains(p, "$") {
		p = os.ExpandEnv(p)
	}
	return filepath.Clean(p)
}

var idCleanRe = regexp.MustCompile(`[^a-z0-9]+`)

// MakeID derives a source id from a display name.
func MakeID(name string) string {
	id := strings.Trim(idCleanRe.ReplaceAllString(strings.ToLower(name), "-"), "-")
	if id == "" {
		id = "app"
	}
	return id
}

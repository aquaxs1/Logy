// Package netmon watches network connections and throughput per application
// ("Datenverkehr"). It only sees metadata (who talks to whom), never content.
package netmon

import (
	"context"
	"fmt"
	"net"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/aquaxs1/logy/internal/logs"
)

// SourceID is the log source for connection events.
const SourceID = "network"

// SourceName is the display name of that source.
const SourceName = "Netzwerk"

// rawConn is a socket as reported by the operating system.
type rawConn struct {
	Proto  string // tcp, tcp6, udp, udp6
	Local  net.IP
	LPort  int
	Remote net.IP
	RPort  int
	State  string
	PID    int
}

// Conn is a connection shown in the UI.
type Conn struct {
	Key        string    `json:"key"`
	Proto      string    `json:"proto"`
	Local      string    `json:"local"`
	Remote     string    `json:"remote"`
	RemoteIP   string    `json:"remoteIp"`
	RemotePort int       `json:"remotePort"`
	Host       string    `json:"host,omitempty"`
	Service    string    `json:"service,omitempty"`
	State      string    `json:"state"`
	PID        int       `json:"pid"`
	AppID      string    `json:"appId"`
	AppName    string    `json:"appName"`
	Since      time.Time `json:"since"`
}

// Rate is the throughput of all network interfaces during one second.
type Rate struct {
	Time time.Time `json:"t"`
	Rx   uint64    `json:"rx"` // bytes received per second
	Tx   uint64    `json:"tx"` // bytes sent per second
}

// AppResolver maps an executable to the id/name used by the log tabs.
type AppResolver func(pid int, exe string) (id, name string)

// Monitor polls connections and interface counters.
type Monitor struct {
	Store   *logs.Store
	Resolve AppResolver
	Enabled func() bool

	mu       sync.Mutex
	conns    map[string]*Conn
	rates    []Rate
	totalRx  uint64
	totalTx  uint64
	started  time.Time
	hosts    map[string]string
	lookups  map[string]bool
	exeCache map[int]string
}

// Start begins polling until ctx is cancelled.
func (m *Monitor) Start(ctx context.Context) {
	m.conns = map[string]*Conn{}
	m.hosts = map[string]string{}
	m.lookups = map[string]bool{}
	m.exeCache = map[int]string{}
	m.started = time.Now()
	go m.rateLoop(ctx)
	go m.connLoop(ctx)
}

func (m *Monitor) enabled() bool { return m.Enabled == nil || m.Enabled() }

func (m *Monitor) rateLoop(ctx context.Context) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	var lastRx, lastTx uint64
	var lastT time.Time
	for {
		if rx, tx, err := interfaceCounters(); err == nil {
			now := time.Now()
			if !lastT.IsZero() && rx >= lastRx && tx >= lastTx {
				secs := now.Sub(lastT).Seconds()
				if secs <= 0 {
					secs = 1
				}
				r := Rate{Time: now, Rx: uint64(float64(rx-lastRx) / secs), Tx: uint64(float64(tx-lastTx) / secs)}
				m.mu.Lock()
				m.rates = append(m.rates, r)
				if len(m.rates) > 300 {
					m.rates = m.rates[len(m.rates)-300:]
				}
				m.totalRx += rx - lastRx
				m.totalTx += tx - lastTx
				m.mu.Unlock()
			}
			lastRx, lastTx, lastT = rx, tx, now
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func (m *Monitor) connLoop(ctx context.Context) {
	t := time.NewTicker(2 * time.Second)
	defer t.Stop()
	first := true
	for {
		if m.enabled() {
			m.poll(first)
			first = false
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

func isLocal(ip net.IP) bool {
	return ip == nil || ip.IsLoopback() || ip.IsUnspecified()
}

func (m *Monitor) poll(first bool) {
	raws, err := snapshot()
	if err != nil {
		return
	}
	self := os.Getpid()
	now := time.Now()
	seen := map[string]bool{}
	var events []logs.Entry
	for _, r := range raws {
		if r.PID == self || r.PID == 0 {
			continue
		}
		tcp := strings.HasPrefix(r.Proto, "tcp")
		if tcp && (r.State != "ESTABLISHED" || isLocal(r.Remote)) {
			continue
		}
		if !tcp && r.Local != nil && r.Local.IsLoopback() {
			continue
		}
		key := fmt.Sprintf("%s|%s|%d|%s|%d|%d", r.Proto, r.Local, r.LPort, r.Remote, r.RPort, r.PID)
		seen[key] = true
		m.mu.Lock()
		c := m.conns[key]
		m.mu.Unlock()
		if c != nil {
			continue
		}
		exe := m.exe(r.PID)
		appID, appName := "", ""
		if m.Resolve != nil {
			appID, appName = m.Resolve(r.PID, exe)
		}
		if !tcp && appID == "" {
			continue // UDP: nur für erkannte Apps (sonst sehr viele System-Sockets)
		}
		if appName == "" {
			appName = fmt.Sprintf("Prozess %d", r.PID)
		}
		proto := strings.ToUpper(strings.TrimSuffix(r.Proto, "6"))
		c = &Conn{Key: key, Proto: proto, Local: hostPort(r.Local, r.LPort), State: r.State, PID: r.PID,
			AppID: appID, AppName: appName, Since: now}
		if r.Remote != nil && !r.Remote.IsUnspecified() {
			c.RemoteIP, c.RemotePort = r.Remote.String(), r.RPort
			c.Remote = hostPort(r.Remote, r.RPort)
			c.Service = service(proto, r.RPort)
			c.Host = m.host(c.RemoteIP)
		} else {
			c.State = "OFFEN"
			c.Service = service(proto, r.LPort)
		}
		m.mu.Lock()
		m.conns[key] = c
		m.mu.Unlock()
		if tcp && !first {
			events = append(events, m.event(c, true, 0))
		}
	}
	m.mu.Lock()
	for k, c := range m.conns {
		if !seen[k] {
			delete(m.conns, k)
			if c.Proto == "TCP" {
				events = append(events, m.event(c, false, now.Sub(c.Since)))
			}
		}
	}
	m.mu.Unlock()
	if len(events) > 0 && m.Store != nil {
		m.Store.Add(events...)
	}
}

func (m *Monitor) event(c *Conn, opened bool, d time.Duration) logs.Entry {
	target := c.Remote
	if c.Host != "" {
		target = c.Host + " (" + c.Remote + ")"
	}
	svc := ""
	if c.Service != "" {
		svc = " · " + c.Service
	}
	msg := fmt.Sprintf("%s verbunden mit %s [%s%s]", c.AppName, target, c.Proto, svc)
	if !opened {
		msg = fmt.Sprintf("%s getrennt von %s nach %s [%s%s]", c.AppName, target, shortDur(d), c.Proto, svc)
	}
	return logs.Entry{Time: time.Now(), Source: SourceID, SourceName: SourceName, Channel: c.AppName, Level: logs.LevelInfo, Message: msg}
}

func shortDur(d time.Duration) string {
	d = d.Round(time.Second)
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	}
	if d < time.Hour {
		return fmt.Sprintf("%dm%02ds", int(d.Minutes()), int(d.Seconds())%60)
	}
	return fmt.Sprintf("%dh%02dm", int(d.Hours()), int(d.Minutes())%60)
}

func hostPort(ip net.IP, port int) string {
	return net.JoinHostPort(ip.String(), strconv.Itoa(port))
}

func (m *Monitor) exe(pid int) string {
	m.mu.Lock()
	e, ok := m.exeCache[pid]
	m.mu.Unlock()
	if ok {
		return e
	}
	e = processExe(pid)
	m.mu.Lock()
	if len(m.exeCache) > 5000 {
		m.exeCache = map[int]string{}
	}
	m.exeCache[pid] = e
	m.mu.Unlock()
	return e
}

// host returns a cached reverse DNS name and resolves unknown ones in the background.
func (m *Monitor) host(ip string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	if h, ok := m.hosts[ip]; ok {
		return h
	}
	if !m.lookups[ip] && len(m.lookups) < 5000 {
		m.lookups[ip] = true
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			names, err := net.DefaultResolver.LookupAddr(ctx, ip)
			h := ""
			if err == nil && len(names) > 0 {
				h = strings.TrimSuffix(names[0], ".")
			}
			m.mu.Lock()
			m.hosts[ip] = h
			for _, c := range m.conns {
				if c.RemoteIP == ip {
					c.Host = h
				}
			}
			m.mu.Unlock()
		}()
	}
	return ""
}

var services = map[int]string{
	20: "FTP", 21: "FTP", 22: "SSH", 25: "SMTP", 53: "DNS", 80: "HTTP", 110: "POP3", 123: "NTP", 143: "IMAP",
	443: "HTTPS", 465: "SMTPS", 587: "SMTP", 993: "IMAPS", 995: "POP3S", 1935: "RTMP", 3074: "Xbox Live",
	3478: "STUN/TURN", 3479: "STUN/TURN", 3480: "STUN/TURN", 5222: "XMPP", 5228: "Google Play",
	6881: "BitTorrent", 8080: "HTTP", 8443: "HTTPS", 19132: "Minecraft Bedrock", 25565: "Minecraft",
	25575: "Minecraft RCON", 27015: "Steam/Source", 27036: "Steam", 3724: "Battle.net", 1119: "Battle.net",
	5795: "Roblox", 49152: "Roblox", 50000: "Discord Voice", 5060: "SIP", 1194: "OpenVPN", 51820: "WireGuard",
}

func service(proto string, port int) string {
	if s, ok := services[port]; ok {
		return s
	}
	if proto == "UDP" && port >= 49152 && port <= 65535 {
		return ""
	}
	return ""
}

// Snapshot is the data for the traffic view.
type Snapshot struct {
	Rates     []Rate    `json:"rates"`
	TotalRx   uint64    `json:"totalRx"`
	TotalTx   uint64    `json:"totalTx"`
	Since     time.Time `json:"since"`
	Conns     []Conn    `json:"conns"`
	Enabled   bool      `json:"enabled"`
	Supported bool      `json:"supported"`
}

// Snapshot returns the current state, connections sorted by app and age.
func (m *Monitor) Snapshot() Snapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := Snapshot{Rates: append([]Rate(nil), m.rates...), TotalRx: m.totalRx, TotalTx: m.totalTx, Since: m.started,
		Enabled: m.enabled(), Supported: supported}
	for _, c := range m.conns {
		s.Conns = append(s.Conns, *c)
	}
	sort.Slice(s.Conns, func(i, j int) bool {
		a, b := s.Conns[i], s.Conns[j]
		if a.AppName != b.AppName {
			return strings.ToLower(a.AppName) < strings.ToLower(b.AppName)
		}
		return a.Since.Before(b.Since)
	})
	return s
}

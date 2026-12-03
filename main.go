// Logy – ein zentrales Log-Tool für Anwendungs- und Systemlogs.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/aquaxs1/logy/internal/agent"
	"github.com/aquaxs1/logy/internal/archive"
	"github.com/aquaxs1/logy/internal/collect"
	"github.com/aquaxs1/logy/internal/config"
	"github.com/aquaxs1/logy/internal/gui"
	"github.com/aquaxs1/logy/internal/logs"
	"github.com/aquaxs1/logy/internal/mclive"
	"github.com/aquaxs1/logy/internal/netmon"
	"github.com/aquaxs1/logy/internal/server"
)

// version is set at build time via -ldflags "-X main.version=...".
var version = "dev"

func init() {
	// GTK and WebView2 must run on the main OS thread.
	runtime.LockOSThread()
}

func usage() {
	fmt.Fprintf(os.Stderr, `Logy %s – zentrales Log-Tool

Verwendung:
  logy [optionen]          Startet Logy als App mit eigenem Fenster
  logy serve [optionen]    Nur Hintergrunddienst (API + MCP), ohne Fenster
  logy mcp [optionen]      MCP-Server über stdio für KI-Agenten (Claude, Cursor, …)
  logy version             Zeigt die Version

Optionen:
`, version)
	flag.PrintDefaults()
}

func main() {
	cmd := ""
	args := os.Args[1:]
	if len(args) > 0 && len(args[0]) > 0 && args[0][0] != '-' {
		cmd, args = args[0], args[1:]
	}
	if cmd != "mcp" && (cmd != "" || len(args) > 0) {
		// Command line use: show output in the calling terminal (Windows GUI build).
		gui.AttachConsole()
	}
	fs := flag.NewFlagSet("logy", flag.ExitOnError)
	flag.CommandLine = fs
	port := fs.Int("port", 0, "Port der internen API (Standard aus Konfiguration, 7878)")
	cfgPath := fs.String("config", config.DefaultPath(), "Pfad zur Konfigurationsdatei")
	browser := fs.Bool("browser", false, "Oberfläche im Browser statt im App-Fenster öffnen")
	fs.Usage = usage
	_ = fs.Parse(args)

	switch cmd {
	case "":
		mode := modeWindow
		if *browser || !gui.Available {
			mode = modeBrowser
		}
		runUI(*cfgPath, *port, mode)
	case "serve":
		runUI(*cfgPath, *port, modeHeadless)
	case "mcp":
		runMCP(*cfgPath, *port)
	case "version":
		fmt.Println("Logy", version)
	case "help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "Unbekannter Befehl %q\n\n", cmd)
		usage()
		os.Exit(2)
	}
}

type uiMode int

const (
	modeWindow uiMode = iota
	modeBrowser
	modeHeadless
)

// fail reports a fatal error as dialog (window mode) or on stderr and exits.
func fail(mode uiMode, msg string) {
	log.Print(msg)
	if mode == modeWindow {
		gui.ShowError("Logy", msg)
	} else {
		fmt.Fprintln(os.Stderr, msg)
	}
	os.Exit(1)
}

// setupLogFile sends Logy's own diagnostics to a file, since the app has no console.
func setupLogFile() {
	dir := config.Dir()
	_ = os.MkdirAll(dir, 0o755)
	f, err := os.OpenFile(filepath.Join(dir, "logy.log"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err == nil {
		log.SetOutput(f)
	}
}

type app struct {
	store   *logs.Store
	manager *collect.Manager
	mcp     *agent.Server
	addr    string
	srv     *http.Server
	archive *archive.Archive
}

func loadConfig(path string, port int) config.Config {
	cfg, err := config.Load(path)
	if err != nil {
		log.Printf("Konfiguration %s konnte nicht gelesen werden (%v) – verwende Standardwerte", path, err)
		cfg = config.Default()
	}
	if port > 0 {
		cfg.Port = port
	}
	return cfg
}

// startApp starts collectors and the HTTP server on an already-open listener.
// The previous session is moved to the archive first, so the live view
// starts fresh.
func startApp(ctx context.Context, cfgPath string, cfg config.Config, ln net.Listener) *app {
	store := logs.NewStore(cfg.MaxEntries)
	now := time.Now()
	arch, err := archive.Open(config.ArchiveDir(), cfg.ArchiveDays, now)
	sink := &collect.Sink{Store: store, Start: now}
	if err != nil {
		log.Printf("Archiv nicht verfügbar: %v", err)
	} else {
		store.SetHook(arch.WriteSession)
		sink.Before = arch.WriteBefore
	}
	mgr := collect.NewManager(sink, cfgPath, cfg)
	nm := &netmon.Monitor{Store: store, Resolve: mgr.AppForExe, Enabled: func() bool { return !mgr.Config().NetworkOff }}
	mc := mclive.NewHub(store, func(active, _ bool) { mgr.SetLive(mclive.SourceID, mclive.SourceName, active) })
	mcp := &agent.Server{Store: store, Manager: mgr, Archive: arch, Net: nm, MC: mc, Version: version}
	a := &app{store: store, manager: mgr, mcp: mcp, addr: ln.Addr().String(), archive: arch}
	srv := &server.Server{Store: store, Manager: mgr, MCP: mcp, Archive: arch, Net: nm, MC: mc, Version: version, Addr: a.addr}
	a.srv = &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	mgr.Start(ctx)
	nm.Start(ctx)
	go func() {
		if err := a.srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("HTTP-Server: %v", err)
		}
	}()
	return a
}

// stop shuts the HTTP server down and flushes the archive.
func (a *app) stop() {
	shutdown, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_ = a.srv.Shutdown(shutdown)
	if a.archive != nil {
		a.archive.Close()
	}
}

// alreadyRunning checks whether a Logy instance answers on the address.
func alreadyRunning(addr string) bool {
	c := http.Client{Timeout: 2 * time.Second}
	resp, err := c.Get("http://" + addr + "/api/info")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	return resp.StatusCode == 200 && strings.Contains(string(b), `"mcpUrl"`)
}

func runUI(cfgPath string, port int, mode uiMode) {
	if mode == modeWindow {
		setupLogFile()
	}
	cfg := loadConfig(cfgPath, port)
	addr := "127.0.0.1:" + strconv.Itoa(cfg.Port)
	url := "http://" + addr + "/"
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		if !alreadyRunning(addr) {
			fail(mode, fmt.Sprintf("Port %d ist belegt (%v).\nBitte das andere Programm beenden oder Logy mit --port starten.", cfg.Port, err))
		}
		// Another Logy instance is running: just show its interface.
		switch mode {
		case modeWindow:
			if err := gui.Run(url, "Logy", config.Dir()); err != nil {
				fail(mode, err.Error())
			}
		case modeBrowser:
			openURL(url)
		default:
			fmt.Println("Logy läuft bereits:", url)
		}
		return
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	a := startApp(ctx, cfgPath, cfg, ln)
	log.Printf("Logy %s läuft auf %s, MCP: http://%s/mcp, Konfiguration: %s", version, url, a.addr, cfgPath)

	switch mode {
	case modeWindow:
		if err := gui.Run(url, "Logy", config.Dir()); err != nil {
			fail(mode, "Das App-Fenster konnte nicht geöffnet werden:\n"+err.Error()+"\n\nTipp: logy --browser öffnet die Oberfläche im Browser.")
		}
		// Window closed: quit.
	default:
		fmt.Printf("Logy %s läuft auf %s\n", version, url)
		fmt.Printf("MCP-Endpunkt für KI-Agenten: http://%s/mcp\n", a.addr)
		fmt.Printf("Konfiguration: %s\n", cfgPath)
		fmt.Println("Beenden mit Strg+C.")
		if mode == modeBrowser {
			openURL(url)
		}
		<-ctx.Done()
	}
	a.stop()
}

// runMCP serves MCP over stdio. If a Logy instance is already running, all
// requests are proxied to it so agent and UI share the same data; otherwise
// Logy is started in the background (UI reachable at the usual address).
func runMCP(cfgPath string, port int) {
	log.SetOutput(os.Stderr)
	cfg := loadConfig(cfgPath, port)
	addr := "127.0.0.1:" + strconv.Itoa(cfg.Port)
	var handler agent.Handler
	var own *app
	if alreadyRunning(addr) {
		log.Printf("Logy MCP: verbunden mit laufender Instanz auf %s", addr)
		handler = agent.HTTPProxy("http://" + addr + "/mcp")
	} else {
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			ln, err = net.Listen("tcp", "127.0.0.1:0")
		}
		if err != nil {
			log.Fatalf("Logy MCP: %v", err)
		}
		own = startApp(context.Background(), cfgPath, cfg, ln)
		log.Printf("Logy MCP: eigene Instanz gestartet, Oberfläche unter http://%s/", own.addr)
		handler = own.mcp.HandleMessage
	}
	if err := agent.ServeStdio(os.Stdin, os.Stdout, handler); err != nil {
		log.Printf("Logy MCP: %v", err)
	}
	if own != nil {
		own.stop()
	}
}

func openURL(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Start(); err != nil {
		fmt.Println("Bitte im Browser öffnen:", url)
		return
	}
	go func() { _ = cmd.Wait() }()
}

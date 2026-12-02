package agent

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/aquaxs1/logy/internal/collect"
	"github.com/aquaxs1/logy/internal/config"
	"github.com/aquaxs1/logy/internal/logs"
)

func newTestServer() *Server {
	st := logs.NewStore(100)
	st.Add(logs.Entry{Time: time.Now(), Source: "mc", SourceName: "Minecraft", Level: logs.LevelError, Message: "Exception in tick"},
		logs.Entry{Time: time.Now(), Source: "mc", SourceName: "Minecraft", Level: logs.LevelInfo, Message: "hello"})
	mgr := collect.NewManager(&collect.Sink{Store: st}, "", config.Config{})
	return &Server{Store: st, Manager: mgr, Version: "test"}
}

func call(t *testing.T, s *Server, msg string) map[string]any {
	t.Helper()
	out := s.HandleMessage([]byte(msg))
	var m map[string]any
	if err := json.Unmarshal(out, &m); err != nil {
		t.Fatalf("bad response %s: %v", out, err)
	}
	return m
}

func TestMCPFlow(t *testing.T) {
	s := newTestServer()
	r := call(t, s, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`)
	if r["result"].(map[string]any)["protocolVersion"] != "2025-03-26" {
		t.Fatalf("version negotiation: %v", r)
	}
	if s.HandleMessage([]byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)) != nil {
		t.Fatal("notification must not get a response")
	}
	r = call(t, s, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`)
	if len(r["result"].(map[string]any)["tools"].([]any)) < 8 {
		t.Fatal("too few tools")
	}
	r = call(t, s, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"query_logs","arguments":{"min_level":"error"}}}`)
	text := r["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(text, "Exception in tick") || strings.Contains(text, "hello") {
		t.Fatalf("query_logs: %s", text)
	}
	r = call(t, s, `{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"nope"}}`)
	if r["result"].(map[string]any)["isError"] != true {
		t.Fatal("expected tool error")
	}
	r = call(t, s, `{"jsonrpc":"2.0","id":5,"method":"bogus"}`)
	if r["error"] == nil {
		t.Fatal("expected method error")
	}
}

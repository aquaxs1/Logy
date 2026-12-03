package mclive

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aquaxs1/logy/internal/logs"
)

func post(t *testing.T, h *Hub, body string) {
	t.Helper()
	w := httptest.NewRecorder()
	h.HandleEvents(w, httptest.NewRequest(http.MethodPost, "/api/minecraft/events", strings.NewReader(body)))
	if w.Code != http.StatusNoContent {
		t.Fatalf("status %d: %s", w.Code, w.Body)
	}
}

func TestSessionLifecycle(t *testing.T) {
	st := logs.NewStore(100)
	changes := 0
	h := &Hub{Store: st, sessions: map[string]*Session{}, OnChange: func(bool, bool) { changes++ }}
	sess := `{"id":"s1","side":"client","version":"1.21.1","loader":"Fabric","loaderVersion":"0.16.14","mods":3,"player":"Steve","started":1700000000000}`
	post(t, h, `{"session":`+sess+`,"events":[{"t":1700000001000,"level":"ERROR","stream":"game","thread":"Render thread","logger":"net.minecraft.client.Minecraft","msg":"boom"},{"t":1700000002000,"level":"INFO","stream":"packets","dir":"S→C","msg":"minecraft:system_chat"}]}`)
	ss := h.Sessions()
	if len(ss) != 1 || !ss[0].Active || ss[0].Label != "Client Steve" || ss[0].Lines != 1 || ss[0].Packets != 1 || ss[0].Errors != 1 {
		t.Fatalf("bad session: %+v", ss)
	}
	r, _ := st.Query(logs.Filter{Channel: "* · Pakete"})
	if r.Total != 1 || r.Entries[0].Message != "[S→C] minecraft:system_chat" {
		t.Fatalf("packets: %+v", r.Entries)
	}
	r, _ = st.Query(logs.Filter{Channel: "Client Steve · Spiel"})
	if r.Total != 1 || r.Entries[0].Message != "[Render thread] Minecraft: boom" || r.Entries[0].Level != logs.LevelError {
		t.Fatalf("game log: %+v", r.Entries)
	}
	post(t, h, `{"session":`+sess+`,"events":[],"bye":true}`)
	post(t, h, `{"session":`+sess+`,"events":[]}`) // late heartbeat
	if h.Sessions()[0].Active {
		t.Fatal("session must stay ended after bye")
	}
	if changes < 2 {
		t.Fatalf("OnChange not called: %d", changes)
	}
}

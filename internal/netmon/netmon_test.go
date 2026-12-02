//go:build !windows

package netmon

import "testing"

func TestParseAddr(t *testing.T) {
	ip, port := parseAddr("0100007F:1F90")
	if ip.String() != "127.0.0.1" || port != 8080 {
		t.Fatalf("got %s:%d", ip, port)
	}
	ip, port = parseAddr("00000000000000000000000001000000:0050")
	if ip.String() != "::1" || port != 80 {
		t.Fatalf("got %s:%d", ip, port)
	}
}

func TestSnapshotRuns(t *testing.T) {
	if _, err := snapshot(); err != nil {
		t.Fatal(err)
	}
	if _, _, err := interfaceCounters(); err != nil {
		t.Skip("keine Schnittstellen:", err)
	}
}

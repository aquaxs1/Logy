package agent

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"time"
)

// Handler processes a raw JSON-RPC message and returns the response (or nil).
type Handler func([]byte) []byte

// ServeStdio reads newline-delimited JSON-RPC messages from r and writes
// responses to w, as required by the MCP stdio transport.
func ServeStdio(r io.Reader, w io.Writer, h Handler) error {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
	bw := bufio.NewWriter(w)
	for sc.Scan() {
		resp := h(sc.Bytes())
		if resp == nil {
			continue
		}
		resp = bytes.ReplaceAll(resp, []byte("\n"), []byte(" "))
		if _, err := bw.Write(append(resp, '\n')); err != nil {
			return err
		}
		if err := bw.Flush(); err != nil {
			return err
		}
	}
	return sc.Err()
}

// HTTPProxy returns a handler that forwards messages to a running Logy
// instance's /mcp endpoint.
func HTTPProxy(url string) Handler {
	client := &http.Client{Timeout: 2 * time.Minute}
	return func(msg []byte) []byte {
		req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(msg))
		if err != nil {
			return nil
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		resp, err := client.Do(req)
		if err != nil {
			return proxyError(msg, "Logy ist nicht erreichbar: "+err.Error())
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode == http.StatusAccepted || len(bytes.TrimSpace(b)) == 0 {
			return nil
		}
		return b
	}
}

func proxyError(msg []byte, text string) []byte {
	var req Request
	if json.Unmarshal(msg, &req) != nil || len(req.ID) == 0 {
		return nil
	}
	return mustJSON(Response{JSONRPC: "2.0", ID: req.ID, Error: &RPCError{-32603, text}})
}

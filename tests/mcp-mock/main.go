// Command mcp-mock is a minimal MCP server used by the MCPRoute functional tests.
//
// MCP port (LISTEN_ADDR, default :8080), any path, any method:
//   - Every request is counted and recorded (method, Mcp-Method, MCP-Protocol-Version, path+query,
//     every Authorization header, the raw body and, for JSON responses, the exact response body and
//     Content-Type).
//   - Every response carries X-Mcp-Server: <SERVER_NAME>.
//   - The body is a fixed JSON-RPC response per Mcp-Method (tools/list, server/discover,
//     resources/read, anything else), with the request's JSON-RPC id and the server name.
//   - tools/call answers with an SSE stream: SSE_EVENT_COUNT progress events SSE_EVENT_INTERVAL
//     apart, then the result event.
//   - subscriptions/listen answers with an SSE stream that sends one event and stays open, idle,
//     until the client goes away.
//
// When TLS_CERT_FILE and TLS_KEY_FILE are both set, the MCP port serves HTTPS; the admin port stays HTTP.
//
// Admin port (ADMIN_ADDR, default :9090), not meant to be routed through an MCPRoute:
//   - GET /requests returns {"count":<requests seen on the MCP port>,"requests":[<last records>]}.
//   - GET /healthz for probes.
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"
)

const maxRecords = 256

type record struct {
	Method              string   `json:"method"`
	MCPMethod           string   `json:"mcpMethod"`
	ProtocolVersion     string   `json:"protocolVersion"`
	Path                string   `json:"path"`
	ResponseContentType string   `json:"responseContentType,omitempty"`
	Authorization       []string `json:"authorization"`
	Body                []byte   `json:"body"`
	ResponseBody        []byte   `json:"responseBody,omitempty"`
}

type recorder struct {
	records []record
	count   int
	mu      sync.Mutex
}

// add counts a request and stores its record; it returns its 1-based sequence number.
func (r *recorder) add(rec record) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.count++
	if len(r.records) == maxRecords {
		r.records = r.records[1:]
	}
	r.records = append(r.records, rec)
	return r.count
}

func (r *recorder) setResponse(seq int, contentType string, body []byte) {
	r.mu.Lock()
	defer r.mu.Unlock()
	// seq is the 1-based request number; map it to its slot if it is still retained.
	idx := len(r.records) - (r.count - seq) - 1
	if idx >= 0 && idx < len(r.records) {
		r.records[idx].ResponseContentType = contentType
		r.records[idx].ResponseBody = body
	}
}

func (r *recorder) snapshot() any {
	r.mu.Lock()
	defer r.mu.Unlock()
	return struct {
		Requests []record `json:"requests"`
		Count    int      `json:"count"`
	}{Count: r.count, Requests: append([]record(nil), r.records...)}
}

func main() {
	name := envOr("SERVER_NAME", "mcp-mock")
	interval, err := time.ParseDuration(envOr("SSE_EVENT_INTERVAL", "1s"))
	if err != nil {
		log.Fatalf("invalid SSE_EVENT_INTERVAL: %v", err)
	}
	events, err := strconv.Atoi(envOr("SSE_EVENT_COUNT", "3"))
	if err != nil {
		log.Fatalf("invalid SSE_EVENT_COUNT: %v", err)
	}

	rec := &recorder{}

	mcp := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		mcpMethod := r.Header.Get("Mcp-Method")
		seq := rec.add(record{
			Method:          r.Method,
			MCPMethod:       mcpMethod,
			ProtocolVersion: r.Header.Get("MCP-Protocol-Version"),
			Path:            r.URL.RequestURI(),
			Authorization:   r.Header.Values("Authorization"),
			Body:            body,
		})

		h := w.Header()
		h.Set("X-Mcp-Server", name)

		var rpc struct {
			ID json.RawMessage `json:"id"`
		}
		_ = json.Unmarshal(body, &rpc)
		id := rpc.ID
		if len(id) == 0 {
			id = json.RawMessage("null")
		}

		switch mcpMethod {
		case "tools/call":
			serveToolsCallSSE(w, r, name, id, events, interval)
			return
		case "subscriptions/listen":
			serveListenSSE(w, r, name)
			return
		}

		resp, _ := json.Marshal(map[string]any{
			"jsonrpc": "2.0",
			"id":      id,
			"result":  resultFor(mcpMethod, name),
		})
		const ct = "application/json"
		rec.setResponse(seq, ct, resp)
		h.Set("Content-Type", ct)
		_, _ = w.Write(resp)
	})

	admin := http.NewServeMux()
	admin.HandleFunc("/requests", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(rec.snapshot())
	})
	admin.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	go func() {
		addr := envOr("ADMIN_ADDR", ":9090")
		log.Printf("mcp-mock %q admin listening on %s", name, addr)
		log.Fatal(http.ListenAndServe(addr, admin)) //nolint:gosec // test fixture
	}()

	addr := envOr("LISTEN_ADDR", ":8080")
	certFile, keyFile := os.Getenv("TLS_CERT_FILE"), os.Getenv("TLS_KEY_FILE")
	if certFile != "" && keyFile != "" {
		log.Printf("mcp-mock %q MCP listening on %s over TLS", name, addr)
		log.Fatal(http.ListenAndServeTLS(addr, certFile, keyFile, mcp)) //nolint:gosec // test fixture
	}
	log.Printf("mcp-mock %q MCP listening on %s", name, addr)
	log.Fatal(http.ListenAndServe(addr, mcp)) //nolint:gosec // test fixture
}

func resultFor(mcpMethod, name string) map[string]any {
	switch mcpMethod {
	case "tools/list":
		return map[string]any{
			"tools": []any{map[string]any{
				"name":        name + "_echo",
				"description": "Echo tool of " + name,
				"inputSchema": map[string]any{"type": "object"},
			}},
		}
	case "server/discover":
		return map[string]any{
			"serverInfo":   map[string]any{"name": name, "version": "1.0.0"},
			"capabilities": map[string]any{"tools": map[string]any{}, "resources": map[string]any{}},
		}
	case "resources/read":
		return map[string]any{
			"contents": []any{map[string]any{
				"uri":      "file:///" + name + "/readme.txt",
				"mimeType": "text/plain",
				"text":     "hello from " + name,
			}},
		}
	default:
		return map[string]any{"_meta": map[string]any{"server": name, "method": mcpMethod}}
	}
}

func startSSE(w http.ResponseWriter) http.Flusher {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	f, _ := w.(http.Flusher)
	return f
}

func writeEvent(w http.ResponseWriter, f http.Flusher, data any) {
	b, _ := json.Marshal(data)
	_, _ = fmt.Fprintf(w, "event: message\ndata: %s\n\n", b)
	if f != nil {
		f.Flush()
	}
}

// serveToolsCallSSE sends progress events interval apart, then the result, each with its emit time
// so a client can tell it received an event before the stream finished.
func serveToolsCallSSE(
	w http.ResponseWriter,
	r *http.Request,
	name string,
	id json.RawMessage,
	events int,
	interval time.Duration,
) {
	f := startSSE(w)
	for i := 1; i <= events; i++ {
		writeEvent(w, f, map[string]any{
			"jsonrpc": "2.0",
			"method":  "notifications/progress",
			"params": map[string]any{
				"progress": i, "total": events, "server": name,
				"emittedAt": time.Now().UTC().Format(time.RFC3339Nano),
			},
		})
		select {
		case <-r.Context().Done():
			return
		case <-time.After(interval):
		}
	}
	writeEvent(w, f, map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"result": map[string]any{
			"content":   []any{map[string]any{"type": "text", "text": "done from " + name}},
			"emittedAt": time.Now().UTC().Format(time.RFC3339Nano),
		},
	})
}

// serveListenSSE sends one event and then keeps the stream open and idle until the client leaves.
func serveListenSSE(w http.ResponseWriter, r *http.Request, name string) {
	f := startSSE(w)
	writeEvent(w, f, map[string]any{
		"jsonrpc": "2.0",
		"method":  "notifications/subscribed",
		"params":  map[string]any{"server": name},
	})
	<-r.Context().Done()
}

func envOr(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

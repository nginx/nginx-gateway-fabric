// Command ext-auth-mock serves the two roles used by the ExternalAuth forwardBody functional tests.
// A single binary backs both so only one image is built; the roles run as separate Deployments.
//
// Both roles record every request whose path does not start with "/_" (kept in a bounded buffer)
// and expose them through GET-only control endpoints, which are never recorded:
//
//	GET /_last[?match=s]  — newest record: {"method","path","host","remoteAddr","transferEncoding",
//	                        "headers","bodyLen","bodySHA256"}; 404 if none
//	GET /_count[?match=s] — {"count": N}
//
// path is the raw request URI, so percent-encoding, query strings and odd segments are preserved.
// With match, only records whose raw URI (auth role: the Path header when present) contains s count.
// Tests should put a unique token in each request path and read back with ?match=<token>. Probes
// should use /_count so they do not pollute the records. remoteAddr is the client connection, so
// tests can tell whether connections are reused.
//
//   - -role=auth: the verdict is chosen from the original request path. NGF's internal auth location
//     sends it in the Path header (falling back to the request URI). Substring match, first hit wins:
//     deny401 -> 401 with one WWW-Authenticate; www2 -> 401 with two; deny403 -> 403;
//     statusNNN -> NNN; as-alice -> 200 with X-Auth-User: alice; xother -> 200 with X-Other: leak;
//     as-groups -> 200 with two X-Auth-Groups values; anything else -> 200.
//     Response bodies are always empty.
//
//   - -role=backend: responds 200 with the record as JSON.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"io"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

const (
	roleAuth    = "auth"
	roleBackend = "backend"
)

var statusRe = regexp.MustCompile(`status([2-5][0-9][0-9])(?:[^0-9]|$)`)

const maxRecords = 1000

type record struct {
	Headers          http.Header `json:"headers"`
	Method           string      `json:"method"`
	Path             string      `json:"path"`
	Host             string      `json:"host"`
	RemoteAddr       string      `json:"remoteAddr"`
	TransferEncoding string      `json:"transferEncoding"`
	BodySHA256       string      `json:"bodySHA256"`
	BodyLen          int         `json:"bodyLen"`
	// key is what ?match= is tested against.
	key string
}

type store struct {
	records []record
	mu      sync.Mutex
}

func (s *store) add(r record) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.records) >= maxRecords {
		s.records = append(s.records[:0], s.records[1:]...)
	}
	s.records = append(s.records, r)
}

// find returns the newest matching record and the number of matches.
func (s *store) find(match string) (record, int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var last record
	var found bool
	count := 0
	for _, r := range s.records {
		if strings.Contains(r.key, match) {
			last, found = r, true
			count++
		}
	}
	return last, count, found
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Printf("failed to encode response: %v", err)
	}
}

func authVerdict(w http.ResponseWriter, path string) {
	switch {
	case strings.Contains(path, "deny401"):
		w.Header().Set("WWW-Authenticate", `Basic realm="x"`)
		w.WriteHeader(http.StatusUnauthorized)
	case strings.Contains(path, "www2"):
		w.Header().Add("WWW-Authenticate", `Basic realm="x"`)
		w.Header().Add("WWW-Authenticate", `Bearer realm="y"`)
		w.WriteHeader(http.StatusUnauthorized)
	case strings.Contains(path, "deny403"):
		w.WriteHeader(http.StatusForbidden)
	case statusRe.MatchString(path):
		code, _ := strconv.Atoi(statusRe.FindStringSubmatch(path)[1])
		w.WriteHeader(code)
	case strings.Contains(path, "as-alice"):
		w.Header().Set("X-Auth-User", "alice")
		w.WriteHeader(http.StatusOK)
	case strings.Contains(path, "xother"):
		w.Header().Set("X-Other", "leak")
		w.WriteHeader(http.StatusOK)
	case strings.Contains(path, "as-groups"):
		w.Header().Add("X-Auth-Groups", "admin")
		w.Header().Add("X-Auth-Groups", "dev")
		w.WriteHeader(http.StatusOK)
	default:
		w.WriteHeader(http.StatusOK)
	}
}

func main() {
	role := flag.String("role", roleBackend, "mock role: auth or backend")
	addr := flag.String("addr", ":8080", "listen address")
	flag.Parse()

	if *role != roleAuth && *role != roleBackend {
		log.Fatalf("invalid -role %q", *role)
	}

	s := &store{}

	// A plain handler, not a ServeMux, which would clean and redirect odd paths like // or /./.
	handler := func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/_") {
			if r.Method != http.MethodGet {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			last, count, found := s.find(r.URL.Query().Get("match"))
			switch r.URL.Path {
			case "/_last":
				if !found {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				writeJSON(w, last)
			case "/_count":
				writeJSON(w, map[string]int{"count": count})
			default:
				w.WriteHeader(http.StatusNotFound)
			}
			return
		}

		body, err := io.ReadAll(r.Body)
		if err != nil {
			log.Printf("failed to read body: %v", err)
		}
		sum := sha256.Sum256(body)
		rec := record{
			Method:           r.Method,
			Path:             r.RequestURI,
			Host:             r.Host,
			RemoteAddr:       r.RemoteAddr,
			TransferEncoding: strings.Join(r.TransferEncoding, ","),
			Headers:          r.Header,
			BodyLen:          len(body),
			BodySHA256:       hex.EncodeToString(sum[:]),
			key:              r.RequestURI,
		}

		if *role == roleAuth {
			// NGF's auth location sends the original URI in the Path header.
			path := r.Header.Get("Path")
			if path == "" {
				path = r.URL.RequestURI()
			} else {
				rec.key = path
			}
			s.add(rec)
			authVerdict(w, path)
			return
		}
		s.add(rec)
		writeJSON(w, rec)
	}

	log.Printf("ext-auth-mock role=%s listening on %s", *role, *addr)
	if err := http.ListenAndServe(*addr, http.HandlerFunc(handler)); err != nil {
		log.Fatalf("server error: %v", err)
	}
}

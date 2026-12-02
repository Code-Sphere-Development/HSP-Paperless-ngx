package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

type stateRec struct {
	id     string
	avail  pluginsdk.Availability
	reason string
	rep    any
}

type fakeSink struct {
	mu      sync.Mutex
	devices map[string]pluginsdk.Device
	removed []string
	states  []stateRec
	logs    []string
}

func newSink() *fakeSink { return &fakeSink{devices: map[string]pluginsdk.Device{}} }

func (s *fakeSink) UpsertDevice(d pluginsdk.Device) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.devices[d.ExternalID] = d
	return nil
}

func (s *fakeSink) RemoveDevice(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.devices, id)
	s.removed = append(s.removed, id)
	return nil
}

func (s *fakeSink) StateWithReason(id string, a pluginsdk.Availability, reason string, rep any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.states = append(s.states, stateRec{id, a, reason, rep})
	return nil
}

func (s *fakeSink) Logf(level, format string, args ...any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.logs = append(s.logs, level+": "+fmt.Sprintf(format, args...))
}

// last returns the newest state reported for the capability key.
func (s *fakeSink) last(t *testing.T, key string) stateRec {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.states) - 1; i >= 0; i-- {
		if strings.HasSuffix(s.states[i].id, "/"+key) {
			return s.states[i]
		}
	}
	t.Fatalf("no state for %s", key)
	return stateRec{}
}

func (s *fakeSink) count(key string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, st := range s.states {
		if strings.HasSuffix(st.id, "/"+key) {
			n++
		}
	}
	return n
}

func (s *fakeSink) allText() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, _ := json.Marshal(s.states)
	return strings.Join(s.logs, "\n") + string(b)
}

func value(t *testing.T, st stateRec) any {
	t.Helper()
	m, ok := st.rep.(map[string]any)
	if !ok {
		t.Fatalf("state %+v has no value", st)
	}
	if v, ok := m["value"]; ok {
		return v
	}
	return m["on"]
}

// fakePaperless is a Paperless-ngx on loopback.
type fakePaperless struct {
	mu     sync.Mutex
	srv    *httptest.Server
	token  string
	user   string
	pass   string
	fail   map[string]int // path -> HTTP status
	body   map[string]string
	docs   []docInfo
	hits   map[string]int
	header string // X-Version
}

const (
	statsJSON   = `{"documents_total":120,"documents_inbox":7,"inbox_tag":1,"character_count":456789,"tag_count":12,"correspondent_count":9,"document_type_count":5,"storage_path_count":2,"current_asn":88,"document_file_type_counts":[{"mime_type":"application/pdf","mime_type_count":120}]}`
	statusJSON  = `{"pngx_version":"2.14.7","install_type":"docker","storage":{"total":1000000000000,"available":250000000000},"database":{"type":"postgresql","status":"OK"},"tasks":{"redis_status":"OK","celery_status":"OK","index_status":"WARNING","classifier_status":"OK"}}`
	tasksJSON   = `[{"status":"SUCCESS"},{"status":"PENDING"},{"status":"STARTED"},{"status":"FAILURE"},{"status":"FAILURE"}]`
	remoteJSON  = `{"version":"v2.15.0","update_available":true}`
	goodToken   = "tok-SECRET-123456"
	goodUser    = "alice"
	goodPass    = "pw-SECRET-xyz"
	timeLayout1 = "2026-12-01T10:00:00+01:00"
)

func newFake(t *testing.T) *fakePaperless {
	t.Helper()
	f := &fakePaperless{token: goodToken, user: goodUser, pass: goodPass, fail: map[string]int{}, hits: map[string]int{},
		body:   map[string]string{"/api/statistics/": statsJSON, "/api/status/": statusJSON, "/api/tasks/": tasksJSON, "/api/remote_version/": remoteJSON},
		docs:   []docInfo{{ID: 5, Title: "Rechnung", Added: timeLayout1}, {ID: 4, Title: "Vertrag", Added: "2026-11-30T10:00:00+01:00"}},
		header: "2.14.7"}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakePaperless) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hits[r.URL.Path]++
	w.Header().Set("Content-Type", "application/json")
	if f.header != "" {
		w.Header().Set("X-Version", f.header)
	}
	if code := f.fail[r.URL.Path]; code != 0 {
		w.WriteHeader(code)
		_, _ = w.Write([]byte(`{"detail":"x"}`))
		return
	}
	if r.URL.Path == "/api/token/" {
		var in struct{ Username, Password string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		if r.Method != http.MethodPost || in.Username != f.user || in.Password != f.pass {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"non_field_errors":["Unable to log in with provided credentials."]}`))
			return
		}
		_, _ = w.Write([]byte(`{"token":"` + f.token + `"}`))
		return
	}
	if r.Header.Get("Authorization") != "Token "+f.token {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"detail":"Invalid token."}`))
		return
	}
	if r.URL.Path == "/api/documents/" {
		b, _ := json.Marshal(map[string]any{"count": len(f.docs), "results": f.docs})
		_, _ = w.Write(b)
		return
	}
	if b, ok := f.body[r.URL.Path]; ok {
		_, _ = w.Write([]byte(b))
		return
	}
	w.WriteHeader(http.StatusNotFound)
}

func (f *fakePaperless) set(key, body string) {
	f.mu.Lock()
	f.body[key] = body
	f.mu.Unlock()
}

func (f *fakePaperless) failWith(path string, code int) {
	f.mu.Lock()
	if code == 0 {
		delete(f.fail, path)
	} else {
		f.fail[path] = code
	}
	f.mu.Unlock()
}

func (f *fakePaperless) setDocs(d ...docInfo) {
	f.mu.Lock()
	f.docs = d
	f.mu.Unlock()
}

func (f *fakePaperless) url() string { return f.srv.URL }

func (f *fakePaperless) client() *apiClient {
	b, _ := normalizeBases(f.srv.URL)
	return newAPIClient(b[0], f.token)
}

func testHandler(t *testing.T) (*handler, *fakeSink) {
	t.Helper()
	h := &handler{manual: true, dataDir: t.TempDir(), locale: "de"}
	s := newSink()
	if err := h.start(context.Background(), s, nil); err != nil {
		t.Fatal(err)
	}
	return h, s
}

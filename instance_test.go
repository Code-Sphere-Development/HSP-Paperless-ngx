package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

func newTestInstance(t *testing.T, f *fakePaperless) (*instance, *fakeSink) {
	t.Helper()
	s := newSink()
	rec := record{Name: "Archiv", URL: f.url(), Token: goodToken}
	in := newInstance(rec, s, "de", f.client())
	if err := in.report(); err != nil {
		t.Fatal(err)
	}
	return in, s
}

func TestDeviceCapabilities(t *testing.T) {
	f := newFake(t)
	in, _ := newTestInstance(t, f)
	d := in.device()
	if d.ExternalID != instanceID(f.url()) || d.Name != "Archiv" || len(d.Capabilities) != len(capTable) {
		t.Fatalf("device = %+v", d)
	}
	allowed := map[string][]string{"connectivity": {"binary_sensor"}, "timestamp": {"sensor"}}
	seen := map[string]bool{}
	for _, c := range d.Capabilities {
		if seen[c.Key] || seen[c.ExternalID] || !strings.HasPrefix(c.ExternalID, d.ExternalID+"/") {
			t.Errorf("duplicate or foreign ID %s", c.ExternalID)
		}
		seen[c.Key], seen[c.ExternalID] = true, true
		if c.Name == "" {
			t.Errorf("%s has no name", c.Key)
		}
		if c.DisplayHint != "" {
			ok := false
			for _, ty := range allowed[c.DisplayHint] {
				ok = ok || ty == c.Type
			}
			if !ok {
				t.Errorf("%s: display %s with type %s", c.Key, c.DisplayHint, c.Type)
			}
		}
	}
	for _, k := range []string{"documents", "inbox", "tasks_pending", "tasks_failed", "update_available", "new_document", "storage_free", "last_document_added"} {
		if !seen[k] {
			t.Errorf("capability %s missing", k)
		}
	}
	for _, c := range d.Capabilities {
		if c.Key == "health" {
			lab := c.Attributes["value_labels"].(map[string]string)
			if lab["ok"] != "In Ordnung" || lab["error"] != "Fehler" {
				t.Errorf("labels = %v", lab)
			}
		}
		if c.Key == "new_document" && c.Type != pluginsdk.TypeEvent {
			t.Error("new_document is not an event")
		}
	}
	// English names follow the system language.
	en := newInstance(in.rec, newSink(), "en-US", f.client()).device()
	if en.Capabilities[2].Name != "Documents" {
		t.Errorf("english name = %q", en.Capabilities[2].Name)
	}
}

func TestPollReportsEverything(t *testing.T) {
	f := newFake(t)
	in, s := newTestInstance(t, f)
	in.poll(context.Background())
	want := map[string]any{
		"documents": float64(120), "inbox": float64(7), "characters": float64(456789), "tags": float64(12), "correspondents": float64(9),
		"doc_types": float64(5), "storage_paths": float64(2), "asn": float64(88),
		"storage_free": 250.0, "storage_total": 1000.0, "storage_used": 75.0,
		"health": "warning", "database": "ok", "index": "warning", "redis": "ok",
		"tasks_pending": float64(2), "tasks_failed": float64(2),
		"version": "2.14.7", "latest_version": "2.15.0", "update_available": true, "online": true,
		"last_document": "Rechnung", "last_document_added": "2026-12-01T09:00:00Z",
	}
	for k, w := range want {
		st := s.last(t, k)
		got := value(t, st)
		// JSON numbers from the fake sink are Go numbers: normalise.
		if gn, ok := toFloat(got); ok {
			got = gn
		}
		if wn, ok := toFloat(w); ok {
			w = wn
		}
		if st.avail != pluginsdk.Available || got != w {
			t.Errorf("%s = %v (%s), want %v", k, got, st.avail, w)
		}
	}
	if sm := in.summary(); !sm.Known || sm.Version != "2.14.7" || sm.Documents == nil || *sm.Documents != 120 || sm.ErrCode != "" {
		t.Errorf("summary = %+v", sm)
	}
	// An identical second poll sends nothing new.
	n := len(s.states)
	in.poll(context.Background())
	if len(s.states) != n {
		t.Errorf("%d redundant state updates", len(s.states)-n)
	}
	if strings.Contains(s.allText(), goodToken) {
		t.Error("token leaked")
	}
}

func toFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int64:
		return float64(n), true
	case int:
		return float64(n), true
	}
	return 0, false
}

func TestNewDocumentEvents(t *testing.T) {
	f := newFake(t)
	in, s := newTestInstance(t, f)
	in.poll(context.Background())
	if s.count("new_document") != 1 || s.last(t, "new_document").rep != nil {
		t.Fatalf("first poll must only set the baseline: %+v", s.states)
	}
	in.poll(context.Background())
	f.setDocs(docInfo{ID: 7, Title: "Zwei", Added: "2026-12-02T08:00:00Z"}, docInfo{ID: 6, Title: "Eins", Added: "2026-12-02T07:00:00Z"},
		docInfo{ID: 5, Title: "Rechnung", Added: timeLayout1})
	in.poll(context.Background())
	var events []map[string]any
	for _, st := range s.states {
		if m, ok := st.rep.(map[string]any); ok && strings.HasSuffix(st.id, "/new_document") && m["event"] != nil {
			events = append(events, m)
		}
	}
	if len(events) != 2 || events[0]["title"] != "Eins" || events[1]["title"] != "Zwei" || events[0]["event"] != "new_document" {
		t.Fatalf("events = %v", events)
	}
	if events[1]["seq"].(int64) <= events[0]["seq"].(int64) {
		t.Errorf("seq must increase: %v", events)
	}
	if v := value(t, s.last(t, "last_document")); v != "Zwei" {
		t.Errorf("last_document = %v", v)
	}
	before := s.count("new_document")
	in.poll(context.Background())
	if s.count("new_document") != before {
		t.Error("an old document fired again")
	}
}

func TestEventsOnEmptyArchiveThenFirstDocument(t *testing.T) {
	f := newFake(t)
	f.setDocs()
	in, s := newTestInstance(t, f)
	in.poll(context.Background())
	if st := s.last(t, "last_document"); st.avail != pluginsdk.Unknown {
		t.Errorf("last_document = %+v", st)
	}
	f.setDocs(docInfo{ID: 1, Title: "Erstes", Added: "2026-12-02"})
	in.poll(context.Background())
	if m, ok := s.last(t, "new_document").rep.(map[string]any); !ok || m["title"] != "Erstes" {
		t.Errorf("first document of an empty archive must fire: %+v", s.last(t, "new_document"))
	}
	if v := value(t, s.last(t, "last_document_added")); v != "2026-12-02T00:00:00Z" {
		t.Errorf("date only = %v", v)
	}
}

func TestPollAuthFailureAndRecovery(t *testing.T) {
	f := newFake(t)
	in, s := newTestInstance(t, f)
	in.poll(context.Background())
	f.mu.Lock()
	f.token = "rotated"
	f.mu.Unlock()
	in.poll(context.Background())
	in.poll(context.Background())
	st := s.last(t, "documents")
	if st.avail != pluginsdk.Unavailable || !strings.Contains(st.reason, "Token") {
		t.Errorf("documents = %+v", st)
	}
	if v := value(t, s.last(t, "online")); v != true {
		t.Errorf("online must stay true when only the login fails: %v", v)
	}
	warns := 0
	for _, l := range s.logs {
		if strings.HasPrefix(l, "warn") {
			warns++
		}
	}
	if warns != 1 {
		t.Errorf("%d warnings for a persisting failure, want 1: %v", warns, s.logs)
	}
	if sm := in.summary(); sm.ErrCode != codeAuthFailed {
		t.Errorf("summary = %+v", sm)
	}
	f.mu.Lock()
	f.token = goodToken
	f.mu.Unlock()
	in.poll(context.Background())
	if st := s.last(t, "documents"); st.avail != pluginsdk.Available {
		t.Errorf("after recovery: %+v", st)
	}
	if !strings.Contains(strings.Join(s.logs, "\n"), "info: Paperless-ngx \"Archiv\": stats works again") {
		t.Errorf("no recovery line: %v", s.logs)
	}
	if strings.Contains(s.allText(), goodToken) || strings.Contains(s.allText(), "rotated") {
		t.Error("token leaked")
	}
}

func TestPollUnreachable(t *testing.T) {
	f := newFake(t)
	in, s := newTestInstance(t, f)
	in.poll(context.Background())
	f.srv.Close()
	in.poll(context.Background())
	if v := value(t, s.last(t, "online")); v != false {
		t.Errorf("online = %v", v)
	}
	st := s.last(t, "tasks_failed")
	if st.avail != pluginsdk.Unavailable || st.reason != "Server nicht erreichbar" {
		t.Errorf("tasks_failed = %+v", st)
	}
	if sm := in.summary(); sm.ErrCode != codeUnreachable {
		t.Errorf("summary = %+v", sm)
	}
}

func TestOptionalEndpointsMayFail(t *testing.T) {
	f := newFake(t)
	f.failWith("/api/status/", 403)
	f.failWith("/api/tasks/", 404)
	f.set("/api/remote_version/", `{"version":"0.0.0","update_available":false}`)
	f.set("/api/statistics/", `{"documents_total":3,"documents_inbox":null}`)
	in, s := newTestInstance(t, f)
	in.poll(context.Background())
	if st := s.last(t, "documents"); st.avail != pluginsdk.Available || value(t, st) != int64(3) {
		t.Errorf("documents = %+v", st)
	}
	for _, k := range []string{"storage_free", "health", "tasks_pending", "update_available"} {
		if st := s.last(t, k); st.avail != pluginsdk.Unavailable || st.reason == "" {
			t.Errorf("%s = %+v", k, st)
		}
	}
	if st := s.last(t, "inbox"); st.avail != pluginsdk.Unavailable || !strings.Contains(st.reason, "Posteingangs") {
		t.Errorf("inbox = %+v", st)
	}
	if v := value(t, s.last(t, "version")); v != "2.14.7" {
		t.Errorf("version from the X-Version header = %v", v)
	}
	// A server with the update check switched off is no warning.
	for _, l := range s.logs {
		if strings.Contains(l, "remote failed") {
			t.Errorf("warning for the disabled update check: %s", l)
		}
	}
}

func TestRemoteVersionAskedRarely(t *testing.T) {
	f := newFake(t)
	in, _ := newTestInstance(t, f)
	now := time.Now()
	in.now = func() time.Time { return now }
	in.poll(context.Background())
	in.poll(context.Background())
	if f.hits["/api/remote_version/"] != 1 {
		t.Errorf("remote_version asked %d times", f.hits["/api/remote_version/"])
	}
	now = now.Add(7 * time.Hour)
	in.poll(context.Background())
	if f.hits["/api/remote_version/"] != 2 {
		t.Errorf("remote_version asked %d times after 7h", f.hits["/api/remote_version/"])
	}
}

func TestRunStopsOnCancel(t *testing.T) {
	f := newFake(t)
	in, _ := newTestInstance(t, f)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { in.run(ctx, func() time.Duration { return time.Hour }); close(done) }()
	time.Sleep(100 * time.Millisecond)
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("run did not stop")
	}
}

func TestInstanceIDStable(t *testing.T) {
	if instanceID("http://a:1") != instanceID("http://a:1") || instanceID("http://a:1") == instanceID("http://a:2") {
		t.Error("instanceID not stable/unique")
	}
	if !strings.HasPrefix(instanceID("x"), "paperless-") {
		t.Error("prefix")
	}
}

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

func act(t *testing.T, h *handler, action string, payload any) (map[string]any, error) {
	t.Helper()
	b, _ := json.Marshal(payload)
	raw, err := h.Action(context.Background(), action, b)
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	return m, nil
}

func codeOf(err error) string {
	if e, ok := err.(*pluginsdk.Error); ok {
		return e.Code
	}
	return "?"
}

func TestAddWithToken(t *testing.T) {
	f := newFake(t)
	h, s := testHandler(t)
	res, err := act(t, h, "add", map[string]any{"url": f.url(), "token": goodToken, "name": "Archiv"})
	if err != nil {
		t.Fatal(err)
	}
	id := instanceID(f.url())
	if res["id"] != id || res["name"] != "Archiv" {
		t.Errorf("result = %v", res)
	}
	if _, ok := s.devices[id]; !ok {
		t.Error("device not reported")
	}
	if strings.Contains(toJSON(res), goodToken) {
		t.Error("token in the add result")
	}
	// Persisted with mode 0600, token inside.
	raw, err := os.ReadFile(store{h.dataDir}.path())
	if err != nil || !strings.Contains(string(raw), goodToken) {
		t.Fatalf("stored: %s %v", raw, err)
	}
	fi, _ := os.Stat(store{h.dataDir}.path())
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", fi.Mode().Perm())
	}
	// Default name is the host.
	f2 := newFake(t)
	res, err = act(t, h, "add", map[string]any{"url": f2.url(), "token": goodToken})
	if err != nil || res["name"] != "127.0.0.1" {
		t.Errorf("default name: %v %v", res, err)
	}
}

func TestAddWithLoginDoesNotStorePassword(t *testing.T) {
	f := newFake(t)
	h, s := testHandler(t)
	if _, err := act(t, h, "add", map[string]any{"url": f.url(), "username": goodUser, "password": goodPass}); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(store{h.dataDir}.path())
	if strings.Contains(string(raw), goodPass) || !strings.Contains(string(raw), goodToken) {
		t.Errorf("store = %s", raw)
	}
	in := h.instances[instanceID(f.url())]
	if in.client.token != goodToken || in.rec.Token != goodToken {
		t.Error("the exchanged token is not used")
	}
	list, _ := act(t, h, "list", nil)
	if strings.Contains(toJSON(list), goodPass) || strings.Contains(toJSON(list), goodToken) || strings.Contains(s.allText(), goodPass) {
		t.Error("secret leaked")
	}
	for _, l := range s.logs {
		if strings.Contains(l, goodPass) || strings.Contains(l, goodUser) {
			t.Errorf("log %q", l)
		}
	}
}

func TestAddErrors(t *testing.T) {
	f := newFake(t)
	h, s := testHandler(t)
	cases := []struct {
		name string
		in   map[string]any
		code string
	}{
		{"wrong password", map[string]any{"url": f.url(), "username": goodUser, "password": "bad"}, "auth_failed"},
		{"wrong token", map[string]any{"url": f.url(), "token": "bad"}, "auth_failed"},
		{"no credentials", map[string]any{"url": f.url()}, "missing_credentials"},
		{"user without password", map[string]any{"url": f.url(), "username": goodUser}, "missing_credentials"},
		{"bad url", map[string]any{"url": "ftp://x", "token": "t"}, "invalid_url"},
		{"empty url", map[string]any{"url": "", "token": "t"}, "invalid_url"},
		{"long name", map[string]any{"url": f.url(), "token": goodToken, "name": strings.Repeat("x", 65)}, "invalid_name"},
		{"control in name", map[string]any{"url": f.url(), "token": goodToken, "name": "a\nb"}, "invalid_name"},
		{"unknown field", map[string]any{"url": f.url(), "token": goodToken, "x": 1}, "invalid_args"},
		{"unreachable", map[string]any{"url": "http://127.0.0.1:1", "token": "t"}, "unreachable"},
	}
	for _, c := range cases {
		if _, err := act(t, h, "add", c.in); codeOf(err) != c.code {
			t.Errorf("%s: %v, want %s", c.name, err, c.code)
		}
	}
	f.set("/api/statistics/", "<html></html>")
	if _, err := act(t, h, "add", map[string]any{"url": f.url(), "token": goodToken}); codeOf(err) != "not_paperless" {
		t.Errorf("not paperless: %v", err)
	}
	if len(s.devices) != 0 || len(h.instances) != 0 {
		t.Error("a failed add left a device behind")
	}
	if _, err := os.Stat(store{h.dataDir}.path()); err == nil {
		t.Error("a failed add wrote the store")
	}
	if strings.Contains(s.allText(), goodPass) {
		t.Error("password logged")
	}
}

func TestAddDuplicateAndLimit(t *testing.T) {
	f := newFake(t)
	h, _ := testHandler(t)
	in := map[string]any{"url": f.url(), "token": goodToken}
	if _, err := act(t, h, "add", in); err != nil {
		t.Fatal(err)
	}
	in["url"] = f.url() + "/"
	if _, err := act(t, h, "add", in); codeOf(err) != "duplicate" {
		t.Errorf("duplicate: %v", err)
	}
	for len(h.instances) < maxInstances {
		h.instances[sprint(len(h.instances))] = &instance{}
	}
	f2 := newFake(t)
	if _, err := act(t, h, "add", map[string]any{"url": f2.url(), "token": goodToken}); codeOf(err) != "too_many" {
		t.Errorf("limit: %v", err)
	}
}

func sprint(n int) string { return strings.Repeat("i", n+1) }

func toJSON(v any) string { b, _ := json.Marshal(v); return string(b) }

func TestAddWithoutSchemeNeedsConfirmForHTTP(t *testing.T) {
	f := newFake(t) // plain HTTP only: the https attempt is a connection error
	h, s := testHandler(t)
	host := strings.TrimPrefix(f.url(), "http://")
	in := map[string]any{"url": host, "username": goodUser, "password": goodPass}
	if _, err := act(t, h, "add", in); codeOf(err) != "http_only" {
		t.Fatalf("without confirmation: %v", err)
	}
	// Not a single credential-bearing request reached the server, nothing stored.
	if f.hits["/api/token/"] != 0 || f.hits["/api/statistics/"] != 0 || len(h.instances) != 0 {
		t.Errorf("credentials used before the confirmation: %v", f.hits)
	}
	if _, err := os.Stat(store{h.dataDir}.path()); err == nil {
		t.Error("store written")
	}
	in["allow_http"] = true
	res, err := act(t, h, "add", in)
	if err != nil || res["url"] != f.url() {
		t.Errorf("res = %v, err = %v", res, err)
	}
	if strings.Contains(s.allText(), goodPass) {
		t.Error("password logged")
	}
}

func TestAddWithoutSchemeNothingAnswers(t *testing.T) {
	h, _ := testHandler(t)
	if _, err := act(t, h, "add", map[string]any{"url": "127.0.0.1:1", "token": "t"}); codeOf(err) != "unreachable" {
		t.Errorf("%v", err)
	}
	if _, err := act(t, h, "add", map[string]any{"url": "127.0.0.1:1", "token": "t", "allow_http": true}); codeOf(err) != "unreachable" {
		t.Errorf("%v", err)
	}
}

func TestAddHTTPSErrorNeverFallsBack(t *testing.T) {
	// A server whose certificate is not trusted: no http fallback, even with the flag.
	var plainHits int
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { plainHits++ }))
	defer srv.Close()
	h, _ := testHandler(t)
	host := strings.TrimPrefix(srv.URL, "https://")
	for _, allow := range []bool{false, true} {
		_, err := act(t, h, "add", map[string]any{"url": host, "token": "secret-t", "allow_http": allow})
		if codeOf(err) != "tls" {
			t.Errorf("allow_http=%v: %v, want tls", allow, err)
		}
	}
	if plainHits != 0 {
		t.Errorf("%d requests reached the server", plainHits)
	}
}

func TestAddExplicitHTTPAllowed(t *testing.T) {
	f := newFake(t)
	h, _ := testHandler(t)
	if _, err := act(t, h, "add", map[string]any{"url": f.url(), "token": goodToken}); err != nil {
		t.Errorf("explicit http:// must work: %v", err)
	}
}

func TestRemoveListPersistence(t *testing.T) {
	f1, f2 := newFake(t), newFake(t)
	h, s := testHandler(t)
	if _, err := act(t, h, "add", map[string]any{"url": f1.url(), "token": goodToken, "name": "zeta"}); err != nil {
		t.Fatal(err)
	}
	if _, err := act(t, h, "add", map[string]any{"url": f2.url(), "token": goodToken, "name": "Alpha"}); err != nil {
		t.Fatal(err)
	}
	list, _ := act(t, h, "list", nil)
	items := list["instances"].([]any)
	if len(items) != 2 || items[0].(map[string]any)["name"] != "Alpha" || items[1].(map[string]any)["name"] != "zeta" {
		t.Errorf("not sorted by name: %v", items)
	}
	// Restart: the servers come back from the data directory.
	h2 := &handler{manual: true, dataDir: h.dataDir, locale: "de"}
	s2 := newSink()
	if err := h2.start(context.Background(), s2, nil); err != nil {
		t.Fatal(err)
	}
	if len(h2.instances) != 2 || len(s2.devices) != 2 {
		t.Fatalf("after restart: %d instances, %d devices", len(h2.instances), len(s2.devices))
	}
	if h2.instances[instanceID(f1.url())].rec.Token != goodToken {
		t.Error("token lost")
	}
	// Remove one.
	if _, err := act(t, h, "remove", map[string]any{"id": "nope"}); codeOf(err) != "not_found" {
		t.Errorf("unknown id: %v", err)
	}
	if _, err := act(t, h, "remove", map[string]any{"id": instanceID(f1.url())}); err != nil {
		t.Fatal(err)
	}
	if len(h.instances) != 1 || len(s.removed) != 1 || s.removed[0] != instanceID(f1.url()) {
		t.Errorf("remove: %d instances, removed %v", len(h.instances), s.removed)
	}
	recs, _, _ := store{h.dataDir}.load()
	if len(recs) != 1 || recs[0].Name != "Alpha" {
		t.Errorf("store after remove: %+v", recs)
	}
	if _, err := act(t, h, "bogus", nil); codeOf(err) != "unknown_action" {
		t.Errorf("bogus: %v", err)
	}
}

func TestBrokenStoreStartsEmpty(t *testing.T) {
	dir := t.TempDir()
	_ = os.WriteFile(store{dir}.path(), []byte("garbage"), 0o600)
	h := &handler{manual: true, dataDir: dir}
	s := newSink()
	if err := h.start(context.Background(), s, nil); err != nil || len(h.instances) != 0 {
		t.Fatalf("%v %d", err, len(h.instances))
	}
	if len(s.logs) == 0 {
		t.Error("no warning for the broken store")
	}
}

func TestCommandAndSnapshotUnsupported(t *testing.T) {
	h, _ := testHandler(t)
	if err := h.Command(context.Background(), "x", "press", nil); err == nil {
		t.Error("command accepted")
	}
	if _, _, err := h.Snapshot(context.Background(), "x"); codeOf(err) != "unsupported" {
		t.Error("snapshot")
	}
}

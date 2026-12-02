package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The core validates the manifest itself (make check runs market pack).
// These tests check what market pack does not: the declared values, the
// configuration schema, the texts and the sandbox rules of the page.

const pageJS = "paperless-page.js"

func readTexts(t *testing.T) map[string]map[string]string {
	t.Helper()
	texts := map[string]map[string]string{}
	for _, lang := range []string{"de", "en"} {
		b, err := os.ReadFile(filepath.Join("plugin", "i18n", lang+".json"))
		if err != nil {
			t.Fatal(err)
		}
		tx := map[string]string{}
		if err := json.Unmarshal(b, &tx); err != nil {
			t.Fatal(err)
		}
		texts[lang] = tx
	}
	return texts
}

func readPage(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("plugin", "ui", pageJS))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestManifest(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("plugin", "plugin.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		line, _, _ = strings.Cut(line, "#")
		k, v, ok := strings.Cut(line, ":")
		if ok && !strings.HasPrefix(k, " ") {
			got[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	want := map[string]string{"id": "paperless", "name": "{de: Paperless-ngx, en: Paperless-ngx}", "version": "0.1.1", "protocol": "1",
		"executable": "plugin-paperless", "config_schema": "schema.json", "translations": "i18n"}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
	for _, k := range []string{"builtin", "needs", "provides"} {
		if _, ok := got[k]; ok {
			t.Errorf("unexpected %s in the manifest", k)
		}
	}
	m := string(raw)
	for _, w := range []string{"element: paperless-page", "element: paperless-add-page", "id: add", "script: ui/paperless-page.js", "add_device:", "page: add"} {
		if !strings.Contains(m, w) {
			t.Errorf("manifest lacks %q", w)
		}
	}
	if n := strings.Count(m, "min: admin"); n != 5 { // 2 pages + 3 actions
		t.Errorf("%d admin-only entries, want 5", n)
	}
	for _, bad := range []string{"min: control", "min: view"} {
		if strings.Contains(m, bad) {
			t.Errorf("manifest has %q", bad)
		}
	}
	for _, a := range []string{"list", "add", "remove"} {
		if !strings.Contains(m, "{id: "+a+", min: admin}") {
			t.Errorf("action %s missing or not admin-only", a)
		}
	}
	if !regexp.MustCompile(`^\d+\.\d+\.\d+$`).MatchString(got["version"]) {
		t.Errorf("version %q", got["version"])
	}
}

func TestSchema(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("plugin", "schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	var s struct {
		Type       string `json:"type"`
		Properties map[string]struct {
			Type    string `json:"type"`
			Title   string `json:"title"`
			Default any    `json:"default"`
			Min     *int   `json:"minimum"`
			Max     *int   `json:"maximum"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	p := s.Properties["poll_seconds"]
	if s.Type != "object" || len(s.Properties) != 1 || p.Type != "integer" || p.Min == nil || *p.Min != minPollSeconds ||
		p.Max == nil || *p.Max != maxPollSeconds || p.Default != float64(defaultPollSeconds) {
		t.Errorf("schema = %+v", s)
	}
	for _, lang := range []string{"de", "en"} {
		if readTexts(t)[lang][p.Title] == "" {
			t.Errorf("no %s text for %q", lang, p.Title)
		}
	}
	if strings.Contains(string(raw), "password") || strings.Contains(string(raw), "token") {
		t.Error("the schema must not hold secrets: servers are added through the UI")
	}
}

func TestTextsComplete(t *testing.T) {
	texts := readTexts(t)
	for k, v := range texts["de"] {
		if v == "" || texts["en"][k] == "" {
			t.Errorf("key %s: de %q, en %q", k, v, texts["en"][k])
		}
	}
	for k := range texts["en"] {
		if texts["de"][k] == "" {
			t.Errorf("key %s missing in de", k)
		}
	}
}

var keyRe = regexp.MustCompile(`'(paperless\.(?:ui|add|val|err)\.[a-z_.]+)'`)

// Every error code the plugin can return, and every failure code shown for a
// server, has a plain-language text.
func TestErrorCodesHaveTexts(t *testing.T) {
	codes := []string{"http_only", "invalid_url", "invalid_name", "invalid_args", "missing_credentials", codeUnreachable, codeTLS, codeAuthFailed, codeForbidden,
		codeNotFound, codeNotPaperless, codeServer, codeTooLarge, codeRedirect, "duplicate", "too_many", "storage_failed", "unknown_action"}
	for lang, tx := range readTexts(t) {
		for _, c := range codes {
			if tx["paperless.err."+c] == "" {
				t.Errorf("%s: no text for error %s", lang, c)
			}
		}
	}
}

// Every text key the page uses exists in both languages, and no stale keys remain.
func TestPageTextKeysBothWays(t *testing.T) {
	js := readPage(t)
	used := map[string]bool{}
	for _, m := range keyRe.FindAllStringSubmatch(js, -1) {
		used[m[1]] = true
	}
	if len(used) < 30 {
		t.Fatalf("found only %d keys", len(used))
	}
	for lang, tx := range readTexts(t) {
		for k := range used {
			if tx[k] == "" {
				t.Errorf("%s: no text for %s", lang, k)
			}
		}
		for k := range tx {
			dynamic := strings.HasPrefix(k, "paperless.err.") || strings.HasPrefix(k, "paperless.config.")
			if !used[k] && !dynamic {
				t.Errorf("%s: key %s is not used by the page", lang, k)
			}
		}
	}
}

// The page runs in a sandboxed iframe (allow-scripts only, opaque origin):
// no form submit, no window.top, no fetch except the guarded text fallback.
func TestPageWorksInSandbox(t *testing.T) {
	js := readPage(t)
	for _, bad := range []string{"createElement('form'", "el('form'", "addEventListener('submit'", "window.top", "window.parent", "parent.", "XMLHttpRequest", "localStorage", "document.cookie", "sessionStorage"} {
		if strings.Contains(js, bad) {
			t.Errorf("page uses %q, which does not work in the sandbox", bad)
		}
	}
	if n := strings.Count(js, "fetch("); n != 1 || !strings.Contains(js, "window.origin === 'null'") {
		t.Errorf("%d fetch calls, the only one must be the text fallback guarded against the sandbox", n)
	}
	if !strings.Contains(js, "window.smarthome.t") || strings.Index(js, "window.smarthome.t") > strings.Index(js, "texts[key]") {
		t.Error("window.smarthome.t must be asked before the fallback texts")
	}
	if !strings.Contains(js, "type: 'button'") || !strings.Contains(js, "ev.key === 'Enter'") {
		t.Error("buttons must be type=button and Enter handled by hand")
	}
	if !strings.Contains(js, "window.smarthome.pluginAction") {
		t.Error("actions must go through window.smarthome.pluginAction")
	}
	for _, c := range regexp.MustCompile(`call\('(\w+)'`).FindAllStringSubmatch(js, -1) {
		switch c[1] {
		case "list", "add", "remove":
		default:
			t.Errorf("page calls action %q", c[1])
		}
	}
	// The DOM is built with textContent only.
	for _, bad := range []string{"innerHTML", "outerHTML", "insertAdjacentHTML", "document.write"} {
		if strings.Contains(js, bad) {
			t.Errorf("page uses %s", bad)
		}
	}
}

// The password is never kept by the page after a failed try and the token
// field is a password field.
func TestPageHandlesSecretsCarefully(t *testing.T) {
	js := readPage(t)
	if !strings.Contains(js, "this.values.password = ''") {
		t.Error("the password must be cleared after a failed try")
	}
	if !strings.Contains(js, "'paperless.add.token', { type: 'password' }") || !strings.Contains(js, "'paperless.add.password', { type: 'password'") {
		t.Error("token and password fields must be type=password")
	}
}

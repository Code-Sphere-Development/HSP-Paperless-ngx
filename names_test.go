package main

import "testing"

func TestNames(t *testing.T) {
	for _, c := range capTable {
		de, en := text("de", c.key), text("en", c.key)
		if de == "" || en == "" {
			t.Errorf("%s: de %q en %q", c.key, de, en)
		}
	}
	for k := range textDE {
		if textEN[k] == "" {
			t.Errorf("%s missing in en", k)
		}
	}
	for k := range textEN {
		if textDE[k] == "" {
			t.Errorf("%s missing in de", k)
		}
	}
	for _, code := range []string{codeUnreachable, codeTLS, codeAuthFailed, codeForbidden, codeNotFound, codeNotPaperless, codeServer, codeTooLarge, codeRedirect, "disabled"} {
		if text("de", "reason."+code) == "" || text("en", "reason."+code) == "" {
			t.Errorf("no reason text for %s", code)
		}
	}
	for in, want := range map[string]string{"": "de", "en": "en", "EN-us": "en", "de_DE": "de", "fr": "de"} {
		if got := normalizeLocale(in); got != want {
			t.Errorf("normalizeLocale(%q) = %q", in, got)
		}
	}
	if reasonText("en", "weird") != "Server not reachable" {
		t.Error("unknown reason falls back")
	}
}

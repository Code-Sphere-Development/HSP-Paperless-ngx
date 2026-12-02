package main

import (
	"os"
	"strings"
	"testing"
)

func TestStoreRoundTrip(t *testing.T) {
	s := store{t.TempDir()}
	recs := []record{{Name: "A", URL: "http://a:8000", Token: "ta"}, {Name: "B", URL: "https://b.example/sub", Token: "tb"}}
	if err := s.save(recs); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(s.path())
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v %v", fi.Mode().Perm(), err)
	}
	got, skipped, err := s.load()
	if err != nil || len(skipped) != 0 || len(got) != 2 || got[0] != recs[0] || got[1] != recs[1] {
		t.Fatalf("load = %+v %v %v", got, skipped, err)
	}
	entries, _ := os.ReadDir(s.dir)
	if len(entries) != 1 {
		t.Errorf("temporary files left: %v", entries)
	}
}

func TestStoreMissingAndBroken(t *testing.T) {
	s := store{t.TempDir()}
	if recs, _, err := s.load(); err != nil || recs != nil {
		t.Errorf("missing file: %v %v", recs, err)
	}
	_ = os.WriteFile(s.path(), []byte(`{"instances":[{"name":"x","url":"ftp://x","token":"t"},{"name":"y","url":"http://y","token":""},
	{"name":"ok","url":"http://z/","token":"t"},{"name":"dup","url":"http://z","token":"t"}]}`), 0o600)
	recs, skipped, err := s.load()
	if err != nil || len(recs) != 1 || recs[0].URL != "http://z" || len(skipped) != 3 {
		t.Errorf("load = %+v %v %v", recs, skipped, err)
	}
	for _, sk := range skipped {
		if strings.Contains(sk, "token") && strings.Contains(sk, "t\"") {
			t.Errorf("skip message quotes data: %s", sk)
		}
	}
	_ = os.WriteFile(s.path(), []byte(`not json`), 0o600)
	if _, _, err := s.load(); err == nil {
		t.Error("invalid JSON accepted")
	}
	if err := (store{}).save(nil); err == nil {
		t.Error("save without directory")
	}
}

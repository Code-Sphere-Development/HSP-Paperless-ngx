package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestNormalizeBases(t *testing.T) {
	cases := []struct {
		in   string
		want []string // empty: invalid
	}{
		{"http://192.168.1.10:8000", []string{"http://192.168.1.10:8000"}},
		{"HTTPS://Paperless.Example.org/", []string{"https://paperless.example.org"}},
		{"paperless.lan:8000", []string{"https://paperless.lan:8000", "http://paperless.lan:8000"}},
		{"https://host/paperless/api/", []string{"https://host/paperless"}},
		{"https://host/sub/", []string{"https://host/sub"}},
		{"ftp://host", nil}, {"", nil}, {"http://", nil}, {"http://user:pw@host", nil},
		{"http://host?x=1", nil}, {"http://host#a", nil}, {"http://host:99999", nil}, {"http://ho st", nil},
		{"javascript:alert(1)", nil},
	}
	for _, c := range cases {
		got, err := normalizeBases(c.in)
		if len(c.want) == 0 {
			if err == nil {
				t.Errorf("%q accepted: %v", c.in, got)
			}
			continue
		}
		if err != nil || len(got) != len(c.want) {
			t.Errorf("%q: %v %v", c.in, got, err)
			continue
		}
		for i := range got {
			if got[i].String() != c.want[i] {
				t.Errorf("%q[%d] = %s, want %s", c.in, i, got[i], c.want[i])
			}
		}
	}
}

func TestClientLogin(t *testing.T) {
	f := newFake(t)
	ctx := context.Background()
	b, _ := normalizeBases(f.url())
	cl := newAPIClient(b[0], "")
	tok, err := cl.login(ctx, goodUser, goodPass)
	if err != nil || tok != goodToken {
		t.Fatalf("login = %q, %v", tok, err)
	}
	if _, err := cl.login(ctx, goodUser, "wrong"); errCode(err) != codeAuthFailed {
		t.Errorf("wrong password: %v", err)
	}
	f.failWith("/api/token/", 404)
	if _, err := cl.login(ctx, goodUser, goodPass); errCode(err) != codeNotPaperless {
		t.Errorf("no token endpoint: %v", err)
	}
}

func TestClientErrors(t *testing.T) {
	f := newFake(t)
	ctx := context.Background()
	if _, _, err := f.client().statistics(ctx); err != nil {
		t.Fatal(err)
	}
	bad := f.client()
	bad.token = "nope"
	if _, _, err := bad.statistics(ctx); errCode(err) != codeAuthFailed {
		t.Errorf("bad token: %v", err)
	}
	for _, c := range []struct {
		status int
		code   string
	}{{403, codeForbidden}, {404, codeNotFound}, {500, codeServer}, {502, codeServer}} {
		f.failWith("/api/statistics/", c.status)
		if _, _, err := f.client().statistics(ctx); errCode(err) != c.code {
			t.Errorf("status %d: %v, want %s", c.status, err, c.code)
		}
	}
	f.failWith("/api/statistics/", 0)
	f.set("/api/statistics/", "<html>login</html>")
	if _, _, err := f.client().statistics(ctx); errCode(err) != codeNotPaperless {
		t.Errorf("html: %v", err)
	}
	f.set("/api/statistics/", `{"hello":"world"}`)
	if _, _, err := f.client().statistics(ctx); errCode(err) != codeNotPaperless {
		t.Errorf("other json: %v", err)
	}
	f.set("/api/statistics/", `{"documents_total":1,"pad":"`+strings.Repeat("a", maxBodyBytes)+`"}`)
	if _, _, err := f.client().statistics(ctx); errCode(err) != codeTooLarge {
		t.Errorf("large: %v", err)
	}
	f.srv.Close()
	if _, _, err := f.client().statistics(ctx); errCode(err) != codeUnreachable {
		t.Errorf("closed: %v", err)
	}
}

func TestClientTLSNotTrusted(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	defer srv.Close()
	b, _ := normalizeBases(srv.URL)
	if _, _, err := newAPIClient(b[0], "x").statistics(context.Background()); errCode(err) != codeTLS {
		t.Errorf("self-signed certificate: %v", err)
	}
}

func TestClientRedirects(t *testing.T) {
	var gotAuth string
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(statsJSON))
	}))
	defer target.Close()
	// Same host (different port counts as the same hostname): followed, token kept.
	same := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+r.URL.Path, http.StatusFound)
	}))
	defer same.Close()
	b, _ := normalizeBases(same.URL)
	if _, _, err := newAPIClient(b[0], "tok").statistics(context.Background()); err != nil || gotAuth != "Token tok" {
		t.Errorf("same-host redirect: %v auth=%q", err, gotAuth)
	}
	// Another host: refused, the token is never sent there.
	gotAuth = ""
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, strings.Replace(target.URL, "127.0.0.1", "localhost", 1), http.StatusFound)
	}))
	defer other.Close()
	b, _ = normalizeBases(other.URL)
	if _, _, err := newAPIClient(b[0], "tok").statistics(context.Background()); errCode(err) != codeRedirect || gotAuth != "" {
		t.Errorf("cross-host redirect: %v auth=%q", err, gotAuth)
	}
}

func TestClientSendsTokenHeaderOnly(t *testing.T) {
	f := newFake(t)
	f.client().statistics(context.Background())
	// token is in the header (fake checks it) and never in the URL
	if f.hits["/api/statistics/"] != 1 {
		t.Fatal("no request")
	}
}

func TestTasksShapes(t *testing.T) {
	f := newFake(t)
	n, err := f.client().tasks(context.Background())
	if err != nil || n.Pending != 2 || n.Failed != 2 {
		t.Errorf("array: %+v %v", n, err)
	}
	f.set("/api/tasks/", `{"count":2,"results":[{"status":"RETRY"},{"status":"FAILURE"}]}`)
	n, err = f.client().tasks(context.Background())
	if err != nil || n.Pending != 1 || n.Failed != 1 {
		t.Errorf("paged: %+v %v", n, err)
	}
	f.set("/api/tasks/", `"x"`)
	if _, err = f.client().tasks(context.Background()); errCode(err) != codeNotPaperless {
		t.Errorf("garbage: %v", err)
	}
}

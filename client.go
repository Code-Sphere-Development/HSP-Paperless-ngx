package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	requestTimeout = 15 * time.Second
	maxBodyBytes   = 8 << 20
)

// apiError is a failure with a stable code (translated on the page). Its text
// never contains the URL, a token or a password.
type apiError struct{ Code string }

func (e *apiError) Error() string { return e.Code }

func errCode(err error) string {
	var ae *apiError
	if errors.As(err, &ae) {
		return ae.Code
	}
	return "unreachable"
}

// Error codes of the client.
const (
	codeUnreachable  = "unreachable"
	codeTLS          = "tls"
	codeAuthFailed   = "auth_failed"
	codeForbidden    = "forbidden"
	codeNotFound     = "not_found"
	codeNotPaperless = "not_paperless"
	codeServer       = "server_error"
	codeTooLarge     = "too_large"
	codeRedirect     = "redirect"
)

// normalizeBases turns what the user typed into base URLs (scheme://host[:port][/prefix],
// no trailing slash, no "/api"). Without a scheme https is tried before http.
func normalizeBases(input string) ([]*url.URL, error) {
	s := strings.TrimSpace(input)
	if s == "" || len(s) > 300 || strings.ContainsAny(s, " \t\r\n") {
		return nil, &apiError{"invalid_url"}
	}
	var schemes []string
	if i := strings.Index(s, "://"); i >= 0 {
		schemes = []string{strings.ToLower(s[:i])}
		s = s[i+3:]
	} else {
		schemes = []string{"https", "http"}
	}
	var out []*url.URL
	for _, sc := range schemes {
		if sc != "http" && sc != "https" {
			return nil, &apiError{"invalid_url"}
		}
		u, err := url.Parse(sc + "://" + s)
		if err != nil || u.Host == "" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.Contains(s, "?") || strings.Contains(s, "#") {
			return nil, &apiError{"invalid_url"}
		}
		if p := u.Port(); p != "" {
			if n := atoiSafe(p); n < 1 || n > 65535 {
				return nil, &apiError{"invalid_url"}
			}
		}
		path := strings.TrimRight(u.Path, "/")
		path = strings.TrimSuffix(path, "/api")
		u.Path, u.RawPath = path, ""
		u.Scheme = sc
		u.Host = strings.ToLower(u.Host)
		out = append(out, u)
	}
	return out, nil
}

func atoiSafe(s string) int {
	n := 0
	for _, r := range s {
		if r < '0' || r > '9' || n > 100000 {
			return -1
		}
		n = n*10 + int(r-'0')
	}
	return n
}

// apiClient talks to one Paperless-ngx instance.
type apiClient struct {
	base  *url.URL
	token string // never logged
	hc    *http.Client
}

func newAPIClient(base *url.URL, token string) *apiClient {
	hc := &http.Client{
		Timeout: requestTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			// Credentials only ever go to the same origin: scheme, host and port
			// must equal those of the first request.
			if len(via) >= 5 || req.URL.Scheme != via[0].URL.Scheme || req.URL.Host != via[0].URL.Host {
				return &apiError{codeRedirect}
			}
			return nil
		},
	}
	return &apiClient{base: base, token: token, hc: hc}
}

func (c *apiClient) endpoint(path string, q url.Values) string {
	u := *c.base
	u.Path = strings.TrimRight(u.Path, "/") + path
	u.RawQuery = q.Encode()
	return u.String()
}

// do sends the request and decodes a JSON answer into out (nil: ignore the body).
func (c *apiClient) do(ctx context.Context, method, path string, q url.Values, body any, out any) (http.Header, error) {
	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.endpoint(path, q), rd)
	if err != nil {
		return nil, &apiError{"invalid_url"}
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.token != "" {
		req.Header.Set("Authorization", "Token "+c.token)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return nil, classify(err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes+1))
	if err != nil {
		return nil, &apiError{codeUnreachable}
	}
	if len(raw) > maxBodyBytes {
		return nil, &apiError{codeTooLarge}
	}
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		return nil, &apiError{codeAuthFailed}
	case resp.StatusCode == http.StatusForbidden:
		return nil, &apiError{codeForbidden}
	case resp.StatusCode == http.StatusNotFound:
		return nil, &apiError{codeNotFound}
	case resp.StatusCode == http.StatusBadRequest && path == "/api/token/":
		return nil, &apiError{codeAuthFailed}
	case resp.StatusCode >= 400:
		return nil, &apiError{codeServer}
	case resp.StatusCode >= 300:
		return nil, &apiError{codeRedirect}
	}
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			return nil, &apiError{codeNotPaperless}
		}
	}
	return resp.Header, nil
}

// classify maps a transport error to a code without keeping its text (it
// contains the URL).
func classify(err error) error {
	var ae *apiError
	if errors.As(err, &ae) {
		return ae
	}
	var (
		unknownAuth x509.UnknownAuthorityError
		hostErr     x509.HostnameError
		certInvalid x509.CertificateInvalidError
		recHdr      tls.RecordHeaderError
	)
	if errors.As(err, &unknownAuth) || errors.As(err, &hostErr) || errors.As(err, &certInvalid) {
		return &apiError{codeTLS}
	}
	if errors.As(err, &recHdr) {
		return &apiError{codeUnreachable}
	}
	return &apiError{codeUnreachable}
}

// reached says whether err means that a server answered at all (any HTTP
// response), as opposed to a transport, certificate or redirect failure.
func reached(err error) bool {
	if err == nil {
		return true
	}
	switch errCode(err) {
	case codeUnreachable, codeTLS, codeRedirect, codeTooLarge:
		return false
	}
	return true
}

// probe contacts the server WITHOUT any credentials, only to learn whether
// and how it can be reached.
func (c *apiClient) probe(ctx context.Context) error {
	cl := &apiClient{base: c.base, hc: c.hc}
	_, err := cl.do(ctx, http.MethodGet, "/api/", nil, nil, nil)
	return err
}

// login exchanges user name and password for an API token. The password is
// used for this request only.
func (c *apiClient) login(ctx context.Context, user, password string) (string, error) {
	var out struct {
		Token string `json:"token"`
	}
	if _, err := c.do(ctx, http.MethodPost, "/api/token/", nil, map[string]string{"username": user, "password": password}, &out); err != nil {
		if errCode(err) == codeNotFound {
			return "", &apiError{codeNotPaperless}
		}
		return "", err
	}
	if out.Token == "" {
		return "", &apiError{codeAuthFailed}
	}
	return out.Token, nil
}

// statistics is /api/statistics/; fields that older versions lack stay nil.
type statistics struct {
	DocumentsTotal     *int64 `json:"documents_total"`
	DocumentsInbox     *int64 `json:"documents_inbox"`
	CharacterCount     *int64 `json:"character_count"`
	TagCount           *int64 `json:"tag_count"`
	CorrespondentCount *int64 `json:"correspondent_count"`
	DocumentTypeCount  *int64 `json:"document_type_count"`
	StoragePathCount   *int64 `json:"storage_path_count"`
	CurrentASN         *int64 `json:"current_asn"`
}

func (c *apiClient) statistics(ctx context.Context) (statistics, http.Header, error) {
	var s statistics
	h, err := c.do(ctx, http.MethodGet, "/api/statistics/", nil, nil, &s)
	if err == nil && s.DocumentsTotal == nil {
		return s, h, &apiError{codeNotPaperless}
	}
	return s, h, err
}

// serverStatus is /api/status/ (administrators only).
type serverStatus struct {
	Version string `json:"pngx_version"`
	Storage struct {
		Total     *int64 `json:"total"`
		Available *int64 `json:"available"`
	} `json:"storage"`
	Database struct {
		Status string `json:"status"`
	} `json:"database"`
	Tasks struct {
		Redis      string `json:"redis_status"`
		Celery     string `json:"celery_status"`
		Index      string `json:"index_status"`
		Classifier string `json:"classifier_status"`
	} `json:"tasks"`
}

func (c *apiClient) status(ctx context.Context) (serverStatus, error) {
	var s serverStatus
	_, err := c.do(ctx, http.MethodGet, "/api/status/", nil, nil, &s)
	return s, err
}

// taskCounts counts the unacknowledged background tasks.
type taskCounts struct{ Pending, Failed int64 }

func (c *apiClient) tasks(ctx context.Context) (taskCounts, error) {
	var raw json.RawMessage
	q := url.Values{"acknowledged": {"false"}}
	if _, err := c.do(ctx, http.MethodGet, "/api/tasks/", q, nil, &raw); err != nil {
		return taskCounts{}, err
	}
	var list []struct {
		Status string `json:"status"`
	}
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) > 0 && trimmed[0] == '{' {
		var page struct {
			Results []struct {
				Status string `json:"status"`
			} `json:"results"`
		}
		if err := json.Unmarshal(trimmed, &page); err != nil {
			return taskCounts{}, &apiError{codeNotPaperless}
		}
		list = page.Results
	} else if err := json.Unmarshal(trimmed, &list); err != nil {
		return taskCounts{}, &apiError{codeNotPaperless}
	}
	var n taskCounts
	for _, t := range list {
		switch strings.ToUpper(t.Status) {
		case "PENDING", "STARTED", "RETRY":
			n.Pending++
		case "FAILURE":
			n.Failed++
		}
	}
	return n, nil
}

// remoteVersion is /api/remote_version/ (the server asks GitHub; "0.0.0"
// means the check is disabled).
type remoteVersion struct {
	Version         string `json:"version"`
	UpdateAvailable bool   `json:"update_available"`
}

func (c *apiClient) remoteVersion(ctx context.Context) (remoteVersion, error) {
	var r remoteVersion
	if _, err := c.do(ctx, http.MethodGet, "/api/remote_version/", nil, nil, &r); err != nil {
		return r, err
	}
	if r.Version == "" || strings.TrimPrefix(r.Version, "v") == "0.0.0" {
		return r, &apiError{"disabled"}
	}
	return r, nil
}

type docInfo struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
	Added string `json:"added"`
}

// latestDocuments returns the newest documents (newest first) and the total.
func (c *apiClient) latestDocuments(ctx context.Context, n int) ([]docInfo, int64, error) {
	q := url.Values{"ordering": {"-added"}, "page_size": {fmt.Sprint(n)}, "fields": {"id,title,added"}}
	var out struct {
		Count   int64     `json:"count"`
		Results []docInfo `json:"results"`
	}
	if _, err := c.do(ctx, http.MethodGet, "/api/documents/", q, nil, &out); err != nil {
		return nil, 0, err
	}
	return out.Results, out.Count, nil
}

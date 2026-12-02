package main

import (
	"bytes"
	"context"
	"encoding/json"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

const maxNameLen = 64

func errCodeOf(code string) error { return pluginsdk.Errorf(code, "%s", code) }

// Action implements the actions of the UI pages (all admin-only, see
// plugin.yaml): list, add, remove.
func (h *handler) Action(ctx context.Context, action string, payload json.RawMessage) (json.RawMessage, error) {
	var (
		res any
		err error
	)
	switch action {
	case "list":
		res = h.actionList()
	case "add":
		res, err = h.actionAdd(ctx, payload)
	case "remove":
		res, err = h.actionRemove(payload)
	default:
		return nil, pluginsdk.Errorf("unknown_action", "unknown action %q", action)
	}
	if err != nil {
		return nil, err
	}
	return json.Marshal(res)
}

func decodeStrict(payload json.RawMessage, v any) error {
	if len(bytes.TrimSpace(payload)) == 0 {
		payload = []byte("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return pluginsdk.Errorf("invalid_args", "payload is not valid")
	}
	return nil
}

// listItem is one row of the overview page. It never carries the token.
type listItem struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	URL       string `json:"url"`
	Version   string `json:"version"`
	Documents *int64 `json:"documents"`
	Inbox     *int64 `json:"inbox"`
	Known     bool   `json:"known"`
	Error     string `json:"error"` // failure code, "" when fine
}

func (h *handler) actionList() map[string]any {
	h.mu.Lock()
	ins := make([]*instance, 0, len(h.instances))
	for _, in := range h.instances {
		ins = append(ins, in)
	}
	h.mu.Unlock()
	items := make([]listItem, 0, len(ins))
	for _, in := range ins {
		s := in.summary()
		in.mu.Lock()
		it := listItem{ID: in.id, Name: in.rec.Name, URL: in.rec.URL, Version: s.Version, Documents: s.Documents,
			Inbox: s.Inbox, Known: s.Known, Error: s.ErrCode}
		in.mu.Unlock()
		items = append(items, it)
	}
	sort.Slice(items, func(i, j int) bool {
		a, b := strings.ToLower(items[i].Name), strings.ToLower(items[j].Name)
		if a != b {
			return a < b
		}
		return items[i].URL < items[j].URL
	})
	return map[string]any{"instances": items}
}

type addRequest struct {
	Name     string `json:"name"`
	URL      string `json:"url"`
	Token    string `json:"token"`
	Username string `json:"username"`
	Password string `json:"password"`
	// AllowHTTP is the user's explicit confirmation to use plain http after
	// https turned out to be unreachable (only for URLs typed without scheme).
	AllowHTTP bool `json:"allow_http"`
}

func validName(s string) error {
	if utf8.RuneCountInString(s) > maxNameLen {
		return errCodeOf("invalid_name")
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return errCodeOf("invalid_name")
		}
	}
	return nil
}

// rank orders failures so the most telling one is reported when every
// candidate URL failed: a server that answered beats a transport error.
func rank(code string) int {
	switch code {
	case codeAuthFailed, codeForbidden, codeNotPaperless, codeNotFound:
		return 3
	case codeTLS:
		return 2
	}
	return 1
}

// connect tries the candidate base URLs in order and returns the first that
// accepts the credentials and answers like Paperless-ngx, with the token.
func (h *handler) connect(ctx context.Context, bases []string, r addRequest) (base, token string, err error) {
	if len(bases) > 1 {
		// No scheme typed: decide the scheme with credential-free probes first.
		cl, e := h.clientFor(bases[0], "")
		if e != nil {
			return "", "", e
		}
		pe := cl.probe(ctx)
		switch {
		case reached(pe):
			bases = bases[:1]
		case errCode(pe) != codeUnreachable:
			return "", "", pe // certificate or redirect problem: never fall back
		case !r.AllowHTTP:
			// https is not reachable. Offer http only if something answers there.
			hc, e := h.clientFor(bases[1], "")
			if e == nil && reached(hc.probe(ctx)) {
				return "", "", &apiError{"http_only"}
			}
			return "", "", pe
		default:
			bases = bases[1:]
		}
	}
	var worst error
	for _, b := range bases {
		cl, e := h.clientFor(b, strings.TrimSpace(r.Token))
		if e == nil && r.Token == "" {
			var t string
			t, e = cl.login(ctx, r.Username, r.Password)
			if e == nil {
				cl.token = t
			}
		}
		if e == nil {
			_, _, e = cl.statistics(ctx)
		}
		if e == nil {
			return b, cl.token, nil
		}
		if worst == nil || rank(errCode(e)) > rank(errCode(worst)) {
			worst = e
		}
	}
	return "", "", worst
}

func (h *handler) actionAdd(ctx context.Context, payload json.RawMessage) (any, error) {
	var r addRequest
	if err := decodeStrict(payload, &r); err != nil {
		return nil, err
	}
	r.Name, r.URL, r.Token = strings.TrimSpace(r.Name), strings.TrimSpace(r.URL), strings.TrimSpace(r.Token)
	if err := validName(r.Name); err != nil {
		return nil, err
	}
	cands, err := normalizeBases(r.URL)
	if err != nil {
		return nil, errCodeOf("invalid_url")
	}
	if r.Token == "" && (strings.TrimSpace(r.Username) == "" || r.Password == "") {
		return nil, errCodeOf("missing_credentials")
	}
	if len(r.Token) > 200 || len(r.Username) > 200 || len(r.Password) > 500 {
		return nil, errCodeOf("invalid_args")
	}
	h.changeMu.Lock()
	defer h.changeMu.Unlock()
	h.mu.Lock()
	n := len(h.instances)
	h.mu.Unlock()
	if n >= maxInstances {
		return nil, errCodeOf("too_many")
	}
	strs := make([]string, len(cands))
	for i, c := range cands {
		strs[i] = c.String()
	}
	base, token, err := h.connect(ctx, strs, r)
	r.Password = "" // not needed any more, never stored
	if err != nil {
		return nil, errCodeOf(errCode(err))
	}
	id := instanceID(base)
	h.mu.Lock()
	_, dup := h.instances[id]
	h.mu.Unlock()
	if dup {
		return nil, errCodeOf("duplicate")
	}
	name := r.Name
	if name == "" {
		name = cands[0].Hostname()
	}
	rec := record{Name: name, URL: base, Token: token}
	if err := h.persist(append(h.records(), rec)); err != nil {
		h.logWarn("saving the Paperless-ngx servers failed: %v", err)
		return nil, errCodeOf("storage_failed")
	}
	if _, err := h.activate(rec); err != nil {
		h.logWarn("reporting a Paperless-ngx server failed: %v", err)
	}
	return map[string]any{"id": id, "name": name, "url": base}, nil
}

func (h *handler) logWarn(format string, args ...any) {
	h.mu.Lock()
	out := h.out
	h.mu.Unlock()
	if out != nil {
		out.Logf("warn", format, args...)
	}
}

// records are the current instances' records.
func (h *handler) records() []record {
	h.mu.Lock()
	defer h.mu.Unlock()
	var recs []record
	for _, in := range h.instances {
		in.mu.Lock()
		recs = append(recs, in.rec)
		in.mu.Unlock()
	}
	sort.Slice(recs, func(i, j int) bool { return recs[i].URL < recs[j].URL })
	return recs
}

func (h *handler) persist(recs []record) error {
	h.mu.Lock()
	dir := h.dataDir
	h.mu.Unlock()
	return store{dir}.save(recs)
}

func (h *handler) actionRemove(payload json.RawMessage) (any, error) {
	var r struct {
		ID string `json:"id"`
	}
	if err := decodeStrict(payload, &r); err != nil {
		return nil, err
	}
	h.changeMu.Lock()
	defer h.changeMu.Unlock()
	h.mu.Lock()
	in := h.instances[r.ID]
	h.mu.Unlock()
	if in == nil {
		return nil, errCodeOf("not_found")
	}
	var rest []record
	for _, rec := range h.records() {
		if instanceID(rec.URL) != r.ID {
			rest = append(rest, rec)
		}
	}
	if err := h.persist(rest); err != nil {
		h.logWarn("saving the Paperless-ngx servers failed: %v", err)
		return nil, errCodeOf("storage_failed")
	}
	in.stop()
	h.mu.Lock()
	delete(h.instances, r.ID)
	out := h.out
	h.mu.Unlock()
	if err := out.RemoveDevice(r.ID); err != nil {
		h.logWarn("removing a device failed: %v", err)
	}
	return map[string]any{"id": r.ID, "name": in.name()}, nil
}

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"math"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

// sink is what an instance reports to (the SDK client).
type sink interface {
	UpsertDevice(pluginsdk.Device) error
	RemoveDevice(extID string) error
	StateWithReason(extCapID string, avail pluginsdk.Availability, reason string, reported any) error
	Logf(level, format string, args ...any)
}

// instanceID is the stable device ID, derived from the base URL only so that
// renaming an instance keeps its history.
func instanceID(baseURL string) string {
	sum := sha256.Sum256([]byte(baseURL))
	return "paperless-" + hex.EncodeToString(sum[:6])
}

// Poll groups: what one API call delivers. A failing call makes exactly the
// capabilities of its group unavailable.
const (
	gConn   = "conn" // /api/statistics/ response itself: reachability and version header
	gStats  = "stats"
	gStatus = "status"
	gTasks  = "tasks"
	gRemote = "remote"
	gDocs   = "docs"
)

const (
	remoteEvery = 6 * time.Hour // the server asks GitHub for this; no need to ask often
	docsWindow  = 25            // newest documents looked at per poll
)

type capSpec struct {
	key, group, typ, hint string
	diag                  bool
	attrs                 map[string]any
}

var (
	count   = map[string]any{"state_class": "measurement"}
	healthL = map[string]any{"value_labels": "health"} // replaced by labels(locale)
)

// capTable lists every capability of an instance.
var capTable = []capSpec{
	{key: "online", group: gConn, typ: pluginsdk.TypeBinarySensor, hint: "connectivity"},
	{key: "version", group: gConn, typ: pluginsdk.TypeSensor, diag: true},
	{key: "documents", group: gStats, typ: pluginsdk.TypeSensor, attrs: count},
	{key: "inbox", group: gStats, typ: pluginsdk.TypeSensor, attrs: count},
	{key: "characters", group: gStats, typ: pluginsdk.TypeSensor, diag: true, attrs: count},
	{key: "doc_types", group: gStats, typ: pluginsdk.TypeSensor, diag: true, attrs: count},
	{key: "correspondents", group: gStats, typ: pluginsdk.TypeSensor, diag: true, attrs: count},
	{key: "tags", group: gStats, typ: pluginsdk.TypeSensor, diag: true, attrs: count},
	{key: "storage_paths", group: gStats, typ: pluginsdk.TypeSensor, diag: true, attrs: count},
	{key: "asn", group: gStats, typ: pluginsdk.TypeSensor, diag: true},
	{key: "storage_free", group: gStatus, typ: pluginsdk.TypeSensor, attrs: map[string]any{"unit": "GB", "state_class": "measurement"}},
	{key: "storage_total", group: gStatus, typ: pluginsdk.TypeSensor, diag: true, attrs: map[string]any{"unit": "GB", "state_class": "measurement"}},
	{key: "storage_used", group: gStatus, typ: pluginsdk.TypeSensor, attrs: map[string]any{"unit": "%", "state_class": "measurement"}},
	{key: "health", group: gStatus, typ: pluginsdk.TypeSensor, attrs: healthL},
	{key: "database", group: gStatus, typ: pluginsdk.TypeSensor, diag: true, attrs: healthL},
	{key: "redis", group: gStatus, typ: pluginsdk.TypeSensor, diag: true, attrs: healthL},
	{key: "celery", group: gStatus, typ: pluginsdk.TypeSensor, diag: true, attrs: healthL},
	{key: "index", group: gStatus, typ: pluginsdk.TypeSensor, diag: true, attrs: healthL},
	{key: "classifier", group: gStatus, typ: pluginsdk.TypeSensor, diag: true, attrs: healthL},
	{key: "tasks_pending", group: gTasks, typ: pluginsdk.TypeSensor, attrs: count},
	{key: "tasks_failed", group: gTasks, typ: pluginsdk.TypeSensor, attrs: count},
	{key: "latest_version", group: gRemote, typ: pluginsdk.TypeSensor, diag: true},
	{key: "update_available", group: gRemote, typ: pluginsdk.TypeBinarySensor},
	{key: "last_document", group: gDocs, typ: pluginsdk.TypeSensor},
	{key: "last_document_added", group: gDocs, typ: pluginsdk.TypeSensor, hint: "timestamp"},
	{key: "new_document", group: gDocs, typ: pluginsdk.TypeEvent, attrs: map[string]any{"events": []string{"new_document"}}},
}

var groupOf = func() map[string]string {
	m := map[string]string{}
	for _, c := range capTable {
		m[c.key] = c.group
	}
	return m
}()

// instance is one Paperless-ngx server.
type instance struct {
	id     string
	out    sink
	locale string
	client *apiClient
	now    func() time.Time

	mu       sync.Mutex
	rec      record
	sent     map[string]string // capability key -> last reported (availability, reason, value)
	lastErr  map[string]string // group -> failure code logged last ("" = fine)
	seq      int64
	baseline bool  // first document list seen
	lastDoc  int64 // highest document ID seen
	remote   remoteVersion
	remoteE  error
	remoteAt time.Time
	snap     summary
	cancel   context.CancelFunc
}

// summary is what the overview page shows.
type summary struct {
	Version   string
	Documents *int64
	Inbox     *int64
	ErrCode   string // "" when reachable and logged in
	Known     bool   // a poll has finished
}

func newInstance(rec record, out sink, locale string, client *apiClient) *instance {
	return &instance{id: instanceID(rec.URL), rec: rec, out: out, locale: locale, client: client, now: time.Now,
		sent: map[string]string{}, lastErr: map[string]string{}}
}

func (in *instance) cap(c capSpec) pluginsdk.Capability {
	var attrs map[string]any
	if len(c.attrs) > 0 {
		attrs = map[string]any{}
		for k, v := range c.attrs {
			attrs[k] = v
		}
		if _, ok := attrs["value_labels"]; ok {
			attrs["value_labels"] = map[string]string{"ok": text(in.locale, "ok"), "warning": text(in.locale, "warning"), "error": text(in.locale, "error")}
		}
	}
	return pluginsdk.Capability{ExternalID: in.id + "/" + c.key, Key: c.key, Name: text(in.locale, c.key), Type: c.typ,
		DisplayHint: c.hint, Diagnostic: c.diag, Attributes: attrs}
}

func (in *instance) device() pluginsdk.Device {
	caps := make([]pluginsdk.Capability, 0, len(capTable))
	for _, c := range capTable {
		caps = append(caps, in.cap(c))
	}
	u, _ := url.Parse(in.rec.URL)
	ids := []pluginsdk.Identifier{}
	if u != nil {
		ids = append(ids, pluginsdk.Identifier{Kind: "name", Value: "paperless-" + u.Host + u.Path})
	}
	return pluginsdk.Device{ExternalID: in.id, Name: in.rec.Name, Manufacturer: "Paperless-ngx", Model: "Paperless-ngx",
		Identifiers: ids, Capabilities: caps}
}

// report announces the device; the next poll sends all states again.
func (in *instance) report() error {
	in.mu.Lock()
	in.sent = map[string]string{}
	in.mu.Unlock()
	return in.out.UpsertDevice(in.device())
}

func (in *instance) summary() summary {
	in.mu.Lock()
	defer in.mu.Unlock()
	return in.snap
}

func (in *instance) name() string {
	in.mu.Lock()
	defer in.mu.Unlock()
	return in.rec.Name
}

// capState is one value to report.
type capState struct {
	key    string
	avail  pluginsdk.Availability
	reason string
	rep    map[string]any
}

func val(key string, v any) capState {
	return capState{key: key, avail: pluginsdk.Available, rep: map[string]any{"value": v}}
}

func unknown(key string) capState { return capState{key: key, avail: pluginsdk.Unknown} }

func num(key string, p *int64) capState {
	if p == nil {
		return unknown(key)
	}
	return val(key, *p)
}

// send reports a state unless it equals the last one sent.
func (in *instance) send(s capState) {
	b, _ := json.Marshal(s.rep)
	marker := string(s.avail) + "|" + s.reason + "|" + string(b)
	in.mu.Lock()
	if in.sent[s.key] == marker {
		in.mu.Unlock()
		return
	}
	in.sent[s.key] = marker
	in.mu.Unlock()
	var rep any
	if s.rep != nil {
		rep = s.rep
	}
	_ = in.out.StateWithReason(in.id+"/"+s.key, s.avail, s.reason, rep)
}

// failGroup makes every capability of the group unavailable with the reason
// of code; "online" stays a value.
func (in *instance) failGroup(group, code string) {
	reason := reasonText(in.locale, code)
	for _, c := range capTable {
		if c.group != group {
			continue
		}
		if c.key == "online" {
			in.send(capState{key: "online", avail: pluginsdk.Available, rep: map[string]any{"on": !networkFailure(code)}})
			continue
		}
		in.send(capState{key: c.key, avail: pluginsdk.Unavailable, reason: reason})
	}
}

func networkFailure(code string) bool {
	switch code {
	case codeUnreachable, codeTLS, codeRedirect, codeTooLarge, codeServer:
		return true
	}
	return false
}

// fatal codes mean the other calls would fail the same way.
func fatalCode(code string) bool {
	return networkFailure(code) || code == codeAuthFailed || code == codeNotPaperless
}

// note logs one warning when the failure of a group changes and one info line
// when it is gone. Never logs more than the code.
func (in *instance) note(group string, err error) {
	code := ""
	if err != nil {
		code = errCode(err)
	}
	in.mu.Lock()
	prev := in.lastErr[group]
	in.lastErr[group] = code
	name := in.rec.Name
	in.mu.Unlock()
	switch {
	case code != "" && code != prev:
		in.out.Logf("warn", "Paperless-ngx %q: %s failed (%s)", name, group, code)
	case code == "" && prev != "":
		in.out.Logf("info", "Paperless-ngx %q: %s works again", name, group)
	}
}

// poll asks the server once and reports everything.
func (in *instance) poll(ctx context.Context) {
	c := in.client
	stats, hdr, statsErr := c.statistics(ctx)
	if ctx.Err() != nil {
		return
	}
	in.note(gStats, statsErr)
	snap := summary{Known: true}
	if statsErr != nil && fatalCode(errCode(statsErr)) {
		code := errCode(statsErr)
		for _, g := range []string{gConn, gStats, gStatus, gTasks, gRemote, gDocs} {
			in.failGroup(g, code)
		}
		snap.ErrCode = code
		in.mu.Lock()
		snap.Version = in.snap.Version
		in.snap = snap
		in.mu.Unlock()
		return
	}
	if statsErr != nil {
		in.failGroup(gStats, errCode(statsErr))
	} else {
		in.reportStats(stats)
		snap.Documents, snap.Inbox = stats.DocumentsTotal, stats.DocumentsInbox
	}

	st, stErr := c.status(ctx)
	version := ""
	if stErr == nil {
		version = strings.TrimSpace(st.Version)
	}
	if version == "" {
		version = strings.TrimSpace(hdr.Get("X-Version"))
	}
	in.send(capState{key: "online", avail: pluginsdk.Available, rep: map[string]any{"on": true}})
	if version == "" {
		in.send(unknown("version"))
	} else {
		in.send(val("version", version))
	}
	snap.Version = version
	in.note(gStatus, stErr)
	in.reportStatus(st, stErr)

	tc, tErr := c.tasks(ctx)
	in.note(gTasks, tErr)
	if tErr != nil {
		in.failGroup(gTasks, errCode(tErr))
	} else {
		in.send(val("tasks_pending", tc.Pending))
		in.send(val("tasks_failed", tc.Failed))
	}

	in.pollRemote(ctx)

	docs, _, dErr := c.latestDocuments(ctx, docsWindow)
	in.note(gDocs, dErr)
	if dErr != nil {
		in.failGroup(gDocs, errCode(dErr))
	} else {
		in.reportDocs(docs)
	}
	if ctx.Err() != nil {
		return
	}
	in.mu.Lock()
	in.snap = snap
	in.mu.Unlock()
}

func (in *instance) reportStats(s statistics) {
	in.send(num("documents", s.DocumentsTotal))
	if s.DocumentsInbox == nil {
		in.send(capState{key: "inbox", avail: pluginsdk.Unavailable, reason: text(in.locale, "reason.no_inbox")})
	} else {
		in.send(num("inbox", s.DocumentsInbox))
	}
	in.send(num("characters", s.CharacterCount))
	in.send(num("doc_types", s.DocumentTypeCount))
	in.send(num("correspondents", s.CorrespondentCount))
	in.send(num("tags", s.TagCount))
	in.send(num("storage_paths", s.StoragePathCount))
	in.send(num("asn", s.CurrentASN))
}

// level maps a component status of the server to ok, warning or error.
func level(s string) string {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "OK":
		return "ok"
	case "WARNING":
		return "warning"
	case "ERROR":
		return "error"
	}
	return ""
}

func gb(b int64) float64 { return math.Round(float64(b)/1e9*100) / 100 }

func (in *instance) reportStatus(s serverStatus, err error) {
	if err != nil {
		in.failGroup(gStatus, errCode(err))
		return
	}
	if s.Storage.Total != nil && s.Storage.Available != nil && *s.Storage.Total > 0 {
		t, a := *s.Storage.Total, *s.Storage.Available
		in.send(val("storage_free", gb(a)))
		in.send(val("storage_total", gb(t)))
		in.send(val("storage_used", math.Round(float64(t-a)/float64(t)*1000)/10))
	} else {
		for _, k := range []string{"storage_free", "storage_total", "storage_used"} {
			in.send(unknown(k))
		}
	}
	comps := []struct{ key, status string }{{"database", s.Database.Status}, {"redis", s.Tasks.Redis}, {"celery", s.Tasks.Celery},
		{"index", s.Tasks.Index}, {"classifier", s.Tasks.Classifier}}
	worst, seen := "ok", false
	for _, c := range comps {
		l := level(c.status)
		if l == "" {
			in.send(unknown(c.key))
			continue
		}
		seen = true
		in.send(val(c.key, l))
		if l == "error" || (l == "warning" && worst == "ok") {
			worst = l
		}
	}
	if seen {
		in.send(val("health", worst))
	} else {
		in.send(unknown("health"))
	}
}

func (in *instance) pollRemote(ctx context.Context) {
	in.mu.Lock()
	due := in.remoteAt.IsZero() || in.now().Sub(in.remoteAt) >= remoteEvery
	in.mu.Unlock()
	if due {
		r, err := in.client.remoteVersion(ctx)
		if ctx.Err() != nil {
			return
		}
		in.mu.Lock()
		in.remote, in.remoteE, in.remoteAt = r, err, in.now()
		in.mu.Unlock()
	}
	in.mu.Lock()
	r, err := in.remote, in.remoteE
	in.mu.Unlock()
	in.note(gRemote, ignoreDisabled(err))
	if err != nil {
		in.failGroup(gRemote, errCode(err))
		return
	}
	in.send(val("latest_version", strings.TrimPrefix(strings.TrimSpace(r.Version), "v")))
	in.send(capState{key: "update_available", avail: pluginsdk.Available, rep: map[string]any{"on": r.UpdateAvailable}})
}

// ignoreDisabled: a server with the update check switched off is a setting,
// not a failure worth a warning.
func ignoreDisabled(err error) error {
	if err != nil && errCode(err) == "disabled" {
		return nil
	}
	return err
}

// parseAdded reads the "added" value (date-time, or just a date in older versions).
func parseAdded(s string) (time.Time, bool) {
	for _, layout := range []string{time.RFC3339Nano, "2006-01-02T15:04:05", "2006-01-02"} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

// reportDocs reports the newest document and fires "new_document" for every
// document with a higher ID than the highest seen. The first list only sets
// the baseline, so a restart does not announce the whole archive.
func (in *instance) reportDocs(docs []docInfo) {
	in.send(capState{key: "new_document", avail: pluginsdk.Available})
	newest := -1
	for i, d := range docs {
		if newest < 0 || d.ID > docs[newest].ID {
			newest = i
		}
	}
	if newest < 0 {
		in.send(unknown("last_document"))
		in.send(unknown("last_document_added"))
		in.mu.Lock()
		in.baseline = true
		in.mu.Unlock()
		return
	}
	n := docs[newest]
	in.send(val("last_document", n.Title))
	if t, ok := parseAdded(n.Added); ok {
		in.send(val("last_document_added", t.Format(time.RFC3339)))
	} else {
		in.send(unknown("last_document_added"))
	}
	in.mu.Lock()
	base, last := in.baseline, in.lastDoc
	in.baseline = true
	if n.ID > in.lastDoc {
		in.lastDoc = n.ID
	}
	in.mu.Unlock()
	if !base {
		return
	}
	var fresh []docInfo
	for _, d := range docs {
		if d.ID > last {
			fresh = append(fresh, d)
		}
	}
	sort.Slice(fresh, func(i, j int) bool { return fresh[i].ID < fresh[j].ID })
	for _, d := range fresh {
		in.mu.Lock()
		in.seq = max(in.seq+1, in.now().UnixMilli())
		seq := in.seq
		in.mu.Unlock()
		st := map[string]any{"event": "new_document", "seq": seq, "id": d.ID, "title": d.Title}
		if t, ok := parseAdded(d.Added); ok {
			st["added"] = t.Format(time.RFC3339)
		}
		// Not through send: every occurrence counts.
		_ = in.out.StateWithReason(in.id+"/new_document", pluginsdk.Available, "", st)
	}
}

// run polls until ctx ends; every returns the current interval.
func (in *instance) run(ctx context.Context, every func() time.Duration) {
	for {
		in.poll(ctx)
		t := time.NewTimer(every())
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
	}
}

// stop ends the polling goroutine.
func (in *instance) stop() {
	in.mu.Lock()
	cancel := in.cancel
	in.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

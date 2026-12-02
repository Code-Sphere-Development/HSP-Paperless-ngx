// Command plugin-paperless shows the state of Paperless-ngx servers in
// HomeSphere: document counts, inbox, background tasks, storage, health,
// version and an event for every new document (see plugin/plugin.yaml).
package main

import (
	"context"
	"encoding/json"
	"os"
	"sync"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

const maxInstances = 20

type handler struct {
	mu        sync.Mutex
	out       sink
	ctx       context.Context
	locale    string
	cfg       config
	dataDir   string
	instances map[string]*instance // by device ID
	changeMu  sync.Mutex           // one add/remove at a time

	// Seams (zero values select the real ones).
	newClient func(base string, token string) (*apiClient, error)
	manual    bool // no polling goroutines: tests call poll themselves
}

func main() { pluginsdk.Run("paperless", &handler{}) }

func (h *handler) Start(ctx context.Context, c *pluginsdk.Client, raw json.RawMessage) error {
	h.mu.Lock()
	h.locale = c.Locale()
	if h.dataDir == "" {
		h.dataDir = os.Getenv(pluginsdk.EnvData)
	}
	h.mu.Unlock()
	return h.start(ctx, c, raw)
}

func (h *handler) start(ctx context.Context, out sink, raw json.RawMessage) error {
	cfg, err := parseConfig(raw)
	if err != nil {
		out.Logf("warn", "Paperless-ngx plugin configuration invalid: %v", err)
		cfg = config{PollSeconds: defaultPollSeconds}
	}
	h.mu.Lock()
	h.out, h.ctx, h.cfg = out, ctx, cfg
	h.instances = map[string]*instance{}
	h.mu.Unlock()
	recs, skipped, err := store{h.dataDir}.load()
	if err != nil {
		out.Logf("warn", "reading the stored Paperless-ngx servers failed: %v", err)
	}
	for _, s := range skipped {
		out.Logf("warn", "skipped a stored Paperless-ngx server, %s", s)
	}
	for _, r := range recs {
		if _, err := h.activate(r); err != nil {
			out.Logf("warn", "starting a Paperless-ngx server failed: %v", err)
		}
	}
	return nil
}

// ConfigChanged applies a new poll interval live; an invalid one is rejected.
func (h *handler) ConfigChanged(_ context.Context, raw json.RawMessage) error {
	cfg, err := parseConfig(raw)
	if err != nil {
		return err
	}
	h.mu.Lock()
	h.cfg = cfg
	h.mu.Unlock()
	return nil
}

func (h *handler) pollEvery() time.Duration {
	h.mu.Lock()
	defer h.mu.Unlock()
	return time.Duration(h.cfg.PollSeconds) * time.Second
}

func (h *handler) clientFor(base, token string) (*apiClient, error) {
	if h.newClient != nil {
		return h.newClient(base, token)
	}
	bases, err := normalizeBases(base)
	if err != nil || len(bases) == 0 {
		return nil, &apiError{"invalid_url"}
	}
	return newAPIClient(bases[0], token), nil
}

// activate reports the device of rec and starts polling it.
func (h *handler) activate(r record) (*instance, error) {
	cl, err := h.clientFor(r.URL, r.Token)
	if err != nil {
		return nil, err
	}
	h.mu.Lock()
	in := newInstance(r, h.out, h.locale, cl)
	if old := h.instances[in.id]; old != nil {
		old.stop()
	}
	h.instances[in.id] = in
	ctx, manual := h.ctx, h.manual
	h.mu.Unlock()
	if err := in.report(); err != nil {
		return in, err
	}
	if !manual {
		cctx, cancel := context.WithCancel(ctx)
		in.mu.Lock()
		in.cancel = cancel
		in.mu.Unlock()
		go in.run(cctx, h.pollEvery)
	}
	return in, nil
}

// Command: the plugin has nothing to control.
func (h *handler) Command(context.Context, string, string, map[string]any) error {
	return pluginsdk.Errorf("invalid_args", "the Paperless-ngx plugin has no controls")
}

func (h *handler) Snapshot(context.Context, string) ([]byte, string, error) {
	return nil, "", pluginsdk.Errorf("unsupported", "the Paperless-ngx plugin has no snapshots")
}

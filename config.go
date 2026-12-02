package main

import (
	"encoding/json"
	"fmt"
)

const (
	defaultPollSeconds = 60
	minPollSeconds     = 15
	maxPollSeconds     = 3600
)

// config is the plugin configuration (plugin/schema.json). The Paperless
// instances themselves are added in the UI and live in the data directory.
type config struct{ PollSeconds int }

func parseConfig(raw json.RawMessage) (config, error) {
	c := config{PollSeconds: defaultPollSeconds}
	if len(raw) == 0 || string(raw) == "null" {
		return c, nil
	}
	var in struct {
		PollSeconds *json.Number `json:"poll_seconds"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return c, fmt.Errorf("configuration is not a valid object: %w", err)
	}
	if in.PollSeconds != nil {
		n, err := in.PollSeconds.Int64()
		if err != nil || n < minPollSeconds || n > maxPollSeconds {
			return c, fmt.Errorf("poll_seconds must be an integer between %d and %d", minPollSeconds, maxPollSeconds)
		}
		c.PollSeconds = int(n)
	}
	return c, nil
}

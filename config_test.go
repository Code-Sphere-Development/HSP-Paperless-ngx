package main

import (
	"encoding/json"
	"testing"
)

func TestParseConfig(t *testing.T) {
	cases := []struct {
		in   string
		want int
		bad  bool
	}{
		{``, defaultPollSeconds, false}, {`null`, defaultPollSeconds, false}, {`{}`, defaultPollSeconds, false},
		{`{"poll_seconds":120}`, 120, false}, {`{"poll_seconds":15}`, 15, false}, {`{"poll_seconds":3600}`, 3600, false},
		{`{"poll_seconds":14}`, 0, true}, {`{"poll_seconds":3601}`, 0, true}, {`{"poll_seconds":"x"}`, 0, true}, {`{"poll_seconds":1.5}`, 0, true},
		{`[1]`, 0, true},
	}
	for _, c := range cases {
		got, err := parseConfig(json.RawMessage(c.in))
		if c.bad != (err != nil) || (!c.bad && got.PollSeconds != c.want) {
			t.Errorf("%q = %+v, %v", c.in, got, err)
		}
	}
}

func TestConfigChangedLive(t *testing.T) {
	h, _ := testHandler(t)
	if err := h.ConfigChanged(nil, json.RawMessage(`{"poll_seconds":300}`)); err != nil || h.pollEvery().Seconds() != 300 {
		t.Errorf("%v %v", err, h.pollEvery())
	}
	if err := h.ConfigChanged(nil, json.RawMessage(`{"poll_seconds":1}`)); err == nil || h.pollEvery().Seconds() != 300 {
		t.Error("invalid configuration must be rejected and the old one kept")
	}
}

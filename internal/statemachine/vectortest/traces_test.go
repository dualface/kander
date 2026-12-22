package vectortest

import (
	"strings"
	"testing"
)

const counterTraces = `{"machine":"counter","params":[{"limit":1},{"limit":2}],"traces":2}
{"params":0,"trace":0,"step":0,"state":{"n":0},"event":{"event":"inc","args":{}},"accepted":true,"next":{"n":1},"queries":{"zero":true}}
{"params":0,"trace":0,"step":1,"state":{"n":1},"event":{"event":"inc","args":{}},"accepted":false,"next":{"n":1},"queries":{"zero":false}}
{"params":0,"trace":1,"step":0,"state":{"n":0},"event":{"event":"reset","args":{}},"accepted":false,"next":{"n":0},"queries":{"zero":true}}
{"params":1,"trace":0,"step":0,"state":{"n":0},"event":{"event":"inc","args":{}},"accepted":true,"next":{"n":1},"queries":{"zero":true}}
{"params":1,"trace":0,"step":1,"state":{"n":1},"event":{"event":"inc","args":{}},"accepted":true,"next":{"n":2},"queries":{"zero":false}}
{"params":1,"trace":1,"step":0,"state":{"n":0},"event":{"event":"reset","args":{}},"accepted":false,"next":{"n":0},"queries":{"zero":true}}
`

func twoLimitMachine() Machine[counterParams, uint64, counterEvent] {
	m := counterMachine()
	m.Params = []counterParams{{limit: 1}, {limit: 2}}
	return m
}

func TestCheckTracesReplaysEveryParameterSet(t *testing.T) {
	steps, err := CheckTraces(strings.NewReader(counterTraces), twoLimitMachine())
	if err != nil {
		t.Fatal(err)
	}
	if steps != 6 {
		t.Fatalf("steps = %d, want 6", steps)
	}
}

func TestCheckTracesRejectsMismatches(t *testing.T) {
	lines := strings.SplitAfter(counterTraces, "\n")
	cases := []struct {
		name, data, want string
	}{
		{"empty", "", "trace header"},
		{"missing parameter set", strings.Join(lines[:4], ""), "traces end at parameters 0"},
		{"missing last trace", strings.Join(lines[:6], ""), "traces end at parameters 1 trace 0"},
		{"skipped trace", strings.Join(lines[:3], "") + strings.Join(lines[4:], ""), "invalid trace start"},
		{"repeated parameter set", counterTraces + strings.Join(lines[4:], ""), "invalid trace start"},
		{"headless trace", lines[0] + lines[2], "precondition mismatch"},
		{"wrong parameters", strings.Replace(counterTraces, `{"limit":2}`, `{"limit":3}`, 1), "trace parameters at 1"},
		{"accepted", strings.Replace(counterTraces, `"accepted":false,"next":{"n":1}`, `"accepted":true,"next":{"n":1}`, 1), "parameters 0 trace 0 step 1"},
		{"next", strings.Replace(counterTraces, `"next":{"n":2}`, `"next":{"n":3}`, 1), "parameters 1 trace 0 step 1"},
		{"queries", strings.Replace(counterTraces, `"queries":{"zero":false}`, `"queries":{"zero":true}`, 1), "precondition mismatch"},
		{"event", strings.Replace(counterTraces, `"event":"reset"`, `"event":"clear"`, 1), "missing from alphabet"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := CheckTraces(strings.NewReader(tc.data), twoLimitMachine())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

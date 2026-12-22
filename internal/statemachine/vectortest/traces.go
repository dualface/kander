package vectortest

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"testing"
)

func ReplayTraces[P, S, E any](t testing.TB, path string, m Machine[P, S, E]) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := CheckTraces(f, m); err != nil {
		t.Fatal(err)
	}
}

func CheckTraces[P, S, E any](r io.Reader, m Machine[P, S, E]) (int, error) {
	scan := bufio.NewScanner(r)
	scan.Buffer(nil, maxLineBytes)
	var h struct {
		Machine string
		Params  []json.RawMessage
		Traces  int
	}
	if !scan.Scan() || json.Unmarshal(scan.Bytes(), &h) != nil || h.Machine != m.Name || h.Traces < 1 || len(h.Params) == 0 || len(h.Params) != len(m.Params) {
		return 0, fmt.Errorf("invalid %s trace header", m.Name)
	}
	events := map[string]E{}
	for _, e := range m.Events {
		events[m.EncodeEvent(e)] = e
	}
	for i, p := range m.Params {
		if m.EncodeParams(p) != string(h.Params[i]) {
			return 0, fmt.Errorf("unexpected trace parameters at %d", i)
		}
	}
	var state S
	trace, step, pi, steps := h.Traces-1, 0, -1, 0
	for scan.Scan() {
		var row struct {
			Params, Trace, Step         int
			State, Event, Next, Queries json.RawMessage
			Accepted                    bool
		}
		if err := json.Unmarshal(scan.Bytes(), &row); err != nil {
			return steps, err
		}
		if row.Step == 0 {
			nextParams, nextTrace := pi, trace+1
			if nextTrace == h.Traces {
				nextParams, nextTrace = pi+1, 0
			}
			if row.Params != nextParams || row.Trace != nextTrace || nextParams >= len(m.Params) {
				return steps, fmt.Errorf("invalid trace start: %s", scan.Bytes())
			}
			pi, trace, step = nextParams, nextTrace, 0
			state = m.Initial(m.Params[pi])
		}
		if pi < 0 || row.Trace != trace || row.Params != pi || row.Step != step || m.EncodeState(state) != string(row.State) || m.EncodeQueries(state, m.Params[pi]) != string(row.Queries) {
			return steps, fmt.Errorf("trace precondition mismatch: %s", scan.Bytes())
		}
		ev, ok := events[string(row.Event)]
		if !ok {
			return steps, fmt.Errorf("trace event missing from alphabet: %s", row.Event)
		}
		next, accepted := m.Step(state, ev, m.Params[pi])
		if accepted != row.Accepted || m.EncodeState(next) != string(row.Next) {
			return steps, fmt.Errorf("parameters %d trace %d step %d got (%s, %v), want (%s, %v)", pi, trace, step, m.EncodeState(next), accepted, row.Next, row.Accepted)
		}
		state = next
		step++
		steps++
	}
	if err := scan.Err(); err != nil {
		return steps, err
	}
	if pi != len(m.Params)-1 || trace != h.Traces-1 {
		return steps, fmt.Errorf("traces end at parameters %d trace %d, want parameters %d trace %d", pi, trace, len(m.Params)-1, h.Traces-1)
	}
	return steps, nil
}

package vectortest

import (
	"bufio"
	"encoding/json"
	"os"
	"testing"
)

// ReplayTraces checks long Lean paths without enumerating every possible
// event sequence at their depth. Events come from the machine's alphabet.
func ReplayTraces[P, S, E any](t testing.TB, path string, m Machine[P, S, E]) {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	scan := bufio.NewScanner(f)
	scan.Buffer(nil, maxLineBytes)
	var h struct {
		Machine string
		Params  []json.RawMessage
		Traces  int
	}
	if !scan.Scan() || json.Unmarshal(scan.Bytes(), &h) != nil || h.Machine != m.Name || h.Traces < 1 || len(h.Params) != len(m.Params) {
		t.Fatalf("invalid %s trace header", m.Name)
	}
	events := map[string]E{}
	for _, e := range m.Events {
		events[m.EncodeEvent(e)] = e
	}
	for i, p := range m.Params {
		if m.EncodeParams(p) != string(h.Params[i]) {
			t.Fatalf("unexpected trace parameters at %d", i)
		}
	}
	var state S
	trace, step, pi := -1, 0, -1
	for scan.Scan() {
		var row struct {
			Params, Trace, Step         int
			State, Event, Next, Queries json.RawMessage
			Accepted                    bool
		}
		if err := json.Unmarshal(scan.Bytes(), &row); err != nil {
			t.Fatal(err)
		}
		if row.Step == 0 {
			if row.Trace != trace+1 || row.Params < 0 || row.Params >= len(m.Params) {
				t.Fatalf("invalid trace start: %s", scan.Bytes())
			}
			trace, step, pi = row.Trace, 0, row.Params
			state = m.Initial(m.Params[pi])
		}
		if pi < 0 || row.Trace != trace || row.Params != pi || row.Step != step || m.EncodeState(state) != string(row.State) || m.EncodeQueries(state, m.Params[pi]) != string(row.Queries) {
			t.Fatalf("trace precondition mismatch: %s", scan.Bytes())
		}
		ev, ok := events[string(row.Event)]
		if !ok {
			t.Fatalf("trace event missing from alphabet: %s", row.Event)
		}
		next, accepted := m.Step(state, ev, m.Params[pi])
		if accepted != row.Accepted || m.EncodeState(next) != string(row.Next) {
			t.Fatalf("trace %d step %d got (%s, %v), want (%s, %v)", trace, step, m.EncodeState(next), accepted, row.Next, row.Accepted)
		}
		state = next
		step++
	}
	if err := scan.Err(); err != nil {
		t.Fatal(err)
	}
	if trace+1 != h.Traces {
		t.Fatalf("found %d traces, want %d", trace+1, h.Traces)
	}
}

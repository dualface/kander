package reviewdisposition

import (
	"testing"

	"github.com/dualface/kander/v2/internal/statemachine/vectortest"
)

func TestRecoveryTraces(t *testing.T) {
	vectortest.ReplayTraces(t, "testdata/traces.jsonl", vectortest.Machine[Params, State, Event]{
		Name: "reviewdisposition", Params: vectorParams, Events: append(vectorEvents[:len(vectorEvents):len(vectorEvents)], traceEvents...), Initial: Initial, Step: Step,
		EncodeParams: encodeParams, EncodeState: encodeState, EncodeEvent: encodeEvent, EncodeQueries: encodeQueries,
	})
}

package eventcmd

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
)

func TestHandoffNoticeInTail(t *testing.T) {
	ev := api.Event{Type: api.EventTypeHandoffFinished, TaskID: "member", Data: json.RawMessage(`{"summary":"v2 · 1/2 · cleanup_unconfirmed\nrecover","report_command":"kander start report tail"}`)}
	line := formatTailLine(ev)
	if !strings.Contains(line, "v2 · 1/2") || !strings.Contains(line, "kander start report tail") || strings.Contains(line, "\n") {
		t.Fatal(line)
	}
	ev.Type = api.EventTypeHandoffRecorded
	if strings.Contains(formatTailLine(ev), "start report") {
		t.Fatal("unrelated event rendered a report")
	}
}

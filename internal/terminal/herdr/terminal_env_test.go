package herdr

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/terminal/terminaltest"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestMain(m *testing.M) {
	terminaltest.ClearEnv()
	os.Exit(m.Run())
}

func TestPaneFocusSocket(t *testing.T) {
	for _, tc := range []struct {
		name, response string
		ok             bool
	}{
		{"ok", `{"id":"kander-focus","result":{"type":"pane_info","pane":{"pane_id":"w1:p3"}}}`, true},
		{"rejected", `{"id":"kander-focus","error":{"code":"pane_not_found"}}`, false},
		{"wrong-id", `{"id":"other","result":{"type":"pane_info","pane":{"pane_id":"w1:p3"}}}`, false},
		{"wrong-pane", `{"id":"kander-focus","result":{"type":"pane_info","pane":{"pane_id":"w1:p9"}}}`, false},
		{"invalid", "invalid", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, server := net.Pipe()
			defer client.Close()
			requests := make(chan map[string]any, 1)
			go func() {
				defer server.Close()
				var request map[string]any
				_ = json.NewDecoder(server).Decode(&request)
				requests <- request
				_, _ = server.Write([]byte(tc.response + "\n"))
			}()
			err := sendPaneFocus(context.Background(), client, "w1:p3")
			testassert.Eq(t, (err == nil), tc.ok, "error=%v", err)
			request := <-requests
			testassert.False(t, request["method"] != "pane.focus" || request["params"].(map[string]any)["pane_id"] != "w1:p3", "request=%v", request)
		})
	}
}

func TestPaneFocusCancellation(t *testing.T) {
	client, server := net.Pipe()
	defer client.Close()
	defer server.Close()
	ctx, cancel := context.WithCancel(context.Background())
	finished := make(chan error, 1)
	go func() { finished <- sendPaneFocus(ctx, client, "p3") }()
	cancel()
	select {
	case err := <-finished:
		testassert.Err(t, err, "cancellation succeeded")
	case <-time.After(time.Second):
		t.Fatal("socket did not cancel")
	}
	testassert.Err(t, focusPane(context.Background(), "", "p3"), "missing socket succeeded")
}

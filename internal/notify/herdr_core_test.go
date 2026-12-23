package notify

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/internal/board"
	"github.com/dualface/kander/internal/config"
	"github.com/dualface/kander/internal/launch"
	"github.com/dualface/kander/internal/liveness"
	"github.com/dualface/kander/internal/terminal"
	"github.com/dualface/kander/internal/terminal/builtin"
)

func writeFakeHCStatus(t *testing.T, fakeBin, status string) string {
	t.Helper()
	program := filepath.Join(fakeBin, "hc")
	body := `{"address":"t8","labels":{"kander.session":"s1"},"state":"live","status":` + status + `}`
	if err := os.WriteFile(program, []byte("#!/bin/sh\nprintf '%s\\n' '"+body+"'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return program
}

func TestHerdrCoreNotifyProbeWaitsForProgramStatus(t *testing.T) {
	_, fakeBin := setupBoard(t)
	backend, ok := terminal.Lookup(builtin.HerdrCore)
	if !ok {
		t.Fatal("herdr-core is not registered")
	}
	session := liveness.TaskSession{Agent: "claude", Reference: "s1"}
	for status, want := range map[string]string{
		"null":                                  "busy",
		`{"app":"codex","state":"idle"}`:        "stale",
		`{"app":"claude-code","state":"idle"}`:  "ready",
		`{"app":"claude-code","state":"error"}`: "busy",
	} {
		program := writeFakeHCStatus(t, fakeBin, status)
		if got := AgentNotifyProbe(backend, program, "t8", session, 0); got.State != want {
			t.Fatalf("status %s: probe=%+v, want %s", status, got, want)
		}
	}
}

func TestHerdrCoreNotifyUnreportedAgentByMarker(t *testing.T) {
	_, fakeBin := setupBoard(t)
	backend, ok := terminal.Lookup(builtin.HerdrCore)
	if !ok {
		t.Fatal("herdr-core is not registered")
	}
	for _, tc := range []struct {
		status, reference, want string
		target                  bool
	}{
		{"null", "s1", "ready", true},
		{"null", "other", "stale", false},
		{"null", "", "uncertain", false},
		{`{"app":"claude-code","state":"idle"}`, "s1", "stale", false},
	} {
		program := writeFakeHCStatus(t, fakeBin, tc.status)
		session := liveness.TaskSession{Agent: "cursor", Reference: tc.reference}
		if got := AgentNotifyProbe(backend, program, "t8", session, 0); got.State != tc.want {
			t.Fatalf("status %s reference %q: probe=%+v, want %s", tc.status, tc.reference, got, tc.want)
		}
		if _, err := AgentNotifyTarget(backend, program, "t8", session); (err == nil) != tc.target {
			t.Fatalf("status %s reference %q: target err=%v, want accepted %v", tc.status, tc.reference, err, tc.target)
		}
	}
}

func TestHerdrCoreDispatchTargetUnreportedAgent(t *testing.T) {
	_, fakeBin := setupBoard(t)
	writeFakeHCStatus(t, fakeBin, "null")
	card := "# Task\n\n- SESSION: cursor s1\n- WINDOW: herdr-core:t8\n"
	target, busy, err := dispatchTarget(t.Context(), "herdr-core:t8", "", "20261223-test-task", card)
	if err != nil || busy || target.PaneID != "t8" || target.Window != "herdr-core:t8" {
		t.Fatalf("target=%+v busy=%v err=%v", target, busy, err)
	}
	mismatch := "# Task\n\n- SESSION: cursor other\n- WINDOW: herdr-core:t8\n"
	if _, _, err := dispatchTarget(t.Context(), "herdr-core:t8", "", "20261223-test-task", mismatch); err == nil {
		t.Fatal("mismatched session marker passed dispatchTarget")
	}
	writeFakeHCStatus(t, fakeBin, `{"app":"claude-code","state":"idle"}`)
	if _, _, err := dispatchTarget(t.Context(), "herdr-core:t8", "", "20261223-test-task", card); err == nil {
		t.Fatal("other reporting app passed dispatchTarget for unreported agent")
	}
}

func TestOverrideBackendPrefersTheWindowBackend(t *testing.T) {
	core, _, _ := terminal.ParseWindow("herdr-core:t8")
	if got, ok := overrideBackend(core, true); !ok || got.Name() != builtin.HerdrCore {
		t.Fatalf("herdr-core window: %v %v", got, ok)
	}
	tmux, _, _ := terminal.ParseWindow("tmux:$1:@1:%1")
	for _, tc := range []struct {
		backend terminal.Backend
		parsed  bool
	}{{tmux, true}, {nil, false}} {
		if got, ok := overrideBackend(tc.backend, tc.parsed); !ok || got.Name() != builtin.Herdr {
			t.Fatalf("fallback: %v %v", got, ok)
		}
	}
}

func TestNotifyRefusesUnknownAgentRecoveryBeforeDispatch(t *testing.T) {
	root, _ := setupBoard(t)
	cfg, err := config.Load(false)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Launcher = "herdr-core"
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	taskID, path := makeReview(t, root, "pstatus-notify")
	setExecutionFields(t, path, "futurecli session-1", "herdr:w1:t9:w1:p9")
	t.Setenv("KANBAN_HERDR_STALE_PANE", "w1:p9")
	t.Setenv("KANBAN_HERDR_LIST_JSON", `{"id":"cli:pane:list","result":{"type":"pane_list","panes":[]}}`)
	before, err := board.ReadSnapshot(root, taskID)
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = capture(t, func() error {
		return commandNotify(root, taskID, "sync", "", "", true, 61, launch.DispatchOptions{Kind: "sync", Base: strings.Repeat("a", 40)})
	})
	if err == nil || !strings.Contains(err.Error(), "futurecli") {
		t.Fatalf("err=%v", err)
	}
	after, err := board.ReadSnapshot(root, taskID)
	if err != nil || after.Revision != before.Revision || board.MetadataFrom(after.Text, "DISPATCH_ID") != "" {
		t.Fatalf("dispatch written before the refusal: %v\n%s", err, after.Text)
	}
}

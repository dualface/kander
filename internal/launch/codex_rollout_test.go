package launch

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/internal/config"
	"github.com/dualface/kander/internal/process"
)

func insertCodexContext(t *testing.T, path string, records string) {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	head, prompt, ok := bytes.Cut(body, []byte("\n"))
	if !ok {
		t.Fatal("missing rollout header")
	}
	if err := os.WriteFile(path, []byte(string(head)+"\n"+records+string(prompt)), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestCodexLargeStartupContext(t *testing.T) {
	const event = `{"type":"event_msg","payload":{"type":"task_started"}}` + "\n"
	const task = "task-1"
	for name, records := range map[string]string{
		"many records": strings.Repeat(event, 80),
		"large context": event + `{"type":"response_item","payload":{"type":"additional_tools","role":"developer"}}
{"type":"response_item","payload":{"type":"message","role":"developer","content":[{"type":"input_text","text":"` + strings.Repeat("x", 1<<20) + `"}]}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<environment_context>"}]}}
{"type":"world_state","payload":{}}
{"type":"turn_context","payload":{}}
{"type":"event_msg","payload":{"type":"thread_settings_applied"}}
`,
	} {
		t.Run(name, func(t *testing.T) {
			_, cwd := codexScanFixture(t)
			start := time.Now()
			file := codexRolloutAt(t, task, "own", "own-session", "Execute Kanban task task-1; full instructions", start)
			insertCodexContext(t, file.Path, records)
			id, err := discoverNewCodexSession(task, start, cwd, time.Second)
			if err != nil || id != "own-session" {
				t.Fatalf("id=%q err=%v", id, err)
			}
			resolved, err := findCodexSession(t.Context(), task)
			if err != nil || resolved != id {
				t.Fatalf("lookup=%q err=%v", resolved, err)
			}
			ids, err := (codexSessionProvider{}).AdoptCandidates(task, start, cwd)
			if err != nil || len(ids) != 1 || ids[0] != id {
				t.Fatalf("adoption=%v err=%v", ids, err)
			}
			proof, err := proveOpenSession(t.Context(), process.ProcessFiles{Identity: "pid", Files: []process.OpenFile{file}}, task, id, cwd)
			if err != nil || proof.reference != id {
				t.Fatalf("proof=%q err=%v", proof.reference, err)
			}
		})
	}
}

func TestCodexDiscoveryReasons(t *testing.T) {
	freezeClock(t)
	_, cwd := codexScanFixture(t)
	start := nowFn()
	const task = "task-1"
	check := func(key string, args ...any) {
		t.Helper()
		id, err := discoverNewCodexSession(task, start, cwd, time.Second)
		if id != "" || err == nil || err.Error() != config.Text(key, args...) {
			t.Fatalf("want %s, got id=%q err=%v", key, id, err)
		}
	}
	foreign := t.TempDir()
	old := codexRolloutAt(t, task, "old", "old", "", start.Add(-time.Minute))
	rewriteRolloutDirectory(t, old, foreign)
	check("launch.the_newly_started_codex_session_has_not_appeared_yet")
	other := codexRolloutAt(t, task, "foreign", "foreign", "", start)
	rewriteRolloutDirectory(t, other, foreign)
	check("launch.codex_rollout_directory_mismatch")
	codexRolloutAt(t, task, "unrelated", "unrelated", "mention Execute Kanban task task-1; private text", start)
	check("launch.codex_rollout_prompt_mismatch")
	limit := codexRolloutAt(t, task, "large", "large", "", start)
	insertCodexContext(t, limit.Path, strings.Repeat("{\"type\":\"world_state\"}\n", codexMaxRecords))
	check("launch.codex_rollout_limit", codexMaxBytes>>20, codexMaxRecords)
	codexRolloutAt(t, task, "own", "own", "", start)
	id, err := discoverNewCodexSession(task, start, cwd, time.Second)
	if err != nil || id != "own" {
		t.Fatalf("id=%q err=%v", id, err)
	}
}

func TestCodexPartialRollout(t *testing.T) {
	root, cwd := codexScanFixture(t)
	start := time.Now()
	file := codexRolloutAt(t, "task", "partial", "partial", "", start)
	body, err := os.ReadFile(file.Path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Truncate(file.Path, int64(len(body)-5)); err != nil {
		t.Fatal(err)
	}
	scan := newCodexRolloutScan(root, codexPromptPrefixes("task"), start, cwd)
	if ids, err := scan.candidates(t.Context(), start); err != nil || len(ids) != 0 {
		t.Fatalf("incomplete=%v err=%v", ids, err)
	}
	if err := os.WriteFile(file.Path, body, 0600); err != nil {
		t.Fatal(err)
	}
	if ids, err := scan.candidates(t.Context(), start); err != nil || len(ids) != 1 || ids[0] != "partial" {
		t.Fatalf("complete=%v err=%v", ids, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := scan.candidates(ctx, start); !errors.Is(err, context.Canceled) {
		t.Fatalf("err=%v", err)
	}
}

func TestCodexByteBudget(t *testing.T) {
	root, cwd := codexScanFixture(t)
	start := time.Now()
	file := codexRolloutAt(t, "task", "large", "large", "", start)
	insertCodexContext(t, file.Path, `{"type":"world_state","payload":{"context":"`+strings.Repeat("x", codexMaxBytes)+`"}}`+"\n")
	scan := codexScanner{newCodexRolloutScan(root, codexPromptPrefixes("task"), start, cwd)}
	expired, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	for _, ctx := range []context.Context{t.Context(), t.Context(), expired} {
		ids, err := scan.Candidates(ctx)
		if len(ids) != 0 || err == nil || err.Error() != config.Text("launch.codex_rollout_limit", codexMaxBytes>>20, codexMaxRecords) {
			t.Fatalf("ids=%v err=%v", ids, err)
		}
	}
	if scan.opened != 1 {
		t.Fatalf("opened %d times", scan.opened)
	}
}

func TestCodexExtendedScanExcludesLaterConversation(t *testing.T) {
	root, cwd := codexScanFixture(t)
	start := time.Now()
	file := codexRolloutAt(t, "task", "unrelated", "unrelated", "", start)
	insertCodexContext(t, file.Path, `{"type":"response_item","payload":{"type":"message","role":"assistant"}}`+"\n"+strings.Repeat("{\"type\":\"world_state\"}\n", 80))
	scan := newCodexRolloutScan(root, codexPromptPrefixes("task"), start, cwd)
	if ids, err := scan.candidates(t.Context(), start); err != nil || len(ids) != 0 {
		t.Fatalf("launch=%v err=%v", ids, err)
	}
	if ids, err := codexSessionsForTask(t.Context(), "task"); err != nil || len(ids) != 0 {
		t.Fatalf("lookup=%v err=%v", ids, err)
	}
}

type deadlineAfterRolloutLimit struct {
	context.Context
	scan *codexRolloutScan
}

func (c deadlineAfterRolloutLimit) Err() error {
	if c.scan.reason == rolloutLimit {
		return context.DeadlineExceeded
	}
	return c.Context.Err()
}

func TestCodexDeadlineAfterNewLimit(t *testing.T) {
	root, cwd := codexScanFixture(t)
	start := time.Now()
	file := codexRolloutAt(t, "task", "first", "first", "unrelated", start)
	scan := codexScanner{newCodexRolloutScan(root, codexPromptPrefixes("task"), start, cwd)}
	if _, err := scan.Candidates(t.Context()); err == nil || err.Error() != config.Text("launch.codex_rollout_prompt_mismatch") {
		t.Fatalf("initial scan: %v", err)
	}
	insertCodexContext(t, file.Path, strings.Repeat("{\"type\":\"world_state\"}\n", codexMaxRecords))
	codexRolloutAt(t, "task", "second", "second", "", start)
	ctx := deadlineAfterRolloutLimit{t.Context(), scan.codexRolloutScan}
	ids, err := scan.Candidates(ctx)
	if len(ids) != 0 || err == nil || err.Error() != config.Text("launch.codex_rollout_limit", codexMaxBytes>>20, codexMaxRecords) {
		t.Fatalf("ids=%v err=%v", ids, err)
	}
	if ids, err := scan.Candidates(t.Context()); err != nil || len(ids) != 1 || ids[0] != "second" {
		t.Fatalf("retry=%v err=%v", ids, err)
	}
}

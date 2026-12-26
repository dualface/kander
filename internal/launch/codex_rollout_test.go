package launch

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/config"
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
	if err := os.WriteFile(path, []byte(string(head)+"\n"+records+string(prompt)), 0o600); err != nil {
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
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"# AGENTS.md instructions\n\n<INSTRUCTIONS>\nUse global rules.\n</INSTRUCTIONS>"}]}}
{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<environment_context>\n<cwd>/work</cwd>\n</environment_context>"}]}}
{"type":"world_state","payload":{}}
{"type":"turn_context","payload":{}}
{"type":"event_msg","payload":{"type":"thread_settings_applied"}}
`,
	} {
		t.Run(name, func(t *testing.T) {
			freezeClock(t)
			_, cwd := codexScanFixture(t)
			start := nowFn()
			file := codexRolloutAt(t, task, "own", "own-session", "Execute Kanban task task-1; full instructions", start)
			insertCodexContext(t, file.Path, records)
			body, err := os.ReadFile(file.Path)
			if err != nil {
				t.Fatal(err)
			}
			if name == "many records" && len(body) >= 1<<20 {
				t.Fatalf("expected file smaller than 1 MiB, got %d", len(body))
			}
			if name == "large context" && bytes.Index(body, []byte("Execute Kanban task task-1")) <= 1<<20 {
				t.Fatalf("expected prompt after 1 MiB")
			}
			id, err := discoverNewCodexSession(task, start, cwd, time.Second)
			if err != nil || id != "own-session" {
				t.Fatalf("discovery id=%q err=%v", id, err)
			}
			scan, err := (codexSessionProvider{}).AdoptionScan(task, cwd, "", start)
			if err != nil {
				t.Fatalf("AdoptionScan: %v", err)
			}
			ids, err := scan.Candidates(t.Context())
			if err != nil || len(ids) != 1 || ids[0] != id {
				t.Fatalf("adoption=%v err=%v", ids, err)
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
		if strings.Contains(err.Error(), "private text") {
			t.Fatalf("diagnostic leaked session content: %v", err)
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

func TestCodexDiscoveryContinuesPollingAfterInterimReason(t *testing.T) {
	root, cwd := codexScanFixture(t)
	origin := time.Now()
	var extra time.Duration
	previousNow, previousSleep := nowFn, sleepFn
	t.Cleanup(func() { nowFn, sleepFn = previousNow, previousSleep })
	nowFn = func() time.Time { return origin.Add(extra) }
	const task = "task-1"
	codexRolloutAt(t, task, "unrelated", "unrelated", "not the task prompt", origin)
	polls := 0
	sleepFn = func(d time.Duration) {
		polls++
		extra += d
		if polls == 1 {
			codexRolloutAt(t, task, "own", "own-session", "", origin)
		}
	}
	scan := codexScanner{newCodexRolloutScan(root, codexPromptPrefixes(task), origin, cwd)}
	id, err := waitForSessionCandidates(scan, time.Second, 100*time.Millisecond, (codexSessionProvider{}).Failures())
	if err != nil || id != "own-session" {
		t.Fatalf("id=%q err=%v polls=%d", id, err, polls)
	}
	if polls != 1 {
		t.Fatalf("expected match on second poll, polls=%d", polls)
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
	if _, settled := scan.settled[file.Path]; settled {
		t.Fatalf("incomplete rollout must not be permanently settled")
	}
	if err := os.WriteFile(file.Path, body, 0o600); err != nil {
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

func TestCodexPartialTrailingRecordAfterPrompt(t *testing.T) {
	root, cwd := codexScanFixture(t)
	start := time.Now()
	file := codexRolloutAt(t, "task", "trailing", "trailing-session", "", start)
	insertCodexContext(t, file.Path, `{"type":"response_item","payload":{"type":"message","role":"developer","content":[{"type":"input_text","text":"`+strings.Repeat("x", 2<<20)+`"}]}}`+"\n")
	completeBody, err := os.ReadFile(file.Path)
	if err != nil {
		t.Fatal(err)
	}
	incompleteBody := append(append([]byte{}, completeBody...), []byte(`{"type":"turn_context"`)...)
	if err := os.WriteFile(file.Path, incompleteBody, 0o600); err != nil {
		t.Fatal(err)
	}
	scan := newCodexRolloutScan(root, codexPromptPrefixes("task"), start, cwd)
	if ids, err := scan.candidates(t.Context(), start); err != nil || len(ids) != 0 {
		t.Fatalf("incomplete tail=%v err=%v", ids, err)
	}
	if _, settled := scan.settled[file.Path]; settled {
		t.Fatalf("rollout with incomplete trailing record must not be permanently settled")
	}
	if err := os.WriteFile(file.Path, append(incompleteBody, []byte("}\n")...), 0o600); err != nil {
		t.Fatal(err)
	}
	if ids, err := scan.candidates(t.Context(), start); err != nil || len(ids) != 1 || ids[0] != "trailing-session" {
		t.Fatalf("completed tail=%v err=%v", ids, err)
	}
	largeTail := append(append([]byte{}, completeBody...), []byte(`{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"`+strings.Repeat("y", codexMaxBytes)+`"}]}}`+"\n")...)
	if err := os.WriteFile(file.Path, largeTail, 0o600); err != nil {
		t.Fatal(err)
	}
	adopt, err := (codexSessionProvider{}).AdoptionScan("task", cwd, "", start)
	if err != nil {
		t.Fatalf("AdoptionScan: %v", err)
	}
	if ids, err := adopt.Candidates(t.Context()); err != nil || len(ids) != 1 || ids[0] != "trailing-session" {
		t.Fatalf("large valid tail=%v err=%v", ids, err)
	}
}

func TestCodexAssistantCapsPostPromptTailAtLegacyWindow(t *testing.T) {
	freezeClock(t)
	_, cwd := codexScanFixture(t)
	start := nowFn()
	const task = "task-1"
	file := codexRolloutAt(t, task, "responded", "responded-session", "", start)
	base, err := os.ReadFile(file.Path)
	if err != nil {
		t.Fatal(err)
	}
	var tail strings.Builder
	tail.WriteString(`{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}}` + "\n")
	tail.WriteString(strings.Repeat(`{"type":"world_state"}`+"\n", codexLegacyRecords-3))
	tail.WriteString(`{"type":"turn_context"`)
	if err := os.WriteFile(file.Path, append(base, []byte(tail.String())...), 0o600); err != nil {
		t.Fatal(err)
	}
	id, err := discoverNewCodexSession(task, start, cwd, time.Second)
	if err != nil || id != "responded-session" {
		t.Fatalf("discovery id=%q err=%v", id, err)
	}
	adopt, err := (codexSessionProvider{}).AdoptionScan(task, cwd, "", start)
	if err != nil {
		t.Fatalf("AdoptionScan: %v", err)
	}
	if ids, err := adopt.Candidates(t.Context()); err != nil || len(ids) != 1 || ids[0] != "responded-session" {
		t.Fatalf("adoption=%v err=%v", ids, err)
	}
	raw, err := os.ReadFile(file.Path)
	if err != nil {
		t.Fatal(err)
	}
	stream := newRolloutStream(bytes.NewReader(raw))
	for {
		var record rolloutRecord
		if !stream.next(t.Context(), &record) {
			break
		}
	}
	if stream.count != codexLegacyRecords || stream.incomplete {
		t.Fatalf("count=%d incomplete=%t, want %d and false", stream.count, stream.incomplete, codexLegacyRecords)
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
	for name, prefix := range map[string]string{
		"assistant before legacy cap": `{"type":"response_item","payload":{"type":"message","role":"assistant"}}` + "\n" + strings.Repeat("{\"type\":\"world_state\"}\n", 80),
		"assistant after legacy cap":  strings.Repeat("{\"type\":\"world_state\"}\n", 70) + `{"type":"response_item","payload":{"type":"message","role":"assistant"}}` + "\n",
		"assistant before prompt within 64 after 1 MiB": `{"type":"response_item","payload":{"type":"message","role":"developer","content":[{"type":"input_text","text":"` + strings.Repeat("x", (1<<20)+1024) + `"}]}}` + "\n" +
			`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"unrelated initial message"}]}}` + "\n" +
			`{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"reply"}]}}` + "\n",
	} {
		t.Run(name, func(t *testing.T) {
			root, cwd := codexScanFixture(t)
			start := time.Now()
			file := codexRolloutAt(t, "task", "unrelated", "unrelated", "", start)
			insertCodexContext(t, file.Path, prefix)
			scan := newCodexRolloutScan(root, codexPromptPrefixes("task"), start, cwd)
			if ids, err := scan.candidates(t.Context(), start); err != nil || len(ids) != 0 {
				t.Fatalf("launch=%v err=%v", ids, err)
			}
			adopt, err := (codexSessionProvider{}).AdoptionScan("task", cwd, "", start)
			if err != nil {
				t.Fatalf("AdoptionScan: %v", err)
			}
			if ids, err := adopt.Candidates(t.Context()); err != nil || len(ids) != 0 {
				t.Fatalf("adoption=%v err=%v", ids, err)
			}
		})
	}
}

func TestCodexAdoptionStopsAtFirstUserMessageWithExpandedLimits(t *testing.T) {
	_, cwd := codexScanFixture(t)
	start := time.Now()
	const task = "task-1"
	file := codexRolloutAt(t, task, "later", "later-session", "", start)
	prefix := `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<environment_context>\n<cwd>/work</cwd>\n</environment_context>"}]}}` + "\n" +
		`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"Unrelated first user prompt"}]}}` + "\n" +
		strings.Repeat(`{"type":"world_state"}`+"\n", 80)
	insertCodexContext(t, file.Path, prefix)
	adopt, err := (codexSessionProvider{}).AdoptionScan(task, cwd, "", start)
	if err != nil {
		t.Fatalf("AdoptionScan: %v", err)
	}
	if ids, err := adopt.Candidates(t.Context()); err != nil || len(ids) != 0 {
		t.Fatalf("adoption=%v err=%v", ids, err)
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

type deadlineAtErrCall struct {
	context.Context
	trigger int
	calls   int
}

func (c *deadlineAtErrCall) Err() error {
	c.calls++
	if c.calls >= c.trigger {
		return context.DeadlineExceeded
	}
	return c.Context.Err()
}

func TestCodexDeadlineImmediatelyAfterByteLimit(t *testing.T) {
	root, cwd := codexScanFixture(t)
	start := time.Now()
	file := codexRolloutAt(t, "task", "first", "first", "unrelated", start)
	scan := codexScanner{newCodexRolloutScan(root, codexPromptPrefixes("task"), start, cwd)}
	if _, err := scan.Candidates(t.Context()); err == nil || err.Error() != config.Text("launch.codex_rollout_prompt_mismatch") {
		t.Fatalf("initial scan: %v", err)
	}
	insertCodexContext(t, file.Path, `{"type":"world_state","payload":{"context":"`+strings.Repeat("x", codexMaxBytes)+`"}}`+"\n")
	ctx := &deadlineAtErrCall{Context: t.Context(), trigger: 5}
	ids, err := scan.Candidates(ctx)
	if len(ids) != 0 || err == nil || err.Error() != config.Text("launch.codex_rollout_limit", codexMaxBytes>>20, codexMaxRecords) {
		t.Fatalf("ids=%v err=%v calls=%d", ids, err, ctx.calls)
	}
	if ctx.calls != 5 {
		t.Fatalf("expected deadline on exact post-limit ctx.Err check (call 5), got %d", ctx.calls)
	}
}

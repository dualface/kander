package takeover

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
)

func resetLang(t *testing.T) {
	t.Helper()
	t.Setenv(config.EnvLang, "cn")
	t.Setenv(config.EnvLangCLI, "1")
	config.ApplyLanguageArgument([]string{"kander", "--lang", "cn"})
}

func capture(t *testing.T, fn func() error) (string, string, error) {
	t.Helper()
	oldOut, oldErr := os.Stdout, os.Stderr
	outR, outW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	errR, errW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout, os.Stderr = outW, errW
	runErr := fn()
	_ = outW.Close()
	_ = errW.Close()
	os.Stdout, os.Stderr = oldOut, oldErr
	out, _ := io.ReadAll(outR)
	errb, _ := io.ReadAll(errR)
	_ = outR.Close()
	_ = errR.Close()
	return string(out), string(errb), runErr
}

func setupBoard(t *testing.T) (root, fakeBin string) {
	t.Helper()
	resetLang(t)
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fakes")
	}
	root = t.TempDir()
	for _, state := range board.States {
		if err := os.Mkdir(filepath.Join(root, state), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv(board.EnvBoardDir, root)
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Language = "cn"
	cfg.AgentLanguage = "zh-CN"
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	fakeBin = filepath.Join(root, "fake-bin")
	if err := os.Mkdir(fakeBin, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFakeHerdr(t, filepath.Join(fakeBin, "herdr"), filepath.Join(root, "herdr.log"))
	writeFakeTmux(t, filepath.Join(fakeBin, "tmux"), filepath.Join(root, "tmux.log"))
	t.Setenv("PATH", fakeBin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("KANBAN_HERDR_LOG", filepath.Join(root, "herdr.log"))
	t.Setenv("KANBAN_TMUX_LOG", filepath.Join(root, "tmux.log"))
	return root, fakeBin
}

func writeFakeHerdr(t *testing.T, path, log string) {
	t.Helper()
	script := `#!/bin/sh
log="${KANBAN_HERDR_LOG}"
if [ "$1" = "agent" ] && [ "$2" = "prompt" ]; then
  if [ -n "${KANBAN_HERDR_PROMPT_FAIL:-}" ]; then
    printf '%s\n' "$KANBAN_HERDR_PROMPT_FAIL" >&2
    exit 1
  fi
  printf '%s\n' "$@" > "$log.prompt"
  exit 0
fi
if [ "$1" = "pane" ] && [ "$2" = "read" ]; then
  if [ ! -f "$log.read" ]; then
    touch "$log.read"
    exit 0
  fi
  printf '%s\n' "$KANBAN_HERDR_AGENT_OUTPUT"
  exit 0
fi
if [ "$1" = "pane" ] && [ "$2" = "get" ]; then
  if [ -n "${KANBAN_HERDR_STALE_PANE:-}" ] && [ "$3" = "$KANBAN_HERDR_STALE_PANE" ]; then
    printf '%s\n' '{"error":{"code":"pane_not_found","message":"gone"}}' >&2
    exit 1
  fi
  agent="${KANBAN_HERDR_AGENT:-claude}"
  status="${KANBAN_HERDR_STATUS:-idle}"
  tab="w1:t8"
  session="${KANBAN_HERDR_SESSION:-session-1}"
  kind="${KANBAN_HERDR_SESSION_KIND:-}"
  if [ -f "$log.prompt" ]; then
    printf '%s\n' "{\"id\":\"cli:pane:get\",\"result\":{\"pane\":{\"pane_id\":\"$3\",\"tab_id\":\"$tab\"}}}"
    exit 0
  fi
  if [ -n "$kind" ]; then
    printf '%s\n' "{\"id\":\"cli:pane:get\",\"result\":{\"pane\":{\"pane_id\":\"$3\",\"tab_id\":\"$tab\",\"agent\":\"$agent\",\"agent_status\":\"$status\",\"agent_session\":{\"kind\":\"$kind\",\"value\":\"$session\"}}}}"
  else
    printf '%s\n' "{\"id\":\"cli:pane:get\",\"result\":{\"pane\":{\"pane_id\":\"$3\",\"tab_id\":\"$tab\",\"agent\":\"$agent\",\"agent_status\":\"$status\",\"agent_session\":{\"value\":\"$session\"}}}}"
  fi
  exit 0
fi
if [ "$1" = "pane" ] && [ "$2" = "list" ]; then
  session="${KANBAN_HERDR_SESSION:-session-1}"
  printf '%s\n' "{\"id\":\"cli:pane:list\",\"result\":{\"panes\":[{\"pane_id\":\"w1:p8\",\"tab_id\":\"w1:t8\",\"agent\":\"claude\",\"agent_status\":\"idle\",\"agent_session\":{\"value\":\"$session\"}}]}}"
  exit 0
fi
if [ "$1" = "tab" ] && [ "$2" = "close" ]; then
  printf '%s\n' "$@" > "$log.close"
  exit 0
fi
exit 1
`
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

func writeFakeTmux(t *testing.T, path, log string) {
	t.Helper()
	script := `#!/bin/sh
log="${KANBAN_TMUX_LOG}"
if [ "$1" = "display-message" ]; then
  target=""
  i=1
  while [ "$i" -le "$#" ]; do
    eval "arg=\${$i}"
    if [ "$arg" = "-t" ]; then
      i=$((i+1))
      eval "target=\${$i}"
    fi
    i=$((i+1))
  done
  if [ -n "${KANBAN_TMUX_STALE_PANE:-}" ] && [ "$target" = "$KANBAN_TMUX_STALE_PANE" ]; then
    printf '%s\n' "can't find pane $target" >&2
    exit 1
  fi
  case "${5:-$6}" in
    *pane_current_command*pane_in_mode*pane_dead*)
      dead="${KANBAN_TMUX_DEAD:-0}"
      [ -f "$log.instruction" ] && dead=1
      printf '%s\t%s\t%s\n' "${KANBAN_TMUX_CURRENT_COMMAND:-claude}" "${KANBAN_TMUX_IN_MODE:-0}" "$dead"
      exit 0
      ;;
    *session_id*session_name*window_id*window_panes*)
      printf '%s\t%s\t%s\t%s\n' '$88' "${KANBAN_TMUX_TARGET_SESSION_NAME:-relocated}" '@8' "${KANBAN_TMUX_WINDOW_PANES:-1}"
      exit 0
      ;;
    '#{window_id}')
      printf '%s\n' "$target"
      exit 0
      ;;
  esac
  printf '%s\n' '$88'
  exit 0
fi
if [ "$1" = "show-options" ]; then
  printf '%s\n' "${KANBAN_TMUX_PANE_SESSION:-session-1}"
  exit 0
fi
if [ "$1" = "list-panes" ]; then
  printf '%s\n' "$KANBAN_TMUX_LIST_PANES"
  exit 0
fi
if [ "$1" = "send-keys" ]; then
  printf '%s\n' "$*" >> "$log.instruction"
  exit 0
fi
if [ "$1" = "kill-window" ]; then
  printf '%s\n' "$@" > "$log.kill"
  exit 0
fi
exit 0
`
	if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
}

func doneCard(title string) string {
	return "# " + title + "\n\n- TYPE: Feature\n- SIZE: small\n- TASK_GROUP:\n- CREATED_AT: 2026-09-04 02:19\n- OWNER: claude\n- SESSION: claude session-1\n- WINDOW: herdr:w1:t9:w1:p9\n- STARTED_AT: 2026-09-04 11:00\n- FINISHED_AT: 2026-09-04 12:00\n- TASK_BRANCH: task/demo\n- RESULT: completed\n\n## GOAL\n\n实现目标\n\n## USER_DECISIONS\n\nN/A\n\n## EXPECTED_OUTCOME\n\n产生可验证结果\n\n## ACCEPTANCE_CRITERIA\n\n- [ ] 满足验收\n\n## THREAT_MODEL\n\nN/A\n\n## OUT_OF_SCOPE\n\n- 无额外范围\n\n## DISCUSSION\n\nSELF_REVIEW: 通过\nCARD_REVIEW: 通过\n\n## IMPLEMENTATION\n\n## SUMMARY\n完成\n"
}

func makeDone(t *testing.T, _ string, slug, window string) (string, string, board.ExecutionRecord) {
	t.Helper()
	store, err := board.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	var taskID, doneText string
	var record board.ExecutionRecord
	if err := store.Write(t.Context(), func(tx *board.Tx) error {
		created, err := tx.NewTask(board.NewTaskInput{Kind: "feature", Slug: slug, Title: "任务 " + slug, Language: "en"})
		if err != nil {
			return err
		}
		taskID = created.Entry.TaskID
		text := doneCard("任务 " + slug)
		text = regexp.MustCompile(`(?m)^- WINDOW:.*$`).ReplaceAllLiteralString(text, "- WINDOW: "+window)
		if err := tx.PutDocumentNoBump(taskID, "spec.md", []byte(text)); err != nil {
			return err
		}
		if _, err := tx.MoveTask(taskID, "todo", board.MoveOptions{}); err != nil {
			return err
		}
		working, err := tx.MoveTask(taskID, "working", board.MoveOptions{})
		if err != nil {
			return err
		}
		if _, err := tx.BindExecutionCursor(working.Entry); err != nil {
			return err
		}
		in := board.TakeoverInput{Owner: board.MetadataFrom(working.Text, board.FieldOwner), Session: board.MetadataFrom(working.Text, board.FieldSession), Window: board.MetadataFrom(working.Text, board.FieldWindow)}
		if _, _, err := tx.BeginTakeoverEntry(working.Entry, in); err != nil {
			return err
		}
		if err := tx.ConfirmTaskStartEntry(working.Entry); err != nil {
			return err
		}
		if _, err := tx.MoveTask(taskID, "review", board.MoveOptions{}); err != nil {
			return err
		}
		requirements := map[string]string{"PMQA": "N/A: dismissal fixture", "Security": "N/A: dismissal fixture"}
		batchID := "dismiss-" + slug
		p := board.ReviewPlan{Schema: 1, Sealed: true, PlanID: batchID, Author: "fixture", Basis: "dismissal test", CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{taskID}, Batches: []board.ReviewPlanBatch{{BatchID: batchID, TaskIDs: []string{taskID}, Base: strings.Repeat("a", 40), TargetCommit: strings.Repeat("b", 40), Requirements: requirements}}}
		if err := tx.CreateReviewPlanFull(p, nil); err != nil {
			return err
		}
		view, err := tx.ReadReviewBatchView(batchID)
		if err != nil {
			return err
		}
		request := board.ReviewCloseRequest{BatchID: batchID, ExpectedRevision: view.Batch.Revision, ViewHash: board.ReviewViewDigest(view), Author: "fixture", Roles: map[string]board.ReviewRoleConclusion{}}
		edges, _, err := board.ReviewClosureEdges(view, request)
		if err != nil {
			return err
		}
		if _, err := tx.CloseReviewBatchFull(request, board.ReviewGitEvidence{CWD: "/repo", Head: view.Batch.TargetCommit, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges}); err != nil {
			return err
		}
		done, err := tx.MoveTask(taskID, "done", board.MoveOptions{})
		if err != nil {
			return err
		}
		doneText = done.Text
		record, _, err = tx.CurrentExecutionFull(taskID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return taskID, doneText, record
}

func TestAgentExitCommands(t *testing.T) {
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	for _, agent := range []string{"claude", "devin", "opencode", "kimi", "agy"} {
		exit, err := AgentExitCommand(agent)
		if err != nil || exit != "/exit" {
			t.Fatal(agent, exit, err)
		}
	}
	for _, agent := range []string{"cursor", "pi", "droid"} {
		quit, err := AgentExitCommand(agent)
		if err != nil || quit != "/quit" {
			t.Fatal(agent, quit, err)
		}
	}
}

package launch

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/spf13/cobra"
)

// lateDiscoveryFailure makes the session discovery of a launch fail. during runs
// inside the launch, after the agent started and before discovery gives up.
func lateDiscoveryFailure(t *testing.T, during func()) {
	t.Helper()
	expired := false
	stubDiscovery(t, func(call int) []string {
		if call == 2 {
			during()
			expired = true
		}
		return []string{"existing"}
	})
	previous := nowFn
	nowFn = func() time.Time {
		if expired {
			return previous().Add(time.Hour)
		}
		return previous()
	}
	t.Cleanup(func() { nowFn = previous })
}

func skipOnWindows(t *testing.T) {
	t.Helper()
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
}

func containerClosed(root string) bool {
	_, err := os.Stat(filepath.Join(root, "tmux.log.kill"))
	return err == nil
}

func requireUnresolved(t *testing.T, err error) *UnresolvedError {
	t.Helper()
	var unresolved *UnresolvedError
	testassert.True(t, errors.As(err, &unresolved), "err=%v", err)
	return unresolved
}

func foregroundAgent(t *testing.T, bin string) {
	t.Helper()
	testassert.NoErr(t, os.WriteFile(filepath.Join(bin, "devin"), []byte("#!/bin/sh\nexec sleep 30\n"), 0o755))
	stdinIsTTY, stdoutIsTTY, stderrIsTTY = func() bool { return true }, func() bool { return true }, func() bool { return true }
	t.Cleanup(func() {
		stdinIsTTY = func() bool { return fileIsTTY(os.Stdin) }
		stdoutIsTTY = func() bool { return fileIsTTY(os.Stdout) }
		stderrIsTTY = func() bool { return fileIsTTY(os.Stderr) }
	})
}

// An unmarked pane leaves only takeover (after stopping the old executor by hand)
// in exitLaunch's output and exits with exitUnresolved.
func TestUnresolvedOutputAndExitStatus(t *testing.T) {
	setupBoard(t)
	task := "20261214-late-output-task"
	err := &UnresolvedError{
		TaskID:   task,
		Window:   "tmux:@9",
		Reason:   "session discovery timed out",
		Command:  commandName,
		Unmarked: true,
	}
	code := 0
	out, _, _ := capture(t, func() error { code = exitLaunch(err); return nil })
	testassert.False(t, code != exitUnresolved || code == 1, "code=%d", code)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	testassert.False(t, !strings.HasPrefix(lines[0], "started-unresolved: "+task+" window=tmux:") || !strings.Contains(lines[0], " reason="), "out=%q", out)
	steps := 0
	for _, line := range lines {
		if strings.Contains(line, "resume "+task) {
			steps++
			testassert.False(t, !strings.Contains(line, "--decision <reference>") || strings.Contains(line, "--adopt"), "next step: %q", line)
		}
	}
	window := strings.TrimPrefix(strings.Fields(lines[0])[2], "window=")
	testassert.False(t, steps != 1 || !strings.Contains(out, config.Text("launch.unmarked_executor_stop_first", window)), "out=%q", out)
	code = 0
	_, _, _ = capture(t, func() error { code = exitLaunch(errors.New("plain")); return nil })
	testassert.Eq(t, code, 1, "plain failure code")
}

func TestResumeRefusesMixedAdoptOptions(t *testing.T) {
	setupBoard(t)
	for _, args := range [][]string{
		{"--adopt", "task"},
		{"--adopt", "--decision", "user", "--agent", "claude", "task"},
		{"--adopt", "--decision", "user", "--message", "go", "task"},
		{"--adopt", "--decision", "user", "--launcher", "tmux", "task"},
		{"--adopt", "--decision", "user", "--timeout", "90", "task"},
		{"--adopt", "--decision", "user", "--kind", "sync", "task"},
	} {
		code := 0
		_, _, _ = capture(t, func() error { code = RunResumeRemote(args); return nil })
		testassert.CheckEq(t, code, 2, "%v: code=%d", args, code)
	}
}

type settlementProbe struct {
	remote.ProjectService
	keys    []string
	updates []api.ExecutionUpdate
	cut     string
}

var errSettlementCut = errors.New("injected settlement cut")

func (p *settlementProbe) Execution(ctx context.Context, key, id string, u api.ExecutionUpdate, c client.Claim) (api.Task, error) {
	p.keys = append(p.keys, key)
	p.updates = append(p.updates, u)
	if p.cut == "before-release" && len(p.keys) == 1 {
		return api.Task{}, errSettlementCut
	}
	task, err := p.ProjectService.Execution(ctx, key, id, u, c)
	if err == nil && len(p.keys) == 1 {
		switch p.cut {
		case "response", "tamper", "live", "successor":
			return api.Task{}, errSettlementCut
		case "generation":
			task.Claim.Generation++
		case "active":
			task.Claim.Status = api.ClaimActive
		}
	}
	return task, err
}

func TestLaunchAbandonmentRecovery(t *testing.T) {
	for _, cut := range []string{"response", "save", "tamper", "generation", "active", "release", "before-release", "live", "successor"} {
		t.Run(cut, func(t *testing.T) {
			rig := newBreakpointRig(t)
			task, order := rig.acceptOrder(t, "bp-settlement")
			s := rig.target
			req := api.ClaimRequest{ClientID: s.Client.ClientID(), ExecutionID: "first", Owner: "codex", PolicyRevision: s.PolicyRevision(), BranchMode: s.BranchMode(), StartOrderID: order.ID, Start: &api.StartInput{Session: "codex pending"}}
			takeover := cut == "release" || cut == "before-release"
			if takeover {
				first, err := s.Project.Claim(t.Context(), client.NewKey(), task.TaskID, req)
				testassert.NoErr(t, err)
				rig.advance(180 * time.Second)
				rig.heartbeatTarget(t)
				s = rig.requester
				req = api.ClaimRequest{ClientID: s.Client.ClientID(), Owner: "claude", PolicyRevision: s.PolicyRevision(), BranchMode: s.BranchMode(), ExpectedGeneration: first.Claim.Generation, ExpectedRevision: first.Task.Revision, Decision: "user authorized takeover"}
			}
			j, _, err := s.BeginAction("task-launch", task.TaskID)
			testassert.NoErr(t, err)
			defer j.Close()
			req.ExecutionID = j.Value.ExecutionID
			testassert.NoErr(t, freezeRemoteLaunch(j, task.TaskID, req, nil, takeover, ""))
			grant, err := replayLaunchGrant(t.Context(), s, j)
			testassert.NoErr(t, err)
			probe := &settlementProbe{ProjectService: s.Project, cut: cut}
			s.Project = probe
			if cut == "release" {
				probe.cut = "response"
			}
			if cut == "save" {
				orig := saveAbandonmentReceipt
				t.Cleanup(func() { saveAbandonmentReceipt = orig })
				saveAbandonmentReceipt = func(*remote.ActionJournal) error { saveAbandonmentReceipt = orig; return errSettlementCut }
			}
			if cut == "live" {
				j.Value.Phase, j.Value.AgentCommand = "launching", remote.AgentCommandSent
				c := remote.Credential{ServerURL: s.ServerURL, ClientID: req.ClientID, ProjectID: s.Info.ID, TaskID: task.TaskID, ExecutionID: req.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token}
				testassert.NoErr(t, s.SaveCredential(c))
				err = abandonUnlaunchedGeneration(t.Context(), s, c, false, j, "delivery failed and closed")
			} else {
				err = recoverRemoteLaunch(t.Context(), s, j)
			}
			testassert.False(t, err == nil || len(j.Value.Result) == 0 || j.Value.Phase == "failed" || len(probe.keys) != 1, "cut not reached: phase=%s calls=%d err=%v", j.Value.Phase, len(probe.keys), err)
			testassert.False(t, cut != "generation" && cut != "active" && !errors.Is(err, errSettlementCut), err)
			before, err := s.Project.Show(t.Context(), task.TaskID)
			testassert.False(t, err != nil || before.Claim == nil || api.ClaimStands(before.Claim.Status) != (cut == "before-release"), "unsettled service claim %v %v", before.Claim, err)
			if _, found, err := s.Credential(task.TaskID); err != nil || found != (cut != "save") {
				t.Fatalf("credential after cut %v %v", found, err)
			}
			testassert.NoErr(t, j.Close())
			rig.advance(180 * time.Second)
			if cut == "successor" {
				next := req
				next.ExecutionID, next.StartOrderID, next.ExpectedRevision = "new-execution", "", before.Revision
				grant, err := s.Project.Claim(t.Context(), client.NewKey(), task.TaskID, next)
				testassert.NoErr(t, err)
				before = grant.Task
				c := remote.Credential{ServerURL: s.ServerURL, ClientID: next.ClientID, ProjectID: s.Info.ID, TaskID: task.TaskID, ExecutionID: next.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token}
				testassert.NoErr(t, s.SaveCredential(c))
			}
			retry, fresh, err := s.BeginAction("task-launch", task.TaskID)
			testassert.False(t, err != nil || fresh, "reopen: %v %v", fresh, err)
			defer retry.Close()
			if cut == "tamper" {
				original := retry.Value
				for _, corrupt := range []func(*remote.LocalAction){
					func(a *remote.LocalAction) { a.AgentCommand = remote.AgentCommandSent },
					func(a *remote.LocalAction) { a.ClaimInput = nil },
					func(a *remote.LocalAction) { a.ClaimKey = client.NewKey() },
					func(a *remote.LocalAction) { a.Takeover = true },
					func(a *remote.LocalAction) { a.Result = []byte(`{"TaskID":"x","Agent":"codex","Launcher":"tmux"}`) },
				} {
					retry.Value = original
					corrupt(&retry.Value)
					err := recoverAbandonment(t.Context(), s, retry)
					testassert.False(t, err == nil || len(probe.keys) != 1 || retry.Value.Phase == "failed", "accepted changed intent: %v", err)
				}
				return
			}
			err = recoverRemoteLaunch(t.Context(), s, retry)
			testassert.False(t, retry.Value.Phase != "failed" || len(retry.Value.Result) != 0 || retry.Value.ExecutionID != req.ExecutionID || retry.Value.ClaimKey != j.Value.ClaimKey, "incomplete replay: phase=%s err=%v", retry.Value.Phase, err)
			if cut == "before-release" {
				testassert.False(t, len(probe.keys) != 3 || probe.keys[0] != probe.keys[1] || probe.keys[1] == probe.keys[2] || probe.updates[1].ObservationTicket == probe.updates[2].ObservationTicket, "expected exact retry then renewed release ticket")
			} else if len(probe.keys) != 2 || probe.keys[0] == "" || probe.keys[0] != probe.keys[1] || !reflect.DeepEqual(probe.updates[0], probe.updates[1]) {
				t.Fatal("unstable replay")
			}
			after, err := s.Project.Show(t.Context(), task.TaskID)
			testassert.False(t, err != nil || after.Revision != before.Revision || api.ClaimStands(after.Claim.Status) != (cut == "successor") || after.Claim.Generation != before.Claim.Generation, "duplicate settlement %v %v", after.Claim, err)
			if latest, found, err := s.Credential(task.TaskID); err != nil || found != (cut == "successor") || found && latest.ExecutionID != "new-execution" {
				t.Fatalf("credential retained %v %v", found, err)
			}
		})
	}
}

func writeFakeTmux(t *testing.T, path, log string) {
	t.Helper()
	script := `#!/bin/sh
log="${KANBAN_TMUX_LOG:-` + log + `}"
printf '%s\n' "$1" >> "$log.order"
if [ "$1" = "display-message" ]; then
  case "${5:-}" in
    *pane_current_command*pane_in_mode*pane_dead*)
      current="${KANBAN_TMUX_CURRENT_COMMAND:-}"
      [ -n "$current" ] || { [ -f "$log.current" ] && current=$(sed -n '1p' "$log.current"); }
      printf '%s\t%s\t%s\n' "${current:-codex}" "${KANBAN_TMUX_IN_MODE:-0}" "${KANBAN_TMUX_DEAD:-0}"
      exit 0
      ;;
    *pane_current_command*pane_dead*)
      printf '%s\t0\n' "${KANBAN_TMUX_CURRENT_COMMAND:-codex}"
      exit 0
      ;;
    '#{session_id}')
      printf '%s\n' '$42'
      exit 0
      ;;
    *pane_current_path*)
      printf '%s\n' "${KANBAN_TMUX_PANE_CWD:-$KANBAN_LAUNCH_CWD}"
      exit 0
      ;;
  esac
  printf '%s\n' '$42'
  exit 0
fi
if [ "$1" = "has-session" ]; then
  for name in ${KANBAN_TMUX_SESSIONS:-}; do
    [ "$name" = "${3#=}" ] && exit 0
  done
  exit 1
fi
if [ "$1" = "show-options" ]; then
  if [ "${2:-}" = "-p" ]; then
    if [ -n "${KANBAN_TMUX_PANE_SESSION:-}" ]; then
      printf '%s\n' "$KANBAN_TMUX_PANE_SESSION"
    elif [ -f "$log.pane-session" ]; then
      sed -n '1p' "$log.pane-session"
    else
      exit 1
    fi
    exit 0
  fi
  [ -n "${KANBAN_TMUX_PROJECT:-}" ] || exit 1
  printf '%s\n' "$KANBAN_TMUX_PROJECT"
  exit 0
fi
if [ "$1" = "set-option" ] && [ "$2" = "-p" ]; then
  printf '%s\n' "$@" > "$log.pane-setopt"
  if [ "${KANBAN_TMUX_PANE_SETOPT_FAIL:-}" = "1" ]; then
    printf '%s\n' 'fake pane setopt failure' >&2
    exit 1
  fi
  printf '%s\n' "$6" > "$log.pane-session"
  exit 0
fi
if [ "$1" = "set-option" ]; then
  printf '%s\n' "$@" > "$log.setopt"
  exit 0
fi
if [ "$1" = "kill-window" ]; then
  printf '%s\n' "$@" > "$log.kill"
  if [ "${KANBAN_TMUX_KILL_FAIL:-}" = "1" ]; then
    printf '%s\n' 'fake kill failure' >&2
    exit 1
  fi
  exit 0
fi
if [ "$1" = "send-keys" ]; then
  printf '%s\n' "$@" >> "$log.send-keys"
  exit 0
fi
if [ "$1" = "respawn-pane" ]; then
  [ "$5" = "-c" ] && shift 2
  printf '%s\n' "$5" > "$log.command"
  command=${5#cd -- * && }; command=${command#exec }
  if [ "${command%% *}" = "env" ]; then
    command=${command#env }
    while [ "${command%% *}" != "$command" ]; do
      tok=${command%% *}
      case "$tok" in
        *=*) command=${command#* } ;;
        *) break ;;
      esac
    done
  fi
  current=${command%% *}
  printf '%s\n' "${current##*/}" > "$log.current"
  if [ "${current##*/}" = "codex" ] && [ "${KANBAN_TMUX_SKIP_CODEX_ROLLOUT:-}" != "1" ]; then
    task=$(printf '%s\n' "$5" | grep -Eo '[0-9]{8}-[a-z0-9-]+-task' | head -n 1)
    if [ -n "$task" ]; then
      session_dir="${CODEX_HOME:-$HOME/.codex}/sessions/$(date -u +%Y/%m/%d)"
      mkdir -p "$session_dir"
      printf '{"type":"session_meta","payload":{"id":"fake-codex-session","cwd":"%s","timestamp":"%s.999Z"}}\n' "$KANBAN_LAUNCH_CWD" "$(date -u +%Y-%m-%dT%H:%M:%S)" > "$session_dir/rollout-$task.jsonl"
      printf '{"type":"event_msg","payload":{"type":"user_message","message":"执行 Kanban 任务 %s; full instructions are in the UTF-8 task file at /tmp/task.md; read the complete file first and follow it exactly."}}\n' "$task" >> "$session_dir/rollout-$task.jsonl"
    fi
  fi
  if [ -n "${KANBAN_TMUX_MUTATE_CARD:-}" ]; then
    printf '%s\n' '# agent mutation' >> "$KANBAN_TMUX_MUTATE_CARD"
  fi
  if [ "${KANBAN_TMUX_RESPAWN_FAIL:-}" = "1" ]; then
    printf '%s\n' 'fake tmux respawn failure' >&2
    exit 1
  fi
  exit 0
fi
if [ "$1" = "capture-pane" ]; then
  printf '%s\n' "$@" >> "$log.capture"
  if [ -n "${KANBAN_TMUX_PANE_OUTPUT:-}" ] || [ -n "${KANBAN_TMUX_READY_AFTER:-}" ] || [ -n "${KANBAN_TMUX_BLOCKED_OUTPUT:-}" ] || [ -f "$log.pane-output" ]; then
    count=0
    [ -f "$log.ready-count" ] && count=$(cat "$log.ready-count")
    count=$((count+1))
    echo "$count" > "$log.ready-count"
    after="${KANBAN_TMUX_READY_AFTER:-0}"
    if [ "$after" -gt 0 ] 2>/dev/null && [ "$count" -lt "$after" ]; then
      printf '%s\n' "${KANBAN_TMUX_PRE_READY_OUTPUT:-starting}"
      exit 0
    fi
    if [ -n "${KANBAN_TMUX_BLOCKED_OUTPUT:-}" ]; then
      printf '%s\n' "$KANBAN_TMUX_BLOCKED_OUTPUT"
      exit 0
    fi
    if [ -f "$log.pane-output" ]; then
      cat "$log.pane-output"
      exit 0
    fi
    printf '%s\n' "${KANBAN_TMUX_PANE_OUTPUT:-}"
    exit 0
  fi
  exit 1
fi
printf '%s\n' "$@" > "$log"
if [ "${KANBAN_TMUX_FAIL:-}" = "1" ]; then
  printf '%s\n' 'fake tmux failure' >&2
  exit 1
fi
printf '%s\t%s\n' '@9' '%9'
`
	testassert.NoErr(t, os.WriteFile(path, []byte(script), 0o755))
}

func writeFakeAgent(t *testing.T, path string) {
	t.Helper()
	script := `#!/bin/sh
if [ "$1" = "create-chat" ]; then
  if [ "${KANBAN_CURSOR_CHAT_FAIL:-}" = "1" ]; then
    printf '%s\n' 'fake create-chat failure' >&2
    exit 1
  fi
  printf '%s\n' "${KANBAN_CURSOR_CHAT_ID:-chat-fake-0001}"
  exit 0
fi
exit 0
`
	if runtime.GOOS == "windows" {
		path += ".cmd"
		script = "@echo off\r\nexit /b 0\r\n"
	}
	testassert.NoErr(t, os.WriteFile(path, []byte(script), 0o755))
}

func writeFakeHerdr(t *testing.T, path, log string) {
	t.Helper()
	script := `#!/bin/sh
log="${KANBAN_HERDR_LOG}"
if [ "$1" = "tab" ] && [ "$2" = "create" ]; then
  printf '%s\n' "tab create" >> "$log.order"
  printf '%s\n' "$@" > "$log.create"
  if [ "${KANBAN_HERDR_CREATE_FAIL:-}" = "1" ]; then
    printf '%s\n' 'fake herdr create failure' >&2
    exit 1
  fi
  printf '%s\n' '{"id":"cli:tab:create","result":{"type":"tab_created","tab":{"tab_id":"w1:t9"},"root_pane":{"pane_id":"w1:p9","tab_id":"w1:t9"}}}'
  exit 0
fi
if [ "$1" = "pane" ] && [ "$2" = "wait-output" ]; then
  printf '%s\n' "pane wait-output" >> "$log.order"
  printf '%s\n' "$@" > "$log.wait"
  printf '%s\n' "$@" >> "$log.wait-all"
  recent=0
  prev=""
  for a in "$@"; do
    if [ "$prev" = "--source" ] && [ "$a" = "recent" ]; then
      recent=1
    fi
    prev="$a"
  done
  if [ "$recent" = "1" ]; then
    count=0
    [ -f "$log.ready-count" ] && count=$(cat "$log.ready-count")
    count=$((count+1))
    echo "$count" > "$log.ready-count"
    after="${KANBAN_HERDR_READY_AFTER:-0}"
    if [ "$after" -gt 0 ] 2>/dev/null && [ "$count" -lt "$after" ]; then
      exit 1
    fi
  fi
  if [ "${KANBAN_HERDR_WAIT_FAIL:-}" = "1" ]; then
    printf '%s\n' 'fake herdr wait failure' >&2
    exit 1
  fi
  exit 0
fi
if [ "$1" = "pane" ] && [ "$2" = "run" ]; then
  printf '%s\n' "pane run" >> "$log.order"
  printf '%s\n' "$@" > "$log.run"
  if [ "${KANBAN_HERDR_RUN_FAIL:-}" = "1" ]; then
    printf '%s\n' 'fake herdr run failure' >&2
    exit 1
  fi
  task=$(printf '%s\n' "$4" | grep -Eo '[0-9]{8}-[a-z0-9-]+-task' | head -n 1)
  if [ -n "$task" ] && printf '%s' "$4" | grep -q '/codex'; then
    session_dir="${CODEX_HOME:-$HOME/.codex}/sessions/$(date -u +%Y/%m/%d)"
    mkdir -p "$session_dir"
    printf '{"type":"session_meta","payload":{"id":"fake-codex-%s","cwd":"%s","timestamp":"%s.999Z"}}\n' "$task" "$KANBAN_LAUNCH_CWD" "$(date -u +%Y-%m-%dT%H:%M:%S)" > "$session_dir/rollout-$task.jsonl"
    printf '{"type":"event_msg","payload":{"type":"user_message","message":"执行 Kanban 任务 %s; full instructions are in the UTF-8 task file at /tmp/task.md; read the complete file first and follow it exactly."}}\n' "$task" >> "$session_dir/rollout-$task.jsonl"
  fi
  exit 0
fi
if [ "$1" = "agent" ] && [ "$2" = "prompt" ]; then
  printf '%s\n' "agent prompt" >> "$log.order"
  printf '%s\n' "$@" >> "$log.prompt"
  if [ "${KANBAN_HERDR_PROMPT_FAIL:-}" = "1" ]; then
    printf '%s\n' 'approval required' >&2
    exit 1
  fi
  exit 0
fi
if [ "$1" = "pane" ] && [ "$2" = "get" ]; then
  if [ -n "${KANBAN_HERDR_PANE_JSON:-}" ]; then
    printf '%s\n' "$KANBAN_HERDR_PANE_JSON"
    exit 0
  fi
  agent="${KANBAN_HERDR_AGENT:-claude}"
  status="${KANBAN_HERDR_STATUS:-idle}"
  printf '%s\n' "{\"id\":\"cli:pane:get\",\"result\":{\"pane\":{\"pane_id\":\"$3\",\"tab_id\":\"w1:t9\",\"agent\":\"$agent\",\"agent_status\":\"$status\",\"agent_session\":{\"value\":\"${KANBAN_HERDR_SESSION:-}\"}}}}"
  exit 0
fi
if [ "$1" = "tab" ] && [ "$2" = "close" ]; then
  printf '%s\n' "$@" > "$log.close"
  exit 0
fi
if [ "$1" = "pane" ] && [ "$2" = "read" ]; then
  count=0
  [ -f "$log.ready-count" ] && count=$(cat "$log.ready-count")
  after="${KANBAN_HERDR_READY_AFTER:-0}"
  if [ -n "${KANBAN_HERDR_BLOCKED_OUTPUT:-}" ]; then
    printf '%s\n' "$KANBAN_HERDR_BLOCKED_OUTPUT"
    exit 0
  fi
  if [ "$after" -gt 0 ] 2>/dev/null && [ "$count" -lt "$after" ]; then
    printf '%s\n' "${KANBAN_HERDR_PRE_READY_OUTPUT:-starting}"
    exit 0
  fi
  if [ -n "${KANBAN_HERDR_AGENT_OUTPUT:-}" ]; then
    printf '%s\n' "$KANBAN_HERDR_AGENT_OUTPUT"
    exit 0
  fi
  printf '%s\n' "${KANBAN_HERDR_OUTPUT:-}"
  exit 0
fi
exit 1
`
	testassert.NoErr(t, os.WriteFile(path, []byte(script), 0o755))
}

// fakeReceipts is the read-only view of the receipts that refuseBeforeSession reads.
type fakeReceipts struct {
	found  bool
	phase  string
	err    error
	peeked int
}

func (f *fakeReceipts) PeekAction(string, any) (remote.LocalAction, bool, error) {
	f.peeked++
	return remote.LocalAction{Phase: f.phase}, f.found, f.err
}

// refuseBeforeSessionAs runs refuseBeforeSession inside a command, because the --json state it
// consults belongs to the command that runs. It returns the answer of the check and how many
// times the check looked the project up.
func refuseBeforeSessionAs(t *testing.T, withJSON bool, launcher string, lookup func(context.Context, *config.Config) (receiptReader, bool, error)) (answer error, lookups int) {
	t.Helper()
	previous := lookupHost
	t.Cleanup(func() { lookupHost = previous })
	lookupHost = func(ctx context.Context, cfg *config.Config) (receiptReader, bool, error) {
		lookups++
		return lookup(ctx, cfg)
	}
	probe := &cobra.Command{Use: "probe", Args: cobra.NoArgs, RunE: func(*cobra.Command, []string) error {
		answer = refuseBeforeSession(config.DefaultConfig(), launcher, "task-launch", true, "logical")
		return nil
	}}
	args := []string{}
	if withJSON {
		args = append(args, "--json")
	}
	commandtest.Capture(func() int { return commandtest.Run(probe, args...) })
	return answer, lookups
}

func isInteractiveRefusal(err error) bool {
	var failure *command.Failure
	return errors.As(err, &failure) && failure.Code == command.CodeInteractive
}

// The check before the session has five ways to end. Only a call that cannot be told apart from a
// start reaches the read-only lookup; a lookup or a receipt that cannot be read ends the call with
// its own error and never hands the call on to Open, which would register the project.
func TestRefuseBeforeSessionBranches(t *testing.T) {
	failure := errors.New("lookup failed: the service did not answer")
	view := func(receipts *fakeReceipts, nothing bool, err error) func(context.Context, *config.Config) (receiptReader, bool, error) {
		return func(context.Context, *config.Config) (receiptReader, bool, error) {
			if err != nil || nothing {
				return nil, nothing, err
			}
			return receipts, false, nil
		}
	}

	t.Run("without --json nothing is read", func(t *testing.T) {
		err, lookups := refuseBeforeSessionAs(t, false, "foreground", view(nil, false, failure))
		testassert.False(t, err != nil || lookups != 0, "err=%v lookups=%d", err, lookups)
	})
	t.Run("a launcher with a container reads nothing", func(t *testing.T) {
		err, lookups := refuseBeforeSessionAs(t, true, "tmux", view(nil, false, failure))
		testassert.False(t, err != nil || lookups != 0, "err=%v lookups=%d", err, lookups)
	})
	t.Run("a lookup that fails is the result", func(t *testing.T) {
		err, lookups := refuseBeforeSessionAs(t, true, "foreground", view(nil, false, failure))
		testassert.False(t, err != failure || lookups != 1, "err=%v lookups=%d", err, lookups)
	})
	t.Run("no receipt can exist, so the call is refused", func(t *testing.T) {
		err, _ := refuseBeforeSessionAs(t, true, "foreground", view(nil, true, nil))
		testassert.True(t, isInteractiveRefusal(err), "err=%v", err)
	})
	t.Run("a receipt that would be replayed lets the call through", func(t *testing.T) {
		receipts := &fakeReceipts{found: true, phase: "complete"}
		err, _ := refuseBeforeSessionAs(t, true, "foreground", view(receipts, false, nil))
		testassert.False(t, err != nil || receipts.peeked != 1, "err=%v peeked=%d", err, receipts.peeked)
	})
	t.Run("a receipt that cannot be read is the result", func(t *testing.T) {
		receipts := &fakeReceipts{err: failure}
		err, _ := refuseBeforeSessionAs(t, true, "foreground", view(receipts, false, nil))
		testassert.Eq(t, err, failure)
	})
	t.Run("a known project without a replayable receipt is refused", func(t *testing.T) {
		for name, receipts := range map[string]*fakeReceipts{"no receipt": {}, "a prepared launch": {found: true, phase: "prepared"}} {
			err, _ := refuseBeforeSessionAs(t, true, "foreground", view(receipts, false, nil))
			testassert.True(t, isInteractiveRefusal(err), "%s: err=%v", name, err)
		}
	})
}

// A caller that opened the session before it launched marks its input, and the mark is not part
// of the receipt key: the logical input of the receipt and the intent of a command receipt are
// the same bytes with and without it, so no stored receipt changes its key.
func TestSessionCheckedMarkStaysOutOfTheReceiptKey(t *testing.T) {
	input := remoteLaunchInput{Agent: "claude", Launcher: "foreground", TaskID: "task", Message: "go", Decision: "d", Takeover: true, Native: true}
	marked := input
	marked.SessionChecked = true
	plain := testkit.MarshalJSON(t, launchReceiptInput{"task", input})
	withMark := testkit.MarshalJSON(t, launchReceiptInput{"task", marked})
	testassert.Eq(t, string(plain), string(withMark), "the receipt key changed")
	intent := testkit.MarshalJSON(t, nativeResumeIntent{Input: marked})
	testassert.NotContains(t, strings.ToLower(string(intent)), "sessionchecked", "the intent of a command receipt holds the mark")
}

type releaseProbe struct {
	remote.ProjectService
	keys                     []string
	updates                  []api.ExecutionUpdate
	block, lose, readFailure bool
}

func (p *releaseProbe) Execution(ctx context.Context, key, id string, u api.ExecutionUpdate, c client.Claim) (api.Task, error) {
	p.keys = append(p.keys, key)
	p.updates = append(p.updates, u)
	if p.block {
		return api.Task{}, errSettlementCut
	}
	task, err := p.ProjectService.Execution(ctx, key, id, u, c)
	if err == nil && p.lose {
		return api.Task{}, errSettlementCut
	}
	return task, err
}

func (p *releaseProbe) ExecutionState(ctx context.Context, id string, c client.Claim) (api.ExecutionState, error) {
	if p.readFailure {
		return api.ExecutionState{}, errSettlementCut
	}
	return p.ProjectService.ExecutionState(ctx, id, c)
}

func TestLaunchReleaseRecovery(t *testing.T) {
	for _, cut := range []string{"edit", "repeated", "sync", "refresh-sync", "successor", "sent", "confirmed"} {
		t.Run(cut, func(t *testing.T) {
			rig := newBreakpointRig(t)
			task, order := rig.acceptOrder(t, "bp-refresh")
			id := task.TaskID
			prev := rig.target
			first, err := prev.Project.Claim(t.Context(), client.NewKey(), id, api.ClaimRequest{ClientID: prev.Client.ClientID(), ExecutionID: "first", Owner: "codex", PolicyRevision: prev.PolicyRevision(), BranchMode: prev.BranchMode(), StartOrderID: order.ID, Start: &api.StartInput{Session: "codex pending"}})
			testassert.NoErr(t, err)
			rig.advance(180 * time.Second)
			s := rig.requester
			j, _, err := s.BeginAction("task-launch", id)
			testassert.NoErr(t, err)
			defer func() {
				if j != nil {
					_ = j.Close()
				}
			}()
			req := api.ClaimRequest{ClientID: s.Client.ClientID(), ExecutionID: j.Value.ExecutionID, Owner: "claude", PolicyRevision: s.PolicyRevision(), BranchMode: s.BranchMode(), ExpectedGeneration: first.Claim.Generation, ExpectedRevision: first.Task.Revision, Decision: "user authorized takeover", Start: &api.StartInput{Session: "claude pending"}}
			testassert.NoErr(t, freezeRemoteLaunch(j, id, req, nil, true, ""))
			grant, err := replayLaunchGrant(t.Context(), s, j)
			testassert.NoErr(t, err)
			c := remote.Credential{ServerURL: s.ServerURL, ClientID: req.ClientID, ProjectID: s.Info.ID, TaskID: id, ExecutionID: req.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token}
			probe := &releaseProbe{ProjectService: s.Project, block: cut != "sync"}
			s.Project = probe
			reopen := func() {
				t.Helper()
				testassert.NoErr(t, j.Close())
				var fresh bool
				j, fresh, err = s.BeginAction("task-launch", id)
				testassert.False(t, err != nil || fresh || len(j.Value.Result) == 0, "missing intent fresh=%t err=%v", fresh, err)
			}
			retry := func() error { reopen(); return recoverRemoteLaunch(t.Context(), s, j) }
			if cut == "sync" {
				restore := remote.UseActionSyncForTest(func(root, path string) error { return errSettlementCut })
				t.Cleanup(restore)
				for i := 0; i < 3; i++ {
					if i > 0 {
						reopen()
					}
					err := recoverRemoteLaunch(t.Context(), s, j)
					testassert.False(t, !errors.Is(err, errSettlementCut) || len(probe.keys) != 0, "sent despite failed flush %d: calls=%d err=%v", i, len(probe.keys), err)
				}
				restore()
				err := retry()
				testassert.False(t, len(probe.keys) != 1 || j.Value.Phase != "failed", "flush recovery failed: %v", err)
				return
			}
			if cut == "sent" {
				j.Value.Phase, j.Value.AgentCommand = "launching", remote.AgentCommandSent
				testassert.NoErr(t, s.SaveCredential(c))
				err = abandonUnlaunchedGeneration(t.Context(), s, c, true, j, "")
			} else {
				err = recoverRemoteLaunch(t.Context(), s, j)
			}
			testassert.False(t, !errors.Is(err, errSettlementCut) || len(probe.keys) != 1, "before submit: %v", err)
			probe.block = false
			current, err := s.Project.Show(t.Context(), id)
			testassert.NoErr(t, err)
			text := strings.Replace(current.Text, "## DISCUSSION\n", "## DISCUSSION\n\nUser clarification after takeover.\n", 1)
			edited, err := s.Project.PutDocument(t.Context(), client.NewKey(), id, api.Document{Path: "spec.md", Text: text, ExpectedRevision: current.Revision}, c.Claim())
			testassert.False(t, err != nil || edited.Revision == current.Revision || !strings.Contains(edited.Text, "User clarification"), "edit: %v", err)
			switch cut {
			case "successor":
				rig.advance(180 * time.Second)
				successor, err := prev.Project.Takeover(t.Context(), client.NewKey(), id, api.ClaimRequest{ClientID: prev.Client.ClientID(), ExecutionID: "successor", Owner: "codex", ExpectedGeneration: c.Generation, ExpectedRevision: edited.Revision, Decision: "new user action", BranchMode: prev.BranchMode()})
				testassert.NoErr(t, err)
				err = retry()
				after, readErr := prev.Project.Show(t.Context(), id)
				testassert.False(t, err == nil || readErr != nil || len(probe.keys) != 2 || j.Value.Phase == "failed" || len(j.Value.Result) == 0 || !reflect.DeepEqual(after.Claim, successor.Task.Claim), "successor touched: %v %v claim=%+v", err, readErr, after.Claim)
				return
			case "confirmed", "sent":
				if cut == "confirmed" {
					testassert.NoErr(t, testassert.ErrOf(probe.ProjectService.Execution(t.Context(), client.NewKey(), id, api.ExecutionUpdate{Action: api.ExecutionConfirm}, *c.Claim())))
				}
				requireUnresolved(t, retry())
				testassert.False(t, j.Value.Phase != "unresolved" || len(j.Value.Result) != 0 || len(probe.keys) != 2, "bad fence %s calls=%d", j.Value.Phase, len(probe.keys))
				testassert.NoErr(t, j.Close())
				disk, found, err := s.PeekAction("task-launch", id)
				testassert.False(t, err != nil || !found || disk.Phase != "unresolved" || len(disk.Result) != 0, "missing durable fence: %v", err)
				if _, found, err := s.Credential(id); err != nil || !found {
					t.Fatalf("lost unresolved credential: %v", err)
				}
				return
			case "refresh-sync":
				flushes := 0
				restore := remote.UseActionSyncForTest(func(root, path string) error {
					flushes++
					if flushes == 2 {
						return errSettlementCut
					}
					return nil
				})
				t.Cleanup(restore)
				if err := retry(); !errors.Is(err, errSettlementCut) || len(probe.keys) != 2 || flushes != 2 {
					t.Fatalf("sent refreshed intent before sync: calls=%d flushes=%d err=%v", len(probe.keys), flushes, err)
				}
				restore()
			case "repeated":
				probe.readFailure = true
				if err := retry(); !errors.Is(err, errSettlementCut) || len(probe.keys) != 2 || len(j.Value.Result) == 0 {
					t.Fatalf("lost intent on read failure: %v", err)
				}
				probe.readFailure = false
				probe.lose = true
				if err := retry(); !errors.Is(err, errSettlementCut) || len(probe.keys) != 4 || len(j.Value.Result) == 0 {
					t.Fatalf("lost refreshed intent: %v", err)
				}
				probe.lose = false
			}
			err = retry()
			testassert.False(t, j.Value.Phase != "failed" || len(j.Value.Result) != 0, "recovery failed %s %v", j.Value.Phase, err)
			n := len(probe.keys)
			testassert.False(t, cut != "repeated" && n != 3, "unexpected calls: %v", probe.keys)
			testassert.False(t, n < 3 || probe.keys[0] != probe.keys[1] || probe.keys[0] == probe.keys[n-1] || probe.updates[n-1].ExpectedRevision != edited.Revision || probe.updates[0].ObservationTicket == probe.updates[n-1].ObservationTicket, "unexpected retry sequence %v", probe.keys)
			testassert.False(t, cut == "repeated" && (n != 5 || probe.keys[2] != probe.keys[0] || probe.keys[3] != probe.keys[4] || !reflect.DeepEqual(probe.updates[3], probe.updates[4])), "unstable replay after refresh")
			if _, found, err := s.Credential(id); err != nil || found {
				t.Fatalf("released credential remains: %v", err)
			}
			after, err := s.Project.Show(t.Context(), id)
			testassert.False(t, err != nil || after.Claim == nil || after.Text != edited.Text || after.Revision != edited.Revision || after.Claim.Status != api.ClaimLost || after.Claim.Generation != c.Generation, "lost changes or claim not released: %v %+v", err, after.Claim)
		})
	}
}

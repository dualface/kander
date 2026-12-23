package launch

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/handoffproof"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/worker"
)

type scheduleCommandFailure struct {
	Invocation string `json:"invocation"`
	Command    string `json:"command"`
	TaskID     string `json:"task_id,omitempty"`
	Code       string `json:"code"`
}

func scheduleCommandName(args []string, startOrder string) string {
	if len(args) > 0 && args[0] == "--json" {
		args = args[1:]
	}
	if len(args) > 0 && args[0] == "recover" {
		return "recover"
	}
	if startOrder != "" {
		return "start-order"
	}
	return "start"
}

func scheduleCommandTaskID(args []string) string {
	if len(args) == 0 {
		return ""
	}
	return args[len(args)-1]
}

func scheduleCommandErrorCode(stderr string) string {
	var code string
	_, stopWriteMessage := command.Describe(&api.Error{Code: api.CodeStopWriteRequired, Message: config.Text("remote.shared_stop_required")})
	stopWriteLine := "kander: " + stopWriteMessage
	for line := range strings.SplitSeq(stderr, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "{") {
			var envelope struct {
				Error struct {
					Code string `json:"code"`
				} `json:"error"`
			}
			if json.Unmarshal([]byte(line), &envelope) == nil && envelope.Error.Code != "" {
				code = envelope.Error.Code
			}
			continue
		}
		if code == "" && line == stopWriteLine {
			code = api.CodeStopWriteRequired
		}
	}
	return code
}

func recordScheduleCommandFailure(t *testing.T, path, invocation, cmd, taskID, code string) {
	t.Helper()
	raw, err := json.Marshal(scheduleCommandFailure{Invocation: invocation, Command: cmd, TaskID: taskID, Code: code})
	testassert.NoErr(t, err)
	file, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	testassert.NoErr(t, err)
	_, err = file.Write(append(raw, '\n'))
	testassert.NoErr(t, err)
	testassert.NoErr(t, file.Close())
}

func TestScheduleCommandHelper(t *testing.T) {
	if len(os.Args) < 5 || os.Args[2] != "--" || os.Args[3] != "start" {
		return
	}
	invID := fmt.Sprintf("inv-%d-%d", os.Getpid(), time.Now().UnixNano())
	t.Run(invID, func(t *testing.T) {
		args := os.Args[4:]
		if args[0] == "--json" {
			t.Setenv("TMUX", "/tmp/fake-tmux,1,0")
			t.Setenv("TMUX_PANE", "%7")
			id := args[len(args)-1]
			generation := "g1"
			if strings.HasSuffix(id, "-join-task") {
				generation = "g2"
				defer func() {
					file, err := os.OpenFile(filepath.Join(os.Getenv("SCHEDULE_TEST"), "join-exited"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
					testassert.NoErr(t, err)
					_, err = file.WriteString("x")
					testassert.NoErr(t, err)
					testassert.NoErr(t, file.Close())
				}()
			}
			t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, id, generation))
			t.Setenv("KANBAN_TMUX_LOG", os.Getenv("SCHEDULE_TEST")+"/"+id)
		}
		cmdName := scheduleCommandName(args, os.Getenv("KANDER_START_ORDER"))
		runArgs := args
		if cmdName == "recover" && !slices.Contains(runArgs, "--json") {
			runArgs = append([]string{"--json"}, runArgs...)
		}
		code, stdout, stderr := commandtest.Capture(func() int {
			return commandtest.Run(NewStartCommand(), runArgs...)
		})
		_, _ = os.Stdout.WriteString(stdout)
		_, _ = os.Stderr.WriteString(stderr)
		if code != 0 {
			if logPath := os.Getenv("SCHEDULE_FAILURE_LOG"); logPath != "" {
				recordScheduleCommandFailure(t, logPath, invID, cmdName, scheduleCommandTaskID(args), scheduleCommandErrorCode(stderr))
			}
		}
		testassert.Eq(t, code, 0)
	})
}

func newScheduledFixture(t *testing.T, intercept func(string, http.Handler, http.ResponseWriter, *http.Request) bool) (startBaseFixture, string, api.NewStartAuthorization, *atomic.Bool) {
	f := newStartBaseFixture(t)
	ctx := t.Context()
	root, bin := t.TempDir(), t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	service, err := server.Open(server.Options{DataDir: root, Logger: slog.New(slog.DiscardHandler)})
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = service.Close() })
	handler := service.Handler()
	var dropped atomic.Bool
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if intercept != nil && intercept(bin, handler, w, r) {
			return
		}
		if r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/start-orders") && dropped.CompareAndSwap(false, true) {
			handler.ServeHTTP(httptest.NewRecorder(), r)
			panic(http.ErrAbortHandler)
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(httpServer.Close)
	f.cfg = envConfig("claude", "tmux", nil)
	f.cfg.Project.Name = "lifecycle-project"
	f.cfg.Server.URL = httpServer.URL
	_, err = config.Save(f.cfg)
	testassert.NoErr(t, err)
	f.session, err = remote.Open(ctx, f.cfg, f.cwd)
	testassert.NoErr(t, err)
	initTestPolicy(t, f.session)
	s := f.session
	public, private, err := ed25519.GenerateKey(nil)
	testassert.NoErr(t, err)
	pin := handoffproof.PublicKeyPath(root, s.Info.ID, s.Client.ClientID())
	seed := remote.SharedHostSeedPath(os.Getenv("XDG_CONFIG_HOME"), s.ServerURL, s.Info.ID, s.Client.ClientID())
	for path, data := range map[string][]byte{pin: public, seed: private.Seed()} {
		testassert.NoErr(t, os.MkdirAll(filepath.Dir(path), 0700))
		testassert.NoErr(t, os.WriteFile(path, data, 0600))
	}
	_, err = remote.RegisterProject(s.Home, s.ServerURL, api.ProjectID(s.Info.Name), s.Info.Name, f.cwd, time.Now())
	testassert.NoErr(t, err)
	host, err := remote.HostName(s.Home)
	testassert.NoErr(t, err)
	testassert.NoErr(t, remote.StoreHostScan(s.Home, remote.HostScan{ScannedAt: time.Now(), Path: os.Getenv("PATH"), Projects: []remote.ProjectScan{{ServerURL: s.ServerURL, Project: s.Info.Name, Agents: []remote.AgentScan{{Name: "claude"}}, Launchers: []string{"foreground", "tmux"}}}}))
	policy := s.CurrentPolicy()
	req := api.NewStartAuthorization{Schedule: true, Source: "user", Scope: "task_set", GrantedBy: "operator", DecisionRef: "parallel pairs", TargetHost: host, TargetClientID: s.Client.ClientID(), PolicyEpoch: policy.Epoch, PolicyRevision: policy.Revision, Agent: "claude"}
	exe, err := os.Executable()
	testassert.NoErr(t, err)
	script := filepath.Join(bin, "start")
	testassert.NoErr(t, os.WriteFile(script, []byte(fmt.Sprintf("#!/bin/sh\nSCHEDULE_FAILURE_LOG=%q exec %q -test.run=^TestScheduleCommandHelper$ -- \"$@\" >>%q 2>&1\n", bin+"/output.failures", exe, bin+"/output")), 0700))
	t.Setenv("SCHEDULE_TEST", bin)
	return f, bin, req, &dropped
}
func startScheduleWorker(t *testing.T, s *remote.Session, bin string) func() {
	ctx := t.Context()
	script := bin + "/start"
	wctx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		done <- worker.Serve(wctx, worker.Options{Home: s.Home, Managed: true, AcceptOrders: true, HeartbeatWait: time.Second, StartExecutable: func() (string, error) { return script, nil }, Logger: slog.New(slog.NewTextHandler(os.Stderr, nil))})
	}()
	stop := sync.OnceFunc(func() { cancel(); <-done })
	t.Cleanup(stop)
	return stop
}
func TestScheduleConcurrentSharedChains(t *testing.T) {
	var interrupted, restored atomic.Bool
	f, bin, req, dropped := newScheduledFixture(t, func(bin string, handler http.Handler, w http.ResponseWriter, r *http.Request) bool {
		if !restored.Load() && r.Method == "GET" && strings.HasSuffix(r.URL.Path, "-alpha-head-task/handoff") {
			id := filepath.Base(filepath.Dir(r.URL.Path))
			if _, err := os.Stat(filepath.Join(bin, id)); err == nil {
				interrupted.Store(true)
				http.Error(w, "handoff temporarily offline", http.StatusServiceUnavailable)
				return true
			}
		}
		return false
	})
	s := f.session
	ctx := t.Context()
	pairs := map[string]string{}
	for _, slug := range []string{"alpha", "beta"} {
		tail := f.todo(t, slug+"-tail", "- INTEGRATION_TARGET: v2", "- TASK_BRANCH:")
		head := f.todo(t, slug+"-head", "- INTEGRATION_TARGET: v2", "- TASK_BRANCH:", "- HANDOFF_TO: "+tail.TaskID)
		pairs[head.TaskID] = tail.TaskID
		req.Cards = append(req.Cards, api.AuthorizedCardBinding{TaskID: head.TaskID, Role: board.HandoffRoleHead, OutgoingTaskID: tail.TaskID, ExpectedRevision: head.Revision, ContractDigest: board.ContractDigest(head.Text), IntegrationTarget: "v2"}, api.AuthorizedCardBinding{TaskID: tail.TaskID, Role: board.HandoffRoleTail, IncomingTaskID: head.TaskID, ExpectedRevision: tail.Revision, ContractDigest: board.ContractDigest(tail.Text), IntegrationTarget: "v2"})
	}
	other := f.todo(t, "excluded", "- INTEGRATION_TARGET: v2", "- TASK_BRANCH:")
	view, err := s.Project.TaskHandoff(ctx, req.Cards[0].TaskID)
	testassert.NoErr(t, err)
	req.ExpectedRepository = view.Repository
	_, err = s.Client.Project(s.Info.ID).CreateStartAuthorization(ctx, "", req)
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(bin+"/claude", []byte(`#!/bin/sh
set -eu
test "$1" = --print
test -z "${KANDER_COORDINATOR_EXECUTION_ID:-}"
printf '%s %s %s %s %s\n' "$KANDER_TASK_ID" "$KANDER_EXECUTION_ID" "$PWD" "$(git branch --show-current)" "$(git rev-parse HEAD)" >> "$SCHEDULE_TEST/log"
if test -n "${KANDER_HANDOFF_STAGE:-}"; then
  for i in $(seq 1 100); do
    if test "$(wc -l < "$SCHEDULE_TEST/log")" -ge 2; then break; fi
    sleep 0.1
  done
  test "$(wc -l < "$SCHEDULE_TEST/log")" -ge 2
  echo "$KANDER_TASK_ID" > stage
  git add stage
  git -c user.name=Agent -c user.email=agent@example.invalid commit -m "Finish stage"
  git rev-parse HEAD > "$SCHEDULE_TEST/$KANDER_TASK_ID"
  printf '{"acceptance":"ok","known_issues":"none","interfaces":"stage"}' > "$KANDER_HANDOFF_STAGE"
else
  test -f stage
  touch "$SCHEDULE_TEST/$KANDER_TASK_ID"
fi
`), 0700))
	stop := startScheduleWorker(t, s, bin)
	deadline := time.Now().Add(60 * time.Second)
	for {
		data, _ := os.ReadFile(bin + "/output")
		if interrupted.Load() && strings.Contains(string(data), "--- FAIL: TestScheduleCommandHelper") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("missing driver interruption %s", data)
		}
		time.Sleep(100 * time.Millisecond)
	}
	stop()
	reg := remote.ProjectRegistration{ServerURL: s.ServerURL, Project: s.Info.Name, Root: f.cwd}
	pending, err := remote.PendingScheduledHandoffs(s.Home, reg)
	testassert.NoErr(t, err)
	testassert.True(t, len(pending) > 0)
	shared, err := s.ScheduledSharedHost(f.cwd)
	testassert.NoErr(t, err)
	root, err := s.LocalDataRoot()
	testassert.NoErr(t, err)
	var checked bool
	for _, id := range pending {
		path := filepath.Join(root, "scheduled-handoffs", id+".json")
		data, err := os.ReadFile(path)
		if os.IsNotExist(err) {
			continue
		}
		testassert.NoErr(t, err)
		if !strings.Contains(string(data), "-alpha-head-task") {
			continue
		}
		altered := strings.Replace(string(data), `"ok"`, `"changed"`, 1)
		testassert.True(t, altered != string(data))
		testassert.NoErr(t, os.WriteFile(path, []byte(altered), 0600))
		testassert.True(t, api.IsCode(shared.SubmitScheduledHandoff(ctx, id), api.CodeHandoffConflict))
		testassert.NoErr(t, os.WriteFile(path, data, 0600))
		checked = true
	}
	testassert.True(t, checked)
	restored.Store(true)
	startScheduleWorker(t, s, bin)
	for {
		ok := true
		for _, tail := range pairs {
			if _, err := os.Stat(bin + "/" + tail); err != nil {
				ok = false
			}
		}
		if ok {
			break
		}
		if time.Now().After(deadline) {
			data, _ := os.ReadFile(bin + "/output")
			a, _ := s.Client.Project(s.Info.ID).StartAuthorizations(ctx, "", "")
			t.Fatalf("starts %+v output %s", a.Authorizations[0].Schedule, data)
		}
		time.Sleep(100 * time.Millisecond)
	}
	testassert.True(t, dropped.Load())
	data, err := os.ReadFile(bin + "/log")
	testassert.NoErr(t, err)
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	testassert.Eq(t, len(lines), 4)
	seen := map[string][]string{}
	a, err := s.Client.Project(s.Info.ID).StartAuthorizations(ctx, "", "")
	testassert.NoErr(t, err)
	for _, line := range lines {
		fields := strings.Fields(line)
		st := a.Authorizations[0].Schedule[fields[0]]
		testassert.Eq(t, st.State, board.ScheduleConfirmed)
		testassert.Eq(t, st.Generation, uint64(1))
		testassert.Eq(t, st.ExecutionID, fields[1])
		seen[fields[0]] = fields
	}
	paths := map[string]bool{}
	for head, tail := range pairs {
		h, sub := seen[head], seen[tail]
		testassert.Eq(t, h[2], sub[2])
		testassert.Eq(t, h[3], sub[3])
		testassert.Eq(t, h[4], f.commits["v2"])
		tip, err := os.ReadFile(bin + "/" + head)
		testassert.NoErr(t, err)
		testassert.Eq(t, sub[4], strings.TrimSpace(string(tip)))
		testassert.Eq(t, lifecycleGit(t, h[2], "status", "--porcelain"), "")
		paths[h[2]] = true
	}
	testassert.Eq(t, len(paths), 2)
	card, err := s.Project.Show(ctx, other.TaskID)
	testassert.NoErr(t, err)
	testassert.True(t, card.Claim == nil && card.State == "todo")
}

func TestScheduleConcurrentOrdinaryJoin(t *testing.T) {
	var lost, interrupted, replayed atomic.Pointer[api.ClaimGrant]
	f, bin, req, dropped := newScheduledFixture(t, func(bin string, handler http.Handler, w http.ResponseWriter, r *http.Request) bool {
		if r.Method != "POST" || !strings.HasSuffix(r.URL.Path, "-join-task/claim") {
			return false
		}

		record := httptest.NewRecorder()
		handler.ServeHTTP(record, r)
		var grant api.ClaimGrant
		if json.Unmarshal(record.Body.Bytes(), &grant) == nil && grant.Claim.Generation == 1 {
			exits, _ := os.ReadFile(filepath.Join(bin, "join-exited"))
			if len(exits) == 1 {
				interrupted.Store(&grant)
				panic(http.ErrAbortHandler)
			}
			if len(exits) == 0 {
				lost.Store(&grant)
				panic(http.ErrAbortHandler)
			}
			replayed.Store(&grant)
		}
		w.WriteHeader(record.Code)
		_, _ = w.Write(record.Body.Bytes())
		return true
	})
	s, ctx := f.session, t.Context()
	a := f.todo(t, "first", "- INTEGRATION_TARGET: v2", "- TASK_BRANCH:")
	b := f.todo(t, "second", "- INTEGRATION_TARGET: v2", "- TASK_BRANCH:")
	join, err := s.Project.NewTask(ctx, "", api.NewTask{Type: "feature", Slug: "join", Title: "Join deliveries", Language: "en", Difficulty: "routine", Risk: "low", Scale: "S"})
	testassert.NoErr(t, err)
	join.Text = strings.ReplaceAll(join.Text, "<FILL_IN>", "filled")
	join.Text = strings.Replace(join.Text, "- RESULT:", "- INTEGRATION_TARGET: v2\n- RESULT:", 1)
	join.Text = strings.Replace(join.Text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\nCARD_REVIEW: PASS\n", 1)
	body := strings.Replace(join.Text, "## DISCUSSION\n", "## DISCUSSION\n\n```text\nPREREQUISITES: "+a.TaskID+", "+b.TaskID+"\n```\n", 1)
	join, err = s.Project.PutDocument(ctx, "", join.TaskID, api.Document{Path: "spec.md", Text: body, ExpectedRevision: join.Revision}, nil)
	testassert.NoErr(t, err)
	req.Launcher = "tmux-session"
	req.Agent = ""
	real, err := exec.LookPath("tmux")
	testassert.NoErr(t, err)
	testassert.True(t, strings.Contains(real, "fake-bin"))
	testassert.NoErr(t, os.WriteFile(bin+"/tmux", []byte(fmt.Sprintf(`#!/bin/sh
if test "$1" = respawn-pane; then
  for arg do :; done
  /bin/sh -c "$arg" || exit 1
fi
exec %q "$@"
`, real)), 0700))
	for _, c := range []api.Task{a, b, join} {
		deps, err := board.PrerequisiteIDsFrom(c.Text, c.TaskID)
		testassert.NoErr(t, err)
		req.Cards = append(req.Cards, api.AuthorizedCardBinding{TaskID: c.TaskID, Role: board.HandoffRoleStandalone, Prerequisites: deps, ExpectedRevision: c.Revision, ContractDigest: board.ContractDigest(c.Text), IntegrationTarget: "v2"})
	}
	view, err := s.Project.TaskHandoff(ctx, req.Cards[0].TaskID)
	testassert.NoErr(t, err)
	req.ExpectedRepository = view.Repository
	_, err = s.Client.Project(s.Info.ID).CreateStartAuthorization(ctx, "", req)
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(bin+"/claude", []byte(`#!/bin/sh
set -eu
printf '%s %s %s %s\n' "$KANDER_TASK_ID" "$KANDER_EXECUTION_ID" "$PWD" "$(git rev-parse HEAD)" >> "$SCHEDULE_TEST/log"
sleep 1
`), 0700))
	startScheduleWorker(t, s, bin)
	lines := func(want int) map[string][]string {
		t.Helper()
		deadline := time.Now().Add(90 * time.Second)
		for {
			data, _ := os.ReadFile(bin + "/log")
			results := map[string][]string{}
			for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
				if line == "" {
					continue
				}
				fields := strings.Fields(line)
				testassert.True(t, results[fields[0]] == nil)
				results[fields[0]] = fields
			}
			auth, err := s.Client.Project(s.Info.ID).StartAuthorizations(ctx, "", "")
			testassert.NoErr(t, err)
			ready := len(results) == want
			for id, f := range results {
				st := auth.Authorizations[0].Schedule[id]
				ready = ready && st.State == board.ScheduleConfirmed && st.ExecutionID == f[1]
			}
			if ready {
				return results
			}
			if time.Now().After(deadline) {
				out, _ := os.ReadFile(bin + "/output")
				t.Fatalf("log %s, starts %+v output %s", data, auth.Authorizations[0].Schedule, out)
			}
			time.Sleep(150 * time.Millisecond)
		}
	}
	logs := lines(2)
	testassert.True(t, dropped.Load())
	testassert.True(t, logs[a.TaskID][2] != logs[b.TaskID][2])
	var finish sync.WaitGroup
	release := make(chan struct{})
	for _, c := range []api.Task{a, b} {
		testassert.Eq(t, logs[c.TaskID][3], f.commits["v2"])
		done := scheduledDelivery(t, f, c.TaskID, logs[c.TaskID][2])
		finish.Go(func() {
			select {
			case <-release:
				done()
			case <-ctx.Done():
			}
		})
	}
	close(release)
	finish.Wait()
	logs = lines(3)
	testassert.True(t, lost.Load() != nil && interrupted.Load() != nil && replayed.Load() != nil)
	testassert.Eq(t, lost.Load().Claim.ExecutionID, interrupted.Load().Claim.ExecutionID)
	testassert.Eq(t, lost.Load().Claim.ExecutionID, replayed.Load().Claim.ExecutionID)
	testassert.True(t, logs[join.TaskID][1] != lost.Load().Claim.ExecutionID)
	current, err := s.Project.Show(ctx, join.TaskID)
	testassert.NoErr(t, err)
	testassert.Eq(t, current.Claim.Generation, uint64(2))
	testassert.Eq(t, logs[join.TaskID][3], lifecycleGit(t, f.bare, "rev-parse", "v2"))
}

func scheduledDelivery(t *testing.T, f startBaseFixture, id, dir string) func() {
	t.Helper()
	s, ctx := f.session, t.Context()
	cred, ok, err := s.Credential(id)
	testassert.NoErr(t, err)
	testassert.True(t, ok)
	own := cred.Claim()
	shown, err := s.Project.Show(ctx, id)
	testassert.NoErr(t, err)
	text := strings.ReplaceAll(shown.Text, "- [ ]", "- [x]")
	text = strings.Replace(text, "## SUMMARY\n", "## SUMMARY\n\nCompleted.\n", 1)
	_, err = s.Project.PutDocument(ctx, "", id, api.Document{Path: "spec.md", Text: text, ExpectedRevision: shown.Revision}, own)
	testassert.NoErr(t, err)
	_, err = s.Client.Project(s.Info.ID).RecordResiduals(ctx, "", id, api.ResidualRecord{None: true}, own)
	testassert.NoErr(t, err)
	base := lifecycleGit(t, f.bare, "rev-parse", "v2")
	lifecycleGit(t, dir, "fetch", "origin", "v2")
	lifecycleGit(t, dir, "merge", "--ff-only", "FETCH_HEAD")
	testassert.NoErr(t, os.WriteFile(filepath.Join(dir, id), []byte(id), 0600))
	lifecycleGit(t, dir, "add", id)
	lifecycleGit(t, dir, "-c", "user.name=Agent", "-c", "user.email=test@example.invalid", "commit", "-m", "Complete "+id)
	commit := lifecycleGit(t, dir, "rev-parse", "HEAD")
	_, err = s.PublishCommit(ctx, dir, id, commit, cred)
	testassert.NoErr(t, err)
	_, err = s.Project.Move(ctx, "", id, api.Move{State: "review", DeliveryCommit: commit}, own)
	testassert.NoErr(t, err)
	plan := board.ReviewPlan{Schema: 1, PlanID: "plan-" + id, Sealed: true, Author: "claude", Basis: "Git integration fixture", CWD: "project:" + s.Info.ID, ReportLanguage: "en", TaskIDs: []string{id}, PolicyRevision: s.PolicyRevision(), Batches: []board.ReviewPlanBatch{{BatchID: "batch-" + id, TaskIDs: []string{id}, Base: base, TargetCommit: commit, Requirements: map[string]string{"PMQA": "N/A: fixture", "Security": "N/A: fixture"}}}}
	_, err = s.Project.ReviewPlan(ctx, "", plan, own)
	testassert.NoErr(t, err)
	raw, err := s.Project.ReviewBatchView(ctx, "batch-"+id)
	testassert.NoErr(t, err)
	var view board.ReviewBatchView
	testassert.NoErr(t, json.Unmarshal(raw, &view))
	request := board.ReviewCloseRequest{BatchID: view.Batch.BatchID, ExpectedRevision: view.Batch.Revision, ViewHash: board.ReviewViewDigest(view), Author: "claude", Roles: map[string]board.ReviewRoleConclusion{}}
	edges, _, err := board.ReviewClosureEdges(view, request)
	testassert.NoErr(t, err)
	_, err = s.Project.ReviewClose(ctx, "", map[string]any{"request": request, "evidence": board.ReviewGitEvidence{CWD: plan.CWD, Head: commit, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges}}, own)
	testassert.NoErr(t, err)
	_, err = s.Integrate(ctx, dir, remote.IntegrationOptions{OperationID: "integrate-" + id, Purpose: "deliver", TargetRef: "refs/heads/v2", Commit: commit, TaskID: id, Decision: "deliver the closed review"})
	testassert.NoErr(t, err)
	return func() {
		_, err := s.MoveTask(ctx, id, api.Move{State: "done", Result: "completed"})
		if err != nil {
			t.Error(err)
		}
	}
}

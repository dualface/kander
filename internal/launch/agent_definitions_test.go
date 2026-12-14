package launch

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func appendAgentDefDir(t *testing.T, dir string) {
	t.Helper()
	prev := config.AgentDefinitionDirs
	config.AgentDefinitionDirs = func() []config.AgentDefinitionDir {
		return append(slices.Clone(prev()), config.AgentDefinitionDir{Source: config.AgentSourceGlobal, Path: dir})
	}
	config.ReloadAgentDefinitions()
	t.Cleanup(func() {
		config.AgentDefinitionDirs = prev
		config.ReloadAgentDefinitions()
	})
}

func disableBuiltinRename(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	for _, name := range config.EmbeddedAgentNames() {
		def := config.AgentFor(name)
		if def.RenameCommand == "" {
			continue
		}
		def.SchemaVersion = config.AgentSchemaVersion
		def.Name = name
		def.DefinitionDir = ""
		def.RenameCommand = ""
		data := testkit.MarshalJSON(t, def)
		testassert.NoErr(t, os.WriteFile(filepath.Join(dir, name+".json"), data, 0o600))
	}
	appendAgentDefDir(t, dir)
}

func installGlobalAgent(t *testing.T, name string, doc map[string]any) {
	t.Helper()
	dir := t.TempDir()
	doc["schema_version"] = 2
	doc["name"] = name
	data := testkit.MarshalJSON(t, doc)
	testassert.NoErr(t, os.WriteFile(filepath.Join(dir, name+".json"), data, 0o600))
	appendAgentDefDir(t, dir)
}

func installGlobalAgentDef(t *testing.T, name string, def config.AgentDefinition) {
	t.Helper()
	def.SchemaVersion = config.AgentSchemaVersion
	def.Name = name
	def.DefinitionDir = ""
	data := testkit.MarshalJSON(t, def)
	dir := t.TempDir()
	testassert.NoErr(t, os.WriteFile(filepath.Join(dir, name+".json"), data, 0o600))
	appendAgentDefDir(t, dir)
}

func TestBuiltinAgentArguments(t *testing.T) {
	session := AgentSession{Agent: "codex", Reference: "session-id"}
	for _, test := range []struct {
		agent         string
		start, resume []string
	}{
		{"codex", []string{"--model", "model", "--config", `model_reasoning_effort="high"`, "--dangerously-bypass-approvals-and-sandbox"}, []string{"resume", "--model", "model", "--config", `model_reasoning_effort="high"`, "--dangerously-bypass-approvals-and-sandbox", "session-id"}},
		{"claude", []string{"--model", "model", "--effort", "high", "--dangerously-skip-permissions", "--session-id", "session-id"}, []string{"--model", "model", "--effort", "high", "--dangerously-skip-permissions", "--resume", "session-id"}},
		{"grok", []string{"--model", "model", "--effort", "high", "--permission-mode", "bypassPermissions", "--session-id", "session-id"}, []string{"--model", "model", "--effort", "high", "--permission-mode", "bypassPermissions", "--resume", "session-id"}},
		{"cursor", []string{"--model", "model", "--trust", "--force", "--resume", "session-id"}, []string{"--model", "model", "--trust", "--force", "--resume", "session-id"}},
		{"devin", []string{"--model", "model", "--permission-mode", "dangerous", "--respect-workspace-trust", "false", "--"}, []string{"--model", "model", "--permission-mode", "dangerous", "--respect-workspace-trust", "false", "--resume", "session-id", "--"}},
		{"opencode", []string{"--model", "model", "--auto", "--prompt"}, []string{"--model", "model", "--session", "session-id", "--auto", "--prompt"}},
		{"kimi", []string{"--auto", "--model", "model"}, []string{"--auto", "--model", "model", "--session", "session-id"}},
		{"droid", []string{"--auto", "high"}, []string{"--auto", "high", "--resume", "session-id"}},
		{"agy", []string{"--model", "model", "--effort", "high", "--dangerously-skip-permissions", "--prompt-interactive"}, []string{"--conversation", "session-id", "--model", "model", "--effort", "high", "--dangerously-skip-permissions", "--prompt-interactive"}},
	} {
		t.Run(test.agent, func(t *testing.T) {
			session.Agent = test.agent
			for _, resume := range []bool{false, true} {
				want := test.start
				if resume {
					want = test.resume
				}
				got, err := agentArguments(test.agent, map[string]string{"standard_model": "model", "standard_effort": "high"}, "standard", session, resume)
				testassert.False(t, err != nil || !reflect.DeepEqual(got, want), "%q != %q: %v", got, want, err)
			}
		})
	}
}

// The configuration accepts an agent whose program does not resolve, so the
// launch is the step that refuses it.
func TestRequireAgentProgramRefusesMissingExecutable(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing-agent")
	installGlobalAgent(t, "custom", map[string]any{
		"path":    missing,
		"args":    map[string]any{"start": []string{"--session-id", "{session}"}, "resume": []string{"--resume", "{session}"}},
		"session": map[string]any{"mode": "generated"},
	})
	cfg := envConfig("custom", "tmux", nil)
	program, err := requireAgentProgram("custom", cfg)
	testassert.False(t, program != nil || err == nil || err.Error() != config.Text("launch.agent_is_not_in_path", missing), "%+v %v", program, err)
}

func TestAllocatedAgentSession(t *testing.T) {
	testkit.SkipOnWindows(t, "fake agents are POSIX shell scripts")
	_, _, bin := setupBoard(t)
	allocator := filepath.Join(bin, "allocator")
	for _, test := range []struct {
		output, parse string
		exit          int
		bad           bool
		usePathToken  bool
	}{
		{"allocated-id", process.ParseRaw, 0, false, false},
		{"allocated-id", process.ParseRaw, 0, false, true},
		{`{"id":"json-id"}`, "json_field:id", 0, false, false},
		{`{"id":42}`, "json_field:id", 0, true, false},
		{"two\nlines", process.ParseRaw, 0, true, false},
		{"ok", process.ParseRaw, 1, true, false},
	} {
		script := "#!/bin/sh\nprintf '%s' '" + test.output + "'\nexit " + itoa(test.exit) + "\n"
		testassert.NoErr(t, os.WriteFile(allocator, []byte(script), 0700))
		cmd0 := allocator
		var prog *process.AgentProgram
		if test.usePathToken {
			cmd0 = "{path}"
			prog = &process.AgentProgram{Path: allocator}
		}
		id, err := allocateAgentSession(sessionLaunch{
			Program: prog,
			Definition: &config.AgentSessionDefinition{
				Mode: "allocated",
				Allocate: &config.SessionAllocate{
					Command: []string{cmd0, "literal $(no-shell)"},
					Output:  &process.OutputSpec{Source: process.SourceStdout, Parse: test.parse},
				},
			},
		})
		testassert.False(t, (err != nil) != test.bad || (!test.bad && id == ""), "id=%q err=%v", id, err)
	}
}

func TestTemplateStartAppendsPromptAndUsesConfiguredProgram(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	root, _, bin := setupBoard(t)
	installGlobalAgent(t, "custom", map[string]any{
		"path":         filepath.Join(bin, "claude"),
		"process_name": "node",
		"args":         map[string]any{"start": []string{"--model", "{model}", "--session-id", "{session}"}, "resume": []string{"--resume", "{session}"}},
		"session":      map[string]any{"mode": "generated"},
	})
	cfg := envConfig("custom", "tmux", nil)
	loadEffective = func() (*config.Config, error) { return cfg, nil }
	var got []string
	previous := newShellInvocation
	newShellInvocation = func(p process.AgentProgram, args []string, env map[string]string) (process.ProcessInvocation, error) {
		got = append([]string{p.Path}, args...)
		return previous(p, args, env)
	}
	t.Cleanup(func() { newShellInvocation = previous })
	id, _ := makeTodo(t, root, "custom-template")
	testassert.NoErr(t, testassert.ErrOf3(capture(t, func() error { return commandStart(root, "custom", "tmux", id) })))
	testassert.False(t, got[0] != filepath.Join(bin, "claude") || got[1] != "--session-id" || !strings.Contains(got[len(got)-1], "UTF-8"), "%q", got)
}

func TestNoneSessionArgumentsDoNotReuseTerminalIdentity(t *testing.T) {
	installGlobalAgent(t, "noneagent", map[string]any{
		"path":    "noneagent",
		"args":    map[string]any{"start": []string{"--flag"}, "resume": []string{"--flag"}},
		"session": map[string]any{"mode": "none"},
	})
	cfg := config.DefaultConfig()
	args, err := agentArguments("noneagent", nil, "small", AgentSession{Agent: "noneagent", Reference: "terminal-marker"}, false, cfg)
	testassert.NoErr(t, err)
	for _, arg := range args {
		testassert.False(t, arg == "--resume" || arg == "--session-id" || arg == "terminal-marker", "none passed session identity: %q", args)
	}
}

// snapshotHost is one client home against a shared server.
func snapshotHost(t *testing.T, url, name string) (*remote.Session, *config.Config) {
	t.Helper()
	t.Setenv(remote.EnvClientHome, filepath.Join(t.TempDir(), name))
	cfg := config.DefaultConfig()
	cfg.Server.URL = url
	cfg.Project.Name = "snapshot-project"
	dir, err := filepath.Abs(".")
	testassert.NoErr(t, err)
	session, err := remote.Open(t.Context(), cfg, dir)
	testassert.NoErr(t, err)
	return session, cfg
}

func snapshotServer(t *testing.T) string {
	t.Helper()
	srv, err := server.Open(server.Options{DataDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	httpServer := httptest.NewServer(srv.Handler())
	t.Cleanup(func() { httpServer.Close(); _ = srv.Close() })
	t.Chdir(t.TempDir())
	t.Setenv(board.EnvBoardDir, filepath.Join(t.TempDir(), "forbidden-board"))
	return httpServer.URL
}

func readyCard(t *testing.T, session *remote.Session, slug, group string) api.Task {
	t.Helper()
	task, err := session.Project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: slug, Title: "Snapshot " + slug, Language: "en", Difficulty: "standard", Risk: "low", Scale: "S"})
	testassert.NoErr(t, err)
	text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
	review := "SELF_REVIEW: PASS\n"
	if group != "" {
		text = strings.Replace(text, "- TASK_GROUP:", "- TASK_GROUP: "+group, 1)
		review += "CARD_REVIEW: PASS\n"
	}
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\n"+review, 1)
	task, err = session.Project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)
	testassert.NoErr(t, err)
	task, err = session.Project.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil)
	testassert.NoErr(t, err)
	return task
}

func policyMode(t *testing.T, session *remote.Session, mode string) {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.Git.BranchMode = mode
	putTestPolicy(t, session, cfg)
}

// The end-to-end case of the card: a group claimed while the policy says
// main-develop keeps that branch model after the policy moves to main-only.
// The coordinator view still shows it, the start branch of a member is
// computed from it, and the dispatch evidence check accepts develop and
// refuses main for the group. A group claimed afterwards, by a host whose
// policy read is stale, gets main-only after the client refreshed it.
func TestGroupSnapshotKeepsTheMainlineAfterThePolicyChanges(t *testing.T) {
	url := snapshotServer(t)
	a, cfgA := snapshotHost(t, url, "host-a")
	policyMode(t, a, config.GitBranchModeMainDevelop)
	b, _ := snapshotHost(t, url, "host-b")
	group := "20261127-snapshot-group"
	members := []string{readyCard(t, a, "snapshot-one", group).TaskID, readyCard(t, a, "snapshot-two", group).TaskID}
	testassert.NoErr(t, testassert.ErrOf(b.AcquireCoordinator(t.Context(), board.CoordinatorClaim{GroupID: group, Owner: "codex", Token: "public-label", Basis: "snapshot fixture", Members: members}, "snapshot fixture")))

	policyMode(t, a, config.GitBranchModeMainOnly)
	testassert.NoErr(t, a.RefreshPolicy(t.Context()))
	testassert.Eq(t, cfgA.Git.BranchMode, config.GitBranchModeMainOnly, "host A does not work with the new policy")
	view, err := a.Project.Group(t.Context(), group)
	testassert.False(t, err != nil || view.Claim == nil || view.Claim.BranchSnapshot == nil || view.Claim.BranchSnapshot.BranchMode != config.GitBranchModeMainDevelop, "coordinator view: %+v %v", view.Claim, err)
	shown, err := json.Marshal(coordinatorShowResult{CoordinatorCheckpoint: *view.Checkpoint, BranchSnapshot: groupSnapshot(view)})
	testassert.False(t, err != nil || !strings.Contains(string(shown), `"branch_snapshot":{"branch_mode":"main-develop","policy_revision":1,"scope":"group"}`) || !strings.Contains(string(shown), `"group_id":"`+group+`"`), "coordinator show: %s %v", shown, err)
	member, err := a.Project.Show(t.Context(), members[0])
	testassert.NoErr(t, err)
	snapshot, err := branchSnapshotOf(t.Context(), a, member)
	testassert.False(t, err != nil || snapshot == nil || snapshot.Scope != api.BranchSnapshotGroup, "member snapshot: %+v %v", snapshot, err)
	testassert.Eq(t, mainlineFor(cfgA, snapshot), "develop", "member mainline")
	branch, err := startBranch(cfgA, member.Text, snapshot)
	testassert.False(t, err != nil || branch != "group/"+group, "member start branch: %s %v", branch, err)

	cwd, first := integrationGit(t)
	gitIn(t, cwd, "branch", "main", first)
	useGitBranchMode(t, config.GitBranchModeMainOnly)
	testassert.NoErr(t, checkIntegrationTarget(t.Context(), targetEvidence(cwd, first, "refs/heads/develop"), "", snapshot, false), "develop refused for the group")
	testassert.Err(t, checkIntegrationTarget(t.Context(), targetEvidence(cwd, first, "refs/heads/main"), "", snapshot, false), "main accepted for the group")

	// Host B still works with the policy it read before the change.
	later := "20261127-later-snapshot-group"
	laterMember := readyCard(t, a, "later-one", later).TaskID
	grant, err := b.AcquireCoordinator(t.Context(), board.CoordinatorClaim{GroupID: later, Owner: "codex", Token: "public-label", Basis: "snapshot fixture", Members: []string{laterMember}}, "snapshot fixture")
	testassert.NoErr(t, err, "stale group claim was not retried")
	if s := grant.Claim.BranchSnapshot; s == nil || s.BranchMode != config.GitBranchModeMainOnly || s.PolicyRevision != b.PolicyRevision() {
		t.Fatalf("later group snapshot: %+v (host B at revision %d)", s, b.PolicyRevision())
	}
}

// Without a snapshot the mainline branch stays that of the configuration;
// with one, the configuration is not read.
func TestStartBranchFollowsTheSnapshot(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Git.BranchMode = config.GitBranchModeMainOnly
	develop := &api.BranchSnapshot{BranchMode: config.GitBranchModeMainDevelop, Scope: api.BranchSnapshotTask}
	card := "# Card\n\n- TYPE: Feature\n"
	for _, tc := range []struct {
		snapshot *api.BranchSnapshot
		want     string
	}{{nil, "main"}, {develop, "develop"}} {
		branch, err := startBranch(cfg, card, tc.snapshot)
		testassert.False(t, err != nil || branch != tc.want, "snapshot %+v: %s %v", tc.snapshot, branch, err)
	}
	targetMain := "# Card\n\n- TYPE: Feature\n- INTEGRATION_TARGET: main\n"
	testassert.Err(t, testassert.ErrOf(startBranch(cfg, targetMain, develop)), "main accepted as a target under a main-develop snapshot")
	testassert.Err(t, verifyPortableWrapUpTarget(t.TempDir(), "main", "refs/heads/main", develop), "main accepted as a wrap-up target under a main-develop snapshot")
}

// The launch journal of a claim refused as stale takes the new revision in
// one save and resends the claim with its key.
func TestJournaledClaimTakesTheNewPolicyRevision(t *testing.T) {
	url := snapshotServer(t)
	session, _ := snapshotHost(t, url, "host-journal")
	policyMode(t, session, config.GitBranchModeMainDevelop)
	testassert.NoErr(t, session.RefreshPolicy(t.Context()))
	frozen := session.PolicyRevision()
	task := readyCard(t, session, "journal-claim", "")
	policyMode(t, session, config.GitBranchModeMainOnly)
	request := api.ClaimRequest{ClientID: session.Client.ClientID(), ExecutionID: "journal-execution", Owner: "codex", PolicyRevision: frozen, BranchMode: config.GitBranchModeMainDevelop}
	journal, _, err := session.BeginAction("journal-claim-test", task.TaskID)
	testassert.NoErr(t, err)
	testassert.NoErr(t, freezeRemoteLaunch(journal, task.TaskID, request, nil, false, ""))
	key := journal.Value.ClaimKey
	grant, err := claimJournaled(t.Context(), session, journal, nil)
	if err != nil {
		journal.Close()
		t.Fatal(err)
	}
	testassert.False(t, journal.Value.ClaimKey != key || journal.Value.ClaimInput.PolicyRevision != frozen+1 || journal.Value.ClaimInput.BranchMode != config.GitBranchModeMainOnly, "journal: %+v", journal.Value)
	testassert.NoErr(t, journal.Close())
	saved, found, err := session.PeekAction("journal-claim-test", task.TaskID)
	testassert.False(t, err != nil || !found || saved.ClaimInput == nil || saved.ClaimInput.PolicyRevision != frozen+1, "saved journal: %+v %v", saved, err)
	s := grant.Claim.BranchSnapshot
	testassert.False(t, s == nil || s.BranchMode != config.GitBranchModeMainOnly, "snapshot: %+v", s)
}

// A card without a declared integration target integrates into the mainline
// branch of its branch snapshot: a distributed wrap-up receipt for another
// branch is refused, even after the policy moved to that branch's model. A
// card claimed before snapshots keeps letting the receipt supply the target.
func TestPortableWrapUpTargetDefaultsToTheSnapshotMainline(t *testing.T) {
	cwd, _ := integrationGit(t)
	refused := launchError("board.dispatch_evidence_invalid", "integration CWD or target ref").Error()
	develop := &api.BranchSnapshot{BranchMode: config.GitBranchModeMainDevelop, Scope: api.BranchSnapshotGroup}
	mainOnly := &api.BranchSnapshot{BranchMode: config.GitBranchModeMainOnly, PolicyRevision: 2, Scope: api.BranchSnapshotTask}
	useGitBranchMode(t, config.GitBranchModeMainOnly)
	for _, tc := range []struct {
		name     string
		snapshot *api.BranchSnapshot
		ref      string
		ok       bool
	}{
		{"main-develop snapshot, develop", develop, "refs/heads/develop", true},
		{"main-develop snapshot, main", develop, "refs/heads/main", false},
		{"main-develop snapshot, other branch", develop, "refs/heads/v2", false},
		{"main-only snapshot, main", mainOnly, "refs/heads/main", true},
		{"main-only snapshot, develop", mainOnly, "refs/heads/develop", false},
		{"no snapshot", nil, "refs/heads/v2", true},
	} {
		err := verifyPortableWrapUpTarget(cwd, "", tc.ref, tc.snapshot)
		testassert.CheckFalse(t, tc.ok && err != nil || !tc.ok && (err == nil || err.Error() != refused), "%s: %v", tc.name, err)
	}
	testassert.False(t, !portableTargetNeedsSnapshot("") || !portableTargetNeedsSnapshot("main") || portableTargetNeedsSnapshot("v2"), "the snapshot lookup does not cover the default target")
}

// The coordinator Git facts of a wrap-up are checked against the group's
// snapshot through the service: a group claimed under main-develop keeps
// refusing an integration receipt for main after the policy moved to
// main-only, before any receipt or Git verification.
func TestCoordinatorWrapUpFactsRefuseAReceiptOutsideTheSnapshotMainline(t *testing.T) {
	url := snapshotServer(t)
	a, _ := snapshotHost(t, url, "host-a")
	policyMode(t, a, config.GitBranchModeMainDevelop)
	b, _ := snapshotHost(t, url, "host-b")
	group := "20261127-wrap-up-target-group"
	member := readyCard(t, a, "wrap-up-target", group).TaskID
	testassert.NoErr(t, testassert.ErrOf(b.AcquireCoordinator(t.Context(), board.CoordinatorClaim{GroupID: group, Owner: "codex", Token: "public-label", Basis: "snapshot fixture", Members: []string{member}}, "snapshot fixture")))
	policyMode(t, a, config.GitBranchModeMainOnly)

	cwd, _ := integrationGit(t)
	refused := launchError("board.dispatch_evidence_invalid", "integration CWD or target ref").Error()
	facts := board.CoordinatorGitFacts{Integration: board.DispatchIntegration{TaskID: member, TargetRef: "refs/heads/main"}}
	err := verifyRemoteCoordinatorGitFacts(t.Context(), a, cwd, facts)
	testassert.False(t, err == nil || err.Error() != refused, "a receipt for main passed the group's main-develop snapshot: %v", err)
	// develop passes the target check and reaches the receipt verification,
	// which refuses this incomplete receipt for its own reason.
	facts.Integration.TargetRef = "refs/heads/develop"
	if err := verifyRemoteCoordinatorGitFacts(t.Context(), a, cwd, facts); err == nil || err.Error() == refused {
		t.Fatalf("develop was refused as the target of the group: %v", err)
	}
}

// The review end-to-end case of the card, with two client homes: host A sets a
// policy that requires PMQA for large tasks while host B's own configuration
// skips it. B's batch that marks PMQA N/A without a decision record is
// refused, and the same batch quoting a decision record of the card is
// accepted and records it.
func TestReviewPolicyOfOneHostBindsTheBatchesOfAnother(t *testing.T) {
	url := snapshotServer(t)
	a, _ := snapshotHost(t, url, "host-a")
	required := config.DefaultConfig()
	required.ReviewStages["large"]["PMQA"] = "required"
	putTestPolicy(t, a, required)

	t.Setenv(remote.EnvClientHome, filepath.Join(t.TempDir(), "host-b"))
	local := config.DefaultConfig()
	local.Server.URL, local.Project.Name = url, "snapshot-project"
	local.ReviewStages["large"]["PMQA"] = "skip"
	dir, err := filepath.Abs(".")
	testassert.NoErr(t, err)
	b, err := remote.Open(t.Context(), local, dir)
	testassert.NoErr(t, err)
	testassert.Eq(t, config.LocalPolicyValues(local).ReviewStages["large"]["PMQA"], "skip", "host B's own configuration")

	task, err := b.Project.NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: "two-homes", Title: "Two homes", Language: "en", Large: true})
	testassert.NoErr(t, err)
	text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\nCARD_REVIEW: PASS\n", 1)
	task, err = b.Project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(b.Project.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil)))
	grant, err := b.Project.Claim(t.Context(), "", task.TaskID, api.ClaimRequest{ClientID: b.Client.ClientID(), ExecutionID: "two-homes", Owner: "codex", PolicyRevision: b.PolicyRevision(), BranchMode: b.BranchMode()})
	testassert.NoErr(t, err)
	proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	plan := board.ReviewPlan{Schema: 1, PlanID: "two-homes-plan", Author: "codex", Basis: "two homes", CWD: "project:" + b.Info.ID, ReportLanguage: "en", TaskIDs: []string{task.TaskID}, PolicyRevision: b.PolicyRevision(),
		Batches: []board.ReviewPlanBatch{{BatchID: "two-homes-batch", TaskIDs: []string{task.TaskID}, Base: strings.Repeat("a", 40), TargetCommit: strings.Repeat("b", 40), Requirements: map[string]string{"PMQA": "N/A: host B skips it", "Security": "required"}}}}
	_, err = b.Project.ReviewPlan(t.Context(), "two-homes-missing", plan, &proof)
	testassert.True(t, api.IsCode(err, api.CodePolicyRequirementUnmet), "host B's N/A without a decision: %v", err)
	decision, err := b.Project.RecordDecision(t.Context(), "", task.TaskID, api.DecisionHuman, api.DecisionInput{Question: "Skip PMQA for this card?", Options: []api.DecisionOption{{Key: "skip", Label: "Skip"}}, Answer: "skip", Channel: "web", RecordedBy: "reported-account"})
	testassert.NoErr(t, err)
	plan.Batches[0].RequirementDecisions = map[string]string{"PMQA": decision.ID}
	testassert.NoErr(t, testassert.ErrOf(b.Project.ReviewPlan(t.Context(), "two-homes-decided", plan, &proof)), "host B's N/A with a decision")
	raw, err := a.Project.ReviewResource(t.Context(), "batches", "two-homes-batch")
	var batch board.ReviewBatch
	if err == nil {
		err = json.Unmarshal(raw, &batch)
	}
	testassert.False(t, err != nil || batch.PolicyRevision != a.PolicyRevision() || batch.RequirementDecisions["PMQA"] != decision.ID, "batch read by host A: %+v %v", batch, err)
}

// useChatConfig sets the Chat Agent and launcher for PreviewChat/StartChat.
func useChatConfig(t *testing.T, agent, launcher string) {
	t.Helper()
	oldLoad := loadEffective
	loadEffective = func() (*config.Config, error) {
		cfg := envConfig("codex", launcher, map[string]string{"large": agent, "small": "codex"})
		cfg.ChatAgent = agent
		return cfg, nil
	}
	t.Cleanup(func() { loadEffective = oldLoad })
}

// captureTaskFile records the body and path of every task file StartChat creates.
func captureTaskFile(t *testing.T) (body, path *string) {
	t.Helper()
	body, path = new(string), new(string)
	oldCreate := createTaskFile
	createTaskFile = func(text, prefix string, trailer process.TaskFileTrailer) (string, error) {
		created, err := oldCreate(text, prefix, trailer)
		*body, *path = text, created
		return created, err
	}
	t.Cleanup(func() { createTaskFile = oldCreate })
	return body, path
}

func TestStartChatHandsTheMessageWithoutBoardWrites(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	root, _, _ := setupBoard(t)
	useChatConfig(t, "claude", "tmux")
	oldNow := nowFn
	nowFn = func() time.Time { return time.Date(2026, 9, 14, 18, 5, 9, 0, time.Local) }
	t.Cleanup(func() { nowFn = oldNow })
	body, taskFile := captureTaskFile(t)
	message := "first line\nsecond line with \"quotes\" & $HOME"

	result, err := StartChat(ChatRequest{Root: root, Message: message})
	testassert.NoErr(t, err)
	testassert.False(t, result.Agent != "claude" || result.Launcher != "tmux", "result=%+v", result)
	testassert.True(t, strings.HasPrefix(result.Address, "tmux:"), "address must carry the launcher prefix for focus: %q", result.Address)
	testassert.True(t, strings.HasSuffix(*body, "\n\n"+message), "task file body must preserve the message verbatim: %q", *body)
	data, err := os.ReadFile(*taskFile)
	testassert.NoErr(t, err, "task file handed to the agent must stay")
	testassert.Contains(t, string(data), "\n\n"+message+"\n", "task file content")
	testassert.True(t, strings.HasPrefix(filepath.Base(*taskFile), "kander-chat-"), "task file=%s", *taskFile)
	testassert.Contains(t, mustRead(t, filepath.Join(root, "tmux.log")), "chat-20260914-180509", "window name missing from tmux calls")
	command := lastCommand(t, root)
	testassert.False(t, !strings.Contains(command, "claude") || !strings.Contains(command, *taskFile), "command=%s", command)
	testassert.NotContains(t, command, "second line", "the message must not reach the command line")
	for _, state := range board.States {
		entries, err := os.ReadDir(filepath.Join(root, state))
		testassert.NoErr(t, err)
		testassert.Eq(t, len(entries), 0, "chat wrote board state %s: %v", state, entries)
	}
}

func TestStartChatFailureClosesTheContainerAndTaskFile(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	root, _, _ := setupBoard(t)
	useChatConfig(t, "claude", "tmux")
	_, taskFile := captureTaskFile(t)
	t.Setenv("KANBAN_TMUX_RESPAWN_FAIL", "1")
	testassert.Err(t, testassert.ErrOf(StartChat(ChatRequest{Root: root, Message: "hello"})), "expected the launch to fail")
	kill, err := os.ReadFile(filepath.Join(root, "tmux.log.kill"))
	testassert.False(t, err != nil || !strings.Contains(string(kill), "kill-window"), "created window was not closed: %q %v", kill, err)
	testassert.NotEq(t, *taskFile, "", "task file was not created")
	if _, err := os.Stat(*taskFile); !os.IsNotExist(err) {
		t.Fatalf("failed launch left task file %s", *taskFile)
	}
}

func TestStartChatReportsAContainerItCouldNotClose(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	root, _, fakeBin := setupBoard(t)
	useChatConfig(t, "claude", "tmux")
	t.Setenv("KANBAN_TMUX_RESPAWN_FAIL", "1")
	wrapper := t.TempDir()
	script := "#!/bin/sh\nif [ \"$1\" = kill-window ]; then echo kill-window refused >&2; exit 1; fi\nexec " + filepath.Join(fakeBin, "tmux") + " \"$@\"\n"
	testassert.NoErr(t, os.WriteFile(filepath.Join(wrapper, "tmux"), []byte(script), 0o755))
	t.Setenv("PATH", wrapper+string(os.PathListSeparator)+os.Getenv("PATH"))
	testassert.ErrContains(t, testassert.ErrOf(StartChat(ChatRequest{Root: root, Message: "hello"})), "kill-window refused", "the close failure must be reported")
}

func TestStartChatRejectsBeforeCreatingAnything(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	root, _, _ := setupBoard(t)
	for _, tc := range []struct {
		name, launcher, message, want string
	}{
		{"blank message", "tmux", " \n\t", "chat"},
		{"foreground launcher", "foreground", "hello", "foreground"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			useChatConfig(t, "claude", tc.launcher)
			_, taskFile := captureTaskFile(t)
			testassert.ErrContains(t, testassert.ErrOf(StartChat(ChatRequest{Root: root, Message: tc.message})), tc.want)
			testassert.Eq(t, *taskFile, "", "rejected chat created task file")
			testassert.Err(t, testassert.ErrOf(os.Stat(filepath.Join(root, "tmux.log"))), "rejected chat created a container")
		})
	}
}

func TestPreviewChatResolvesTheChatAgentAndRefusesTerminalLaunchers(t *testing.T) {
	setupBoard(t)
	useChatConfig(t, "grok", "tmux")
	preview, err := PreviewChat()
	testassert.NoErr(t, err)
	testassert.False(t, preview.Agent != "grok" || preview.Launcher != "tmux", "preview=%+v", preview)
	useChatConfig(t, "grok", "foreground")
	testassert.ErrContains(t, testassert.ErrOf(PreviewChat()), "foreground", "foreground must be refused with its name")
}

func TestStartChatUsesChatModelNotKanbanLarge(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	root, _, _ := setupBoard(t)
	oldLoad := loadEffective
	loadEffective = func() (*config.Config, error) {
		cfg := envConfig("codex", "tmux", map[string]string{"large": "codex", "small": "codex"})
		cfg.ChatAgent = "claude"
		cfg.Models.Kanban["claude"]["hard_model"] = "kanban-hard"
		cfg.Models.Kanban["claude"]["hard_effort"] = "high"
		cfg.Models.Chat["claude"] = map[string]string{"model": "chat-only-model", "effort": "low"}
		return cfg, nil
	}
	t.Cleanup(func() { loadEffective = oldLoad })

	preview, err := PreviewChat()
	testassert.NoErr(t, err)
	testassert.Eq(t, preview.Agent, "claude", "preview agent")
	testassert.NoErr(t, testassert.ErrOf(StartChat(ChatRequest{Root: root, Message: "hello"})))
	command := lastCommand(t, root)
	testassert.False(t, !strings.Contains(command, "chat-only-model") || !strings.Contains(command, "low"), "chat argv missing dedicated model/effort: %s", command)
	testassert.False(t, strings.Contains(command, "kanban-large") || strings.Contains(command, "gpt-6.2-sol"), "kanban large leaked into chat argv: %s", command)
}

func TestStartChatFallsBackToLargeWhenChatKeysMissing(t *testing.T) {
	testkit.SkipOnWindows(t, "tmux fakes are POSIX")
	root, _, _ := setupBoard(t)
	oldLoad := loadEffective
	loadEffective = func() (*config.Config, error) {
		cfg := envConfig("codex", "tmux", map[string]string{"large": "claude", "small": "codex"})
		cfg.ChatAgent = ""
		cfg.Models.Chat = map[string]map[string]string{}
		cfg.Models.Kanban["claude"]["hard_model"] = "legacy-large"
		cfg.Models.Kanban["claude"]["hard_effort"] = "high"
		return cfg, nil
	}
	t.Cleanup(func() { loadEffective = oldLoad })
	preview, err := PreviewChat()
	testassert.NoErr(t, err)
	testassert.Eq(t, preview.Agent, "claude", "fallback agent")
	testassert.NoErr(t, testassert.ErrOf(StartChat(ChatRequest{Root: root, Message: "hello"})))
	command := lastCommand(t, root)
	testassert.False(t, !strings.Contains(command, "legacy-large") || !strings.Contains(command, "high"), "fallback argv=%s", command)
}

const codeModeOnArg, codeModeOffArg = envClaudeCodeMode + "=1", envClaudeCodeMode + "=0"

func requireCodeMode(t *testing.T, session *remote.Session, task, intent string) remote.Credential {
	t.Helper()
	credential, found, err := session.Credential(task)
	testassert.False(t, err != nil || !found || credential.CodeMode != intent, "credential code mode=%q want %q (found=%t err=%v)", credential.CodeMode, intent, found, err)
	command := lastCommand(t, filepath.Dir(os.Getenv("KANBAN_TMUX_LOG")))
	want := map[string]string{codeModeOn: codeModeOnArg, codeModeOff: codeModeOffArg}[intent]
	testassert.False(t, want == "" && strings.Contains(command, envClaudeCodeMode) || want != "" && !strings.Contains(command, want), "intent %s, launched command: %s", intent, command)
	return credential
}

// A new start of the claude executor follows the host switch, records the
// intent in the credential, and keeps it out of the receipt key.
func TestRemoteStartInjectsTheHostSwitch(t *testing.T) {
	skipOnWindows(t)
	for _, tc := range []struct {
		on   bool
		want string
	}{{true, codeModeOn}, {false, codeModeOff}} {
		t.Run(tc.want, func(t *testing.T) {
			cfg, session, card, _, _ := remoteLifecycleFixture(t, "code-mode-start-"+tc.want)
			config.SetExecutorCodeMode(cfg, tc.on)
			probed := stubAgentVersion(t, "2.1.323 (Claude Code)", nil)
			testassert.NoErr(t, testassert.ErrOf(StartRemote("claude", "tmux", card.TaskID)))
			requireCodeMode(t, session, card.TaskID, tc.want)
			testassert.Eq(t, tc.on, (len(*probed) == 1), "probed")
			receipt, found, err := session.PeekAction("task-launch", launchReceiptInput{card.TaskID, remoteLaunchInput{Agent: "claude", Launcher: "tmux", TaskID: card.TaskID}})
			testassert.False(t, err != nil || !found || receipt.CodeMode != tc.want, "receipt found=%t code mode=%q err=%v", found, receipt.CodeMode, err)
		})
	}
}

// A native resume injects what the previous generation recorded, whatever the
// switch says now; a takeover reads the switch again; a takeover by another
// agent, a dialect: claude wrapper included, records none, and the native
// resume after it injects nothing.
func TestRemoteResumePathsKeepOrReplaceTheIntent(t *testing.T) {
	skipOnWindows(t)
	session, card, _ := remoteGitFixture(t, "code-mode-resume")
	cfg, err := loadEffective()
	testassert.NoErr(t, err)
	stubAgentVersion(t, "2.1.330 (Claude Code)", nil)
	config.SetExecutorCodeMode(cfg, true)
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, card.TaskID, "g1"))
	testassert.NoErr(t, testassert.ErrOf(StartRemote("claude", "tmux", card.TaskID)))
	first := requireCodeMode(t, session, card.TaskID, codeModeOn)

	config.SetExecutorCodeMode(cfg, false)
	probed := stubAgentVersion(t, "", errors.New("a native resume must not probe"))
	markRemoteExecutorStopped(t, session, card.TaskID)
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, card.TaskID, "g2"))
	testassert.Eq(t, RunResumeRemote([]string{card.TaskID, "--message", "Continue"}), 0, "native resume exit")
	second := requireCodeMode(t, session, card.TaskID, codeModeOn)
	if second.Generation != first.Generation+1 || second.Session != first.Session || len(*probed) != 0 {
		t.Fatalf("native resume: generation %d -> %d, session %q -> %q, probed %v", first.Generation, second.Generation, first.Session, second.Session, *probed)
	}

	markRemoteExecutorStopped(t, session, card.TaskID)
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, card.TaskID, "g3"))
	testassert.Eq(t, RunResumeRemote([]string{card.TaskID, "--agent", "claude", "--decision", "code-mode-takeover", "--message", "Take over"}), 0, "takeover exit")
	requireCodeMode(t, session, card.TaskID, codeModeOff)

	// An external wrapper agent is another agent: it never takes part.
	installGlobalAgent(t, "wrapper", map[string]any{
		"path":           "claude",
		"args":           map[string]any{"start": []string{"--session-id", "{session}"}, "resume": []string{"--resume", "{session}"}},
		"session":        map[string]any{"mode": "generated"},
		"rename_command": "",
	})
	cfg.Models.Kanban["wrapper"] = cfg.Models.Kanban["claude"]
	config.SetExecutorCodeMode(cfg, true)
	markRemoteExecutorStopped(t, session, card.TaskID)
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, card.TaskID, "g4"))
	testassert.Eq(t, RunResumeRemote([]string{card.TaskID, "--agent", "wrapper", "--decision", "code-mode-wrapper", "--message", "Take over"}), 0, "wrapper takeover exit")
	requireCodeMode(t, session, card.TaskID, codeModeNone)

	markRemoteExecutorStopped(t, session, card.TaskID)
	t.Setenv("KANBAN_LAUNCH_CWD", taskWorktreePath(t, card.TaskID, "g5"))
	testassert.Eq(t, RunResumeRemote([]string{card.TaskID, "--message", "Continue"}), 0, "wrapper native resume exit")
	requireCodeMode(t, session, card.TaskID, codeModeNone)
}

// The recovery of a launch that crashed after its claim writes the credential
// with the intent the launch froze, not with the switch it reads now.
func TestRemoteLaunchRecoveryWritesTheFrozenIntent(t *testing.T) {
	skipOnWindows(t)
	cfg, session, card, _, _ := remoteLifecycleFixture(t, "code-mode-recovery")
	config.SetExecutorCodeMode(cfg, true)
	stubAgentVersion(t, "2.1.323", nil)
	testassert.NoErr(t, testassert.ErrOf(StartRemote("claude", "tmux", card.TaskID)))
	credential, _, err := session.Credential(card.TaskID)
	testassert.NoErr(t, err)
	// Lose the credential and leave the receipt in the launching phase, as a
	// crash between the claim and the confirmation would.
	logical := launchReceiptInput{card.TaskID, remoteLaunchInput{Agent: "claude", Launcher: "tmux", TaskID: card.TaskID}}
	journal, _, err := session.BeginAction("task-launch", logical)
	testassert.NoErr(t, err)
	journal.Value.Phase = "launching"
	testassert.NoErr(t, journal.Save())
	_ = journal.Close()
	files, err := filepath.Glob(filepath.Join(session.Home, "executions", "*", card.TaskID, credential.ExecutionID+".json"))
	testassert.False(t, err != nil || len(files) != 1, "credential files %v %v", files, err)
	testassert.NoErr(t, os.Remove(files[0]))
	config.SetExecutorCodeMode(cfg, false)
	stubAgentVersion(t, "", errors.New("a recovery must not probe"))
	testassert.Err(t, testassert.ErrOf(StartRemote("claude", "tmux", card.TaskID)), "the recovery reported a confirmed launch")
	recovered, found, err := session.Credential(card.TaskID)
	testassert.False(t, err != nil || !found || recovered.CodeMode != codeModeOn || recovered.ExecutionID != credential.ExecutionID, "recovered credential=%+v found=%t err=%v", recovered, found, err)
}

// A credential that cannot be saved stops the launch before the agent starts.
func TestRemoteStartStopsWhenTheIntentCannotBeRecorded(t *testing.T) {
	skipOnWindows(t)
	cfg, session, card, _, _ := remoteLifecycleFixture(t, "code-mode-record-failure")
	config.SetExecutorCodeMode(cfg, true)
	stubAgentVersion(t, "2.1.323", nil)
	testassert.
		// A file where the credential directory belongs makes every credential write fail.
		NoErr(t, os.WriteFile(filepath.Join(session.Home, "executions"), nil, 0o600))
	log := os.Getenv("KANBAN_TMUX_LOG")
	before, _ := os.ReadFile(log)
	testassert.Err(t, testassert.ErrOf(StartRemote("claude", "tmux", card.TaskID)), "the launch went on without its record")
	if after, _ := os.ReadFile(log); len(after) != len(before) {
		t.Fatalf("the terminal was used without the record:\n%s", after[len(before):])
	}
}

// Chat, orchestrator, issue triage, and the local start without a server never
// inject the variable, whatever the switch says.
func TestOtherLaunchesNeverInjectCodeMode(t *testing.T) {
	skipOnWindows(t)
	root, _, _ := setupBoard(t)
	probed := stubAgentVersion(t, "2.1.400", nil)
	previous := loadEffective
	loadEffective = func() (*config.Config, error) {
		cfg := codeModeConfig(true)
		cfg.ChatAgent = "claude"
		return cfg, nil
	}
	t.Cleanup(func() { loadEffective = previous })
	check := func(name string) {
		t.Helper()
		testassert.NotContains(t, lastCommand(t, root), envClaudeCodeMode, "%s injected Code Mode", name)
	}
	id, _ := makeTodo(t, root, "code-mode-local")
	testassert.NoErr(t, testassert.ErrOf(localStart(root, "claude", "tmux", id)))
	check("local start")
	testassert.NoErr(t, testassert.ErrOf(StartChat(ChatRequest{Root: root, Message: "hello"})))
	check("chat")
	second, _ := makeTodo(t, root, "code-mode-orchestrated")
	testassert.NoErr(t, testassert.ErrOf(startOrchestratorLocal(OrchestrateRequest{Root: root, References: []string{second}, Handover: "Run it.", Agent: "claude", Launcher: "tmux"})))
	check("orchestrator")
	request := triageRequest(t, root)
	request.Agent, request.Launcher = "claude", "tmux"
	testassert.NoErr(t, testassert.ErrOf(StartTriage(request)))
	check("triage")
	testassert.Eq(t, len(*probed), 0, "probed")
}

// The first Code Mode dialog of Claude Code blocks the launch on an observable
// terminal, and the report gives the steps that clear it instead of the general
// advice to answer the dialog in a manual run, which would not show it.
func TestCodeModeDialogBlocksTheLaunchWithItsSteps(t *testing.T) {
	skipOnWindows(t)
	cfg, _, card, _, _ := remoteLifecycleFixture(t, "code-mode-dialog")
	config.SetExecutorCodeMode(cfg, true)
	stubAgentVersion(t, "2.1.323", nil)
	freezeClock(t)
	cfg.Agents["claude"] = config.AgentHostSettings{ExecutorCodeMode: true}
	claudeDef := config.AgentFor("claude")
	claudeDef.RenameCommand = "/rename {name}"
	installGlobalAgentDef(t, "claude", claudeDef)
	dialog := "Code Mode (experimental)\n> 1. No, start without it\n  2. Yes, turn on Code Mode"
	t.Setenv("KANBAN_TMUX_PANE_OUTPUT", dialog)
	launcher := registerStatusLauncher(t, "status-code-mode-dialog", "claude")
	var rule config.PromptBlocked
	for _, item := range config.AgentFor("claude").RenameDelivery.Blocked {
		if item.Match == "Yes, turn on Code Mode" {
			rule = item
		}
	}
	testassert.False(t, rule.Remedy == "" || !strings.Contains(rule.Remedy, "CLAUDE_CODE_EXPERIMENTAL_CODE_MODE=1 claude") || !strings.Contains(rule.Remedy, "kander resume"), "the embedded claude definition lacks the Code Mode steps: %+v", rule)
	_, err := StartRemote("claude", launcher, card.TaskID)
	testassert.False(t, err == nil || err.Error() != config.Text("launch.pane_ready_blocked_remedy", rule.Reason, rule.Remedy, dialog), "launch with the Code Mode dialog: %v", err)
}

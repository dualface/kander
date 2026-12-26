package remote

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/config"
)

func TestHostForgetStoresDryRunRetentionAndIdempotency(t *testing.T) {
	home := forgetSetup(t)
	target := closedForgetURL(t)
	other := closedForgetURL(t)
	spelling := "HTTP://" + strings.TrimPrefix(target, "http://") + "/"
	var removed []Credential
	for _, kind := range []string{"", "group", "integration"} {
		removed = append(removed, forgetCredential(t, home, target, "kind-"+kind, func(c *Credential) { c.ResourceKind = kind }))
	}
	removed = append(removed, forgetCredential(t, home, spelling, "variant", nil))
	for i, result := range []string{"stopped: ", "unresolved: ", "pending: ", "ended: "} {
		removed = append(removed, forgetCredential(t, home, target, "lost-"+string(rune('a'+i)), func(c *Credential) {
			c.Lost = true
			c.AgentPID = 101
			c.AgentStart = "start"
			c.BootID = "boot"
			c.StopAttempts = []string{c.StopTarget()}
			c.StopResult = result + c.StopTarget()
		}))
	}
	removed = append(removed, forgetCredential(t, home, target, "lost-no-target", func(c *Credential) { c.Lost = true }))
	foreign := forgetCredential(t, home, other, "foreign", nil)
	foreignPath := filepath.Join(credentialDir(home, other, foreign.ProjectID, foreign.TaskID), foreign.ExecutionID+".json")
	foreignBefore, _ := os.ReadFile(foreignPath)

	ns := projectNamespace(target, "p-forget")
	projectDir := filepath.Join(home, "projects", ns)
	forgetWrite(t, filepath.Join(projectDir, "project.json"), map[string]any{"schema": 1, "server_url": target, "project_id": "p-forget"})
	for _, suffix := range []string{"worktrees/w/sentinel", "worktree-intents/x", "gc-removals/x", "journal/x", "review-runtime/x", "unknown/x"} {
		forgetWrite(t, filepath.Join(projectDir, suffix), map[string]string{"keep": "unchanged"})
	}
	for _, name := range []string{"client-id", "worker.json", "worker.log", "interactive-env.json", "env-digest.key", "version-refresh.lock"} {
		forgetWrite(t, filepath.Join(home, name), map[string]string{"keep": "unchanged"})
	}
	existing := removed[0]
	retainedPath := filepath.Join(home, "retained-executions", ns, existing.TaskID, existing.ExecutionID+".json")
	forgetWrite(t, retainedPath, RetainedExecution{ServerURL: target, ProjectID: "p-forget", TaskID: existing.TaskID, ExecutionID: existing.ExecutionID, Worktree: "old-worktree", Generation: 1})
	for _, c := range removed {
		forgetWrite(t, filepath.Join(credentialDir(home, c.ServerURL, c.ProjectID, c.TaskID), "old.released"), "old")
	}
	ctx := ExecutionContext{ServerURL: target, ProjectID: "p-forget", ClientID: "c-test", ExecutionID: "x-context"}
	if err := seedHistoricalContext(home, ctx); err != nil {
		t.Fatal(err)
	}
	ctxWithTasks := ExecutionContext{ServerURL: target, ProjectID: "p-forget", ClientID: "c-test", ExecutionID: "x-context-tasks", Tasks: []string{"20261214-planned-standalone-task"}}
	if err := seedHistoricalContext(home, ctxWithTasks); err != nil {
		t.Fatal(err)
	}
	if _, err := config.StorePolicy(home, target, "p-forget", config.PolicySnapshot{}); err != nil {
		t.Fatal(err)
	}
	cachePath := filepath.Join(home, "cache", ns)
	forgetWrite(t, cachePath+".json", cachedList{Server: target, Project: "p-forget"})
	forgetWrite(t, cachePath+".v6.json", cachedList{Server: target, Project: "p-forget"})
	forgetWrite(t, cachePath+".unrelated.json", cachedList{Server: target, Project: "p-forget"})
	root := t.TempDir()
	forgetWrite(t, filepath.Join(root, config.OverlayFilename), map[string]any{"server": map[string]string{"url": target}})
	scan := HostScan{ScannedAt: time.Now().UTC(), Path: "keep-PATH", Env: map[string]string{"KEEP": "value"}, Projects: []ProjectScan{{ServerURL: target, Project: "golf"}, {ServerURL: other, Project: "other"}}}
	if err := UpdateHostRecord(home, func(r *HostRecord) error {
		r.Projects = []ProjectRegistration{{ServerURL: target, Project: "golf", Root: root}, {ServerURL: other, Project: "other", Root: root}}
		r.Scan = &scan
		r.Renames = []ProjectRename{{ServerURL: target, ProjectID: "p-forget", OldName: "a", NewName: "b"}, {ServerURL: other, ProjectID: "p-other", OldName: "a", NewName: "b"}}
		r.extra = map[string]json.RawMessage{"future": json.RawMessage(`{"keep":true}`)}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	before := forgetSnapshot(t, home)
	code, out, stderr := runForget(t, forgetOpts(), "forget", spelling, "--dry-run", "--json")
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, stderr)
	}
	var plan ServerForgetPlan
	if err := json.Unmarshal([]byte(out), &plan); err != nil {
		t.Fatal(err)
	}
	if plan.Credentials.Count != len(removed) || plan.Sessions.Count != 2 || plan.PolicyCache.Count != 1 || plan.ViewCache.Count != 2 || plan.HostRegistrations.Count != 1 || !plan.HostRegistrations.Entries[0].StillBound || len(plan.KeptDirectories) != 1 || !plan.KeptDirectories[0].Worktrees || plan.RetainedExecutions != 1 {
		t.Fatalf("unexpected plan %s", out)
	}
	if !reflect.DeepEqual(before, forgetSnapshot(t, home)) {
		t.Fatal("dry-run changed files")
	}
	code, out, stderr = runForget(t, forgetOpts(), "forget", target, "--yes", "--json")
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, stderr)
	}
	var result ServerForgetPlan
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatalf("not exactly one JSON object: %v %s", err, out)
	}
	if result.Credentials.Removed != len(removed) || result.Sessions.Removed != 2 || result.PolicyCache.Removed != 1 || result.HostScans.Removed != 1 {
		t.Fatal(out)
	}
	for _, c := range removed {
		dir := credentialDir(home, c.ServerURL, c.ProjectID, c.TaskID)
		if _, err := os.Stat(filepath.Join(dir, c.ExecutionID+".json")); !os.IsNotExist(err) {
			t.Fatal("credential remains", c.TaskID)
		}
		if _, err := os.Stat(filepath.Join(dir, c.ExecutionID+".released")); err != nil {
			t.Fatal(err)
		}
		if c.ResourceKind == "" && c.TaskID != existing.TaskID {
			data, err := os.ReadFile(filepath.Join(home, "retained-executions", projectNamespace(c.ServerURL, c.ProjectID), c.TaskID, c.ExecutionID+".json"))
			if err != nil {
				t.Fatal(err)
			}
			var retained RetainedExecution
			if json.Unmarshal(data, &retained) != nil || retained.Worktree != c.Worktree || retained.Branch != c.Branch || retained.BaseCommit != c.BaseCommit {
				t.Fatal("missing recovery facts")
			}
		}
	}
	forgotten, err := ReadHostRecord(home)
	if err != nil || len(forgotten.Renames) != 1 || forgotten.Renames[0].ServerURL != other {
		t.Fatalf("renames %+v %v", forgotten.Renames, err)
	}
	credentials, err := Credentials(home)
	if err != nil || len(credentials) != 1 || credentials[0].ExecutionID != foreign.ExecutionID {
		t.Fatalf("credentials %v %v", credentials, err)
	}
	data, _ := os.ReadFile(foreignPath)
	if string(data) != string(foreignBefore) {
		t.Fatal("foreign changed")
	}
	after := forgetSnapshot(t, home)
	for path, data := range before {
		if strings.HasPrefix(path, "projects"+string(filepath.Separator)) || strings.HasPrefix(path, "retained-executions"+string(filepath.Separator)) || strings.HasSuffix(path, ".released") || strings.HasSuffix(path, "latest-generation") || !strings.Contains(path, string(filepath.Separator)) && path != HostRecordName {
			if after[path] != data {
				t.Fatalf("protected path changed: %s", path)
			}
		}
	}
	host, err := ReadHostRecord(home)
	if err != nil {
		t.Fatal(err)
	}
	if len(host.Projects) != 1 || host.Projects[0].ServerURL != other || len(host.Scan.Projects) != 1 || host.Scan.Path != scan.Path || !host.Scan.ScannedAt.Equal(scan.ScannedAt) || !reflect.DeepEqual(host.Scan.Env, scan.Env) || !strings.Contains(string(host.extra["future"]), `"keep": true`) {
		t.Fatalf("host changed extra fields %+v", host)
	}
	if _, err := os.Stat(config.PolicyCachePath(home, target, "p-forget") + ".lock"); err != nil {
		t.Fatal("cache lock removed")
	}

	if err := StoreHostScan(home, scan); err != nil {
		t.Fatal(err)
	}
	host, _ = ReadHostRecord(home)
	if len(host.Scan.Projects) != 1 || host.Scan.Projects[0].ServerURL != other {
		t.Fatal("scan resurrected registration")
	}
	o := forgetOpts()
	o.probe = func(context.Context, string, time.Duration) ForgetProbe {
		t.Fatal("empty plan probed")
		return ForgetProbe{}
	}
	code, out, stderr = runForget(t, o, "forget", target, "--yes", "--json")
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, stderr)
	}
	var again ServerForgetPlan
	if json.Unmarshal([]byte(out), &again) != nil || !again.empty() || again.Probe != nil || len(again.KeptDirectories) != 1 || again.RetainedExecutions != 7 {
		t.Fatalf("idempotent result %s", out)
	}
}

func TestHostForgetUnfinishedStopsAndChangedTargets(t *testing.T) {
	home := forgetSetup(t)
	target := closedForgetURL(t)
	for _, mode := range []string{"empty", "not-run", "changed"} {
		forgetCredential(t, home, target, mode, func(c *Credential) {
			c.Lost = true
			c.Window = "tmux:one"
			c.Session = "codex old"
			switch mode {
			case "not-run":
				c.StopResult = "not-run: " + c.StopTarget()
			case "changed":
				c.StopAttempts = []string{c.StopTarget()}
				c.StopResult = "stopped: " + c.StopTarget()
				c.Session = "codex new"
			}
		})
	}
	plan, err := PlanServerForget(home, target)
	if err != nil {
		t.Fatal(err)
	}
	if !plan.empty() || len(plan.Kept) != 3 {
		t.Fatalf("%+v", plan)
	}
	for _, e := range plan.Kept {
		if e.StopTarget == "" || e.NextStep == "" || e.TaskID == "" || e.ExecutionID == "" {
			t.Fatal(e)
		}
	}
	o := forgetOpts()
	o.probe = func(context.Context, string, time.Duration) ForgetProbe {
		t.Fatal("only retained records should not probe")
		return ForgetProbe{}
	}
	before := forgetSnapshot(t, home)
	code, out, stderr := runForget(t, o, "forget", target, "--yes", "--json")
	if code != 1 || out == "" {
		t.Fatalf("%d %s %s", code, out, stderr)
	}
	code, _, _ = runForget(t, o, "forget", target, "--dry-run", "--json")
	if code != 1 {
		t.Fatal(code)
	}
	if !reflect.DeepEqual(before, forgetSnapshot(t, home)) {
		t.Fatal("unfinished credential deleted")
	}

	c := forgetCredential(t, home, target, "race", nil)
	plan, err = PlanServerForget(home, target)
	if err != nil {
		t.Fatal(err)
	}
	c.Lost = true
	c.AgentPID = 42
	if err := WriteCredential(home, c); err != nil {
		t.Fatal(err)
	}
	plan.Execute(t.Context())
	if plan.Credentials.Removed != 0 || plan.status() != 1 {
		t.Fatal("new stop target deleted")
	}
	if _, err := os.Stat(filepath.Join(credentialDir(home, c.ServerURL, c.ProjectID, c.TaskID), c.ExecutionID+".json")); err != nil {
		t.Fatal(err)
	}
}

func TestHostForgetNoCandidatesAndNamespaceDamage(t *testing.T) {
	home := forgetSetup(t)
	target := closedForgetURL(t)
	c := forgetCredential(t, home, target, "good", nil)
	ns := projectNamespace(target, c.ProjectID)
	forgetWrite(t, filepath.Join(home, "projects", ns, "project.json"), map[string]any{"schema": 1, "server_url": target, "project_id": c.ProjectID})
	for _, path := range []string{filepath.Join(home, "sessions", ns, "broken.json"), config.PolicyCachePath(home, target, c.ProjectID)} {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	foreignBad := filepath.Join(home, "executions", "foreign", "task", "bad.json")
	forgetWrite(t, foreignBad, "not a credential")
	plan, err := PlanServerForget(home, target)
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Kept) != 2 {
		t.Fatalf("kept %+v", plan.Kept)
	}
	plan.Execute(t.Context())
	if plan.Credentials.Removed != 1 || plan.status() != 1 {
		t.Fatal("good item not removed")
	}

	missing := filepath.Join(t.TempDir(), "absent")
	t.Setenv(EnvClientHome, missing)
	o := forgetOpts()
	o.probe = func(context.Context, string, time.Duration) ForgetProbe {
		t.Fatal("empty home probed")
		return ForgetProbe{}
	}
	code, out, stderr := runForget(t, o, "forget", target, "--dry-run", "--json")
	if code != 0 {
		t.Fatalf("%d %s %s", code, out, stderr)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatal("dry-run created home")
	}
}

func TestHostForgetRefusesLinksBeforeRemoving(t *testing.T) {
	home := forgetSetup(t)
	target := closedForgetURL(t)
	forgetCredential(t, home, target, "safe", nil)
	path := filepath.Join(home, "sessions")
	outside := t.TempDir()
	if err := os.Symlink(outside, path); err != nil {
		t.Skip(err)
	}
	before := forgetSnapshot(t, home)
	_, err := PlanServerForget(home, target)
	if err == nil {
		t.Fatal("followed symlink")
	}
	if !reflect.DeepEqual(before, forgetSnapshot(t, home)) {
		t.Fatal("changed files")
	}
}

func TestHostForgetDeletionFailureKeepsItemAndContinues(t *testing.T) {
	home := forgetSetup(t)
	target := closedForgetURL(t)
	c := forgetCredential(t, home, target, "removable", nil)
	session := ExecutionContext{ServerURL: target, ProjectID: c.ProjectID, ClientID: c.ClientID, ExecutionID: "x-session"}
	if err := seedHistoricalContext(home, session); err != nil {
		t.Fatal(err)
	}
	plan, err := PlanServerForget(home, target)
	if err != nil {
		t.Fatal(err)
	}
	path := executionContextPath(home, target, c.ProjectID, session.ExecutionID)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	plan.Execute(t.Context())
	if plan.Credentials.Removed != 1 || plan.Sessions.Removed != 0 || plan.status() != 1 || len(plan.Kept) != 1 || plan.Kept[0].Path != path || plan.Kept[0].NextStep == "" {
		t.Fatalf("unexpected failure result %+v", plan)
	}
}

func TestForgetServerWithOnlyARenameRecord(t *testing.T) {
	home := filepath.Join(t.TempDir(), "client")
	target := "http://retired.example:1"
	if err := recordRename(home, ProjectRename{ServerURL: target, ProjectID: "p-forget", OldName: "a", NewName: "b"}); err != nil {
		t.Fatal(err)
	}
	plan, err := PlanServerForget(home, target)
	if err != nil || plan.empty() || plan.HostRenames.Count != 1 {
		t.Fatalf("%+v %v", plan, err)
	}
	plan.Execute(t.Context())
	record, err := ReadHostRecord(home)
	if err != nil || len(record.Renames) != 0 || plan.HostRenames.Removed != 1 {
		t.Fatalf("%+v %+v %v", record.Renames, plan, err)
	}
}

package server

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/issue"
	"github.com/dualface/kander/v2/internal/remote"
)

func captureIssueResultCommand(t *testing.T, run func() int) (int, []byte) {
	t.Helper()
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stdout
	os.Stdout = writer
	defer func() { os.Stdout = old }()
	defer writer.Close()
	type readResult struct {
		data []byte
		err  error
	}
	done := make(chan readResult, 1)
	go func() { data, err := io.ReadAll(reader); reader.Close(); done <- readResult{data, err} }()
	code := run()
	writer.Close()
	result := <-done
	if result.err != nil {
		t.Fatal(result.err)
	}
	return code, result.data
}
func TestIssueResultCommandUsesServiceWithoutLocalBoard(t *testing.T) {
	f := newIssueResultFixture(t)
	cwd := t.TempDir()
	t.Chdir(cwd)
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	t.Setenv(remote.EnvClientHome, f.a.Home)
	forbidden := filepath.Join(cwd, "forbidden-board")
	t.Setenv(board.EnvBoardDir, forbidden)
	cfg := config.DefaultConfig()
	cfg.Server.URL = f.http.URL
	cfg.Project.Name = f.a.Info.Name
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	run := func(args []string) int {
		return commandtest.Run(issue.NewCommand(func() issue.IssueProvider { return f.provider }), args...)
	}
	base := []string{"result", "42", "--repo", "github.com/test/repo", "--card", f.cardID}
	code, data := captureIssueResultCommand(t, func() int { return run(append(base, "--action", "inspect")) })
	if code != 0 {
		t.Fatalf("remote inspection: %d %s", code, data)
	}
	var inspection issue.ResultInspection
	if err := json.Unmarshal(data, &inspection); err != nil {
		t.Fatal(err)
	}
	proposal := resultFixtureProposal(inspection)
	raw, err := json.Marshal(proposal)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(cwd, "proposal.json")
	if err := os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	code, data = captureIssueResultCommand(t, func() int { return run(append(base, "--action", "apply", "--file", path)) })
	if code != 0 || f.provider.posts != 1 {
		t.Fatalf("remote apply: %d %s posts=%d", code, data, f.provider.posts)
	}
	var published issue.ResultRecord
	if err := json.Unmarshal(data, &published); err != nil {
		t.Fatal(err)
	}
	verifyIssueCloseCommands(t, f, path, published.Version, func(args ...string) (int, []byte) {
		return captureIssueResultCommand(t, func() int { return run(append(base, args...)) })
	})
	for _, path := range []string{forbidden, filepath.Join(cwd, "kanban")} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("command used local board: %s %v", path, err)
		}
	}
	// A typo must not silently disappear before a potentially public operation.
	if err := os.WriteFile(path, []byte(`{"unknown":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	if code, _ := captureIssueResultCommand(t, func() int { return run(append(base, "--action", "apply", "--file", path)) }); code != 1 {
		t.Fatalf("unknown proposal field code=%d", code)
	}
	if f.provider.posts != 1 {
		t.Fatal("invalid input published another result")
	}
}

// The resource keeps the first decision when the provider reopens the issue.
// The restarted command may record a new decision only against a fresh view.
func verifyIssueCloseCommands(t *testing.T, f *issueResultFixture, path, version string, command func(...string) (int, []byte)) {
	t.Helper()
	inspect := func() issue.ResultInspection {
		t.Helper()
		code, raw := command("--action", "inspect")
		var view issue.ResultInspection
		if err := json.Unmarshal(raw, &view); code != 0 || err != nil || view.Records[version] == nil {
			t.Fatalf("inspect: code=%d data=%s err=%v", code, raw, err)
		}
		return view
	}
	decide := func(input issue.ResultDecision, want int) {
		t.Helper()
		raw, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		if code, data := command("--action", "decide", "--file", path); code != want {
			t.Fatalf("decide %s: code=%d data=%s", input.Decision, code, data)
		}
	}
	first := inspect()
	yes := issue.ResultDecision{Token: first.Token, Version: version, Decision: "yes", UserReference: "approval for initial target"}
	decide(yes, 0)
	closed := inspect()
	if list := closed.Records[version].Decisions; closed.Remote.State != "closed" || len(list) != 1 || list[0].Status != "closed" || list[0].UserReference != yes.UserReference {
		t.Fatalf("first decision: %+v", closed)
	}
	f.provider.value.State, f.provider.value.StateVersion = "open", "42:reopened"
	decide(yes, 1)
	reopened := inspect()
	if reopened.Token == first.Token || f.provider.closes != 1 || len(reopened.Records[version].Decisions) != 1 {
		t.Fatal("stale token changed the reopened target")
	}
	no := issue.ResultDecision{Token: reopened.Token, Version: version, Decision: "no", UserReference: "leave reopened target open"}
	decide(no, 0)
	final := inspect()
	history := final.Records[version].Decisions
	if final.Remote.State != "open" || len(history) != 2 || history[0] != closed.Records[version].Decisions[0] ||
		history[1].Status != "declined" || history[1].UserReference != no.UserReference || history[1].StateVersion != reopened.Remote.StateVersion ||
		f.provider.posts != 1 || f.provider.closes != 1 {
		t.Fatalf("final issue state: %+v posts=%d closes=%d", final, f.provider.posts, f.provider.closes)
	}
}

func TestIssueResultCommandCoversCloseRejectionReauthorizationAndLaunchReplay(t *testing.T) {
	f := newIssueResultFixture(t)
	cwd := t.TempDir()
	t.Chdir(cwd)
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	t.Setenv(remote.EnvClientHome, f.a.Home)
	cfg := config.DefaultConfig()
	cfg.Server.URL = f.http.URL
	cfg.Project.Name = f.a.Info.Name
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	starts := 0
	issue.SetTriageStarter(func(req issue.TriageLaunch) (issue.TriageOutcome, error) {
		starts++
		return issue.TriageOutcome{Address: "tmux:$1:@1:%1", Agent: req.Agent, Launcher: req.Launcher}, nil
	})
	t.Cleanup(func() { issue.SetTriageStarter(nil) })

	run := func(args ...string) (int, []byte) {
		base := []string{"result", "42", "--repo", "github.com/test/repo", "--card", f.cardID}
		return captureIssueResultCommand(t, func() int {
			return commandtest.Run(issue.NewCommand(func() issue.IssueProvider { return f.provider }), append(base, args...)...)
		})
	}
	// Second launch with the same inputs replays the completed receipt; a new operation ID launches once more.
	if code, _ := run("--action", "start", "--agent", "codex", "--launcher", "tmux"); code != 0 || starts != 1 {
		t.Fatalf("first start: code=%d starts=%d", code, starts)
	}
	if code, _ := run("--action", "start", "--agent", "codex", "--launcher", "tmux"); code != 0 || starts != 1 {
		t.Fatalf("replayed start: code=%d starts=%d", code, starts)
	}
	if code, _ := run("--action", "start", "--agent", "codex", "--launcher", "tmux", "--operation-id", "second-session"); code != 0 || starts != 2 {
		t.Fatalf("distinct operation start: code=%d starts=%d", code, starts)
	}

	// Publish once, then exercise definite close rejection followed by fresh re-authorization.
	code, data := run("--action", "inspect")
	var view issue.ResultInspection
	if err := json.Unmarshal(data, &view); code != 0 || err != nil {
		t.Fatalf("inspect: code=%d err=%v", code, err)
	}
	path := filepath.Join(cwd, "input.json")
	writeJSON := func(v any) {
		t.Helper()
		raw, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	writeJSON(resultFixtureProposal(view))
	code, data = run("--action", "apply", "--file", path)
	var published issue.ResultRecord
	if err := json.Unmarshal(data, &published); code != 0 || err != nil || f.provider.posts != 1 {
		t.Fatalf("apply: code=%d err=%v posts=%d", code, err, f.provider.posts)
	}

	code, data = run("--action", "inspect")
	if err := json.Unmarshal(data, &view); code != 0 || err != nil {
		t.Fatalf("inspect after publish: code=%d err=%v", code, err)
	}
	f.provider.closeRejected = true
	writeJSON(issue.ResultDecision{Token: view.Token, Version: published.Version, Decision: "yes", UserReference: "first close attempt"})
	if code, _ := run("--action", "decide", "--file", path); code != 1 || f.provider.closes != 1 {
		t.Fatalf("rejected close: code=%d closes=%d", code, f.provider.closes)
	}
	f.provider.closeRejected = false
	code, data = run("--action", "inspect")
	if err := json.Unmarshal(data, &view); code != 0 || err != nil {
		t.Fatalf("inspect after close rejection: code=%d err=%v", code, err)
	}
	if ds := view.Records[published.Version].Decisions; len(ds) != 1 || ds[0].Status != "rejected" || len(view.Records[published.Version].Failures) != 1 {
		t.Fatalf("close rejection history: %+v", view.Records[published.Version])
	}
	// Reusing close consent without explicit reconsideration is refused; reconsidering authorizes a fresh close.
	writeJSON(issue.ResultDecision{Token: view.Token, Version: published.Version, Decision: "yes", UserReference: "retry without reconsider"})
	if code, _ := run("--action", "decide", "--file", path); code != 1 || f.provider.closes != 1 {
		t.Fatalf("unreconsidered close after rejection: code=%d closes=%d", code, f.provider.closes)
	}
	writeJSON(issue.ResultDecision{Token: view.Token, Version: published.Version, Decision: "yes", Reconsider: true, UserReference: "re-authorized close after provider fix"})
	if code, _ := run("--action", "decide", "--file", path); code != 0 || f.provider.closes != 2 {
		t.Fatalf("re-authorized close: code=%d closes=%d", code, f.provider.closes)
	}
	code, data = run("--action", "inspect")
	if err := json.Unmarshal(data, &view); code != 0 || err != nil {
		t.Fatalf("final inspect: code=%d err=%v", code, err)
	}
	rec := view.Records[published.Version]
	if view.Remote.State != "closed" || rec == nil || len(rec.Decisions) != 2 ||
		rec.Decisions[0].Status != "rejected" || rec.Decisions[1].Status != "closed" ||
		f.provider.posts != 1 || f.provider.closes != 2 {
		t.Fatalf("final record: state=%s rec=%+v posts=%d closes=%d", view.Remote.State, rec, f.provider.posts, f.provider.closes)
	}
}

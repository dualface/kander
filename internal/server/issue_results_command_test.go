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

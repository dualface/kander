package remote

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/spf13/cobra"
)

func diagnosticSession(t *testing.T) *Session {
	t.Helper()
	return &Session{Home: t.TempDir(), ServerURL: "http://localhost:7979", Info: api.Project{ID: "p-test", Name: "test"}}
}

func TestLaunchFailurePrivateBoundsAndRetention(t *testing.T) {
	s := diagnosticSession(t)
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var first, last string
	for n := range 11 {
		record := LaunchFailureRecord{TaskID: "task", ExecutionID: string(rune('a' + n)), CreatedAt: at.Add(time.Duration(n) * time.Minute), Error: strings.Repeat("界", 2000), Screen: LaunchScreen{Text: strings.Repeat("界", 4000) + "END"}, Observations: LaunchObservations{LastObserveError: strings.Repeat("错", 1000)}}
		path, err := WriteLaunchFailure(s, record)
		if err != nil {
			t.Fatal(err)
		}
		if n == 0 {
			first = path
		}
		last = path
	}
	if _, err := os.Stat(first); !os.IsNotExist(err) {
		t.Fatalf("oldest survived: %v", err)
	}
	entries, err := os.ReadDir(filepath.Dir(last))
	if err != nil || len(entries) != 10 {
		t.Fatalf("retention: %d %v", len(entries), err)
	}
	data, err := os.ReadFile(last)
	if err != nil || len(data) > launchFailureLimit {
		t.Fatalf("file bound: %d %v", len(data), err)
	}
	var record LaunchFailureRecord
	if err := json.Unmarshal(data, &record); err != nil {
		t.Fatal(err)
	}
	if record.Schema != 1 || !record.ErrorTruncated || !record.Screen.Truncated || len(record.Error) > 4096 || len(record.Screen.Text) > 8192 || len(record.Observations.LastObserveError) > 1024 || !strings.HasSuffix(record.Screen.Text, "END") || !utf8.ValidString(record.Error+record.Screen.Text+record.Observations.LastObserveError) {
		t.Fatalf("bounds: %+v", record)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(last)
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("private mode: %v %v", info, err)
		}
		if err := os.Chmod(last, 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := WriteLaunchFailure(s, record); err != nil {
			t.Fatal(err)
		}
		info, _ = os.Stat(last)
		if info.Mode().Perm() != 0o600 {
			t.Fatal("replacement did not restore private mode")
		}
	}
}

func TestLaunchFailureEncodedByteLimit(t *testing.T) {
	// Tabs and angle brackets expand during JSON encoding. Metadata and error
	// text deliberately fill the remaining budget to exercise both reductions.
	value := strings.Repeat("<", 1024)
	r := LaunchFailureRecord{TaskID: "task", ExecutionID: "execution", Verb: value, Agent: value, Launcher: value, Window: value, Outcome: value, Code: value, Phase: value, KanderVersion: value, Error: strings.Repeat("<", 4096), Screen: LaunchScreen{Text: strings.Repeat("<", 8192), Source: value, MissingReason: value}, Observations: LaunchObservations{LastObserveError: value, BlockedReason: value, RenameSend: LaunchRenameSend{Error: value}, LastFacts: LaunchPaneFacts{App: value, Status: value}}}
	// Valid producers use fixed small values for metadata; the aggregate limit
	// must still refuse oversized metadata after exhausting removable text.
	if _, err := encodeLaunchFailure(r); err == nil {
		t.Fatal("oversized fixed metadata accepted")
	}
	r.Verb, r.Agent, r.Launcher, r.Window, r.Outcome, r.Code, r.Phase, r.KanderVersion = "start", "agent", "terminal", "window", "unresolved", "code", "prompt", "dev"
	data, err := encodeLaunchFailure(r)
	if err != nil || len(data) > launchFailureLimit {
		t.Fatalf("encoded bound: %d %v", len(data), err)
	}
	var got LaunchFailureRecord
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if !got.ErrorTruncated || !got.Screen.Truncated {
		t.Fatalf("reductions not marked: %+v", got)
	}
}

func TestGCLaunchFailures(t *testing.T) {
	s := diagnosticSession(t)
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	old, err := WriteLaunchFailure(s, LaunchFailureRecord{TaskID: "done", ExecutionID: "old", CreatedAt: at})
	if err != nil {
		t.Fatal(err)
	}
	recent, err := WriteLaunchFailure(s, LaunchFailureRecord{TaskID: "done", ExecutionID: "recent", CreatedAt: at.Add(48 * time.Hour)})
	if err != nil {
		t.Fatal(err)
	}
	active, err := WriteLaunchFailure(s, LaunchFailureRecord{TaskID: "working", ExecutionID: "old", CreatedAt: at})
	if err != nil {
		t.Fatal(err)
	}
	invalid, err := WriteLaunchFailure(s, LaunchFailureRecord{TaskID: "damaged", ExecutionID: "invalid"})
	if err != nil {
		t.Fatal(err)
	}
	corrupt, err := WriteLaunchFailure(s, LaunchFailureRecord{TaskID: "damaged", ExecutionID: "corrupt", CreatedAt: at})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(corrupt, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	empty, err := WriteLaunchFailure(s, LaunchFailureRecord{TaskID: "archived", ExecutionID: "only", CreatedAt: at})
	if err != nil {
		t.Fatal(err)
	}
	root, err := s.LocalDataRoot()
	if err != nil {
		t.Fatal(err)
	}
	r := gcRun{s: s, root: root, cutoff: at.Add(24 * time.Hour), tasks: map[string]api.TaskSummary{"done": {State: "done"}, "working": {State: "working"}, "damaged": {State: "done"}, "archived": {State: "archived"}}, report: &GCProject{}, opts: GCOptions{DryRun: true}}
	r.collectLaunchFailures()
	if r.report.Journal.Count != 2 || len(r.report.Journal.Kept) != 2 || len(r.report.journalRemoved) != 2 {
		t.Fatalf("dry-run: %+v", r.report)
	}
	for _, path := range []string{old, recent, active, invalid, corrupt, empty} {
		if _, err := os.Stat(path); err != nil {
			t.Fatal(err)
		}
	}
	for _, item := range r.report.Journal.Kept {
		if !strings.HasPrefix(item.ID, "launch-failures/damaged/") {
			t.Fatalf("wrong kept id: %s", item.ID)
		}
	}
	r.report = &GCProject{}
	r.opts.DryRun = false
	r.collectLaunchFailures()
	if r.report.Journal.Count != 2 {
		t.Fatalf("run: %+v", r.report)
	}
	if _, err := os.Stat(old); !os.IsNotExist(err) {
		t.Fatal("old record survived")
	}
	if _, err := os.Stat(filepath.Dir(empty)); !os.IsNotExist(err) {
		t.Fatal("empty card directory survived")
	}
	for _, path := range []string{recent, active, invalid, corrupt} {
		if _, err := os.Stat(path); err != nil {
			t.Fatal(err)
		}
	}
}

func TestGCLaunchDiagnosticJSONIDs(t *testing.T) {
	const id = "launch-failures/task/execution.json"
	for _, dryRun := range []bool{false, true} {
		report := GCReport{DryRun: dryRun, Projects: []GCProject{{Journal: GCCategory{Count: 1, Bytes: 1, Kept: []GCEntry{{ID: "launch-failures/task/invalid.json", Reason: "invalid"}}}, journalRemoved: []string{id}}}}
		cmd := &cobra.Command{Use: "collect", RunE: func(*cobra.Command, []string) error { return command.Exit(gcClientOutput(os.Stdout, report)) }}
		code, out, stderr := commandtest.Capture(func() int { return commandtest.Run(cmd, "--json") })
		if code != 1 || stderr != "" {
			t.Fatalf("GC output: %d %q %q", code, out, stderr)
		}
		var got struct {
			Projects []struct {
				Journal GCCategory `json:"journal"`
			} `json:"projects"`
			Notices []command.Notice `json:"notices"`
		}
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatal(err)
		}
		if len(got.Projects) != 1 || got.Projects[0].Journal.Count != 1 || got.Projects[0].Journal.Kept[0].ID != "launch-failures/task/invalid.json" || len(got.Notices) != 1 || got.Notices[0].Code != "gc_journal" || !strings.Contains(got.Notices[0].Message, id) {
			t.Fatalf("GC entry IDs: %s", out)
		}
	}
}

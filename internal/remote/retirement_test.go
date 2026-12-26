package remote

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestHostRetirementKeepsLocalSessionsAndPendingActions(t *testing.T) {
	home := forgetSetup(t)
	cwd := t.TempDir()
	overlay := filepath.Join(cwd, config.OverlayFilename)
	forgetWrite(t, overlay, map[string]any{"orchestrator_agent": "codex", "other": "keep"})
	_, err := inspectHostRetirement(filepath.Join(home, "missing"), cwd)
	testassert.Err(t, err)
	serverURL := "http://retired.invalid"
	credential := forgetCredential(t, home, serverURL, "legacy", func(c *Credential) { c.ResourceKind = "group" })
	ctx := ExecutionContext{ExecutionID: "local-only", ServerURL: serverURL, ProjectID: credential.ProjectID, ClientID: credential.ClientID, Tasks: []string{"standalone"}, Window: "private-window", Session: "private-session"}
	testassert.NoErr(t, seedHistoricalContext(home, ctx))
	ns := projectNamespace(serverURL, ctx.ProjectID)
	dir := filepath.Join(home, "projects", ns, "launch-actions")
	for _, phase := range []string{"launching", "complete"} {
		forgetWrite(t, filepath.Join(dir, phase+".json"), LocalAction{Schema: 1, Kind: "orchestrate", ExecutionID: phase, Phase: phase, TaskFile: "private-plan"})
	}
	forgetWrite(t, filepath.Join(dir, "task.json"), LocalAction{Schema: 1, Kind: "task-launch", ExecutionID: "other", Phase: "launching"})
	before := forgetSnapshot(t, home)
	for range 2 {
		report, err := inspectHostRetirement(home, cwd)
		testassert.NoErr(t, err)
		if !report.ManualCheck || len(report.Records) != 4 || len(report.Config.Overlay) != 1 {
			t.Fatalf("host report: %+v", report)
		}
		data, err := json.Marshal(report)
		testassert.NoErr(t, err)
		for _, private := range []string{"secret", serverURL, "private-", "task-launch"} {
			testassert.NotContains(t, string(data), private)
		}
		for _, want := range []string{"standalone", "launching", "local-only", "complete", "group_credential"} {
			testassert.Contains(t, string(data), want)
		}
	}
	testassert.DeepEq(t, forgetSnapshot(t, home), before)
	testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "broken.json"), []byte("{"), 0600))
	_, err = inspectHostRetirement(home, cwd)
	if err == nil || !strings.Contains(err.Error(), "broken.json") {
		t.Fatalf("unreadable launch journal: %v", err)
	}
}

func seedHistoricalContext(home string, value ExecutionContext) error {
	if !api.ValidIdentity(value.ProjectID) || !api.ValidIdentity(value.ExecutionID) || !api.ValidIdentity(value.ClientID) {
		return errors.New("invalid local execution context")
	}
	for _, taskID := range value.Tasks {
		if !api.ValidIdentity(taskID) {
			return errors.New("invalid local execution context")
		}
	}
	value.Tasks = slices.Clone(value.Tasks)
	path := executionContextPath(home, value.ServerURL, value.ProjectID, value.ExecutionID)
	if err := fs.EnsurePrivateDirectory(home, filepath.Dir(path), true); err != nil {
		return err
	}
	return writeJSON(home, path, value)
}

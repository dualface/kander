package remote

import (
	"bytes"
	"encoding/json"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestRunInitBindsWritesRulesAndAutoInitializesPolicy(t *testing.T) {
	isolatePolicyCommands(t)
	fake := &fakePolicyServer{project: true, remote: "https://example.invalid/app.git"}
	url := fake.serve(t)
	newPolicyClient(t, url, func(cfg *config.Config) { cfg.Server.URL, cfg.Project.Name = "", "" })
	repo := initRulesRepository(t)
	writeFile(t, filepath.Join(repo, "CLAUDE.md"), "# Mine\n")

	var remarks []string
	outcome, err := RunInit(t.Context(), InitOptions{
		Dir:          repo,
		ServerURL:    url,
		ServerURLSet: true,
		ProjectName:  "golf",
		ProjectSet:   true,
		PolicyMode:   InitPolicyAuto,
		OnRemark: func(code, _ string) {
			remarks = append(remarks, code)
		},
	})
	testassert.NoErr(t, err, "RunInit")
	testassert.Eq(t, outcome.ProjectName, "golf", "project name")
	testassert.Eq(t, outcome.Binding, "origin", "binding kind")
	testassert.Eq(t, outcome.ServerURL, url, "server url")
	testassert.NotEq(t, len(outcome.RulesWritten), 0, "rules files written")
	testassert.True(t, outcome.PolicyWritten != nil && outcome.PolicyWritten.Revision > 0, "auto policy written")
	testassert.False(t, outcome.PolicyUnset, "policy should be set")
	testassert.True(t, slices.Contains(remarks, noticeRulesCommit), "commit hint emitted: %v", remarks)

	overlay, err := config.ReadOverlayFile(filepath.Join(repo, config.OverlayFilename))
	testassert.NoErr(t, err, "read overlay")
	gotName, _ := config.OverlayGet(overlay, "project", "name")
	testassert.Eq(t, gotName, "golf", "overlay project.name")
}

type syncWriter struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (w *syncWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.Write(p)
}

func (w *syncWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.buf.String()
}

func TestInitPrintsBindingAndRulesBeforePolicyPrompt(t *testing.T) {
	isolatePolicyCommands(t)
	fake := &fakePolicyServer{project: true, remote: "https://example.invalid/app.git"}
	url := fake.serve(t)
	newPolicyClient(t, url, func(cfg *config.Config) { cfg.Server.URL, cfg.Project.Name = "", "" })
	repo := initRulesRepository(t)
	t.Chdir(repo)

	oldTerminal := policyTerminal
	oldPromptIn := policyPromptIn
	oldStdout := stdout
	oldStderr := stderr
	t.Cleanup(func() {
		policyTerminal = oldTerminal
		policyPromptIn = oldPromptIn
		stdout = oldStdout
		stderr = oldStderr
	})

	pr, pw := io.Pipe()
	t.Cleanup(func() { _ = pr.Close(); _ = pw.Close() })
	outBuf := &syncWriter{}
	errBuf := &syncWriter{}
	policyTerminal = func() bool { return true }
	policyPromptIn = pr
	stdout = outBuf
	stderr = errBuf

	done := make(chan error, 1)
	go func() {
		done <- runInit(nil, url, true, "golf", true, false)
	}()

	deadline := time.Now().Add(5 * time.Second)
	promptText := config.Text("policy.init_confirm")
	for !strings.Contains(errBuf.String(), promptText) {
		testassert.False(t, time.Now().After(deadline), "timed out waiting for policy prompt; stderr=%q stdout=%q", errBuf.String(), outBuf.String())
		time.Sleep(10 * time.Millisecond)
	}

	preOut := outBuf.String()
	testassert.Contains(t, preOut, config.Text("remote.project_bound", "golf", api.ProjectID("golf"), url))
	testassert.Contains(t, preOut, config.Text("host.registration_written", ProjectDir(repo)))
	testassert.Contains(t, preOut, config.Text("projectrules.init_written", filepath.Join(repo, "AGENTS.md")))

	_, err := io.WriteString(pw, "n\n")
	testassert.NoErr(t, err, "answer policy prompt")
	testassert.NoErr(t, <-done, "runInit after declining policy")
}

func TestInitJSONOutsideGitHasNoHostRegistrationSkippedNotice(t *testing.T) {
	isolatePolicyCommands(t)
	fake := &fakePolicyServer{project: true}
	url := fake.serve(t)
	newPolicyClient(t, url, func(cfg *config.Config) { cfg.Server.URL, cfg.Project.Name = "", "" })
	nonGit := t.TempDir()
	t.Chdir(nonGit)

	code, out, errOut := runCommand(NewInitCommand, "--json", "--server", url, "--project", "golf")
	testassert.Eq(t, code, 0, "code=%d out=%q err=%q", code, out, errOut)

	var envelope struct {
		HostRegistration *struct {
			Skipped string `json:"skipped"`
		} `json:"host_registration"`
		Notices []struct {
			Code string `json:"code"`
		} `json:"notices"`
	}
	testassert.NoErr(t, json.Unmarshal([]byte(out), &envelope), "decode json output: %s", out)
	testassert.True(t, envelope.HostRegistration != nil && envelope.HostRegistration.Skipped != "", "host_registration.skipped must be set: %s", out)
	for _, n := range envelope.Notices {
		testassert.NotEq(t, n.Code, "host_registration_skipped", "notices must not include host_registration_skipped")
	}
}

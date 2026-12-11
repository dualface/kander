package takeover

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/statemachine/clientlocalguards"
	"github.com/dualface/kander/v2/internal/terminal"
)

func TestDismissKernelGuardsAllConditions(t *testing.T) {
	// Pre-RPC scene checks: wrong state, scene mismatch, agent-only legacy, exact match.
	if got := evalDismissScenePreRPC(false, true, true, true); got != clientlocalguards.DismissPreVerdictWrongState {
		t.Fatalf("non-done/archived state got=%v want WrongState", got)
	}
	if got := evalDismissScenePreRPC(true, false, true, true); got != clientlocalguards.DismissPreVerdictSceneMismatch {
		t.Fatalf("window mismatch got=%v want SceneMismatch", got)
	}
	if got := evalDismissScenePreRPC(true, true, false, false); got != clientlocalguards.DismissPreVerdictSceneMismatch {
		t.Fatalf("session mismatch without agent-only got=%v want SceneMismatch", got)
	}
	if got := evalDismissScenePreRPC(true, true, false, true); got != clientlocalguards.DismissPreVerdictOkAgentOnly {
		t.Fatalf("agent-only valid got=%v want OkAgentOnly", got)
	}
	if got := evalDismissScenePreRPC(true, true, true, false); got != clientlocalguards.DismissPreVerdictOkExact {
		t.Fatalf("exact match got=%v want OkExact", got)
	}

	// Post-RPC record checks enforce SelfClaimed > RecordMismatch > Ok BEFORE
	// ParseWindow is ever called; target checks then enforce NoContainer > SessionInvalid > Ok.
	if got := evalDismissRecordPostRPC(true, false); got != clientlocalguards.DismissPostVerdictSelfClaimed {
		t.Fatalf("selfClaimed got=%v want SelfClaimed", got)
	}
	if got := evalDismissRecordPostRPC(false, false); got != clientlocalguards.DismissPostVerdictRecordMismatch {
		t.Fatalf("record mismatch got=%v want RecordMismatch", got)
	}
	if got := evalDismissRecordPostRPC(false, true); got != clientlocalguards.DismissPostVerdictOk {
		t.Fatalf("valid post-RPC record got=%v want Ok", got)
	}
	if got := evalDismissTargetPostRPC(false, false); got != clientlocalguards.DismissTargetVerdictNoContainer {
		t.Fatalf("no container got=%v want NoContainer", got)
	}
	if got := evalDismissTargetPostRPC(true, false); got != clientlocalguards.DismissTargetVerdictSessionInvalid {
		t.Fatalf("invalid session got=%v want SessionInvalid", got)
	}
	if got := evalDismissTargetPostRPC(true, true); got != clientlocalguards.DismissTargetVerdictOk {
		t.Fatalf("valid target got=%v want Ok", got)
	}

	// Pre-send checks: TaskChanged > PaneStale (with !allowReverse) / ReverseLookup (with allowReverse) > Proceed.
	if got := evalDismissPreSend(true, true, true); got != clientlocalguards.DismissSendVerdictTaskChanged {
		t.Fatalf("task changed got=%v want TaskChanged", got)
	}
	if got := evalDismissPreSend(false, true, false); got != clientlocalguards.DismissSendVerdictPaneStale {
		t.Fatalf("stale pane without reverse got=%v want PaneStale", got)
	}
	if got := evalDismissPreSend(false, true, true); got != clientlocalguards.DismissSendVerdictReverseLookup {
		t.Fatalf("stale pane with reverse got=%v want ReverseLookup", got)
	}
	if got := evalDismissPreSend(false, false, false); got != clientlocalguards.DismissSendVerdictProceed {
		t.Fatalf("clean pre-send got=%v want Proceed", got)
	}
}

func TestDismissScenePreRPCShortCircuitsBeforeExecutionRecordRPC(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	saved := terminal.DefinitionDirs
	terminal.DefinitionDirs = func() []terminal.DefinitionDir { return nil }
	terminal.ReloadDefinitions()
	t.Cleanup(func() {
		terminal.DefinitionDirs = saved
		terminal.ReloadDefinitions()
	})

	root, _ := setupBoard(t)
	task, path := makeDone(t, root, "pre-rpc-shortcircuit", "herdr:w1:t8:w1:p8")
	text, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	record, _, err := board.CurrentExecution(root, task)
	if err != nil {
		t.Fatal(err)
	}

	cwd := t.TempDir()
	t.Chdir(cwd)
	t.Setenv(board.EnvBoardDir, filepath.Join(cwd, "forbidden-board"))
	home := filepath.Join(t.TempDir(), "client")
	t.Setenv(remote.EnvClientHome, home)
	bindDismissProcess(t, "", "")

	identity, err := remote.ClientID(home)
	if err != nil {
		t.Fatal(err)
	}
	project := api.Project{ID: "dismiss-kernel-project", Name: "dismiss-kernel-project"}

	var execRecordCalls, parseWindowCalls atomic.Int32
	origParseWindow := parseDismissWindow
	parseDismissWindow = func(window string) (terminal.Backend, terminal.Address, bool) {
		parseWindowCalls.Add(1)
		return origParseWindow(window)
	}
	t.Cleanup(func() { parseDismissWindow = origParseWindow })
	servedCard := api.Task{
		TaskID: task, Text: string(text), State: "done", Revision: 10,
		Claim: &api.ClaimView{ClientID: identity, ExecutionID: dismissClaim, Generation: 1, Status: api.ClaimReleased},
	}
	servedRecord := record

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/version", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion})
	})
	mux.HandleFunc("POST /api/v1/projects", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(project)
	})
	mux.HandleFunc("GET /api/v1/projects/{project}/tasks/{task}", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(servedCard)
	})
	mux.HandleFunc("GET /api/v1/projects/{project}/tasks/{task}/execution/record", func(w http.ResponseWriter, r *http.Request) {
		execRecordCalls.Add(1)
		_ = json.NewEncoder(w).Encode(servedRecord)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Server.URL, cfg.Project.Name = srv.URL, project.Name
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	service, err := remote.Open(t.Context(), cfg, cwd)
	if err != nil {
		t.Fatal(err)
	}

	// Save retained execution with a DIFFERENT window to trigger RefusalSceneMismatch.
	cred := remote.Credential{
		ServerURL: service.ServerURL, ClientID: identity, ProjectID: service.Info.ID,
		TaskID: task, ExecutionID: dismissClaim, Generation: 1, Token: dismissToken,
		Session: record.Session, Window: "herdr:w1:t99:w1:p99",
	}
	if err := service.SaveCredential(cred); err != nil {
		t.Fatal(err)
	}
	if err := remote.RemoveCredential(home, cred); err != nil {
		t.Fatal(err)
	}

	// 1. Scene mismatch must fail BEFORE calling GET .../execution/record.
	err = commandRemoteDismiss(cfg, task, 120)
	if err == nil || !strings.Contains(err.Error(), "herdr:w1:t99:w1:p99") {
		t.Fatalf("expected scene_mismatch refusal, got: %v", err)
	}
	if execRecordCalls.Load() != 0 {
		t.Fatalf("scene_mismatch must short-circuit before ExecutionRecord RPC: calls=%d want 0", execRecordCalls.Load())
	}

	// 2. Wrong state must fail BEFORE calling GET .../execution/record.
	servedCard.State = "working"
	err = commandRemoteDismiss(cfg, task, 120)
	if err == nil {
		t.Fatal("working task dismiss must be refused")
	}
	if execRecordCalls.Load() != 0 {
		t.Fatalf("wrong_state must short-circuit before ExecutionRecord RPC: calls=%d want 0", execRecordCalls.Load())
	}

	// 3. Matching scene reaches ExecutionRecord RPC and enforces self_claimed & record_mismatch via DismissRecordPostRPC.
	servedCard.State = "done"
	credMatch := cred
	credMatch.ExecutionID = "finished-executor-2"
	credMatch.Generation = 2
	credMatch.Window = board.MetadataFrom(servedCard.Text, board.FieldWindow)
	if err := service.SaveCredential(credMatch); err != nil {
		t.Fatal(err)
	}
	if err := remote.RemoveCredential(home, credMatch); err != nil {
		t.Fatal(err)
	}
	servedCard.Claim.ExecutionID = credMatch.ExecutionID
	servedCard.Claim.Generation = credMatch.Generation

	servedRecord.Kind = board.ExecutionClaim
	err = commandRemoteDismiss(cfg, task, 120)
	if err == nil || !strings.Contains(err.Error(), string(board.ExecutionClaim)) {
		t.Fatalf("expected self_claimed refusal, got: %v", err)
	}
	if execRecordCalls.Load() != 1 || parseWindowCalls.Load() != 0 {
		t.Fatalf("self_claimed must invoke ExecutionRecord once and never call ParseWindow: rpc=%d parse=%d", execRecordCalls.Load(), parseWindowCalls.Load())
	}

	servedRecord.Kind = record.Kind
	servedRecord.Owner = "different-owner"
	err = commandRemoteDismiss(cfg, task, 120)
	if err == nil || !strings.Contains(err.Error(), "different-owner") {
		t.Fatalf("expected record_mismatch refusal, got: %v", err)
	}
	if execRecordCalls.Load() != 2 || parseWindowCalls.Load() != 0 {
		t.Fatalf("record_mismatch must invoke ExecutionRecord and never call ParseWindow: rpc=%d parse=%d", execRecordCalls.Load(), parseWindowCalls.Load())
	}

	// 4. Only after DismissRecordPostRPC returns Ok does ParseWindow run and feed DismissTargetPostRPC.
	servedRecord.Owner = record.Owner
	badWin := "unsupported:p1"
	servedCard.Text = strings.Replace(servedCard.Text, board.MetadataFrom(servedCard.Text, board.FieldWindow), badWin, 1)
	credNoContainer := credMatch
	credNoContainer.ExecutionID = "finished-executor-3"
	credNoContainer.Generation = 3
	credNoContainer.Window = badWin
	if err := service.SaveCredential(credNoContainer); err != nil {
		t.Fatal(err)
	}
	if err := remote.RemoveCredential(home, credNoContainer); err != nil {
		t.Fatal(err)
	}
	servedCard.Claim.ExecutionID = credNoContainer.ExecutionID
	servedCard.Claim.Generation = credNoContainer.Generation
	err = commandRemoteDismiss(cfg, task, 120)
	if err == nil || !strings.Contains(err.Error(), badWin) {
		t.Fatalf("expected no_container refusal, got: %v", err)
	}
	if execRecordCalls.Load() != 3 || parseWindowCalls.Load() != 1 {
		t.Fatalf("matching record must call ParseWindow once: rpc=%d parse=%d", execRecordCalls.Load(), parseWindowCalls.Load())
	}
}

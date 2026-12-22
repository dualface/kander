package remote

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	checks "github.com/dualface/kander/v2/internal/statemachine/clientpublicationchecks"
	route "github.com/dualface/kander/v2/internal/statemachine/clientpublicationroute"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/dualface/kander/v2/internal/version"
	"github.com/spf13/cobra"
)

func stubProjectService(t *testing.T) (url string, requests *atomic.Int32) {
	t.Helper()
	requests = new(atomic.Int32)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		testassert.CheckEq(t, r.Method, http.MethodGet, "the read-only lookup sent")
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("name") == "known" {
			_, _ = w.Write([]byte(`{"id":"project-a","name":"known"}`))
			return
		}
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"code":"not_found","message":"no such project"}`))
	}))
	t.Cleanup(server.Close)
	return server.URL, requests
}

func listAll(t *testing.T, dir string) []string {
	t.Helper()
	var names []string
	_ = filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err == nil {
			names = append(names, strings.TrimPrefix(path, dir))
		}
		return nil
	})
	return names
}

func TestLookupHostReadsOnlyAndScopesToTheProject(t *testing.T) {
	url, requests := stubProjectService(t)
	home := filepath.Join(t.TempDir(), "client")
	t.Setenv(EnvClientHome, home)
	cfg := &config.Config{Server: config.Server{URL: url}, Project: config.Project{Name: "known"}}

	if _, nothing, err := LookupHost(t.Context(), cfg); err != nil || !nothing {
		t.Fatalf("no client directory: nothing=%v %v", nothing, err)
	}
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(home))), "the lookup created the client directory")
	testassert.Eq(t, requests.Load(), 0, "the lookup asked the service although the host has no identity")
	testassert.
		NoErr(t, os.MkdirAll(home, 0o700))
	testassert.NoErr(t, os.WriteFile(filepath.Join(home, "client-id"), []byte("c-existing\n"), 0o600))
	session := &Session{Home: home, ServerURL: url, Info: api.Project{ID: "project-a"}}
	journal, _, err := session.BeginAction("task-launch", "input-a")
	testassert.NoErr(t, err)
	_ = journal.Close()
	before := listAll(t, home)

	host, nothing, err := LookupHost(t.Context(), cfg)
	testassert.False(t, err != nil || nothing, "known project: nothing=%v %v", nothing, err)
	if existing, found, err := host.PeekAction("task-launch", "input-a"); err != nil || !found || existing.Phase != "prepared" {
		t.Fatalf("the receipt of the project: %+v %v %v", existing, found, err)
	}
	if _, found, err := host.PeekAction("task-launch", "input-b"); err != nil || found {
		t.Fatalf("another key: %v %v", found, err)
	}

	cfg.Project.Name = "other"
	if host, nothing, err := LookupHost(t.Context(), cfg); err != nil || !nothing || host != nil {
		t.Fatalf("unknown project: nothing=%v %v", nothing, err)
	}
	after := listAll(t, home)
	testassert.False(t, strings.Join(before, "|") != strings.Join(after, "|"), "the lookup changed the client directory: %v -> %v", before, after)
}

func TestBeginActionGatedRefusesBeforeTheReceiptIsWritten(t *testing.T) {
	session := &Session{Home: t.TempDir(), ServerURL: "http://127.0.0.1:1", Info: api.Project{ID: "p"}}
	refuse := errors.New("refused")
	var seen []*LocalAction
	gate := func(existing *LocalAction) error {
		seen = append(seen, existing)
		return refuse
	}
	testassert.ErrIs(t, testassert.ErrOf3(session.BeginActionGated("task-launch", "input", true, gate)), refuse, "fresh")
	testassert.Nil(t, seen[0], "fresh receipt seen as")
	_, found, err := session.PeekAction("task-launch", "input")
	testassert.False(t, err != nil || found, "a refused fresh call wrote a receipt: %v %v", found, err)

	journal, _, err := session.BeginAction("task-launch", "input")
	testassert.NoErr(t, err)
	journal.Value.Phase = "failed"
	testassert.NoErr(t, journal.Save())
	_ = journal.Close()
	before, _ := os.ReadFile(journal.Path)
	testassert.ErrIs(t, testassert.ErrOf3(session.BeginActionGated("task-launch", "input", true, gate)), refuse, "failed")
	if seen[1] == nil || seen[1].Phase != "failed" {
		t.Fatalf("failed receipt seen as %+v", seen[1])
	}
	after, _ := os.ReadFile(journal.Path)
	testassert.False(t, string(after) != string(before), "the refusal rewrote the failed receipt:\n%s\n%s", before, after)

	again, fresh, err := session.BeginAction("task-launch", "input")
	testassert.False(t, err != nil || !fresh, "after the refusal: %v %v", fresh, err)
	_ = again.Close()
}

func TestPeekActionCreatesNothingAndChecksLikeBegin(t *testing.T) {
	session := &Session{Home: t.TempDir(), ServerURL: "http://127.0.0.1:1", Info: api.Project{ID: "p"}}
	_, found, err := session.PeekAction("task-launch", "input")
	testassert.False(t, err != nil || found, "%v %v", found, err)
	names := listAll(t, session.Home)
	testassert.False(t, len(names) > 1, "the peek created %v", names)
	journal, _, err := session.BeginAction("task-launch", "input")
	testassert.NoErr(t, err)
	_ = journal.Close()
	testassert.
		NoErr(t, os.WriteFile(journal.Path, []byte(`{"schema":1,"kind":"task-launch","execution_id":"","phase":"complete"}`), 0o600))
	testassert.Err(t, testassert.ErrOf3(session.PeekAction("task-launch", "input")), "peek accepted a receipt without an execution identity")
	testassert.Err(t, testassert.ErrOf3(session.BeginAction("task-launch", "input")), "begin accepted a receipt without an execution identity")
}

func TestTaskLaunchFileScopesByTaskAndFailsClosed(t *testing.T) {
	newSession := func(t *testing.T) (*Session, Credential) {
		t.Helper()
		return &Session{Home: t.TempDir(), ServerURL: "http://127.0.0.1:1", Info: api.Project{ID: "p"}},
			Credential{TaskID: "20261206-this-task", ExecutionID: NewExecutionID(), Window: "tmux:$1:@1:%1"}
	}
	writeReceipt := func(t *testing.T, s *Session, logical string, action LocalAction) string {
		t.Helper()
		j, _, err := s.BeginAction("task-launch", logical)
		testassert.NoErr(t, err)
		j.Value = action
		testassert.NoErr(t, j.Save())
		testassert.NoErr(t, j.Close())
		return j.Path
	}

	t.Run("skips valid other-task receipt and finds this task receipt", func(t *testing.T) {
		s, cred := newSession(t)
		otherFile := filepath.Join(t.TempDir(), "other-task.md")
		thisFile := filepath.Join(t.TempDir(), "this-task.md")
		writeReceipt(t, s, "other", LocalAction{
			Schema: 1, Kind: "task-launch", ExecutionID: cred.ExecutionID, Phase: "complete",
			TaskID: "20261206-other-task", Window: "tmux:$9:@9:%9", TaskFile: otherFile,
		})
		got, err := s.TaskLaunchFile(t.Context(), cred)
		testassert.False(t, err != nil || got != "", "only other-task receipt: got=%q err=%v", got, err)
		writeReceipt(t, s, "this", LocalAction{
			Schema: 1, Kind: "task-launch", ExecutionID: cred.ExecutionID, Phase: "complete",
			TaskID: cred.TaskID, Window: cred.Window, TaskFile: thisFile,
		})
		got, err = s.TaskLaunchFile(t.Context(), cred)
		testassert.False(t, err != nil || got != thisFile, "coexisting receipts: got=%q want=%q err=%v", got, thisFile, err)
	})

	for _, tc := range []struct {
		name  string
		write func(t *testing.T, s *Session, cred Credential)
	}{
		{
			name: "empty task id",
			write: func(t *testing.T, s *Session, cred Credential) {
				writeReceipt(t, s, "empty-task", LocalAction{
					Schema: 1, Kind: "task-launch", ExecutionID: cred.ExecutionID, Phase: "complete",
					TaskID: "", Window: cred.Window, TaskFile: filepath.Join(t.TempDir(), "a.md"),
				})
			},
		},
		{
			name: "non-schema-1",
			write: func(t *testing.T, s *Session, cred Credential) {
				writeReceipt(t, s, "schema-2", LocalAction{
					Schema: 2, Kind: "task-launch", ExecutionID: cred.ExecutionID, Phase: "complete",
					TaskID: "20261206-other-task", Window: cred.Window, TaskFile: filepath.Join(t.TempDir(), "a.md"),
				})
			},
		},
		{
			name: "corrupt json",
			write: func(t *testing.T, s *Session, cred Credential) {
				p := writeReceipt(t, s, "corrupt", LocalAction{
					Schema: 1, Kind: "task-launch", ExecutionID: cred.ExecutionID, Phase: "complete",
					TaskID: "20261206-other-task", Window: cred.Window, TaskFile: filepath.Join(t.TempDir(), "a.md"),
				})
				testassert.NoErr(t, os.WriteFile(filepath.Join(filepath.Dir(p), "broken.json"), []byte("{invalid"), 0o600))
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, cred := newSession(t)
			tc.write(t, s, cred)
			got, err := s.TaskLaunchFile(t.Context(), cred)
			testassert.False(t, err == nil || got != "", "%s: want error, got file=%q err=%v", tc.name, got, err)
		})
	}
}

func publicationKernelSession(t *testing.T) *Session {
	t.Helper()
	return &Session{Home: t.TempDir(), ServerURL: "http://127.0.0.1:1", Info: api.Project{ID: "project"}}
}

func TestClientPublicationHistoryCapacityAndRecovery(t *testing.T) {
	s := publicationKernelSession(t)
	raw := json.RawMessage(`{"run":"r"}`)
	path, err := s.historyPath("review-assign", raw)
	testassert.NoErr(t, err)
	ids := make([]string, 255)
	for i := range ids {
		ids[i] = fmt.Sprintf("review-%03d", i)
	}
	seed := func(raw []byte) {
		t.Helper()
		testassert.NoErr(t, os.WriteFile(path, raw, 0o600))
	}
	data, _ := json.Marshal(ids)
	seed(data)
	appendID := func(id string) ([]string, error) {
		return s.publicationHistory("review-assign", "review-assign", raw, id)
	}

	results := make(chan error, 2)
	for _, id := range []string{"review-a", "review-b"} {
		go func() { _, err := appendID(id); results <- err }()
	}
	first, second := <-results, <-results
	testassert.NotEq(t, (first == nil), (second == nil), "last slot granted incorrectly")
	full, err := appendID("")
	testassert.False(t, err != nil || len(full) != 256 || !slices.Equal(full[:255], ids), "history len=%d err=%v", len(full), err)
	if got, err := appendID(full[255]); err != nil || !slices.Equal(got, full) {
		t.Fatalf("failed to retry at capacity: %v", err)
	}
	fullBytes, _ := json.Marshal(full)
	overflow, _ := json.Marshal(append(full, "too-many"))
	for _, bad := range [][]byte{fullBytes, overflow, []byte("[invalid")} {
		seed(bad)
		testassert.Err(t, testassert.ErrOf(appendID("review-new")), "accepted malformed or overfull history")
		after, err := os.ReadFile(path)
		testassert.False(t, err != nil || !bytes.Equal(after, bad), "refusal rewrote history: %v", err)
	}
	testassert.Err(t, testassert.ErrOf(publicationDecision(checks.History{Locked: false, Valid: true, Add: true})), "accepted unlocked append")
}

func TestClientPublicationMaterialConflictPreservesFirstFile(t *testing.T) {
	s := publicationKernelSession(t)
	raw := json.RawMessage(`{"evidence":{"verified_at":"first","commit":"one"}}`)
	testassert.NoErr(t, testassert.ErrOf(s.freezePublicationMaterial("review-close:batch", raw, nil)))
	root, err := s.LocalDataRoot()
	testassert.NoErr(t, err)
	files, err := filepath.Glob(filepath.Join(root, "review-material", "*.json"))
	testassert.False(t, err != nil || len(files) != 1, "frozen material %v: %v", files, err)
	conflict := []byte(`{"evidence":{"commit":"other"}}`)
	testassert.NoErr(t, os.WriteFile(files[0], conflict, 0o600))
	testassert.Err(t, testassert.ErrOf(s.freezePublicationMaterial("review-close:batch", raw, nil)), "accepted mismatched frozen material")
	got, err := os.ReadFile(files[0])
	testassert.False(t, err != nil || !bytes.Equal(got, conflict), "conflict changed material: %s %v", got, err)
}

func TestClientPublicationRoutesCannotCross(t *testing.T) {
	for _, first := range []route.Event{route.Single{Direct: true}, route.Single{Stale: true}, route.Replay{}, route.Single{}} {
		flow := newPublicationFlow()
		testassert.NoErr(t, flow.advance(first))
		original := flow.state
		for _, event := range []route.Event{route.Replay{}, route.Single{Direct: true}} {
			err := flow.advance(event)
			testassert.False(t, err == nil || flow.state != original, "%T changed terminal phase %v", event, original.Phase)
		}
	}
}

func TestClientPublicationStaleApprovalRemainsPending(t *testing.T) {
	member := api.PublicationMember{TaskID: "20261208-review-task", Generation: 3, Revision: 2}
	p := api.Publication{PublicationPrepare: api.PublicationPrepare{ID: "review-one", Operation: "review-assign", Members: []api.PublicationMember{member}}, Approvals: map[string]api.PublicationApproval{}, Digest: "digest"}
	approval := api.PublicationApproval{TaskID: member.TaskID, Generation: member.Generation - 1, Revision: member.Revision, Digest: p.Digest}
	p.Approvals[member.TaskID] = approval
	testassert.False(t, MemberConfirmed(p, member))
	approval.Generation = member.Generation
	p.Approvals[member.TaskID] = approval
	approved, err := publicationApproval(p, member)
	testassert.NoErr(t, err)
	testassert.True(t, approved)

}

type rebindStub struct {
	protocol      int
	remote        string
	posts         atomic.Int32
	registrations atomic.Int32
	policyWrites  atomic.Int32
	renames       atomic.Int32
}

func (s *rebindStub) serve(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	info := api.Project{ID: api.ProjectID("golf"), Name: "golf", Remote: s.remote, Policy: &api.ProjectPolicy{}}
	switch {
	case r.URL.Path == "/api/v1/version":
		_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: s.protocol, MinProtocol: 5, ServerVersion: version.String()})
		return
	case strings.HasSuffix(r.URL.Path, "/binding"):
		s.posts.Add(1)
		var req api.ProjectBindingUpdate
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.ExpectedRemote != s.remote || r.Header.Get(api.HeaderIdempotencyKey) == "" {
			w.WriteHeader(409)
			return
		}
		s.remote = req.Remote
		info.Remote = s.remote
	case strings.HasSuffix(r.URL.Path, "/rename"):
		s.renames.Add(1)
		info.Name = "tennis"
	case r.Method == http.MethodPost && r.URL.Path == "/api/v1/projects":
		s.registrations.Add(1)
	case r.Method == http.MethodPut && strings.HasSuffix(r.URL.Path, "/policy"):
		s.policyWrites.Add(1)
		_ = json.NewEncoder(w).Encode(api.ProjectPolicy{Epoch: "epoch", Revision: 1})
		return
	}
	_ = json.NewEncoder(w).Encode(info)
}
func rebindSetup(t *testing.T) (*rebindStub, string) {
	t.Helper()
	isolatePolicyCommands(t)
	for _, key := range []string{EnvExecutionID, EnvCoordinatorExecutionID} {
		previous, found := os.LookupEnv(key)
		testassert.NoErr(t, os.Unsetenv(key))
		t.Cleanup(func() {
			if found {
				_ = os.Setenv(key, previous)
			} else {
				_ = os.Unsetenv(key)
			}
		})
	}
	stub := &rebindStub{protocol: api.ProtocolVersion, remote: "https://example.invalid/previous"}
	service := httptest.NewServer(http.HandlerFunc(stub.serve))
	t.Cleanup(service.Close)
	newPolicyClient(t, service.URL, func(cfg *config.Config) { cfg.Git.BranchMode = "main-only" })
	repo := t.TempDir()
	rebindGit(t, repo, "init", "-q", "-b", "main")
	rebindGit(t, repo, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "Initial")

	bare := filepath.Join(t.TempDir(), "origin.git")
	rebindGit(t, repo, "clone", "-q", "--bare", repo, bare)
	rebindGit(t, repo, "remote", "add", "origin", bare)
	t.Chdir(repo)
	return stub, repo
}
func rebindGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	testassert.NoErr(t, err, "git %v: %v %s", args, err, out)
	return strings.TrimSpace(string(out))
}

func TestRebindConfirmation(t *testing.T) {
	for _, answer := range []string{"y\n", "Y\n", "n\n", "\n", "yes\n", "y"} {
		t.Run(strings.ReplaceAll(answer, "\n", "NL"), func(t *testing.T) {
			stub, _ := rebindSetup(t)
			policyTerminal = func() bool { return true }
			policyPromptIn = strings.NewReader(answer)
			code, out, errOut := runCommand(newProjectRebindCommand)
			want, wantCode := int32(0), 1
			if answer == "y\n" || answer == "Y\n" {
				want, wantCode = 1, 0
			}
			testassert.Eq(t, stub.posts.Load(), want, "%q: code %d %s %s", answer, code, out, errOut)
			testassert.Eq(t, code, wantCode, "%q: %s %s", answer, out, errOut)
			testassert.False(t, !strings.Contains(errOut, "Current binding:") || !strings.Contains(errOut, "Target binding:"), "preview: %s", errOut)
			testassert.False(t, stub.policyWrites.Load() != 0 || stub.registrations.Load() != 0, "rebind registered or wrote a policy")
		})
	}
}

func TestCancelledProjectChangesWriteNothing(t *testing.T) {
	for _, tc := range []struct {
		build func() *cobra.Command
		args  []string
	}{{newProjectRebindCommand, nil}, {newProjectRenameCommand, []string{"tennis"}}} {
		for _, answer := range []string{"n\n", "\n", "yes\n", ""} {
			stub, _ := rebindSetup(t)
			policyTerminal = func() bool { return true }
			policyPromptIn = strings.NewReader(answer)
			code, out, errOut := runCommand(tc.build, tc.args...)
			testassert.False(t, code != 1 || stub.posts.Load() != 0 || stub.renames.Load() != 0, "%q: %d %s %s", answer, code, out, errOut)
			home, err := Home()
			testassert.NoErr(t, err)
			testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(home))), "%q created the client home", answer)
		}
	}
	stub, _ := rebindSetup(t)
	policyTerminal = func() bool { return true }
	policyPromptIn = strings.NewReader("y\n")
	code, _, errOut := runCommand(newProjectRenameCommand, "tennis")
	testassert.False(t, code != 0 || stub.renames.Load() != 1 || !strings.Contains(errOut, "golf -> tennis") || !strings.Contains(errOut, api.ProjectID("golf")), "confirmed: %d %s", code, errOut)
}

func TestUnchangedRenameConfirmsTheLocalSync(t *testing.T) {
	for _, answer := range []string{"n\n", "y\n"} {
		stub, repo := rebindSetup(t)
		home, err := Home()
		testassert.NoErr(t, err)
		cfg, err := config.LoadFor(repo)
		testassert.NoErr(t, err)
		testassert.NoErr(t, testassert.ErrOf(RegisterProject(home, config.ServerURL(cfg), api.ProjectID("golf"), "old", repo, time.Now())))
		policyTerminal = func() bool { return true }
		policyPromptIn = strings.NewReader(answer)
		code, _, errOut := runCommand(newProjectRenameCommand, "golf")
		record, err := ReadHostRecord(home)
		testassert.NoErr(t, err)
		confirmed := answer == "y\n"
		testassert.False(t, (code == 0) != confirmed || (record.Projects[0].Project == "golf") != confirmed || stub.renames.Load() != 0, "%q: %d %s %+v", answer, code, errOut, record.Projects)
		testassert.Contains(t, errOut, HostRecordName)
	}
}

func TestRebindNoninteractiveAndUsage(t *testing.T) {
	for _, tc := range []struct {
		args []string
		code string
	}{
		{nil, ""}, {[]string{"--json"}, command.CodeInteractive},
		{[]string{"--yes", "--local", "--remote", "https://example.invalid/x"}, "--remote, --local"},
		{[]string{"--yes", "--remote", "https://user:secret@example.invalid/x"}, "--remote"},
		{[]string{"--yes", "--remote", ""}, "--remote"},
		{[]string{"--yes", "--remote", api.LocalRemote("other", strings.Repeat("a", 64))}, "--remote"},
		{[]string{"--yes", "--project", "1bad"}, "1bad"},
	} {
		t.Run(strings.Join(tc.args, "-"), func(t *testing.T) {
			stub, _ := rebindSetup(t)
			code, out, errOut := runCommand(newProjectRebindCommand, tc.args...)
			testassert.False(t, code != 2 || stub.posts.Load() != 0 || stub.registrations.Load() != 0, "refusal: %d %s %s", code, out, errOut)
			testassert.Contains(t, out+errOut, tc.code)
			testassert.NotContains(t, out+errOut, "secret")
		})
	}
}

func TestRebindNoopAndNoOrigin(t *testing.T) {
	stub, repo := rebindSetup(t)
	stub.remote = rebindGit(t, repo, "remote", "get-url", "origin")
	code, out, errOut := runCommand(newProjectRebindCommand, "--json")
	testassert.False(t, code != 0 || stub.posts.Load() != 0 || !strings.Contains(out, `"binding":"origin"`) || !strings.Contains(out, `"unchanged":true`), "same: %d %s %s", code, out, errOut)
	stub.remote = "https://example.invalid/previous"
	rebindGit(t, repo, "remote", "remove", "origin")
	code, out, errOut = runCommand(newProjectRebindCommand, "--yes")
	testassert.False(t, code != 1 || stub.posts.Load() != 0 || !strings.Contains(errOut, "--local"), "no origin: %d %s %s", code, out, errOut)
	stub.remote = ""
	code, out, errOut = runCommand(newProjectRebindCommand, "--yes", "--remote", "https://example.invalid/new")
	testassert.False(t, code != 1 || stub.posts.Load() != 0 || !strings.Contains(errOut, "Run kander init first"), "unbound: %d %s %s", code, out, errOut)
}

func TestRebindRemoteOutsideACheckout(t *testing.T) {
	stub, _ := rebindSetup(t)
	t.Chdir(t.TempDir())
	code, out, errOut := runCommand(newProjectRebindCommand, "--yes", "--json", "--remote", "https://example.invalid/new")
	testassert.False(t, code != 0 || stub.posts.Load() != 1 || stub.remote != "https://example.invalid/new", "rebind: %d %s %s", code, out, errOut)
	testassert.Contains(t, out, "binding_sync_unchecked")
	testassert.NotContains(t, out, `"registration"`)
}

func TestRebindRegistersOnlyAMatchingCheckout(t *testing.T) {
	stub, repo := rebindSetup(t)
	home, err := Home()
	testassert.NoErr(t, err)
	code, out, errOut := runCommand(newProjectRebindCommand, "--yes", "--json", "--remote", "https://example.invalid/new", repo)
	testassert.False(t, code != 0 || !strings.Contains(out, `"skipped"`), "foreign origin: %d %s %s", code, out, errOut)
	record, err := ReadHostRecord(home)
	testassert.False(t, err != nil || len(record.Projects) != 0, "registered a foreign checkout: %+v %v", record.Projects, err)
	code, out, errOut = runCommand(newProjectRebindCommand, "--yes", "--json", repo)
	testassert.Eq(t, code, 0, "%s %s", out, errOut)
	record, err = ReadHostRecord(home)
	testassert.False(t, err != nil || len(record.Projects) != 1 || record.Projects[0].Root != ProjectDir(repo), "registration: %+v %v", record.Projects, err)
	testassert.Eq(t, stub.posts.Load(), 2)
}

func TestUnchangedRebindConfirmsANewRegistration(t *testing.T) {
	for _, answer := range []string{"n\n", "y\n"} {
		stub, repo := rebindSetup(t)
		stub.remote = "https://example.invalid/new"
		rebindGit(t, repo, "remote", "set-url", "origin", stub.remote)
		policyTerminal = func() bool { return true }
		policyPromptIn = strings.NewReader(answer)
		code, out, errOut := runCommand(newProjectRebindCommand, repo)
		home, err := Home()
		testassert.NoErr(t, err)
		record, err := ReadHostRecord(home)
		testassert.NoErr(t, err)
		confirmed := answer == "y\n"
		testassert.False(t, (code == 0) != confirmed || (len(record.Projects) == 1) != confirmed || stub.posts.Load() != 0, "%q: %d %s %s %+v", answer, code, out, errOut, record.Projects)
		testassert.Contains(t, errOut, ProjectDir(repo))
	}
}

func TestRebindReportsAFailedRegistrationAfterTheServerAccepted(t *testing.T) {
	stub, repo := rebindSetup(t)
	home, err := Home()
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.MkdirAll(filepath.Join(home, HostRecordName), 0o700))
	code, out, errOut := runCommand(newProjectRebindCommand, "--yes", "--json", repo)
	testassert.False(t, code != 1 || stub.posts.Load() != 1 || out != "", "rebind: %d %s %s", code, out, errOut)
	testassert.Contains(t, errOut, codeProjectLocalSyncFailed)
	testassert.Contains(t, errOut, "server has already bound")
}

func TestRebindLocalJSONAndMismatchHints(t *testing.T) {
	stub, _ := rebindSetup(t)
	code, out, errOut := runCommand(newProjectRebindCommand, "--local", "--yes", "--json")
	testassert.False(t, code != 0 || !api.IsLocalRemote(stub.remote) || !strings.Contains(out, `"binding":"local"`), "local: %d %s %s", code, out, errOut)
	local := bindingMismatchError(api.Project{Name: "golf", Remote: stub.remote}).Error()
	testassert.Contains(t, local, "kander project rebind --local")
	origin := bindingMismatchError(api.Project{Name: "golf", Remote: "https://example.invalid/repo"}).Error()
	for _, part := range []string{"kander project rebind", "git remote set-url origin", "https://example.invalid/repo"} {
		testassert.Contains(t, origin, part)
	}
}

func TestRebindBranchWarnings(t *testing.T) {
	_, repo := rebindSetup(t)
	origin := rebindGit(t, repo, "remote", "get-url", "origin")
	local := rebindLocalIdentity(t, repo)
	rebindGit(t, repo, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "Unpushed")
	_, digest, _ := api.ParseLocalRemote(local)
	foreign := api.LocalRemote("another-client", digest)
	for _, tc := range []struct{ old, next, message string }{
		{local, origin, "Target branch main is missing commits"},
		{origin, local, "Current branch main is missing commits"},
		{foreign, origin, "Cannot compare branch main"},
		{origin, foreign, "Cannot compare branch main"},
	} {
		_, out, errOut := runCommand(func() *cobra.Command {
			return &cobra.Command{Use: "compare", RunE: func(*cobra.Command, []string) error {
				rebindWarnings(t.Context(), repo, local, tc.old, tc.next, "main-only")
				return nil
			}}
		})
		testassert.Contains(t, out+errOut, tc.message, "warning")
		testassert.False(t, strings.Contains(tc.message, "Cannot compare") && strings.Contains(out+errOut, "is missing commits"), "compared a foreign local binding: %s %s", out, errOut)
	}
}

func TestRebindRefusalCreatesNoClientHome(t *testing.T) {
	for _, local := range []bool{false, true} {
		t.Run(map[bool]string{false: "origin", true: "local"}[local], func(t *testing.T) {
			stub, _ := rebindSetup(t)
			policyTerminal = func() bool { return true }
			t.Setenv(EnvExecutionID, "agent-execution")
			args := []string{}
			if local {
				args = append(args, "--local")
			}
			code, out, errOut := runCommand(newProjectRebindCommand, args...)
			testassert.False(t, code != 2 || stub.posts.Load() != 0, "refusal: %d %s %s", code, out, errOut)
			home, err := Home()
			testassert.NoErr(t, err)
			testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(home))), "interactive refusal created client home")
		})
	}
}

func TestRebindLeftInit(t *testing.T) {
	stub, _ := rebindSetup(t)
	for _, flag := range []string{"--rebind", "--yes"} {
		code, out, errOut := runCommand(NewInitCommand, flag)
		testassert.False(t, code != 2 || stub.posts.Load() != 0 || stub.registrations.Load() != 0, "%s: %d %s %s", flag, code, out, errOut)
	}
}

func TestRebindLocalIdentityChange(t *testing.T) {
	stub, _ := rebindSetup(t)
	stub.remote = api.LocalRemote("previous-home", strings.Repeat("b", 64))
	code, out, errOut := runCommand(newProjectRebindCommand, "--local", "--yes", "--json")
	testassert.False(t, code != 0 || !api.IsLocalRemote(stub.remote) || strings.Contains(stub.remote, "previous-home") || stub.posts.Load() != 1, "identity: %d %s %s", code, out, errOut)
	testassert.NotContains(t, out+errOut, "binding_sync_", "local identity change compared inaccessible old repository")
}

func TestRebindWarnsWithoutFetchingUnavailableObjects(t *testing.T) {
	_, repo := rebindSetup(t)
	bare := rebindGit(t, repo, "remote", "get-url", "origin")
	old := rebindGit(t, repo, "rev-parse", "HEAD")
	tree := rebindGit(t, repo, "rev-parse", "HEAD^{tree}")
	remoteTip := rebindGit(t, bare, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit-tree", "-p", old, "-m", "Remote-only commit", tree)
	rebindGit(t, bare, "update-ref", "refs/heads/main", remoteTip)
	local := rebindLocalIdentity(t, repo)
	_, out, errOut := runCommand(func() *cobra.Command {
		return &cobra.Command{Use: "compare", RunE: func(*cobra.Command, []string) error {
			rebindWarnings(t.Context(), repo, local, local, bare, "main-develop")
			return nil
		}}
	})
	testassert.False(t, !strings.Contains(out+errOut, "Cannot compare branch main") || !strings.Contains(out+errOut, "Cannot compare branch develop"), "warnings: %s %s", out, errOut)
	testassert.Err(t, exec.CommandContext(t.Context(), "git", "-C", repo, "cat-file", "-e", remoteTip).Run(), "comparison fetched missing objects")
}

func rebindLocalIdentity(t *testing.T, dir string) string {
	t.Helper()
	home, err := Home()
	testassert.NoErr(t, err)
	binding, err := ResolveRepositoryBinding(t.Context(), home, dir, false)
	testassert.False(t, err != nil || binding.Local == "", "local identity: %+v %v", binding, err)
	return binding.Local
}

func TestRebindWarnsWhenPreviousLocalRepositoryIsAnotherCheckout(t *testing.T) {
	stub, repo := rebindSetup(t)
	origin := rebindGit(t, repo, "remote", "get-url", "origin")
	rebindGit(t, repo, "branch", "develop")
	rebindGit(t, repo, "push", "origin", "develop")
	previous := filepath.Join(t.TempDir(), "previous")
	rebindGit(t, repo, "clone", "--no-hardlinks", origin, previous)
	rebindGit(t, previous, "checkout", "develop")
	rebindGit(t, previous, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "Unpublished in the previous checkout")
	previousTip := rebindGit(t, previous, "rev-parse", "develop")
	testassert.NotEq(t, previousTip, rebindGit(t, repo, "rev-parse", "develop"), "fixture must have an old-only commit")
	stub.remote = rebindLocalIdentity(t, previous)
	testassert.NotEq(t, stub.remote, rebindLocalIdentity(t, repo), "fixtures must have different repository identities")
	cfg, err := config.Load(false)
	testassert.NoErr(t, err)
	cfg.Git.BranchMode = "main-develop"
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	code, out, errOut := runCommand(newProjectRebindCommand, "--yes", "--json")
	testassert.False(t, code != 0 || stub.posts.Load() != 1, "rebind: %d %s %s", code, out, errOut)
	result := testkit.UnmarshalJSON[struct {
		Notices []command.Notice `json:"notices"`
	}](t, []byte(out))
	for _, branch := range []string{"develop", "main"} {
		found := false
		for _, notice := range result.Notices {
			testassert.NotEq(t, notice.Code, "binding_sync_missing", "compared the wrong checkout")
			if notice.Code == "binding_sync_unchecked" && strings.Contains(notice.Message, "branch "+branch) {
				found = true
			}
		}
		testassert.True(t, found, "missing unchecked warning for %s: %s", branch, out)
	}
	testassert.Err(t, exec.CommandContext(t.Context(), "git", "-C", repo, "cat-file", "-e", previousTip).Run(), "rebind fetched the old checkout's unpublished commit")
}

func TestBindingBusyHasOnlyOneLocalizedPrefix(t *testing.T) {
	message := "cards [task]: complete them, or archive or trash them on the user's decision"
	code, text, ok := classify(&api.Error{Code: api.CodeBindingBusy, Message: message})
	prefix := config.Text("remote.error_binding_busy")
	testassert.False(t, !ok || code != api.CodeBindingBusy || strings.Count(text, prefix) != 1 || strings.Contains(text, "todo/backlog") || !strings.Contains(text, message), "code=%s text=%s", code, text)
}

func TestRebindUnsafeOrigin(t *testing.T) {
	for _, local := range []bool{false, true} {
		t.Run(map[bool]string{false: "origin", true: "local"}[local], func(t *testing.T) {
			stub, repo := rebindSetup(t)
			rebindGit(t, repo, "remote", "set-url", "origin", "https://kander-secret-user:kander-secret-token@example.invalid/x.git")
			args := []string{"--yes", "--json"}
			if local {
				args = append(args, "--local")
			}
			code, out, errOut := runCommand(newProjectRebindCommand, args...)
			if local {
				testassert.False(t, code != 0 || stub.posts.Load() != 1 || !api.IsLocalRemote(stub.remote), "local: %d %s %s", code, out, errOut)
				home, err := Home()
				testassert.NoErr(t, err)
				binding, err := ResolveRepositoryBinding(t.Context(), home, repo, true)
				testassert.False(t, !errors.Is(err, ErrUnsafeOrigin) || stub.remote != binding.Local, "local target %q, checkout binding %+v: %v", stub.remote, binding, err)
			} else {
				result := testkit.UnmarshalJSON[struct {
					Error struct {
						Message string `json:"message"`
					} `json:"error"`
				}](t, []byte(errOut))
				testassert.False(t, code != 1 || stub.posts.Load() != 0 || result.Error.Message != config.Text("remote.git_unsafe_origin"), "origin: %d %s %s", code, out, errOut)
			}
			for _, secret := range []string{"kander-secret-user", "kander-secret-token"} {
				testassert.NotContains(t, out+errOut, secret, "leaked origin credentials")
			}
		})
	}
}

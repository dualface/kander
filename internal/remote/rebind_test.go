package remote

import (
	"encoding/json"
	"errors"
	"github.com/spf13/cobra"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/version"
)

type rebindStub struct {
	protocol      int
	remote        string
	posts         atomic.Int32
	registrations atomic.Int32
	policyWrites  atomic.Int32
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
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if found {
				_ = os.Setenv(key, previous)
			} else {
				_ = os.Unsetenv(key)
			}
		})
	}
	stub := &rebindStub{protocol: 6, remote: "https://example.invalid/previous"}
	service := httptest.NewServer(http.HandlerFunc(stub.serve))
	t.Cleanup(service.Close)
	newPolicyClient(t, service.URL, func(cfg *config.Config) { cfg.Git.BranchMode = "main-only" })
	repo := t.TempDir()
	rebindGit(t, repo, "init", "-q", "-b", "main")
	rebindGit(t, repo, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "Initial")
	// An accessible bare origin keeps these tests independent of the network.
	bare := filepath.Join(t.TempDir(), "origin.git")
	rebindGit(t, repo, "clone", "-q", "--bare", repo, bare)
	rebindGit(t, repo, "remote", "add", "origin", bare)
	t.Chdir(repo)
	return stub, repo
}
func rebindGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestRebindConfirmationAndPolicyIsolation(t *testing.T) {
	for _, answer := range []string{"y\n", "Y\n", "n\n", "\n", "yes\n", "y"} {
		t.Run(strings.ReplaceAll(answer, "\n", "NL"), func(t *testing.T) {
			stub, _ := rebindSetup(t)
			policyTerminal = func() bool { return true }
			policyPromptIn = strings.NewReader(answer + "n\n")
			if answer == "y" {
				policyPromptIn = strings.NewReader(answer)
			}
			code, out, errOut := runCommand(NewInitCommand, "--rebind")
			want := int32(0)
			if answer == "y\n" || answer == "Y\n" {
				want = 1
			}
			if stub.posts.Load() != want {
				t.Fatalf("%q: code %d %s %s posts %d", answer, code, out, errOut, stub.posts.Load())
			}
			if !strings.Contains(errOut, "Current binding:") || !strings.Contains(errOut, "Target binding:") {
				t.Fatalf("preview: %s", errOut)
			}
			if stub.policyWrites.Load() != 0 {
				t.Fatal("rebind confirmed policy")
			}
			if want == 1 && (code != 0 || !strings.Contains(errOut, "git.branch_mode")) {
				t.Fatalf("policy confirmation missing: %d %s %s", code, out, errOut)
			}
			if want == 0 && (code != 1 || stub.registrations.Load() != 0) {
				t.Fatalf("cancelled init performed work: %d %s %s", code, out, errOut)
			}
		})
	}
}

func TestRebindYesDoesNotConfirmPolicy(t *testing.T) {
	stub, _ := rebindSetup(t)
	policyTerminal = func() bool { return true }
	policyPromptIn = strings.NewReader("n\n")
	code, out, errOut := runCommand(NewInitCommand, "--rebind", "--yes")
	if code != 0 || stub.posts.Load() != 1 || stub.policyWrites.Load() != 0 || !strings.Contains(errOut, "git.branch_mode") {
		t.Fatalf("yes: %d %s %s", code, out, errOut)
	}
}

func TestRebindNoninteractiveAndUsage(t *testing.T) {
	for _, args := range [][]string{{"--rebind"}, {"--rebind", "--json"}, {"--yes"}, {"--yes=false"}} {
		t.Run(strings.Join(args, "-"), func(t *testing.T) {
			stub, _ := rebindSetup(t)
			code, out, errOut := runCommand(NewInitCommand, args...)
			if code != 2 || stub.posts.Load() != 0 || stub.registrations.Load() != 0 {
				t.Fatalf("refusal: %d %s %s", code, out, errOut)
			}
			if strings.Contains(strings.Join(args, " "), "--rebind") && !strings.Contains(out+errOut, "--yes") {
				t.Fatalf("missing confirmation hint: %s %s", out, errOut)
			}
			if strings.Contains(strings.Join(args, " "), "--json") && !strings.Contains(errOut, command.CodeInteractive) {
				t.Fatalf("wrong JSON error: %s", errOut)
			}
		})
	}
}

func TestRebindNoopNoOriginAndOldProtocol(t *testing.T) {
	for _, scenario := range []string{"same", "no-origin", "old", "local-old"} {
		t.Run(scenario, func(t *testing.T) {
			stub, repo := rebindSetup(t)
			args := []string{"--rebind", "--yes", "--json"}
			want := 1
			switch scenario {
			case "same":
				stub.remote = rebindGit(t, repo, "remote", "get-url", "origin")
				want = 0
			case "no-origin":
				rebindGit(t, repo, "remote", "remove", "origin")
			case "old", "local-old":
				stub.protocol = 5
				if scenario == "local-old" {
					args = append(args, "--local")
				}
			}
			code, out, errOut := runCommand(NewInitCommand, args...)
			if code != want || stub.posts.Load() != 0 {
				t.Fatalf("%s: %d %s %s", scenario, code, out, errOut)
			}
			if scenario == "same" && !strings.Contains(out, `"binding":"origin"`) {
				t.Fatal(out)
			}
			if scenario == "no-origin" && !strings.Contains(out+errOut, "--local") {
				t.Fatal(out + errOut)
			}
			if strings.Contains(scenario, "old") && (!strings.Contains(out+errOut, "Upgrade the server first") || stub.registrations.Load() != 0) {
				t.Fatal(out + errOut)
			}
		})
	}
}

func TestRebindLocalJSONAndMismatchHints(t *testing.T) {
	stub, _ := rebindSetup(t)
	code, out, errOut := runCommand(NewInitCommand, "--rebind", "--local", "--yes", "--json")
	if code != 0 || !api.IsLocalRemote(stub.remote) || !strings.Contains(out, `"binding":"local"`) {
		t.Fatalf("local: %d %s %s", code, out, errOut)
	}
	for _, remote := range []string{stub.remote, "https://example.invalid/repo"} {
		err := bindingMismatchError(api.Project{Name: "golf", Remote: remote})
		hint := "kander init --rebind"
		if api.IsLocalRemote(remote) {
			hint += " --local"
		}
		if !strings.Contains(err.Error(), hint) {
			t.Fatal(err)
		}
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
		if !strings.Contains(out+errOut, tc.message) {
			t.Fatalf("warning: %s %s", out, errOut)
		}
		if strings.Contains(tc.message, "Cannot compare") && strings.Contains(out+errOut, "is missing commits") {
			t.Fatalf("compared a foreign local binding: %s %s", out, errOut)
		}
	}
}

func TestRebindRefusalCreatesNoClientHome(t *testing.T) {
	for _, local := range []bool{false, true} {
		t.Run(map[bool]string{false: "origin", true: "local"}[local], func(t *testing.T) {
			stub, _ := rebindSetup(t)
			policyTerminal = func() bool { return true }
			t.Setenv(EnvExecutionID, "agent-execution")
			args := []string{"--rebind"}
			if local {
				args = append(args, "--local")
			}
			code, out, errOut := runCommand(NewInitCommand, args...)
			if code != 2 || stub.posts.Load() != 0 {
				t.Fatalf("refusal: %d %s %s", code, out, errOut)
			}
			home, err := Home()
			if err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(home); !os.IsNotExist(err) {
				t.Fatalf("interactive refusal created client home: %v", err)
			}
		})
	}
}

func TestRebindGeneratedHelp(t *testing.T) {
	rebindSetup(t)
	code, out, errOut := runCommand(NewInitCommand, "--help")
	if code != 0 || !strings.Contains(out, "--rebind") || !strings.Contains(out, "--yes") {
		t.Fatalf("help: %d %s %s", code, out, errOut)
	}
}

func TestRebindLocalIdentityChange(t *testing.T) {
	stub, _ := rebindSetup(t)
	stub.remote = api.LocalRemote("previous-home", strings.Repeat("b", 64))
	code, out, errOut := runCommand(NewInitCommand, "--rebind", "--local", "--yes", "--json")
	if code != 0 || !api.IsLocalRemote(stub.remote) || strings.Contains(stub.remote, "previous-home") || stub.posts.Load() != 1 {
		t.Fatalf("identity: %d %s %s", code, out, errOut)
	}
	if strings.Contains(out+errOut, "binding_sync_") {
		t.Fatal("local identity change compared inaccessible old repository")
	}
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
	if !strings.Contains(out+errOut, "Cannot compare branch main") || !strings.Contains(out+errOut, "Cannot compare branch develop") {
		t.Fatalf("warnings: %s %s", out, errOut)
	}
	if err := exec.CommandContext(t.Context(), "git", "-C", repo, "cat-file", "-e", remoteTip).Run(); err == nil {
		t.Fatal("comparison fetched missing objects")
	}
}

func rebindLocalIdentity(t *testing.T, dir string) string {
	t.Helper()
	home, err := Home()
	if err != nil {
		t.Fatal(err)
	}
	binding, err := ResolveRepositoryBinding(t.Context(), home, dir, false)
	if err != nil || binding.Local == "" {
		t.Fatalf("local identity: %+v %v", binding, err)
	}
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
	if previousTip == rebindGit(t, repo, "rev-parse", "develop") {
		t.Fatal("fixture must have an old-only commit")
	}
	stub.remote = rebindLocalIdentity(t, previous)
	if stub.remote == rebindLocalIdentity(t, repo) {
		t.Fatal("fixtures must have different repository identities")
	}
	cfg, err := config.Load(false)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Git.BranchMode = "main-develop"
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runCommand(NewInitCommand, "--rebind", "--yes", "--json")
	if code != 0 || stub.posts.Load() != 1 {
		t.Fatalf("rebind: %d %s %s", code, out, errOut)
	}
	var result struct {
		Notices []command.Notice `json:"notices"`
	}
	if err := json.Unmarshal([]byte(out), &result); err != nil {
		t.Fatal(err)
	}
	for _, branch := range []string{"develop", "main"} {
		found := false
		for _, notice := range result.Notices {
			if notice.Code == "binding_sync_missing" {
				t.Fatalf("compared the wrong checkout: %+v", notice)
			}
			if notice.Code == "binding_sync_unchecked" && strings.Contains(notice.Message, "branch "+branch) {
				found = true
			}
		}
		if !found {
			t.Fatalf("missing unchecked warning for %s: %s", branch, out)
		}
	}
	if err := exec.CommandContext(t.Context(), "git", "-C", repo, "cat-file", "-e", previousTip).Run(); err == nil {
		t.Fatal("rebind fetched the old checkout's unpublished commit")
	}
}

func TestBindingBusyHasOnlyOneLocalizedPrefix(t *testing.T) {
	message := "cards [task]: complete them, or archive or trash them on the user's decision"
	code, text, ok := classify(&api.Error{Code: api.CodeBindingBusy, Message: message})
	prefix := config.Text("remote.error_binding_busy")
	if !ok || code != api.CodeBindingBusy || strings.Count(text, prefix) != 1 || strings.Contains(text, "todo/backlog") || !strings.Contains(text, message) {
		t.Fatalf("code=%s text=%s", code, text)
	}
}

func TestRebindUnsafeOrigin(t *testing.T) {
	for _, local := range []bool{false, true} {
		t.Run(map[bool]string{false: "origin", true: "local"}[local], func(t *testing.T) {
			stub, repo := rebindSetup(t)
			rebindGit(t, repo, "remote", "set-url", "origin", "https://kander-secret-user:kander-secret-token@example.invalid/x.git")
			args := []string{"--rebind", "--yes", "--json"}
			if local {
				args = append(args, "--local")
			}
			code, out, errOut := runCommand(NewInitCommand, args...)
			if local {
				if code != 0 || stub.posts.Load() != 1 || !api.IsLocalRemote(stub.remote) {
					t.Fatalf("local: %d %s %s", code, out, errOut)
				}
				home, err := Home()
				if err != nil {
					t.Fatal(err)
				}
				binding, err := ResolveRepositoryBinding(t.Context(), home, repo, true)
				if !errors.Is(err, ErrUnsafeOrigin) || stub.remote != binding.Local {
					t.Fatalf("local target %q, checkout binding %+v: %v", stub.remote, binding, err)
				}
			} else {
				var result struct {
					Error struct {
						Message string `json:"message"`
					} `json:"error"`
				}
				if err := json.Unmarshal([]byte(errOut), &result); err != nil {
					t.Fatal(err)
				}
				if code != 1 || stub.posts.Load() != 0 || result.Error.Message != config.Text("remote.git_unsafe_origin") {
					t.Fatalf("origin: %d %s %s", code, out, errOut)
				}
			}
			for _, secret := range []string{"kander-secret-user", "kander-secret-token"} {
				if strings.Contains(out+errOut, secret) {
					t.Fatal("leaked origin credentials")
				}
			}
		})
	}
}

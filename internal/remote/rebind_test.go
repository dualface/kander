package remote

import (
	"encoding/json"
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
	local := api.LocalRemote("client", strings.Repeat("a", 64))
	rebindGit(t, repo, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-qm", "Unpushed")
	for _, tc := range []struct{ old, next, message string }{
		{local, origin, "Target branch main is missing commits"},
		{origin, local, "Current branch main is missing commits"},
	} {
		_, out, errOut := runCommand(func() *cobra.Command {
			return &cobra.Command{Use: "compare", RunE: func(*cobra.Command, []string) error {
				rebindWarnings(t.Context(), repo, tc.old, tc.next, "main-only")
				return nil
			}}
		})
		if !strings.Contains(out+errOut, tc.message) {
			t.Fatalf("warning: %s %s", out, errOut)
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
	local := api.LocalRemote("client", strings.Repeat("a", 64))
	_, out, errOut := runCommand(func() *cobra.Command {
		return &cobra.Command{Use: "compare", RunE: func(*cobra.Command, []string) error {
			rebindWarnings(t.Context(), repo, local, bare, "main-develop")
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

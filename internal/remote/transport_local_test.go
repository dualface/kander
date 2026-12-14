package remote

import (
	"context"
	"encoding/json"
	"errors"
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
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/install/installtest"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/svcinstall"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func localTransportFixture(t *testing.T) (localTransport, string, string, string) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(t.TempDir(), "no-config"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	dir, home := t.TempDir(), filepath.Join(t.TempDir(), "client")
	localTestGit(t, dir, "init", "-b", "v2")
	for name, content := range map[string]string{"changed": "base\n", "untouched": "base\n"} {
		testassert.NoErr(t, os.WriteFile(filepath.Join(dir, name), []byte(content), 0600))
	}
	localTestGit(t, dir, "add", ".")
	localTestGit(t, dir, "commit", "-m", "base")
	base := localTestGit(t, dir, "rev-parse", "HEAD")
	binding, err := ResolveRepositoryBinding(t.Context(), home, dir, false)
	testassert.NoErr(t, err)
	transport := localTransport{expected: binding.Local, home: home, runGit: func(ctx context.Context, dir string, args ...string) (string, error) {
		for _, arg := range args {
			testassert.False(t, arg == "push" || arg == "fetch" || arg == "ls-remote", "network operation: %v", args)
		}
		return gitCommand(ctx, dir, args...)
	}}
	return transport, dir, base, home
}
func localTestGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir, "-c", "user.name=Test", "-c", "user.email=test@example.invalid"}, args...)...)
	out, err := cmd.CombinedOutput()
	testassert.NoErr(t, err, "git %v: %s %v", args, out, err)
	return strings.TrimSpace(string(out))
}
func TestLocalTransportEvidenceAndFailures(t *testing.T) {
	transport, dir, base, _ := localTransportFixture(t)
	ctx := WithFetchOnce(t.Context())
	testassert.NoErr(t, transport.Verify(ctx, dir))
	ref := api.DeliveryRef("project", "20261130-local-task", 1, base)
	found, err := observeTransportRef(ctx, transport, dir, ref, base)
	testassert.False(t, err != nil || found, "missing: %t %v", found, err)
	err = transport.FetchObject(ctx, dir, ref)
	requireLocalFailureClass(t, err, "git_commit_unavailable")
	for range 2 {
		testassert.NoErr(t, transport.CreateRef(ctx, dir, ref, base, false))
	}
	testassert.Eq(t, localTestGit(t, dir, "show-ref", "--verify", localPhysicalRef(ref)), base+" "+localPhysicalRef(ref))
	other := localTestGit(t, dir, "commit-tree", "-p", base, "-m", "other", base+"^{tree}")
	err = transport.CreateRef(ctx, dir, ref, other, true)
	requireLocalFailureClass(t, err, "git_ref_conflict")
	testassert.Contains(t, err.Error(), config.Text("remote.local_git_ref_conflict"))
	err = transport.FetchObject(ctx, dir, strings.Repeat("a", 40))
	requireLocalFailureClass(t, err, "git_commit_unavailable")
	testassert.NoErr(t, transport.Serves(ctx, dir, base))
	if text, err := transport.ListRefs(ctx, dir, logicalEvidencePrefix+"project/*"); err != nil || text != base+"\t"+ref {
		t.Fatalf("list %s %v", text, err)
	}
	testassert.NoErr(t, transport.DeleteRefs(ctx, dir, []string{ref}))
	if text, err := transport.ListRefs(ctx, dir, ref); err != nil || text != "" {
		t.Fatalf("deleted %q %v", text, err)
	}
	testassert.Eq(t, localTestGit(t, dir, "for-each-ref", "--format=%(refname)", logicalEvidencePrefix), "")
	foreign := t.TempDir()
	localTestGit(t, foreign, "init")
	testassert.Err(t, transport.Verify(ctx, foreign), "accepted another repository")
}

func TestLocalTransportAdvancesCheckedOutTargetWithoutStash(t *testing.T) {
	for _, kind := range []string{"unrelated", "modified", "untracked", "autostash", "in-progress", "multiple", "locked", "prunable", "moved", "not-checked-out"} {
		t.Run(kind, func(t *testing.T) {
			transport, dir, base, _ := localTransportFixture(t)
			task := filepath.Join(t.TempDir(), "task")
			localTestGit(t, dir, "worktree", "add", "-b", "task", task, base)
			changed := "changed"
			if kind == "untracked" {
				changed = "new-file"
			}
			testassert.NoErr(t, os.WriteFile(filepath.Join(task, changed), []byte("delivery\n"), 0600))
			localTestGit(t, task, "add", changed)
			localTestGit(t, task, "commit", "-m", "delivery")
			commit := localTestGit(t, task, "rev-parse", "HEAD")
			switch kind {
			case "unrelated", "locked":
				if kind == "locked" {
					held := filepath.Join(t.TempDir(), "held")
					localTestGit(t, dir, "checkout", "--detach", base)
					localTestGit(t, dir, "worktree", "add", held, "v2")
					localTestGit(t, dir, "worktree", "lock", held)
					dir = held
				}
				testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "untouched"), []byte("user work\n"), 0600))
			case "modified", "untracked", "autostash":
				testassert.NoErr(t, os.WriteFile(filepath.Join(dir, changed), []byte("user work\n"), 0600))
				if kind == "autostash" {
					localTestGit(t, dir, "config", "merge.autoStash", "true")
				}
			case "in-progress":
				testassert.NoErr(t, os.WriteFile(filepath.Join(dir, ".git", "MERGE_HEAD"), []byte(commit+"\n"), 0600))
			case "multiple":
				localTestGit(t, dir, "worktree", "add", "--force", filepath.Join(t.TempDir(), "duplicate"), "v2")
			case "prunable":
				held := filepath.Join(t.TempDir(), "held")
				localTestGit(t, dir, "checkout", "--detach", base)
				localTestGit(t, dir, "worktree", "add", held, "v2")
				testassert.NoErr(t, os.RemoveAll(held))
			case "moved":
				localTestGit(t, dir, "commit", "--allow-empty", "-m", "moved")
			case "not-checked-out":
				localTestGit(t, dir, "checkout", "--detach", base)
			}
			beforeHead := localTestGit(t, dir, "rev-parse", "HEAD")
			beforeRef := localTestGit(t, dir, "rev-parse", "v2")
			beforeIndex := localTestGit(t, dir, "ls-files", "--stage")
			beforeStatus := localTestGit(t, dir, "status", "--porcelain")
			err := transport.UpdateRef(t.Context(), task, "refs/heads/v2", commit, base)
			success := kind == "unrelated" || kind == "locked" || kind == "not-checked-out"
			if success {
				testassert.NoErr(t, err)
				testassert.Eq(t, localTestGit(t, dir, "rev-parse", "v2"), commit)
				if kind != "not-checked-out" {
					testassert.Eq(t, localTestGit(t, dir, "status", "--porcelain"), beforeStatus, "status")
					raw, err := os.ReadFile(filepath.Join(dir, "untouched"))
					testassert.False(t, err != nil || string(raw) != "user work\n", "user content %q %v", raw, err)
				}
				return
			}
			if kind == "moved" {
				testassert.ErrIs(t, err, errTargetMoved, "moved")
			} else if code, _ := command.Describe(err); code != "integration_target_checkout_blocked" {
				t.Fatalf("refusal %s: %v", code, err)
			}
			for _, check := range []struct {
				args []string
				want string
			}{
				{[]string{"rev-parse", "HEAD"}, beforeHead}, {[]string{"rev-parse", "v2"}, beforeRef}, {[]string{"ls-files", "--stage"}, beforeIndex}, {[]string{"status", "--porcelain"}, beforeStatus},
			} {
				testassert.Eq(t, localTestGit(t, dir, check.args...), check.want)
			}
			got := localTestGit(t, dir, "stash", "list")
			testassert.False(t, got != "", "created a stash: "+got)
			if kind == "modified" || kind == "autostash" || kind == "untracked" {
				raw, err := os.ReadFile(filepath.Join(dir, changed))
				testassert.False(t, err != nil || string(raw) != "user work\n", "user content %q %v", raw, err)
			}
		})
	}
}

func TestLocalTransportUnheldTargetUsesExpectedOldValue(t *testing.T) {
	transport, dir, base, _ := localTransportFixture(t)
	localTestGit(t, dir, "checkout", "--detach", base)
	other := localTestGit(t, dir, "commit-tree", "-p", base, "-m", "other", base+"^{tree}")
	localTestGit(t, dir, "update-ref", "refs/heads/v2", other, base)
	testassert.Err(t, transport.UpdateRef(t.Context(), dir, "refs/heads/v2", base, base), "overwrote moved target")
	testassert.Eq(t, localTestGit(t, dir, "rev-parse", "v2"), other)
	testassert.NoErr(t, transport.UpdateRef(t.Context(), dir, "refs/heads/group/test", base, ""))
}

func requireLocalFailureClass(t *testing.T, err error, originID string) {
	t.Helper()
	testassert.False(t, err == nil || strings.Contains(err.Error(), "remote"), "local failure: %v", err)
	got, _ := command.Describe(err)
	want, _ := command.Describe(errors.New(config.Text("remote." + originID)))
	testassert.Eq(t, got, want, "failure class %s, origin class %s: %v", got, want, err)
}

func TestLocalTransportUnsafeOrigin(t *testing.T) {
	transport, dir, base, _ := localTransportFixture(t)
	localTestGit(t, dir, "remote", "add", "origin", "https://kander-secret-user:kander-secret-token@example.invalid/x.git")
	testassert.NoErr(t, transport.Verify(t.Context(), dir))
	ref := api.DeliveryRef("project", "20261201-unsafe-task", 1, base)
	testassert.NoErr(t, transport.CreateRef(t.Context(), dir, ref, base, false))
	testassert.Eq(t, localTestGit(t, dir, "show-ref", "--verify", localPhysicalRef(ref)), base+" "+localPhysicalRef(ref))
	testassert.NoErr(t, transport.VerifyDeletion(t.Context(), dir))
	testassert.NoErr(t, transport.DeleteRefs(t.Context(), dir, []string{ref}))
	testassert.Eq(t, localTestGit(t, dir, "for-each-ref", "--format=%(refname)", localEvidencePrefix), "")
}

// uninstallEnvironment isolates the client home, the configuration, and the server data
// directory, and points the configured server URL at serverURL.
func uninstallEnvironment(t *testing.T, serverURL string) (home, dataDir string) {
	t.Helper()
	root := t.TempDir()
	home, dataDir = filepath.Join(root, "client"), filepath.Join(root, "data", "kander-server")
	t.Setenv(EnvClientHome, home)
	t.Setenv("XDG_DATA_HOME", filepath.Join(root, "data"))
	t.Setenv(config.EnvConfig, filepath.Join(root, "config.json"))
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Language = "en"
	cfg.Server.URL = serverURL
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	return home, dataDir
}

// infoServer answers the server information route of a server that reports dataDir.
func infoServer(t *testing.T, dataDir string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path != "/api/v1/server" {
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeNotFound, Message: r.URL.Path})
			return
		}
		_ = json.NewEncoder(w).Encode(api.ServerInfo{PID: 4242, DataDir: dataDir})
	}))
	t.Cleanup(server.Close)
	return server
}

func TestInspectUninstallBackgroundFindsServerWorkerAndLeases(t *testing.T) {
	// The URL is set once the server exists; the data directory it reports is the isolated one.
	root := t.TempDir()
	served := filepath.Join(root, "served")
	server := infoServer(t, served)
	home, dataDir := uninstallEnvironment(t, server.URL)
	holdWorkerLock(t, home)
	testassert.NoErr(t, WriteWorkerRecord(home, WorkerRecord{Version: "2.0.0", PID: 777, StartedAt: time.Now()}))
	live := Credential{ServerURL: server.URL, ClientID: "c-host", ProjectID: "p-1", TaskID: "20261127-live-task", ExecutionID: "x-live", Generation: 3, Token: "t", AgentPID: 55}
	lost := Credential{ServerURL: server.URL, ClientID: "c-host", ProjectID: "p-1", TaskID: "20261127-lost-task", ExecutionID: "x-lost", Generation: 1, Token: "t", Lost: true}
	for _, c := range []Credential{live, lost} {
		testassert.NoErr(t, WriteCredential(home, c))
	}

	found := InspectUninstallBackground(t.Context())
	testassert.Nil(t, found.Err, found.Err)
	testassert.False(t, found.ClientHome != home || found.ServerDataDir != dataDir, "home=%q data=%q", found.ClientHome, found.ServerDataDir)
	testassert.Eq(t, len(found.Processes), 2, "processes")
	srv, worker := found.Processes[0], found.Processes[1]
	testassert.
		// The served directory holds no administration key, so the server is reported, not stopped.
		False(t, srv.Kind != install.UninstallServer || srv.PID != 4242 || srv.Where != server.URL || srv.Stop != nil || srv.Reason == "", "server=%+v", srv)
	testassert.False(t, worker.Kind != install.UninstallWorker || worker.PID != 777 || worker.Where != home || worker.Stop == nil, "worker=%+v", worker)
	want := install.UninstallLease{ProjectID: "p-1", TaskID: live.TaskID, Kind: "task", Generation: 3, AgentPID: 55}
	testassert.False(t, len(found.Leases) != 1 || found.Leases[0] != want, "leases=%+v", found.Leases)

	// With the key readable the server can be stopped.
	key, _ := json.Marshal(map[string]string{"token": "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"})
	testassert.NoErr(t, os.MkdirAll(served, 0o700))
	testassert.NoErr(t, os.WriteFile(filepath.Join(served, api.AdminTokenFile), key, 0o600))
	if found := InspectUninstallBackground(t.Context()); found.Processes[0].Stop == nil {
		t.Fatalf("server with a readable key cannot be stopped: %+v", found.Processes[0])
	}

	// A worker that keeps its lock past the wait is a failure that names the lock file.
	workerStopTimeout = 50 * time.Millisecond
	t.Cleanup(func() { workerStopTimeout = 30 * time.Second })
	testassert.ErrContains(t, worker.Stop(t.Context()), filepath.Join(home, WorkerLockName), "timeout")
}

func TestInspectUninstallBackgroundWithNothingRunning(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	url := server.URL
	server.Close()
	uninstallEnvironment(t, url)
	found := InspectUninstallBackground(t.Context())
	testassert.False(t, found.Err != nil || len(found.Processes) != 0 || len(found.Leases) != 0, "found=%+v", found)
}

// The plan of kander uninstall, with the real inspection of this package, reads the
// configuration without the side effects of a normal read: an empty project overlay in the
// working directory stays, and the configuration directory gets no lock file. A refused and a
// confirmed uninstall plan the same way; cancelling at the prompt plans the same way as well.
func TestUninstallWithTheRealInspectionLeavesTheOverlay(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	installtest.IsolateAgentConfigEnv(t)
	closed := httptest.NewServer(http.NotFoundHandler())
	url := closed.URL
	closed.Close()
	uninstallEnvironment(t, url)
	configDir := filepath.Dir(os.Getenv(config.EnvConfig))
	repo := filepath.Join(t.TempDir(), "repo")
	out, err := exec.Command("git", "init", "-q", repo).CombinedOutput()
	testassert.False(t, err != nil, "%v\n%s", err, out)
	overlay := filepath.Join(repo, ".kander-config.json")
	testkit.WriteFile(t, overlay, "{}\n")
	t.Chdir(repo)
	// No terminal, so the run without --yes is refused after the plan.
	devNull, err := os.Open(os.DevNull)
	testassert.NoErr(t, err)
	defer devNull.Close()
	stdin := os.Stdin
	os.Stdin = devNull
	t.Cleanup(func() { os.Stdin = stdin })

	snapshot := func() []string {
		entries, err := os.ReadDir(configDir)
		testassert.NoErr(t, err)
		var names []string
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		return names
	}
	before := snapshot()
	check := func(step string) {
		t.Helper()
		data, err := os.ReadFile(overlay)
		testassert.False(t, err != nil || string(data) != "{}\n", "%s: the overlay changed: %q %v", step, data, err)
		got := snapshot()
		testassert.False(t, strings.Join(got, ",") != strings.Join(before, ","), "%s: the configuration directory changed: %v -> %v", step, before, got)
	}
	code, _, _ := commandtest.Capture(func() int { return commandtest.Run(install.NewUninstallCommand()) })
	testassert.False(t, code != 2, "refused: code=%d", code)
	check("refused")
	if code, stdout, stderr := commandtest.Capture(func() int { return commandtest.Run(install.NewUninstallCommand(), "--yes") }); code != 0 {
		t.Fatalf("confirmed: code=%d\n%s\n%s", code, stdout, stderr)
	}
	check("confirmed")
}

// A local server bound only in the project overlay (kander init --server writes the URL there)
// is found and can be stopped, and reading the overlay changes neither it nor the configuration
// directory.
func TestInspectUninstallBackgroundFindsTheOverlayServer(t *testing.T) {
	served := filepath.Join(t.TempDir(), "served")
	server := infoServer(t, served)
	key, _ := json.Marshal(map[string]string{"token": "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"})
	testassert.NoErr(t, os.MkdirAll(served, 0o700))
	testassert.NoErr(t, os.WriteFile(filepath.Join(served, api.AdminTokenFile), key, 0o600))
	closed := httptest.NewServer(http.NotFoundHandler())
	scopeURL := closed.URL
	closed.Close()
	uninstallEnvironment(t, scopeURL)
	configDir := filepath.Dir(os.Getenv(config.EnvConfig))
	repo := filepath.Join(t.TempDir(), "repo")
	out, err := exec.Command("git", "init", "-q", repo).CombinedOutput()
	testassert.False(t, err != nil, "%v\n%s", err, out)
	overlay := filepath.Join(repo, ".kander-config.json")
	overlayText := `{"server":{"url":"` + server.URL + `"}}` + "\n"
	testkit.WriteFile(t, overlay, overlayText)
	t.Chdir(repo)
	before, err := os.ReadDir(configDir)
	testassert.NoErr(t, err)

	found := InspectUninstallBackground(t.Context())
	testassert.False(t, found.Err != nil || len(found.Processes) != 1, "found=%+v", found)
	p := found.Processes[0]
	testassert.False(t, p.Kind != install.UninstallServer || p.Where != server.URL || p.PID != 4242 || p.Stop == nil, "overlay server=%+v", p)
	if data, err := os.ReadFile(overlay); err != nil || string(data) != overlayText {
		t.Fatalf("the overlay changed: %q %v", data, err)
	}
	after, err := os.ReadDir(configDir)
	testassert.False(t, err != nil || len(after) != len(before), "the configuration directory changed: %v -> %v (%v)", before, after, err)
}

// sourcesFixture pins English, points the scope file at a temporary config.json
// with scopeURL and the project gate (no server key when empty), and returns a Git repository with a
// project overlay holding overlayURL (no overlay when empty).
func sourcesFixture(t *testing.T, scopeURL, overlayURL string) (scope, repo, overlay string) {
	t.Helper()
	t.Setenv(config.EnvLangCLI, "1")
	t.Setenv(config.EnvLang, "en")
	root := t.TempDir()
	scope = filepath.Join(root, "config.json")
	t.Setenv(config.EnvConfig, scope)
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	if scopeURL != "" {
		cfg.Server.URL = scopeURL
		cfg.Project.Name = "gate"
	}
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	repo = filepath.Join(root, "repo")
	out, err := exec.Command("git", "init", "-q", repo).CombinedOutput()
	testassert.False(t, err != nil, "git init: %v %s", err, out)
	if overlayURL != "" {
		overlay = filepath.Join(repo, config.OverlayFilename)
		testassert.NoErr(t, os.WriteFile(overlay, []byte(`{"server":{"url":"`+overlayURL+`"}}`), 0o600))
	}
	return scope, repo, overlay
}

// requireSources checks that err is its cause with the text of
// config.WithServerURLSources added, and that the code and the transport
// failure stayed.
func requireSources(t *testing.T, err error, effective, dir, code string) {
	t.Helper()
	var failure *command.Failure
	testassert.False(t, !errors.As(err, &failure) || failure.Err == nil, "err=%v is not an annotated failure", err)
	_, cause := command.Describe(failure.Err)
	want := config.WithServerURLSources(cause, effective, dir)
	got, message := command.Describe(err)
	testassert.False(t, err.Error() != want || message != want || got != code, "code=%s want %s\nerror:\n%s\nwant:\n%s", got, code, err, want)
}

func TestOpenNamesServerURLSourcesWhenLocalServerIsNotRunning(t *testing.T) {
	cfg, _, _, _ := serverGateFixture(t)
	serverTerminal = func() bool { return false }
	_, repo, _ := sourcesFixture(t, "http://lab5900:7979", cfg.Server.URL)
	_, err := OpenWith(t.Context(), cfg, repo, OpenOptions{})
	requireSources(t, err, cfg.Server.URL, repo, CodeUnreachable)
}

func TestUnreachableTransportErrorKeepsTheCause(t *testing.T) {
	_, repo, _ := sourcesFixture(t, "", "")
	cause := &client.TransportError{Err: errors.New("dial tcp 192.0.2.1:7878: connect: connection refused")}
	err := unreachableWithSources(cause, config.DefaultConfig(), repo)
	testassert.True(t, client.IsUnreachable(err), "annotated error lost the transport failure: %v", err)
	requireSources(t, err, config.DefaultServerURL, repo, CodeUnreachable)
}

func TestOpenReadOnlyNamesServerURLSources(t *testing.T) {
	cfg, _, _, _ := serverGateFixture(t)
	_, repo, _ := sourcesFixture(t, cfg.Server.URL, "")
	_, err := OpenReadOnly(t.Context(), cfg, repo)
	testassert.True(t, client.IsUnreachable(err), "err=%v", err)
	requireSources(t, err, cfg.Server.URL, repo, CodeUnreachable)
}

func TestLookupHostNamesServerURLSources(t *testing.T) {
	cfg, _, _, _ := serverGateFixture(t)
	_, repo, _ := sourcesFixture(t, cfg.Server.URL, "")
	t.Chdir(repo)
	home, err := Home()
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(ClientID(home)))
	_, _, err = LookupHost(t.Context(), cfg)
	testassert.True(t, client.IsUnreachable(err), "err=%v", err)
	requireSources(t, err, cfg.Server.URL, "", CodeUnreachable)
}

func TestOpenGCNamesServerURLSources(t *testing.T) {
	cfg, _, _, _ := serverGateFixture(t)
	_, repo, _ := sourcesFixture(t, cfg.Server.URL, "")
	t.Chdir(repo)
	_, _, err := openGC(t.Context())
	requireSources(t, err, cfg.Server.URL, "", CodeUnreachable)
}

func TestOtherErrorsKeepTheirText(t *testing.T) {
	t.Run("not configured", func(t *testing.T) {
		_, repo, _ := sourcesFixture(t, "http://lab5900:7979", "")
		_, err := OpenWith(t.Context(), config.DefaultConfig(), repo, OpenOptions{})
		testassert.False(t, err != ErrNotConfigured, "open: %v", err)
		if _, err := OpenReadOnly(t.Context(), config.DefaultConfig(), repo); err != ErrNotConfigured {
			t.Fatalf("read-only: %v", err)
		}
	})
	t.Run("protocol incompatible", func(t *testing.T) {
		cfg, available, v, _ := serverGateFixture(t)
		available.Store(true)
		v.MinProtocol = api.ProtocolVersion + 1
		v.Protocol = api.ProtocolVersion + 1
		_, repo, _ := sourcesFixture(t, cfg.Server.URL, "")
		_, direct := gateClient(t, cfg).CheckCompatible(t.Context())
		testassert.False(t, direct == nil || client.IsUnreachable(direct), "incompatible server answered %v", direct)
		wantCode, wantMessage := command.Describe(direct)
		_, err := OpenReadOnly(t.Context(), cfg, repo)
		code, message := command.Describe(err)
		testassert.False(t, err == nil || code != wantCode || message != wantMessage || err.Error() != direct.Error(), "incompatible server: code=%s message=%q err=%v\nwant code=%s message=%q", code, message, err, wantCode, wantMessage)
	})
}

// renewable is a live credential of execution id.
func renewable(id string) Credential {
	return Credential{
		ServerURL: "http://127.0.0.1:1", ClientID: "client", ProjectID: "project", TaskID: "task",
		ExecutionID: id, Generation: 1, Token: "token-" + id, RenewedAt: time.Now().UTC(),
	}
}

// writeCredential stores c in home, creating the private home first.
func writeCredential(t *testing.T, home string, c Credential) {
	t.Helper()
	testassert.NoErr(t, ensureHome(home))
	testassert.NoErr(t, WriteCredential(home, c))
}

// workerStartFixture replaces the worker starter with a counter and gives the
// test an empty client home. next is the error the counted start returns.
func workerStartFixture(t *testing.T) (home string, starts *atomic.Int32, next *error) {
	t.Helper()
	home = filepath.Join(t.TempDir(), "client")
	var calls atomic.Int32
	var failure error
	old := startCredentialWorker
	startCredentialWorker = func(h, executable string) (*WorkerProcess, error) {
		testassert.CheckFalse(t, h != home || executable == "", "start(%q, %q)", h, executable)
		calls.Add(1)
		return nil, failure
	}
	workerStarterInjected.Store(true)
	t.Cleanup(func() {
		startCredentialWorker = old
		workerStarterInjected.Store(false)
	})
	return home, &calls, &failure
}

func lockPath(home string) string { return filepath.Join(home, WorkerLockName) }

func TestWorkerStartsForARenewableCredential(t *testing.T) {
	home, starts, _ := workerStartFixture(t)
	writeCredential(t, home, renewable("e1"))
	if err := ensureCredentialWorker(home); err != nil || starts.Load() != 1 {
		t.Fatalf("err=%v starts=%d", err, starts.Load())
	}
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(lockPath(home)))), "the probe created worker.lock")
	// The probe takes and releases the lock; it never leaves it held.
	held, err := lockHeld(home, lockPath(home))
	testassert.False(t, held || err != nil, "held=%v err=%v", held, err)
}

func TestWorkerStartsOnlyForRenewableCredentials(t *testing.T) {
	cases := map[string]func(t *testing.T, home string){
		"no credentials": func(*testing.T, string) {},
		"released": func(t *testing.T, home string) {
			c := renewable("e1")
			writeCredential(t, home, c)
			tombstone := filepath.Join(credentialDir(home, c.ServerURL, c.ProjectID, c.TaskID), c.ExecutionID+".released")
			testassert.NoErr(t, os.WriteFile(tombstone, []byte("released\n"), 0o600))
		},
		"lost": func(t *testing.T, home string) {
			c := renewable("e1")
			c.Lost = true
			writeCredential(t, home, c)
		},
		"damaged": func(t *testing.T, home string) {
			c := renewable("e1")
			writeCredential(t, home, c)
			path := filepath.Join(credentialDir(home, c.ServerURL, c.ProjectID, c.TaskID), c.ExecutionID+".json")
			testassert.NoErr(t, os.WriteFile(path, []byte("{"), 0o600))
		},
	}
	for name, prepare := range cases {
		t.Run(name, func(t *testing.T) {
			home, starts, _ := workerStartFixture(t)
			prepare(t, home)
			if err := ensureCredentialWorker(home); err != nil || starts.Load() != 0 {
				t.Fatalf("err=%v starts=%d", err, starts.Load())
			}
			testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(lockPath(home)))), "worker.lock was created")
		})
	}
}

func TestWorkerStartsOnceARenewableCredentialFollowsALostOne(t *testing.T) {
	home, starts, _ := workerStartFixture(t)
	lost := renewable("e1")
	lost.Lost = true
	writeCredential(t, home, lost)
	writeCredential(t, home, renewable("e2"))
	if err := ensureCredentialWorker(home); err != nil || starts.Load() != 1 {
		t.Fatalf("err=%v starts=%d", err, starts.Load())
	}
}

func TestWorkerIsNotStartedWhileOneHoldsTheLock(t *testing.T) {
	home, starts, _ := workerStartFixture(t)
	writeCredential(t, home, renewable("e1"))
	file, err := fs.OpenLockFile(home, lockPath(home))
	testassert.NoErr(t, err)
	defer file.Close()
	lock, err := fs.LockExclusive(file)
	testassert.NoErr(t, err)
	defer lock.Unlock()
	began := time.Now()
	if err := ensureCredentialWorker(home); err != nil || starts.Load() != 0 {
		t.Fatalf("err=%v starts=%d", err, starts.Load())
	}
	// WorkerHeld would wait 50 ms on a held lock; the probe never waits.
	elapsed := time.Since(began)
	testassert.False(t, elapsed > 30*time.Millisecond, "a held worker.lock took %v", elapsed)
	// The probe alone answers within 10 ms. The best of a few tries keeps a
	// scheduling stall of a loaded machine from failing the bound.
	best := time.Hour
	for range 5 {
		began := time.Now()
		held, err := lockHeld(home, lockPath(home))
		testassert.False(t, !held || err != nil, "held=%v err=%v", held, err)
		best = min(best, time.Since(began))
	}
	testassert.False(t, best > 10*time.Millisecond, "the held worker.lock probe took %v", best)
}

func TestOpenSurvivesAWorkerStartFailure(t *testing.T) {
	cfg, available, _, out := serverGateFixture(t)
	available.Store(true)
	home, starts, next := workerStartFixture(t)
	t.Setenv(EnvClientHome, home)
	writeCredential(t, home, renewable("e1"))
	*next = errors.New("no executable")
	s, err := Open(t.Context(), cfg, t.TempDir())
	testassert.False(t, err != nil || s == nil, "Open failed: %v", err)
	if starts.Load() != 1 || !strings.Contains(out.String(), "the background worker did not start") || !strings.Contains(out.String(), "no executable") {
		t.Fatalf("starts=%d notice=%q", starts.Load(), out.String())
	}
}

func TestOpenStartsNoWorkerWhenTheServerIsUnreachable(t *testing.T) {
	cfg, _, _, _ := serverGateFixture(t)
	home, starts, _ := workerStartFixture(t)
	t.Setenv(EnvClientHome, home)
	writeCredential(t, home, renewable("e1"))
	// Nothing listens and there is no board to start a server for.
	cfg.Server.URL = "http://127.0.0.1:1"
	serverTerminal = func() bool { return false }
	if _, err := Open(t.Context(), cfg, t.TempDir()); err == nil || starts.Load() != 0 {
		t.Fatalf("a failed session started the worker: err=%v starts=%d", err, starts.Load())
	}
}

func TestOpenStartsTheWorkerOnceTheServerIsUp(t *testing.T) {
	cfg, available, _, _ := serverGateFixture(t)
	available.Store(true)
	home, starts, _ := workerStartFixture(t)
	t.Setenv(EnvClientHome, home)
	writeCredential(t, home, renewable("e1"))
	if _, err := Open(t.Context(), cfg, t.TempDir()); err != nil || starts.Load() != 1 {
		t.Fatalf("err=%v starts=%d", err, starts.Load())
	}
}

func TestDetachedChildrenGetNeitherTheExecutionVariablesNorTheCallerDirectory(t *testing.T) {
	t.Setenv(EnvExecutionID, "exec-1")
	t.Setenv(EnvCoordinatorExecutionID, "exec-2")
	t.Setenv("KANDER_KEEP_ME", "yes")
	home := filepath.Join(t.TempDir(), "client")
	cmd := workerCommand(home, "/bin/kander")
	testassert.Eq(t, cmd.Dir, home, "worker directory")
	testassert.False(t, !slices.Contains(cmd.Env, EnvClientHome+"="+home) || !slices.Contains(cmd.Env, "KANDER_KEEP_ME=yes"), "worker env lost a variable: %v", cmd.Env)
	for _, entry := range cmd.Env {
		testassert.False(t, strings.HasPrefix(entry, EnvExecutionID+"=") || strings.HasPrefix(entry, EnvCoordinatorExecutionID+"="), "worker env keeps %q", entry)
	}
}

func TestOpenStartsNothingForACommandCanceledWhileTheServerStarts(t *testing.T) {
	cfg, available, _, _ := serverGateFixture(t)
	createBoard(t, cfg)
	home, starts, _ := workerStartFixture(t)
	t.Setenv(EnvClientHome, home)
	writeCredential(t, home, renewable("e1"))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	next := startLocalServer
	startLocalServer = func(c context.Context, o servicectl.StartOptions) (api.ServerInfo, error) {
		// The fixture starter checks its context, so it runs before the
		// cancellation, which the start budget forwards from another goroutine.
		info, err := next(c, o)
		cancel()
		return info, err
	}
	if _, err := Open(ctx, cfg, t.TempDir()); !errors.Is(err, context.Canceled) || starts.Load() != 0 || !available.Load() {
		t.Fatalf("err=%v worker starts=%d", err, starts.Load())
	}
}

// The start wait of a self-start ends with the cancellation of the command: the
// server never becomes available here, so only the cancellation can end it.
func TestOpenReturnsAsSoonAsTheCommandIsCanceledWhileTheServerStarts(t *testing.T) {
	cfg, available, _, _ := serverGateFixture(t)
	createBoard(t, cfg)
	home, starts, _ := workerStartFixture(t)
	t.Setenv(EnvClientHome, home)
	writeCredential(t, home, renewable("e1"))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	startLocalServer = func(c context.Context, o servicectl.StartOptions) (api.ServerInfo, error) {
		cancel()
		select {
		case <-c.Done():
			return api.ServerInfo{}, c.Err()
		case <-time.After(10 * time.Second):
			t.Error("the start wait outlived the cancellation of the command")
			return api.ServerInfo{}, nil
		}
	}
	began := time.Now()
	if _, err := Open(ctx, cfg, t.TempDir()); !errors.Is(err, context.Canceled) || starts.Load() != 0 || available.Load() {
		t.Fatalf("err=%v worker starts=%d", err, starts.Load())
	}
	testassert.False(t, time.Since(began) > 5*time.Second, "Open took %v", time.Since(began))
}

// installWorkerService registers a worker service for home with a fake systemd and returns the
// commands it ran.
func installWorkerService(t *testing.T, home string) *[]string {
	t.Helper()
	var calls []string
	run := func(_ context.Context, name string, args ...string) ([]byte, error) {
		calls = append(calls, strings.Join(append([]string{name}, args...), " "))
		return nil, nil
	}
	svcinstall.UseForTest(t, svcinstall.TestPlatform{GOOS: "linux", Dir: t.TempDir(), Run: run, User: "alice"})
	spec := svcinstall.Spec{Kind: svcinstall.KindWorker, Executable: "/usr/local/bin/kander", Args: WorkerArguments(),
		ClientHome: home, WorkDir: home, LogPath: filepath.Join(home, "worker.log")}
	prepared, err := svcinstall.Prepare(t.Context(), spec)
	testassert.NoErr(t, err)
	testassert.NoErr(t, prepared.Write(t.Context()))
	calls = nil
	return &calls
}

// With the worker service of the client home installed, the self-start asks the service
// manager instead of starting a detached worker.
func TestWorkerSelfStartUsesTheWorkerService(t *testing.T) {
	home, starts, _ := workerStartFixture(t)
	writeCredential(t, home, renewable("e1"))
	calls := installWorkerService(t, home)
	if err := ensureCredentialWorker(home); err != nil || starts.Load() != 0 {
		t.Fatalf("err=%v detached starts=%d", err, starts.Load())
	}
	if want := []string{"systemctl --user start kander-worker.service"}; !slices.Equal(*calls, want) {
		t.Fatalf("commands %q", *calls)
	}
	detached := 0
	if _, err := ensureWorker(home, func(string, string) error { detached++; return nil }); err != nil || detached != 0 || len(*calls) != 2 {
		t.Fatalf("EnsureWorker: err=%v detached=%d commands=%q", err, detached, *calls)
	}
	// Another client home keeps the detached start.
	other := filepath.Join(t.TempDir(), "other")
	testassert.NoErr(t, ensureHome(other))
	if _, err := ensureWorker(other, func(string, string) error { detached++; return nil }); err != nil || detached != 1 || len(*calls) != 2 {
		t.Fatalf("another home: err=%v detached=%d commands=%q", err, detached, *calls)
	}
}

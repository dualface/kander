package remote_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
)

const guardProject = "guard-project"

// guardCheckout is a checkout, a client home that does not exist yet, and a service that
// counts every request it receives. The process configuration names the service only when
// the checkout is bound.
type guardCheckout struct {
	t        *testing.T
	dir      string
	home     string
	config   string
	board    string
	url      string
	requests *atomic.Int64
	// abortShow makes the service drop the connection of every card read, so a confirmation
	// ends in a transport failure after the session opened.
	abortShow *atomic.Bool
	servers   *atomic.Int32
	workers   *atomic.Int32
}

// resolvedTempDir is a temporary directory under its real path: macOS places t.TempDir below
// a symlink, while Git prints resolved paths.
func resolvedTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	testassert.NoErr(t, err)
	return dir
}

func newGuardCheckout(t *testing.T, project string) *guardCheckout {
	t.Helper()
	t.Setenv(config.EnvLang, "en")
	t.Setenv(config.EnvLangCLI, "1")
	t.Setenv("XDG_DATA_HOME", resolvedTempDir(t))
	g := &guardCheckout{t: t, dir: resolvedTempDir(t), requests: &atomic.Int64{}, abortShow: &atomic.Bool{}}
	g.home = filepath.Join(resolvedTempDir(t), "client")
	g.config = filepath.Join(resolvedTempDir(t), "config.json")
	g.board = filepath.Join(resolvedTempDir(t), "forbidden-board")
	t.Setenv(remote.EnvClientHome, g.home)
	t.Setenv(config.EnvConfig, g.config)
	t.Setenv(board.EnvBoardDir, g.board)
	t.Setenv(remote.EnvExecutionID, "")
	_ = os.Unsetenv(remote.EnvExecutionID)
	t.Chdir(g.dir)
	srv, err := server.Open(server.Options{DataDir: filepath.Join(resolvedTempDir(t), "server"), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	handler := srv.Handler()
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.requests.Add(1)
		if g.abortShow.Load() && r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/tasks/") {
			panic(http.ErrAbortHandler)
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(func() { httpServer.Close(); _ = srv.Close() })
	g.url = httpServer.URL
	g.servers, g.workers = remote.CountSelfStartsForTest(t)
	g.writeConfig(project, g.url)
	return g
}

// writeConfig writes the scope configuration; an empty project leaves the checkout unbound.
func (g *guardCheckout) writeConfig(project, url string) {
	g.t.Helper()
	cfg := config.DefaultConfig()
	cfg.Server.URL = url
	cfg.Project.Name = project
	testassert.NoErr(g.t, testassert.ErrOf(config.Save(cfg)))
}

// guardRun is the outcome of one kander guard-write.
type guardRun struct {
	code           int
	stdout, stderr string
}

func (g *guardCheckout) run(args ...string) guardRun {
	g.t.Helper()
	g.requests.Store(0)
	code, stdout, stderr := commandtest.Capture(func() int { return commandtest.Run(remote.NewGuardWriteCommand(), args...) })
	return guardRun{code: code, stdout: stdout, stderr: stderr}
}

// allowed requires exit 0 and, with --json, the result object of path.
func (r guardRun) allowed(t *testing.T, path string) {
	t.Helper()
	testassert.
		// Opening a session may add notices (a worker that did not start, no project policy).
		Eq(t, r.code, 0, "guard-write refused: exit")
	if r.stdout == "" {
		return
	}
	var body struct {
		Path    string `json:"path"`
		Allowed bool   `json:"allowed"`
	}
	err := json.Unmarshal([]byte(r.stdout), &body)
	testassert.False(t, err != nil || body.Path != path || !body.Allowed, "result object for %s: %q", path, r.stdout)
}

// refused requires exit 1 and the --json error object with code, and returns its message.
func (r guardRun) refused(t *testing.T, code string) string {
	t.Helper()
	var body struct {
		Error struct{ Code, Message string }
	}
	testassert.False(t, r.code != 1 || json.Unmarshal([]byte(r.stderr), &body) != nil || body.Error.Code != code, "want refusal %s: exit=%d stdout=%q stderr=%q", code, r.code, r.stdout, r.stderr)
	return body.Error.Message
}

// silent requires that the run sent no request and started no server or worker.
func (g *guardCheckout) silent() {
	g.t.Helper()
	testassert.Eq(g.t, g.requests.Load(), 0, "guard-write sent")
	if g.servers.Load() != 0 || g.workers.Load() != 0 {
		g.t.Fatalf("guard-write started servers=%d workers=%d", g.servers.Load(), g.workers.Load())
	}
}

// absent requires that none of the paths exists.
func absent(t *testing.T, paths ...string) {
	t.Helper()
	for _, path := range paths {
		testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Lstat(path))), "%s exists", path)
	}
}

// guardClaims is the project of the checkout on the service, as a host whose client identity
// is the one of the checkout's client home.
type guardClaims struct {
	g        *guardCheckout
	clientID string
	project  *client.Project
	info     api.Project
}

func (g *guardCheckout) claims() *guardClaims {
	g.t.Helper()
	testassert.NoErr(g.t, os.MkdirAll(g.home, 0o700))
	id, err := remote.ClientID(g.home)
	testassert.NoErr(g.t, err)
	return &guardClaims{g: g, clientID: id, project: g.projectAs(id), info: g.registered()}
}

func (g *guardCheckout) registered() api.Project {
	g.t.Helper()
	c, err := client.New(g.url, "guard-setup")
	testassert.NoErr(g.t, err)
	info, err := c.Register(g.t.Context(), guardProject, "")
	testassert.NoErr(g.t, err)
	return info
}

func (g *guardCheckout) projectAs(clientID string) *client.Project {
	g.t.Helper()
	c, err := client.New(g.url, clientID)
	testassert.NoErr(g.t, err)
	return c.Project(g.registered().ID)
}

// card creates a todo card.
func (c *guardClaims) card(slug string) string {
	t := c.g.t
	t.Helper()
	task, err := c.project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: slug, Title: "Guard a write", Language: "en"})
	testassert.NoErr(t, err)
	text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n", 1)
	task, err = c.project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)
	testassert.NoErr(t, err)
	task, err = c.project.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil)
	testassert.NoErr(t, err)
	return task.TaskID
}

// claim claims a new card for execution as host claimant and returns its grant.
func (c *guardClaims) claim(slug, claimant, execution string) api.ClaimGrant {
	t := c.g.t
	t.Helper()
	task := c.card(slug)
	grant, err := c.g.projectAs(claimant).Claim(t.Context(), "", task, api.ClaimRequest{BranchMode: "main-develop", ClientID: claimant, ExecutionID: execution, Owner: "codex"})
	testassert.NoErr(t, err)
	return grant
}

// credential stores the task credential of execution for the card of grant in the client home.
func (c *guardClaims) credential(grant api.ClaimGrant, execution string, edit func(*remote.Credential)) remote.Credential {
	t := c.g.t
	t.Helper()
	value := remote.Credential{
		ServerURL: c.g.url, ClientID: c.clientID, ProjectID: c.info.ID, TaskID: grant.Task.TaskID,
		ExecutionID: execution, Generation: grant.Claim.Generation, Token: grant.Token,
		RenewInterval: grant.RenewInterval, TTL: grant.TTL, RenewedAt: time.Now().UTC(),
	}
	if edit != nil {
		edit(&value)
	}
	testassert.NoErr(t, remote.WriteCredential(c.g.home, value))
	return value
}

// held claims a card for execution on this host and stores its credential.
func (c *guardClaims) held(slug, execution string) remote.Credential {
	c.g.t.Helper()
	return c.credential(c.claim(slug, c.clientID, execution), execution, nil)
}

// closedURL is a loopback address nothing listens on.
func closedURL(t *testing.T) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	testassert.NoErr(t, err)
	address := listener.Addr().String()
	_ = listener.Close()
	return "http://" + address
}

// B1: an unbound checkout allows every path, kanban/ included, from local facts alone.
func TestGuardWriteAllowsAnUnboundCheckout(t *testing.T) {
	g := newGuardCheckout(t, "")
	for _, target := range []string{"source.go", "kanban", filepath.Join("kanban", "backlog", "task", "spec.md")} {
		g.run("--json", target).allowed(t, filepath.Join(g.dir, target))
		g.silent()
		g.run(target).allowed(t, "")
		g.silent()
	}
	absent(t, g.home, g.board, filepath.Join(g.dir, "kanban"))
}

// B2: without a scope file or overlay the checkout is unbound; a damaged scope file fails.
func TestGuardWriteReadsTheConfigurationLocally(t *testing.T) {
	g := newGuardCheckout(t, "")
	testassert.NoErr(t, os.Remove(g.config))
	g.run("--json", "source.go").allowed(t, filepath.Join(g.dir, "source.go"))
	g.silent()
	absent(t, g.home, g.config)
	testassert.NoErr(t, os.WriteFile(g.config, []byte("{"), 0o600))
	g.run("--json", "source.go").refused(t, "failed")
	g.silent()
}

// B3: a bound checkout refuses the main worktree's kanban/ without asking the service, also for
// a task process, a relative path, and a linked worktree.
func TestGuardWriteRefusesTheMainWorktreeBoardLocally(t *testing.T) {
	g := newGuardCheckout(t, guardProject)
	remote.IsolateGitConfig(t)
	guardGit(t, g.dir, "init")
	guardGit(t, g.dir, "-c", "user.name=Guard", "-c", "user.email=guard@example.invalid", "commit", "--allow-empty", "-m", "Base")
	linked := filepath.Join(resolvedTempDir(t), "linked")
	guardGit(t, g.dir, "worktree", "add", "-b", "linked", linked)
	want := config.Text("remote.guard_service_documents")
	refuse := func() {
		t.Helper()
		for _, target := range []string{filepath.Join(g.dir, "kanban"), filepath.Join(g.dir, "kanban", "backlog", "task", "spec.md")} {
			testassert.Eq(t, g.run("--json", target).refused(t, "failed"), want, "%s", target)
			g.silent()
		}
	}
	refuse()
	testassert.Eq(t, g.run("--json", filepath.Join("kanban", "todo")).refused(t, "failed"), want, "relative path")
	g.silent()
	t.Chdir(linked)
	refuse()
	g.run("--json", filepath.Join("kanban", "todo")).allowed(t, filepath.Join(linked, "kanban", "todo"))
	g.silent()
	t.Chdir(g.dir)
	claims := g.claims()
	held := claims.held("board-task", "execution-board")
	t.Setenv(remote.EnvExecutionID, held.ExecutionID)
	refuse()
}

func guardGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	out, err := cmd.CombinedOutput()
	testassert.False(t, err != nil, "git %v: %v\n%s", args, err, out)
}

// B4: a process that is not a task process is decided locally, so an unreachable service
// does not block it, and nothing is created.
func TestGuardWriteAllowsAProcessWithoutExecutionLocally(t *testing.T) {
	g := newGuardCheckout(t, guardProject)
	g.writeConfig(guardProject, closedURL(t))
	g.run("--json", "source.go").allowed(t, filepath.Join(g.dir, "source.go"))
	g.run("source.go").allowed(t, "")
	g.silent()
	absent(t, g.home, g.board, filepath.Join(g.dir, "kanban"))
}

// B5: an execution without a task credential of this checkout is not a task process: it is
// allowed without asking the service, which here is unreachable.
func TestGuardWriteAllowsAnExecutionWithoutTaskCredential(t *testing.T) {
	const execution = "execution-board-free"
	t.Run("no client home", func(t *testing.T) {
		g := newGuardCheckout(t, guardProject)
		g.writeConfig(guardProject, closedURL(t))
		t.Setenv(remote.EnvExecutionID, execution)
		g.run("--json", "source.go").allowed(t, filepath.Join(g.dir, "source.go"))
		g.silent()
		absent(t, g.home)
	})
	t.Run("no client identity", func(t *testing.T) {
		g := newGuardCheckout(t, guardProject)
		g.writeConfig(guardProject, closedURL(t))
		testassert.NoErr(t, os.MkdirAll(g.home, 0o700))
		t.Setenv(remote.EnvExecutionID, execution)
		g.run("--json", "source.go").allowed(t, filepath.Join(g.dir, "source.go"))
		g.silent()
		absent(t, filepath.Join(g.home, "client-id"))
	})
	// Each credential matches the checkout in every field but the one under test, server URL
	// included, so only that field keeps it from being a task credential. The control case
	// without an edit is a task credential and is refused while the service is unreachable.
	cases := map[string]struct {
		edit    func(*remote.Credential)
		release bool
	}{
		"coordinator credential":     {edit: func(c *remote.Credential) { c.ResourceKind = "group" }},
		"another project credential": {edit: func(c *remote.Credential) { c.ProjectID = config.ProjectIDForName("another-project") }},
		"released credential":        {release: true},
		"control: task credential":   {},
	}
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			g := newGuardCheckout(t, guardProject)
			claims := g.claims()
			closed := closedURL(t)
			claims.credential(claims.claim("other", claims.clientID, execution), execution, func(c *remote.Credential) {
				c.ServerURL = closed
				if test.edit != nil {
					test.edit(c)
				}
			})
			if test.release {
				// The release marker beside a credential file is what Credentials skips.
				marked := false
				_ = filepath.WalkDir(filepath.Join(g.home, "executions"), func(path string, entry os.DirEntry, err error) error {
					if err == nil && !entry.IsDir() && strings.HasSuffix(path, ".json") {
						marked = os.WriteFile(strings.TrimSuffix(path, ".json")+".released", []byte("released\n"), 0o600) == nil
					}
					return nil
				})
				testassert.True(t, marked, "no credential file to mark")
			}
			g.writeConfig(guardProject, closed)
			t.Setenv(remote.EnvExecutionID, execution)
			result := g.run("--json", "source.go")
			if test.edit == nil && !test.release {
				result.refused(t, remote.CodeUnreachable)
				return
			}
			result.allowed(t, filepath.Join(g.dir, "source.go"))
			g.silent()
		})
	}
}

// B6: local data that cannot be read fails without asking the service.
func TestGuardWriteFailsOnUnreadableLocalData(t *testing.T) {
	t.Run("relative client home", func(t *testing.T) {
		g := newGuardCheckout(t, guardProject)
		t.Setenv(remote.EnvClientHome, "client")
		t.Setenv(remote.EnvExecutionID, "execution")
		g.run("--json", "source.go").refused(t, "failed")
		g.silent()
	})
	t.Run("damaged client identity", func(t *testing.T) {
		g := newGuardCheckout(t, guardProject)
		testassert.NoErr(t, os.MkdirAll(g.home, 0o700))
		testassert.NoErr(t, os.WriteFile(filepath.Join(g.home, "client-id"), []byte("not an identity!\n"), 0o600))
		t.Setenv(remote.EnvExecutionID, "execution")
		g.run("--json", "source.go").refused(t, "failed")
		g.silent()
	})
	t.Run("damaged credential", func(t *testing.T) {
		g := newGuardCheckout(t, guardProject)
		claims := g.claims()
		held := claims.held("damaged", "execution")
		dir := filepath.Join(g.home, "executions")
		var damaged bool
		_ = filepath.WalkDir(dir, func(path string, entry os.DirEntry, err error) error {
			if err == nil && !entry.IsDir() && strings.HasSuffix(path, ".json") {
				damaged = os.WriteFile(path, []byte("{"), 0o600) == nil
			}
			return nil
		})
		testassert.True(t, damaged, "no credential file to damage")
		t.Setenv(remote.EnvExecutionID, held.ExecutionID)
		g.run("--json", "source.go").refused(t, "failed")
		g.silent()
	})
}

// B7: a credential this host already marked lost is refused locally with its own text; with
// two cards of one execution, the lost one is named.
func TestGuardWriteRefusesALostCredentialLocally(t *testing.T) {
	const execution = "execution-lost"
	g := newGuardCheckout(t, guardProject)
	claims := g.claims()
	first := claims.held("first", execution)
	second := claims.credential(claims.claim("second", claims.clientID, execution), execution, nil)
	t.Setenv(remote.EnvExecutionID, execution)
	second.Lost = true
	testassert.NoErr(t, remote.WriteCredential(g.home, second))
	message := g.run("--json", "source.go").refused(t, api.CodeLeaseInvalid)
	testassert.False(t, !strings.HasSuffix(message, config.Text("remote.guard_execution_lost", second.TaskID, execution)) || strings.Contains(message, first.TaskID), "lost message: %q", message)
	g.silent()
	second.LostReason = "taken over\nby host b"
	testassert.NoErr(t, remote.WriteCredential(g.home, second))
	message = g.run("--json", "source.go").refused(t, api.CodeLeaseInvalid)
	testassert.True(t, strings.HasSuffix(message, config.Text("remote.guard_execution_lost_reason", second.TaskID, execution, "taken over by host b")), "lost message with reason: %q", message)
	testassert.NotContains(t, message, second.Token, "message carries the credential token")
	g.silent()
}

// B8: a task process whose claim cannot be confirmed is refused with unreachable and a text
// that names the task, the service, and the next step.
func TestGuardWriteRefusesAnUnconfirmedTaskProcess(t *testing.T) {
	const execution = "execution-unconfirmed"
	expect := func(t *testing.T, r guardRun, task, url, token string) {
		t.Helper()
		message := r.refused(t, remote.CodeUnreachable)
		testassert.False(t, message != config.Text("remote.guard_execution_unconfirmed", task, execution, url) || strings.Contains(message, token), "unconfirmed message: %q", message)
	}
	t.Run("transport failure", func(t *testing.T) {
		g := newGuardCheckout(t, guardProject)
		held := g.claims().held("transport", execution)
		t.Setenv(remote.EnvExecutionID, execution)
		g.abortShow.Store(true)
		expect(t, g.run("--json", "source.go"), held.TaskID, g.url, held.Token)
	})
	t.Run("local server not running", func(t *testing.T) {
		g := newGuardCheckout(t, guardProject)
		claims := g.claims()
		closed := closedURL(t)
		held := claims.credential(claims.claim("closed", claims.clientID, execution), execution, func(c *remote.Credential) { c.ServerURL = closed })
		g.writeConfig(guardProject, closed)
		t.Setenv(remote.EnvExecutionID, execution)
		expect(t, g.run("--json", "source.go"), held.TaskID, closed, held.Token)
		testassert.Eq(t, g.servers.Load(), 0, "guard-write started a server")
	})
	t.Run("overlay only", func(t *testing.T) {
		g := newGuardCheckout(t, guardProject)
		held := g.claims().held("overlay", execution)
		g.overlayOnly(g.url)
		t.Setenv(remote.EnvExecutionID, execution)
		g.abortShow.Store(true)
		expect(t, g.run("--json", "source.go"), held.TaskID, g.url, held.Token)
	})
}

// overlayOnly removes the scope file and binds the checkout through its project overlay.
func (g *guardCheckout) overlayOnly(url string) {
	g.t.Helper()
	testassert.NoErr(g.t, os.Remove(g.config))
	overlay := `{"server":{"url":"` + url + `"},"project":{"name":"` + guardProject + `"}}`
	testassert.NoErr(g.t, os.WriteFile(filepath.Join(g.dir, config.OverlayFilename), []byte(overlay), 0o600))
}

// B9: every card the execution holds is confirmed by the service, and then the write is
// allowed with the unchanged result.
func TestGuardWriteAllowsAConfirmedTaskProcess(t *testing.T) {
	const execution = "execution-confirmed"
	g := newGuardCheckout(t, guardProject)
	claims := g.claims()
	claims.held("one", execution)
	t.Setenv(remote.EnvExecutionID, execution)
	g.run("--json", "source.go").allowed(t, filepath.Join(g.dir, "source.go"))
	claims.held("two", execution)
	g.run("--json", "source.go").allowed(t, filepath.Join(g.dir, "source.go"))
	testassert.NotEq(t, g.requests.Load(), 0, "the claims were not confirmed with the service")
	g.run("source.go").allowed(t, "")
	g.overlayOnly(g.url)
	g.run("--json", "source.go").allowed(t, filepath.Join(g.dir, "source.go"))
}

// B10: a claim the execution no longer holds is refused with lease_invalid, also when only
// one of two cards of the execution changed.
func TestGuardWriteRefusesAClaimThatMovedOn(t *testing.T) {
	const execution = "execution-moved"
	cases := map[string]func(c *guardClaims) remote.Credential{
		"other generation": func(c *guardClaims) remote.Credential {
			grant := c.claim("generation", c.clientID, execution)
			return c.credential(grant, execution, func(v *remote.Credential) { v.Generation++ })
		},
		"other execution": func(c *guardClaims) remote.Credential {
			return c.credential(c.claim("execution", c.clientID, "execution-successor"), execution, nil)
		},
		"other client": func(c *guardClaims) remote.Credential {
			return c.credential(c.claim("client", "host-successor", execution), execution, nil)
		},
		"released claim": func(c *guardClaims) remote.Credential {
			held := c.held("released", execution)
			own := *held.Claim()
			ctx := c.g.t.Context()
			testassert.NoErr(c.g.t, testassert.ErrOf(c.project.ObserveAgent(ctx, "stopped", held.TaskID, api.AgentObservation{Status: "stopped", Reason: "guard fixture exit"}, own)))
			state, err := c.project.ExecutionState(ctx, held.TaskID, own)
			testassert.NoErr(c.g.t, err)
			testassert.NoErr(c.g.t, testassert.ErrOf(c.project.Execution(ctx, "release", held.TaskID, api.ExecutionUpdate{Action: api.ExecutionRelease, ExpectedRevision: state.Task.Revision, ObservationTicket: state.ObservationTicket, Decision: "guard fixture release", Presence: &api.AgentObservation{Status: "stopped"}}, own)))
			return held
		},
	}
	for name, moved := range cases {
		t.Run(name, func(t *testing.T) {
			g := newGuardCheckout(t, guardProject)
			claims := g.claims()
			claims.held("a-standing", execution)
			moved(claims)
			t.Setenv(remote.EnvExecutionID, execution)
			g.run("--json", "source.go").refused(t, api.CodeLeaseInvalid)
		})
	}
}

// taskMissing is the code the service refuses a card that does not exist with.
const taskMissing = "board.task_does_not_exist"

// B11: another refusal of the service keeps its code; with two refusals the card with the
// smaller task ID decides.
func TestGuardWriteKeepsTheServiceRefusal(t *testing.T) {
	const execution = "execution-refused"
	g := newGuardCheckout(t, guardProject)
	claims := g.claims()
	held := claims.held("missing", execution)
	t.Setenv(remote.EnvExecutionID, execution)
	missing := func(c *remote.Credential) {
		c.TaskID = strings.Replace(held.TaskID, "missing", "absent", 1)
	}
	claims.credential(api.ClaimGrant{Task: api.Task{TaskID: held.TaskID}, Claim: api.ClaimView{Generation: held.Generation}, Token: held.Token}, execution, missing)
	testassert.NoErr(t, remote.RemoveCredential(g.home, held))
	g.run("--json", "source.go").refused(t, taskMissing)
	// A smaller task ID that is missing wins over a later card whose claim moved on.
	claims.credential(claims.claim("moved", claims.clientID, "execution-successor"), execution, nil)
	g.run("--json", "source.go").refused(t, taskMissing)
}

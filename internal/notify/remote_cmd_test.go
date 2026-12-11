package notify

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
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
)

// remoteNotifyFixture serves a project with one todo card and binds this client to it. project
// acts as the client "holder", so a claim made through it is never held by this client.
func remoteNotifyFixture(t *testing.T, slug string, now ...func() time.Time) (project *client.Project, card api.Task, root, forbidden string) {
	t.Helper()
	root, _ = setupBoard(t)
	t.Chdir(t.TempDir())
	forbidden = filepath.Join(t.TempDir(), "forbidden-board")
	t.Setenv(board.EnvBoardDir, forbidden)
	t.Setenv(remote.EnvClientHome, filepath.Join(t.TempDir(), "client"))
	var clock func() time.Time
	if len(now) != 0 {
		clock = now[0]
	}
	srv, err := server.Open(server.Options{Now: clock, DataDir: filepath.Join(t.TempDir(), "server"), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	httpServer := httptest.NewServer(srv.Handler())
	t.Cleanup(func() { httpServer.Close(); _ = srv.Close() })
	cfg, err := config.Load(false)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Server.URL, cfg.Project.Name = httpServer.URL, slug
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	connection, err := client.New(httpServer.URL, "holder")
	if err != nil {
		t.Fatal(err)
	}
	info, err := connection.Register(t.Context(), cfg.Project.Name, "")
	if err != nil {
		t.Fatal(err)
	}
	project = connection.Project(info.ID)
	card, err = project.NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: slug, Title: "Notify a remote holder", Language: "en", Difficulty: "standard", Risk: "low", Scale: "S"})
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(card.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n", 1)
	card, err = project.PutDocument(t.Context(), "", card.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: card.Revision}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := project.Move(t.Context(), "", card.TaskID, api.Move{State: "todo"}, nil); err != nil {
		t.Fatal(err)
	}
	return project, card, root, forbidden
}

func TestRemoteNotifyCommandQueuesWithoutLocalBoardOrTerminal(t *testing.T) {
	project, card, root, forbidden := remoteNotifyFixture(t, "notify-command")
	grant, err := project.Claim(t.Context(), "", card.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "holder", ExecutionID: "notify-holder", Owner: "claude", Start: &api.StartInput{Session: "claude notify", Window: "tmux:$1:@1:%1"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := project.Execution(t.Context(), "", card.TaskID, api.ExecutionUpdate{Action: api.ExecutionConfirm}, client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}); err != nil {
		t.Fatal(err)
	}
	if code := commandtest.Run(NewCommand(), "--message", "queued remotely", card.TaskID); code != 0 {
		t.Fatalf("remote notify failed: %d", code)
	}
	requests, err := project.Requests(t.Context(), card.TaskID)
	if err != nil || len(requests) != 1 || requests[0].Message != "queued remotely" || requests[0].Status != api.RequestOpen || requests[0].TargetGeneration != 1 {
		t.Fatalf("queued result: %+v %v", requests, err)
	}
	logs, err := filepath.Glob(filepath.Join(root, "*.log*"))
	if err != nil || len(logs) != 0 {
		t.Fatalf("command accessed a local terminal: %v %v", logs, err)
	}
	if _, err := os.Stat(forbidden); !os.IsNotExist(err) {
		t.Fatalf("command created a local board: %v", err)
	}
}

// A dispatch round whose evidence does not match its kind is refused before anything is sent.
func TestRemoteNotifyCommandRefusesAMismatchedShapeWithJSON(t *testing.T) {
	project, card, _, _ := remoteNotifyFixture(t, "notify-json-shape")
	grant, err := project.Claim(t.Context(), "", card.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "holder", ExecutionID: "notify-holder", Owner: "claude", Start: &api.StartInput{Session: "claude notify", Window: "tmux:$1:@1:%1"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := project.Execution(t.Context(), "", card.TaskID, api.ExecutionUpdate{Action: api.ExecutionConfirm}, client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}); err != nil {
		t.Fatal(err)
	}
	evidence := filepath.Join(t.TempDir(), "fix.json")
	if err := os.WriteFile(evidence, []byte(`{"fix":{"batch_id":"x"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := commandtest.Capture(func() int {
		return commandtest.Run(NewCommand(), "--json", "--kind", "sync", "--base", strings.Repeat("a", 40), "--evidence-file", evidence, "--message", "Sync", card.TaskID)
	})
	var refusal struct {
		Error struct{ Code string } `json:"error"`
	}
	if code != 1 || stdout != "" || json.Unmarshal([]byte(stderr), &refusal) != nil || refusal.Error.Code != "board.dispatch_evidence_invalid" {
		t.Fatalf("exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	requests, err := project.Requests(t.Context(), card.TaskID)
	if err != nil || len(requests) != 0 {
		t.Fatalf("requests: %+v %v", requests, err)
	}
}

// The refusals of notify keep their codes with --json: an unfinished start has the board code that
// kander dispatch prepare gives it, a self-claimed execution the generic failure.
func TestRemoteNotifyCommandRefusalsWithJSON(t *testing.T) {
	for _, tc := range []struct {
		slug                 string
		start                *api.StartInput
		launcherlessTakeover bool
		code                 string
		// next lists the commands the message names: the active self-claim or launcherless
		// takeover is released on its holder and taken over afterwards.
		next []string
	}{
		{"notify-json-pending", &api.StartInput{Session: "claude notify", Window: "tmux:$1:@1:%1"}, false, "board.dispatch_start_unfinished", nil},
		{"notify-json-claim", nil, false, "failed", []string{"kander resume %s --release --decision", "kander resume %s --agent <agent> --decision"}},
		{"notify-json-takeover-pending", nil, true, "board.dispatch_start_unfinished", []string{"kander resume %s --release --decision", "kander resume %s --agent <agent> --decision"}},
	} {
		t.Run(tc.slug, func(t *testing.T) {
			var offset atomic.Int64
			project, card, _, _ := remoteNotifyFixture(t, tc.slug, func() time.Time { return time.Now().Add(time.Duration(offset.Load())) })
			if _, err := project.Claim(t.Context(), "", card.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "holder", ExecutionID: "notify-holder", Owner: "claude", Start: tc.start}); err != nil {
				t.Fatal(err)
			}
			if tc.launcherlessTakeover {
				t.Setenv(remote.EnvExecutionID, "")
				offset.Store(int64(api.DefaultTTL + time.Minute))
				cfg, err := config.Load(false)
				if err != nil {
					t.Fatal(err)
				}
				session, err := remote.Open(t.Context(), cfg, "")
				if err != nil {
					t.Fatal(err)
				}
				shown, err := session.Project.Show(t.Context(), card.TaskID)
				if err != nil {
					t.Fatal(err)
				}
				execID := remote.NewExecutionID()
				grant, err := session.Project.Takeover(t.Context(), "", card.TaskID, api.ClaimRequest{
					BranchMode:         "main-develop",
					PolicyRevision:     session.PolicyRevision(),
					ClientID:           session.Client.ClientID(),
					ExecutionID:        execID,
					Owner:              "claude",
					Decision:           "user: launcherless takeover",
					ExpectedRevision:   shown.Revision,
					ExpectedGeneration: shown.Claim.Generation,
				})
				if err != nil {
					t.Fatalf("legacy launcherless takeover: %v", err)
				}
				if err := session.SaveCredential(remote.Credential{
					ServerURL:     session.ServerURL,
					ClientID:      session.Client.ClientID(),
					ProjectID:     session.Info.ID,
					TaskID:        card.TaskID,
					ExecutionID:   execID,
					Generation:    grant.Claim.Generation,
					Token:         grant.Token,
					RenewInterval: grant.RenewInterval,
					TTL:           grant.TTL,
					RenewedAt:     time.Now().UTC(),
				}); err != nil {
					t.Fatal(err)
				}
			}
			code, stdout, stderr := commandtest.Capture(func() int {
				return commandtest.Run(NewCommand(), "--json", "--message", "refused", card.TaskID)
			})
			var refusal struct {
				Error struct{ Code, Message string } `json:"error"`
			}
			if code != 1 || stdout != "" || json.Unmarshal([]byte(stderr), &refusal) != nil || refusal.Error.Code != tc.code {
				t.Fatalf("exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
			}
			for _, next := range tc.next {
				if want := fmt.Sprintf(next, card.TaskID); !strings.Contains(refusal.Error.Message, want) {
					t.Fatalf("the refusal misses %q: %s", want, refusal.Error.Message)
				}
			}
			requests, err := project.Requests(t.Context(), card.TaskID)
			if err != nil || len(requests) != 0 {
				t.Fatalf("requests: %+v %v", requests, err)
			}
		})
	}
}

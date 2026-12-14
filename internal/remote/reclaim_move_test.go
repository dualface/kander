package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
)

func TestReclaimsAfterMove(t *testing.T) {
	cases := []struct {
		state, dispatch string
		replayed        bool
		want            bool
	}{
		{"done", "", false, true},
		{"done", "dispatch-1", false, false},
		{"done", "", true, false},
		{"review", "", false, false},
		{"archived", "", false, false},
	}
	for _, c := range cases {
		if got := reclaimsAfterMove(c.state, c.dispatch, c.replayed); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
}

// reclaimNotices runs the notices of a completion with a fake reclaim in a
// checkout of the card's repository, and returns what went to stderr and the
// options of the call.
func reclaimNotices(t *testing.T, report TaskWorktreeReport) (string, []TaskWorktreeOptions) {
	t.Helper()
	f := newGCFixture(t)
	f.card(gcTask, "done")
	f.worktree(gcTask, 1)
	t.Chdir(f.repo)
	var calls []TaskWorktreeOptions
	previous, previousStderr := reclaimTaskWorktrees, stderr
	t.Cleanup(func() { reclaimTaskWorktrees, stderr = previous, previousStderr })
	var out bytes.Buffer
	stderr = &out
	reclaimTaskWorktrees = func(_ *Session, _ context.Context, task string, opts TaskWorktreeOptions) TaskWorktreeReport {
		if task != gcTask {
			t.Fatalf("task %q", task)
		}
		calls = append(calls, opts)
		return report
	}
	cfg := config.DefaultConfig()
	reclaimAfterDone(t.Context(), f.s, cfg, api.Task{TaskID: gcTask, State: "done"})
	return out.String(), calls
}

func TestReclaimAfterDoneMergesTheEntriesThatWaitForTheExecutor(t *testing.T) {
	out, calls := reclaimNotices(t, TaskWorktreeReport{Kept: []GCEntry{
		{ID: "t/g1", Reason: "inside", Wait: WorktreeWaitInside},
		{ID: "t/g2", Reason: "running", Wait: WorktreeWaitExecutor},
		{ID: "t/g3", Reason: "dirty"},
	}, Errors: []string{"boom"}})
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 || calls[0].Checkout != cwd || calls[0].Mainline != config.MainlineBranch(config.DefaultConfig()) {
		t.Fatalf("calls: %+v", calls)
	}
	want := []string{
		config.Text("remote.worktree_kept", "t/g3", "dirty"),
		config.Text("remote.worktree_reclaim_pending", "t/g1, t/g2"),
		config.Text("remote.worktree_reclaim_failed", gcTask, "boom"),
	}
	if got := strings.Split(strings.TrimSpace(out), "\n"); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("notices:\n%s\nwant:\n%s", out, strings.Join(want, "\n"))
	}
}

type moveOrderFixture struct {
	f         *gcFixture
	worktree  ExecutionWorktree
	serverURL string
	movedTask api.Task
}

func newMoveOrderFixture(t *testing.T, moved api.Task) *moveOrderFixture {
	t.Helper()
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv(EnvExecutionID, "")
	f := newGCFixture(t)
	w := f.worktree(gcTask, 1)
	mf := &moveOrderFixture{f: f, worktree: w, movedTask: moved}
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/version":
			_ = json.NewEncoder(rw).Encode(api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: "test"})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/projects":
			_ = json.NewEncoder(rw).Encode(api.Project{ID: f.s.Info.ID, Name: f.s.Info.Name, Remote: f.bare})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/tasks/"+gcTask):
			_ = json.NewEncoder(rw).Encode(api.Task{TaskID: gcTask, State: "review", Revision: 1, Text: "# Card\n"})
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/tasks/"+gcTask+"/integration"):
			_ = json.NewEncoder(rw).Encode(api.Integration{Phase: "not-applicable"})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/tasks/"+gcTask+"/move"):
			_ = json.NewEncoder(rw).Encode(mf.movedTask)
		default:
			http.NotFound(rw, r)
		}
	}))
	t.Cleanup(srv.Close)
	mf.serverURL = srv.URL

	// Point f.s and the client home at the httptest server so recordedWorktree,
	// TaskCheckout, and ForgetReleasedCredential all use the same namespace.
	f.s.ServerURL = srv.URL
	root, err := f.s.LocalDataRoot()
	if err != nil {
		t.Fatal(err)
	}
	f.root = root
	data, err := json.Marshal(w)
	if err != nil {
		t.Fatal(err)
	}
	f.write(filepath.Join(f.root, "worktree-intents", gcTask), "g1.json", string(data))
	f.write(f.s.Home, "client-id", f.s.Client.ClientID()+"\n")
	cred := Credential{
		ServerURL:   srv.URL,
		ClientID:    f.s.Client.ClientID(),
		ProjectID:   f.s.Info.ID,
		TaskID:      gcTask,
		ExecutionID: w.ExecutionID,
		Generation:  1,
		Token:       strings.Repeat("a", 64),
		Worktree:    w.Path,
	}
	if err := f.s.SaveCredential(cred); err != nil {
		t.Fatal(err)
	}

	cfgPath := filepath.Join(t.TempDir(), "config.json")
	t.Setenv(EnvClientHome, f.s.Home)
	t.Setenv(config.EnvConfig, cfgPath)
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Language = "en"
	cfg.Server.URL = srv.URL
	cfg.Project.Name = f.s.Info.Name
	if _, err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}
	t.Chdir(f.repo)
	return mf
}

func TestRunMoveReclaimsWorktreeBeforeCleaningEvidence(t *testing.T) {
	cases := []struct {
		name              string
		args              []string
		moved             api.Task
		reclaimReport     TaskWorktreeReport
		evidenceReport    EvidenceCleanupReport
		wantEvents        []string
		wantRecordedMatch bool
		wantExit          int
		wantNotices       []string
	}{
		{
			name: "non-replayed done reclaims before cleaning evidence",
			args: []string{"--json", gcTask, "done", "--result", "completed"},
			moved: api.Task{
				TaskID: gcTask, State: "done", Revision: 2, Text: "# Card\n",
				Claim: &api.ClaimView{ClientID: "c-gc-host", ExecutionID: "x-gc-1", Generation: 1, Status: api.ClaimReleased},
			},
			reclaimReport:     TaskWorktreeReport{Kept: []GCEntry{{ID: gcTask + "/g1", Reason: "dirty"}}},
			evidenceReport:    EvidenceCleanupReport{Err: errors.New("refused")},
			wantEvents:        []string{"reclaim", "evidence"},
			wantRecordedMatch: true,
			wantExit:          0,
			wantNotices:       []string{"worktree_kept", "evidence_cleanup"},
		},
		{
			name: "replayed done skips reclaim and still cleans evidence",
			args: []string{"--json", gcTask, "done", "--result", "completed"},
			moved: api.Task{
				TaskID: gcTask, State: "done", Revision: 2, Text: "# Card\n",
				MoveReceipt: &api.MoveReceipt{Replayed: true},
			},
			wantEvents:        []string{"evidence"},
			wantRecordedMatch: true,
			wantExit:          0,
		},
		{
			name: "dispatch-bound done skips reclaim and cleans evidence before dispatch receipt check",
			args: []string{"--json", gcTask, "done", "--result", "completed", "--dispatch-id", "d-1", "--execution-epoch", "1"},
			moved: api.Task{
				TaskID: gcTask, State: "done", Revision: 2, Text: "# Card\n",
				// Missing MoveReceipt.Dispatch triggers the early failure after cleanup.
			},
			wantEvents:        []string{"evidence"},
			wantRecordedMatch: true,
			wantExit:          1,
		},
		{
			name: "dispatch-bound done with valid receipt skips reclaim and cleans evidence",
			args: []string{"--json", gcTask, "done", "--result", "completed", "--dispatch-id", "d-1", "--execution-epoch", "1"},
			moved: api.Task{
				TaskID: gcTask, State: "done", Revision: 2, Text: "# Card\n",
				MoveReceipt: &api.MoveReceipt{Dispatch: &board.Dispatch{Authorization: board.ExecutionAuthorization{DispatchID: "d-1", Epoch: 1}}},
			},
			wantEvents:        []string{"evidence"},
			wantRecordedMatch: true,
			wantExit:          0,
		},
		{
			name:       "move to review runs neither reclaim nor evidence cleanup",
			args:       []string{"--json", gcTask, "review"},
			moved:      api.Task{TaskID: gcTask, State: "review", Revision: 2, Text: "# Card\n"},
			wantEvents: nil,
			wantExit:   0,
		},
		{
			name:       "move to archived runs neither reclaim nor evidence cleanup",
			args:       []string{"--json", gcTask, "archived", "--result", "cancelled", "--reason", "stop", "--decision", "user: stop"},
			moved:      api.Task{TaskID: gcTask, State: "archived", Revision: 2, Text: "# Card\n"},
			wantEvents: nil,
			wantExit:   0,
		},
		{
			name:       "move to trash runs neither reclaim nor evidence cleanup",
			args:       []string{"--json", gcTask, "trash", "--result", "trashed", "--reason", "drop", "--decision", "user: drop"},
			moved:      api.Task{TaskID: gcTask, State: "trash", Revision: 2, Text: "# Card\n"},
			wantEvents: nil,
			wantExit:   0,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			mf := newMoveOrderFixture(t, c.moved)
			var events []string
			var gotRecorded string
			var credForgottenBeforeReclaim bool

			prevReclaim, prevClean := reclaimTaskWorktrees, cleanTaskEvidence
			t.Cleanup(func() { reclaimTaskWorktrees, cleanTaskEvidence = prevReclaim, prevClean })
			reclaimTaskWorktrees = func(s *Session, _ context.Context, task string, _ TaskWorktreeOptions) TaskWorktreeReport {
				if task != gcTask {
					t.Errorf("reclaim task %q, want %q", task, gcTask)
				}
				_, held, err := s.credentialFor(gcTask, mf.worktree.ExecutionID)
				if err != nil {
					t.Errorf("credentialFor: %v", err)
				}
				credForgottenBeforeReclaim = !held
				events = append(events, "reclaim")
				return c.reclaimReport
			}
			cleanTaskEvidence = func(_ *Session, _ context.Context, task, recorded string) EvidenceCleanupReport {
				if task != gcTask {
					t.Errorf("clean task %q, want %q", task, gcTask)
				}
				gotRecorded = recorded
				events = append(events, "evidence")
				return c.evidenceReport
			}

			code, out, errOut := commandtest.Capture(func() int {
				return commandtest.Run(NewMoveCommand(), c.args...)
			})
			if code != c.wantExit {
				t.Fatalf("exit %d, want %d\nstdout=%s\nstderr=%s", code, c.wantExit, out, errOut)
			}
			if !slices.Equal(events, c.wantEvents) {
				t.Fatalf("events %v, want %v", events, c.wantEvents)
			}
			if slices.Contains(c.wantEvents, "reclaim") && !credForgottenBeforeReclaim {
				t.Fatal("released credential was still held when reclaimTaskWorktrees ran")
			}
			if c.wantRecordedMatch && gotRecorded != mf.worktree.Path {
				t.Fatalf("recorded %q, want %q", gotRecorded, mf.worktree.Path)
			}
			if len(c.wantNotices) > 0 {
				var payload struct {
					Notices []struct {
						Code string `json:"code"`
					} `json:"notices"`
				}
				if err := json.Unmarshal([]byte(out), &payload); err != nil {
					t.Fatalf("decode json %q: %v", out, err)
				}
				var gotCodes []string
				for _, n := range payload.Notices {
					if n.Code == "worktree_kept" || n.Code == "worktree_reclaim_pending" || n.Code == "evidence_cleanup" {
						gotCodes = append(gotCodes, n.Code)
					}
				}
				if !slices.Equal(gotCodes, c.wantNotices) {
					t.Fatalf("notice codes %v, want %v (json=%s)", gotCodes, c.wantNotices, out)
				}
			}
		})
	}
}

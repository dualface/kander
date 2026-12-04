package launch

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
)

func lateFailureClock(t *testing.T) *atomic.Int64 {
	t.Helper()
	var offset atomic.Int64
	remoteFixtureNow = func() time.Time { return time.Now().Add(time.Duration(offset.Load())) }
	t.Cleanup(func() { remoteFixtureNow = nil })
	return &offset
}

// endStartAttempt uses real service transitions, including the generation fence.
// It can run in an HTTP handler, so errors use Errorf rather than Fatalf.
func endStartAttempt(t *testing.T, session *remote.Session, id, action string, offset *atomic.Int64) {
	t.Helper()
	credential, found, err := session.Credential(id)
	if err != nil || !found {
		t.Errorf("launch credential: found=%v err=%v", found, err)
		return
	}
	if action == "takeover" {
		offset.Store(int64(api.DefaultTTL + time.Minute))
		other, err := client.New(session.ServerURL, "host-b")
		if err != nil {
			t.Errorf("successor client: %v", err)
			return
		}
		_, err = other.Project(session.Info.ID).Takeover(t.Context(), "", id, api.ClaimRequest{
			BranchMode: "main-develop", PolicyRevision: session.PolicyRevision(), ClientID: "host-b",
			ExecutionID: "successor-execution", Owner: "codex", Decision: "test takeover",
			ExpectedGeneration: credential.Generation,
		})
		if err != nil {
			t.Errorf("takeover: %v", err)
		}
		return
	}
	state, err := session.Project.ExecutionState(t.Context(), id, *credential.Claim())
	if err != nil {
		t.Errorf("adoption state: %v", err)
		return
	}
	_, err = session.Project.Execution(t.Context(), "test-adoption", id, api.ExecutionUpdate{
		Action: api.ExecutionAdopt, ExpectedRevision: state.Task.Revision,
		ObservationTicket: state.ObservationTicket,
		Presence:          &api.AgentObservation{Status: "alive", ObservedAt: time.Now()}, Decision: "test adoption",
	}, *credential.Claim())
	if err != nil {
		t.Errorf("adopt: %v", err)
	}
}

func requireAttemptSuccessor(t *testing.T, session *remote.Session, id, action string) {
	t.Helper()
	if action == "takeover" {
		current, err := session.Project.Show(t.Context(), id)
		if err != nil || current.Claim == nil || current.Claim.ExecutionID != "successor-execution" {
			t.Fatalf("successor claim: %+v %v", current.Claim, err)
		}
	} else {
		credential, found, err := session.Credential(id)
		if err != nil || !found {
			t.Fatalf("adopted credential: %v %v", found, err)
		}
		state, err := session.Project.ExecutionState(t.Context(), id, *credential.Claim())
		if err != nil || state.Record.Status != board.ExecutionRunning {
			t.Fatalf("adopted execution: %+v %v", state.Record, err)
		}
	}
	requireNoLaunchDiagnostic(t, session, id)
}

func requireSupersededOutput(t *testing.T, id string, code int, stdout, stderr string) {
	t.Helper()
	if code != 0 || !strings.Contains(stdout, "superseded: "+id) || strings.Contains(stdout+stderr, "started-unresolved") {
		t.Fatalf("superseded command: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestRemoteDeliveryUnknownSuperseded(t *testing.T) {
	skipOnWindows(t)
	for _, action := range []string{"adopt", "takeover"} {
		for _, command := range []bool{false, true} {
			t.Run(action+map[bool]string{false: "/result", true: "/command"}[command], func(t *testing.T) {
				offset := lateFailureClock(t)
				_, session, card, _, fakeRoot := remoteLifecycleFixture(t, "unknown-superseded")
				lateDiscoveryFailure(t, func() { endStartAttempt(t, session, card.TaskID, action, offset) })
				if command {
					code, stdout, stderr := commandtest.Capture(func() int {
						return RunStartRemote([]string{"--agent", "devin", "--launcher", "tmux", card.TaskID})
					})
					requireSupersededOutput(t, card.TaskID, code, stdout, stderr)
				} else {
					result, err := StartRemote("devin", "tmux", card.TaskID)
					if err != nil || !result.Superseded {
						t.Fatalf("result=%+v err=%v", result, err)
					}
				}
				if containerClosed(fakeRoot) {
					t.Fatal("superseded start closed the executor")
				}
				requireAttemptSuccessor(t, session, card.TaskID, action)
			})
		}
	}
}

func TestRemoteConfirmationRefusedAfterLaunch(t *testing.T) {
	skipOnWindows(t)
	for _, action := range []string{"adopt", "takeover", "revision-conflict"} {
		t.Run(action, func(t *testing.T) {
			offset := lateFailureClock(t)
			var session *remote.Session
			var id string
			end := sync.OnceFunc(func() { endStartAttempt(t, session, id, action, offset) })
			observed := observeExecutionUpdates(t, func(update api.ExecutionUpdate) bool {
				if update.Action != api.ExecutionConfirm {
					return false
				}
				if action == "revision-conflict" {
					return true
				}
				end()
				return false
			})
			_, sessionValue, card, _, fakeRoot := remoteLifecycleFixture(t, "confirm-superseded")
			session, id = sessionValue, card.TaskID
			code, stdout, stderr := commandtest.Capture(func() int {
				return RunStartRemote([]string{"--agent", "claude", "--launcher", "tmux", id})
			})
			if len(observed.confirms()) == 0 {
				t.Fatal("confirmation was not attempted")
			}
			if action == "revision-conflict" {
				if code != 3 || !strings.Contains(stdout, "started-unresolved") {
					t.Fatalf("other refusal: %d %q %q", code, stdout, stderr)
				}
			} else {
				requireSupersededOutput(t, id, code, stdout, stderr)
				requireAttemptSuccessor(t, session, id, action)
			}
			if containerClosed(fakeRoot) {
				t.Fatal("refused confirmation closed the executor")
			}
		})
	}
}

func TestRemoteDeliveryUnknownStateRefusal(t *testing.T) {
	skipOnWindows(t)
	for _, code := range []string{api.CodeHeldByOther, api.CodeLeaseInvalid, api.CodeInternal} {
		t.Run(code, func(t *testing.T) {
			var active atomic.Bool
			remoteFixtureMiddleware = func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if active.Load() && r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/execution") {
						w.Header().Set("Content-Type", "application/json")
						status := http.StatusConflict
						if code == api.CodeInternal {
							status = http.StatusInternalServerError
						}
						w.WriteHeader(status)
						_ = json.NewEncoder(w).Encode(api.Error{Code: code, Message: "injected state refusal"})
						return
					}
					next.ServeHTTP(w, r)
				})
			}
			t.Cleanup(func() { remoteFixtureMiddleware = nil })
			_, session, card, _, fakeRoot := remoteLifecycleFixture(t, "state-refusal")
			lateDiscoveryFailure(t, func() { active.Store(true) })
			result, err := StartRemote("devin", "tmux", card.TaskID)
			active.Store(false)
			if code == api.CodeInternal {
				requireUnresolved(t, err)
				if exitLaunch(err) != 3 {
					t.Fatalf("unresolved exit: %v", err)
				}
			} else if err != nil || !result.Superseded {
				t.Fatalf("result=%+v err=%v", result, err)
			}
			if containerClosed(fakeRoot) {
				t.Fatal("state refusal closed the executor")
			}
			if _, err := session.Project.Show(t.Context(), card.TaskID); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestRemoteRejectedPanePromptSuperseded(t *testing.T) {
	skipOnWindows(t)
	for _, takeover := range []bool{false, true} {
		t.Run(map[bool]string{false: "unresolved", true: "takeover"}[takeover], func(t *testing.T) {
			offset := lateFailureClock(t)
			var session *remote.Session
			var id, log string
			var attempted atomic.Bool
			end := sync.OnceFunc(func() { endStartAttempt(t, session, id, "takeover", offset) })
			remoteFixtureMiddleware = func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if takeover && r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/execution") {
						if _, err := os.Stat(log + ".prompt"); err == nil {
							attempted.Store(true)
							end()
						}
					}
					next.ServeHTTP(w, r)
				})
			}
			t.Cleanup(func() { remoteFixtureMiddleware = nil })
			cfg, sessionValue, card, _, fakeRoot := remoteLifecycleFixture(t, "pane-superseded")
			session, id = sessionValue, card.TaskID
			bin := filepath.Join(fakeRoot, "fake-bin")
			cfg.Agents = map[string]config.AgentDefinition{"panecli": paneAgentDef(filepath.Join(bin, "claude"))}
			log = filepath.Join(fakeRoot, "herdr-rejected.log")
			t.Setenv("KANBAN_HERDR_LOG", log)
			t.Setenv("HERDR_ENV", "1")
			t.Setenv("HERDR_WORKSPACE_ID", "w1")
			t.Setenv("KANBAN_HERDR_AGENT_OUTPUT", "TUI_READY")
			t.Setenv("KANBAN_HERDR_PROMPT_FAIL", "1")
			writeFakeHerdr(t, filepath.Join(bin, "herdr"), log)
			result, err := StartRemote("panecli", "herdr", id)
			if takeover {
				if err != nil || !result.Superseded || !attempted.Load() {
					t.Fatalf("result=%+v attempted=%v err=%v", result, attempted.Load(), err)
				}
				requireAttemptSuccessor(t, session, id, "takeover")
			} else {
				unresolved := requireUnresolved(t, err)
				if !strings.Contains(unresolved.Reason, "pane 保留时，在 pane 中回答对话框，再按输出的下一步处理。") || strings.Contains(unresolved.Reason, "kander start") {
					t.Fatalf("rejected prompt reason: %q", unresolved.Reason)
				}
			}
			if _, err := os.Stat(log + ".close"); !os.IsNotExist(err) {
				t.Fatalf("rejected prompt closed the pane: %v", err)
			}
		})
	}
}

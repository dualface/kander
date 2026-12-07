package remote_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
)

func TestMoveReclaimRefusesProtocol6ServerWithoutCallingTakeover(t *testing.T) {
	var takeoverCalls, reclaimCalls atomic.Int32
	srv := startPolicyServer(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && r.URL.Path == "/api/v1/version" {
				w.Header().Set("Content-Type", "application/json")
				_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: 6, MinProtocol: api.MinProtocolVersion, ServerVersion: "test-proto-6"})
				return
			}
			if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/takeover") {
				takeoverCalls.Add(1)
			}
			if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/reclaim") {
				reclaimCalls.Add(1)
			}
			next.ServeHTTP(w, r)
		})
	})
	c := newServiceClient(t, srv.url(), nil)
	c.use(t)
	session := openSession(t)
	task := todoCard(t, session, "proto-6-reclaim")

	code, stdout, stderr := runService(remote.NewMoveCommand, task, "working", "--owner", "codex", "--decision", "user: reclaim")
	if code == 0 || !strings.Contains(stderr, config.Text("remote.reclaim_server_old")) {
		t.Fatalf("protocol 6 reclaim: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	if takeoverCalls.Load() != 0 || reclaimCalls.Load() != 0 {
		t.Fatalf("protocol 6 reclaim sent requests: takeover=%d reclaim=%d", takeoverCalls.Load(), reclaimCalls.Load())
	}
}

func TestMoveReclaimRefusesBlankDecisionWithoutFallingBackToClaim(t *testing.T) {
	var claimCalls, reclaimCalls, takeoverCalls atomic.Int32
	srv := startPolicyServer(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost {
				switch {
				case strings.HasSuffix(r.URL.Path, "/claim"):
					claimCalls.Add(1)
				case strings.HasSuffix(r.URL.Path, "/reclaim"):
					reclaimCalls.Add(1)
				case strings.HasSuffix(r.URL.Path, "/takeover"):
					takeoverCalls.Add(1)
				}
			}
			next.ServeHTTP(w, r)
		})
	})
	c := newServiceClient(t, srv.url(), nil)
	c.use(t)
	session := openSession(t)
	task := todoCard(t, session, "blank-decision")

	for _, value := range []string{"", "   "} {
		code, stdout, stderr := runService(remote.NewMoveCommand, task, "working", "--owner", "codex", "--decision", value)
		if code == 0 || !strings.Contains(stderr, config.Text("remote.reclaim_decision_required")) {
			t.Fatalf("--decision %q: exit %d\nstdout=%s\nstderr=%s", value, code, stdout, stderr)
		}
	}
	if claimCalls.Load() != 0 || reclaimCalls.Load() != 0 || takeoverCalls.Load() != 0 {
		t.Fatalf("blank decision sent requests: claim=%d reclaim=%d takeover=%d", claimCalls.Load(), reclaimCalls.Load(), takeoverCalls.Load())
	}
	shown, err := session.Project.Show(t.Context(), task)
	if err != nil || shown.State != "todo" {
		t.Fatalf("card changed on blank decision: %+v %v", shown, err)
	}
}

func TestMoveReclaimCallsProtocol7ReclaimAndPreservesExecutionEnv(t *testing.T) {
	var at atomic.Int64
	at.Store(time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC).UnixNano())
	var takeoverCalls, reclaimCalls atomic.Int32
	var receivedDispatch bool
	srv, err := server.Open(server.Options{
		DataDir: t.TempDir(), TTL: 90 * time.Second, RenewInterval: 15 * time.Second,
		Now: func() time.Time { return time.Unix(0, at.Load()) },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = srv.Close() })
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/takeover") {
			takeoverCalls.Add(1)
		}
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/reclaim") {
			reclaimCalls.Add(1)
			body, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(body))
			var req api.ClaimRequest
			if json.Unmarshal(body, &req) == nil && req.Dispatch != nil {
				receivedDispatch = true
			}
		}
		srv.Handler().ServeHTTP(w, r)
	})
	httpSrv := httptest.NewServer(handler)
	t.Cleanup(httpSrv.Close)

	c := newServiceClient(t, httpSrv.URL, nil)
	c.use(t)
	session := openSession(t)
	task := todoCard(t, session, "proto-7-reclaim")

	// Claim and move to review from another client.
	other, err := client.New(httpSrv.URL, "other-host")
	if err != nil {
		t.Fatal(err)
	}
	otherProj := other.Project(session.Info.ID)
	grant1, err := otherProj.Claim(t.Context(), "", task, api.ClaimRequest{
		BranchMode: "main-develop", ClientID: "other-host", ExecutionID: "exec-other", Owner: "claude",
		Start: &api.StartInput{Session: "claude old", Window: "tmux:$1:@1:%1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	proof1 := client.Claim{Token: grant1.Token, Generation: grant1.Claim.Generation}
	text := strings.Replace(grant1.Task.Text, "- TASK_BRANCH:", "- TASK_BRANCH: feat/proto-7-reclaim", 1)
	updated, err := otherProj.PutDocument(t.Context(), "", task, api.Document{Path: "spec.md", Text: text, ExpectedRevision: grant1.Task.Revision}, &proof1)
	if err != nil {
		t.Fatal(err)
	}
	deliveryCommit := strings.Repeat("a", 40)
	if _, err := otherProj.PublishDelivery(t.Context(), "", api.DeliveryEvidence{
		Purpose: "delivery", TaskID: task, ExecutionID: grant1.Claim.ExecutionID,
		Generation: grant1.Claim.Generation, CardRevision: updated.Revision,
		Commit: deliveryCommit, Ref: api.DeliveryRef(otherProj.ID(), task, grant1.Claim.Generation, deliveryCommit),
		Remote: session.Info.Remote, ObservedAt: time.Unix(0, at.Load()),
	}, proof1); err != nil {
		t.Fatal(err)
	}
	if _, err := otherProj.Move(t.Context(), "", task, api.Move{State: "review", DeliveryCommit: deliveryCommit}, &proof1); err != nil {
		t.Fatal(err)
	}
	at.Add(int64(95 * time.Second))

	// Reuse an explicit KANDER_EXECUTION_ID (for example from another task) and verify JSON output.
	sharedExec := remote.NewExecutionID()
	t.Setenv(remote.EnvExecutionID, sharedExec)
	code, stdout, stderr := runService(remote.NewMoveCommand, "--json", task, "working", "--owner", "codex", "--decision", "user: reclaim")
	if code != 0 {
		t.Fatalf("protocol 7 reclaim: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	if takeoverCalls.Load() != 0 || reclaimCalls.Load() != 1 || receivedDispatch {
		t.Fatalf("unexpected calls: takeover=%d reclaim=%d dispatch=%t", takeoverCalls.Load(), reclaimCalls.Load(), receivedDispatch)
	}
	var out struct {
		TaskID      string `json:"task_id"`
		State       string `json:"state"`
		Generation  uint64 `json:"generation"`
		ExecutionID string `json:"execution_id"`
	}
	if err := json.Unmarshal([]byte(stdout), &out); err != nil || out.TaskID != task || out.State != "working" || out.Generation != 2 || out.ExecutionID != sharedExec {
		t.Fatalf("unexpected JSON output: %s err=%v", stdout, err)
	}
	cred, found, err := session.Credential(task)
	if err != nil || !found || cred.ExecutionID != sharedExec || cred.Generation != 2 {
		t.Fatalf("saved credential: found=%t err=%v %+v", found, err, cred)
	}
	shown, err := session.Project.Show(t.Context(), task)
	if err != nil || shown.State != "working" || board.MetadataFrom(shown.Text, board.FieldSession) != "" || board.MetadataFrom(shown.Text, board.FieldWindow) != "" {
		t.Fatalf("reclaimed card:\n%s err=%v", shown.Text, err)
	}

	// Running move --owner --decision again as the current holder hits reclaimRefusal first.
	code, stdout, stderr = runService(remote.NewMoveCommand, task, "working", "--owner", "codex", "--decision", "user: repeat")
	if code == 0 || !strings.Contains(stderr, config.Text("remote.execution_already_holder")) {
		t.Fatalf("holder reclaim refusal: exit %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
}

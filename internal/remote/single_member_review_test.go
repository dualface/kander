package remote_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/version"
)

const singleBatch = "single-batch"

// writeRecord is the proof a write request carried to the server.
type writeRecord struct{ Method, Path, Claims, Publication string }

// writeLog records every request that is not a read, so a test sees which
// proof a command sent and whether a refused command sent anything at all.
type writeLog struct {
	mu      sync.Mutex
	records []writeRecord
}

func (l *writeLog) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			l.mu.Lock()
			l.records = append(l.records, writeRecord{r.Method, r.URL.Path, r.Header.Get(api.HeaderClaims), r.Header.Get(api.HeaderPublication)})
			l.mu.Unlock()
		}
		next.ServeHTTP(w, r)
	})
}

// take returns the writes since the previous call.
func (l *writeLog) take() []writeRecord {
	l.mu.Lock()
	defer l.mu.Unlock()
	records := l.records
	l.records = nil
	return records
}

// singleMember is a one-card review batch whose holder runs on host a, and a
// second process on another host that coordinates the card's task group.
type singleMember struct {
	t                  *testing.T
	holder, coordinate *remote.Session
	log                *writeLog
	clock              *atomic.Int64
	url                string
	task               api.Task
	grant              api.ClaimGrant
	ids                []string
	planned            []string
}

// newSingleMember creates a claimed card in cardGroup and a coordinator
// process of coordGroup. The coordinator of a group other than the card's
// supervises a second card, and an empty cardGroup leaves the card out of
// every group.
func newSingleMember(t *testing.T, cardGroup, coordGroup string) *singleMember {
	t.Helper()
	return newSingleMemberOf(t, cardGroup, coordGroup, false)
}

// newSingleMemberOf with trashed also plans a second card of the group, held by
// the same holder, that leaves the batch before the first review write, so the
// batch keeps two cards and one of them live.
func newSingleMemberOf(t *testing.T, cardGroup, coordGroup string, trashed bool) *singleMember {
	t.Helper()
	t.Setenv(remote.EnvExecutionID, "")
	t.Setenv(remote.EnvCoordinatorExecutionID, "")
	t.Setenv(config.EnvLang, "en")
	t.Setenv(config.EnvLangCLI, "1")
	clock := &atomic.Int64{}
	clock.Store(time.Now().UnixNano())
	srv, err := server.Open(server.Options{DataDir: filepath.Join(t.TempDir(), "server"), TTL: 90 * time.Second, RenewInterval: 15 * time.Second, Now: func() time.Time { return time.Unix(0, clock.Load()) }, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	log := &writeLog{}
	httpServer := httptest.NewServer(log.wrap(srv.Handler()))
	t.Cleanup(func() { httpServer.Close(); _ = srv.Close() })
	a, _ := client.New(httpServer.URL, "host-a")
	b, _ := client.New(httpServer.URL, "host-b")
	info, err := a.Register(t.Context(), "single-member", "")
	testassert.NoErr(t, err)
	open := func(c *client.Client, name string) *remote.Session {
		s := &remote.Session{Client: c, Project: c.Project(info.ID), Info: info, ServerURL: httpServer.URL, Home: filepath.Join(t.TempDir(), name)}
		testassert.NoErr(t, os.MkdirAll(s.Home, 0o700))
		return s
	}
	f := &singleMember{t: t, holder: open(a, "holder"), coordinate: open(b, "coordinator"), log: log, clock: clock, url: httpServer.URL}
	card := f.todo("single-card", cardGroup)
	members := []string{card.TaskID}
	if coordGroup != "" {
		if coordGroup != cardGroup {
			members = []string{f.todo("other-card", coordGroup).TaskID}
		}
		request := board.CoordinatorClaim{GroupID: coordGroup, Owner: "coordinator", Token: "label", Basis: "single member fixture", Members: members}
		testassert.NoErr(t, testassert.ErrOf(f.coordinate.AcquireCoordinator(t.Context(), request, "")))
	}
	f.grant, err = f.holder.Project.Claim(t.Context(), "", card.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: a.ClientID(), ExecutionID: "execution-host-a", Owner: "codex"})
	testassert.NoErr(t, err)
	f.task, f.ids = f.grant.Task, []string{card.TaskID}
	credential := remote.Credential{ServerURL: httpServer.URL, ClientID: a.ClientID(), ProjectID: info.ID, TaskID: card.TaskID, ExecutionID: f.grant.Claim.ExecutionID, Generation: f.grant.Claim.Generation, Token: f.grant.Token}
	testassert.NoErr(t, f.holder.SaveCredential(credential))
	planned := f.ids
	var second remote.Credential
	if trashed {
		other := f.todo("left-card", cardGroup)
		grant, err := f.holder.Project.Claim(t.Context(), "", other.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: a.ClientID(), ExecutionID: "execution-left", Owner: "codex"})
		testassert.NoErr(t, err)
		second = remote.Credential{ServerURL: httpServer.URL, ClientID: a.ClientID(), ProjectID: info.ID, TaskID: other.TaskID, ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token}
		testassert.NoErr(t, f.holder.SaveCredential(second))
		// The server sorts a plan's members in place, so a plan written in
		// another order would not match its own receipt.
		planned = slices.Sorted(slices.Values([]string{card.TaskID, other.TaskID}))
	}
	f.planned = planned
	f.publish("review-plan", f.plan("single-plan"))
	if trashed {
		testassert.NoErr(t, testassert.ErrOf(f.holder.Project.Move(t.Context(), client.NewKey(), second.TaskID, api.Move{State: "trash", Result: "trashed", Reason: "left the batch", Decision: "fixture decision"}, second.Claim())))
	}
	f.log.take()
	return f
}

func (f *singleMember) todo(slug, group string) api.Task {
	f.t.Helper()
	task, err := f.holder.Project.NewTask(f.t.Context(), "", api.NewTask{Type: "chore", Slug: slug, Title: "Review a single member", Language: "en"})
	testassert.NoErr(f.t, err)
	text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n", 1)
	if group != "" {
		text = strings.Replace(text, "- TASK_GROUP:", "- TASK_GROUP: "+group, 1)
		text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nCARD_REVIEW: PASS\n", 1)
	}
	if task, err = f.holder.Project.PutDocument(f.t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil); err != nil {
		f.t.Fatal(err)
	}
	if task, err = f.holder.Project.Move(f.t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil); err != nil {
		f.t.Fatal(err)
	}
	return task
}

func (f *singleMember) plan(id string) board.ReviewPlan {
	return board.ReviewPlan{Schema: 1, PlanID: id, Sealed: true, Author: "coordinator", Basis: "single member", CWD: "/host-a/clone", ReportLanguage: "en", TaskIDs: f.planned, Batches: []board.ReviewPlanBatch{{BatchID: singleBatch, TaskIDs: f.planned, Base: "N/A", TargetCommit: "N/A", Requirements: map[string]string{"PMQA": "N/A: fixture", "Security": "N/A: repository policy"}}}}
}

// publish runs a write the holder proves directly.
func (f *singleMember) publish(operation string, plan board.ReviewPlan) {
	f.t.Helper()
	proof, err := f.holder.ReviewAuthority(f.t.Context(), operation, plan, f.planned)
	testassert.NoErr(f.t, err)
	testassert.NoErr(f.t, testassert.ErrOf(f.holder.Project.ReviewPlan(f.t.Context(), client.NewKey(), plan, proof)))
}

func (f *singleMember) revision() uint64 {
	f.t.Helper()
	task, err := f.holder.Project.Show(f.t.Context(), f.ids[0])
	testassert.NoErr(f.t, err)
	return task.Revision
}

func (f *singleMember) requests() []api.CollabRequest {
	f.t.Helper()
	requests, err := f.holder.Project.Requests(f.t.Context(), f.ids[0])
	testassert.NoErr(f.t, err)
	return requests
}

// awaitHolder checks the wait a coordinator gets, and has the holder confirm
// the publication it names.
func (f *singleMember) awaitHolder(err error) {
	f.t.Helper()
	id := pendingPublicationID(f.t, err)
	for _, want := range []string{f.ids[0], "kander review publication <absolute-CWD> " + id, "kander review confirm <absolute-CWD> " + id + " <task-id>"} {
		testassert.Contains(f.t, err.Error(), want, "wait omits")
	}
	testassert.NoErr(f.t, testassert.ErrOf(f.holder.ConfirmReviewPublication(f.t.Context(), id, f.ids[0])))
}

func (f *singleMember) closeBody() map[string]any {
	f.t.Helper()
	raw, err := f.holder.Project.ReviewBatchView(f.t.Context(), singleBatch)
	testassert.NoErr(f.t, err)
	var view board.ReviewBatchView
	testassert.NoErr(f.t, json.Unmarshal(raw, &view))
	request := board.ReviewCloseRequest{BatchID: singleBatch, ExpectedRevision: view.Batch.Revision, ViewHash: board.ReviewViewDigest(view), Author: "coordinator", Roles: map[string]board.ReviewRoleConclusion{}}
	edges, _, err := board.ReviewClosureEdges(view, request)
	testassert.NoErr(f.t, err)
	evidence := board.ReviewGitEvidence{CWD: "/host-a/clone", Head: "N/A", NotApplicable: "review-plan: all roles explicitly N/A; no Git target", VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges}
	return map[string]any{"request": request, "evidence": evidence}
}

func TestCoordinatorSingleMemberAggregateAwaitsHolderConfirmation(t *testing.T) {
	f := newSingleMember(t, "20261118-single-group", "20261118-single-group")
	before := f.revision()
	_, err := f.coordinate.AggregateReview(t.Context(), singleBatch)
	f.awaitHolder(err)
	requests := f.requests()
	testassert.False(t, len(requests) != 1 || requests[0].Kind != api.RequestReview || requests[0].TargetGeneration != f.grant.Claim.Generation, "holder was not asked to confirm: %+v", requests)
	testassert.Eq(t, f.revision(), before, "waiting for the holder changed the card")
	out, err := f.coordinate.AggregateReview(t.Context(), singleBatch)
	testassert.NoErr(t, err)
	raw, err := f.holder.Project.ReviewBatchView(t.Context(), singleBatch)
	testassert.NoErr(t, err)
	testassert.Eq(t, digest(t, out), digest(t, raw), "printed view is not the published view")
}

func TestCoordinatorSingleMemberOperationsAwaitHolderConfirmation(t *testing.T) {
	f := newSingleMember(t, "20261118-single-group", "20261118-single-group")
	closure := f.closeBody()
	advance := board.ReviewBatchAdvance{BatchID: singleBatch, ExpectedRevision: 1, Advance: board.ReviewAdvance{PreviousTarget: "N/A", Target: "N/A", Reason: "fixture", Deliveries: map[string]string{}}}
	for _, step := range []struct {
		operation string
		payload   any
	}{
		{"review-plan", f.plan("second-plan")},
		{"review-advance", advance},
		{"review-assign", map[string]string{"run_id": "single-run"}},
		{"review-close:" + singleBatch, closure},
	} {
		t.Run(step.operation, func(t *testing.T) {
			_, err := f.coordinate.ReviewAuthority(t.Context(), step.operation, step.payload, f.ids)
			f.awaitHolder(err)
			proof, err := f.coordinate.ReviewAuthority(t.Context(), step.operation, step.payload, f.ids)
			testassert.False(t, err != nil || !strings.HasPrefix(proof.PublicationID, "review-"), "confirmed operation: %+v %v", proof, err)
			if step.operation == "review-close:"+singleBatch {
				testassert.NoErr(t, testassert.ErrOf(f.coordinate.Project.ReviewClose(t.Context(), client.NewKey(), closure, proof)), "confirmed close")
			}
		})
	}
}

func TestHolderRunsSingleMemberAggregateWithDirectProof(t *testing.T) {
	f := newSingleMember(t, "20261118-single-group", "20261118-single-group")
	testassert.NoErr(t, testassert.ErrOf(f.holder.AggregateReview(t.Context(), singleBatch)), "holder needed more than its own proof")
	var writes []writeRecord
	for _, record := range f.log.take() {
		if strings.HasSuffix(record.Path, "/aggregate") {
			writes = append(writes, record)
		}
	}
	testassert.False(t, len(writes) != 1 || writes[0].Claims == "" || writes[0].Publication != "", "aggregate did not carry only the direct proof: %+v", writes)
	testassert.Eq(t, len(f.requests()), 0, "holder created a confirmation request for itself")
}

func TestSingleMemberRefusesProcessesThatAreNotHolderOrCoordinator(t *testing.T) {
	for _, step := range []struct {
		name, cardGroup, coordGroup string
		run                         func(*singleMember) error
	}{
		{"disposition", "20261118-single-group", "20261118-single-group", func(f *singleMember) error {
			_, err := f.coordinate.ReviewAuthority(t.Context(), "review-disposition", map[string]string{"run_id": "single-run"}, f.ids)
			return err
		}},
		{"no group", "", "20261118-single-group", func(f *singleMember) error {
			_, err := f.coordinate.AggregateReview(t.Context(), singleBatch)
			return err
		}},
		{"another group", "20261118-single-group", "20261118-other-group", func(f *singleMember) error {
			_, err := f.coordinate.AggregateReview(t.Context(), singleBatch)
			return err
		}},
	} {
		t.Run(step.name, func(t *testing.T) {
			f := newSingleMember(t, step.cardGroup, step.coordGroup)
			err := step.run(f)
			testassert.True(t, api.IsCode(err, api.CodeHeldByOther), "want held_by_other: %v", err)
			for _, want := range []string{f.grant.Claim.ExecutionID, f.grant.Claim.Owner, "generation " + strconv.FormatUint(f.grant.Claim.Generation, 10)} {
				testassert.Contains(t, err.Error(), want, "refusal omits")
			}
			writes := f.log.take()
			testassert.False(t, len(writes) != 0 || len(f.requests()) != 0, "refused command wrote: %+v", writes)
		})
	}
}

// A coordinator that still holds the credential of a replaced generation asks
// the current holder instead of sending that proof.
func TestCoordinatorWithStaleMemberCredentialAsksCurrentHolder(t *testing.T) {
	f := newSingleMember(t, "20261118-single-group", "20261118-single-group")
	stale := remote.Credential{ServerURL: f.url, ClientID: f.coordinate.Client.ClientID(), ProjectID: f.coordinate.Info.ID, TaskID: f.ids[0], ExecutionID: "stale-execution", Generation: f.grant.Claim.Generation, Token: strings.Repeat("a", 64)}
	testassert.NoErr(t, f.coordinate.SaveCredential(stale))
	f.clock.Add(int64(91 * time.Second))
	successor, _ := client.New(f.url, "host-c")
	grant, err := successor.Project(f.coordinate.Info.ID).Takeover(t.Context(), "", f.ids[0], api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-c", ExecutionID: "successor", Owner: "codex", ExpectedGeneration: f.grant.Claim.Generation, Decision: "explicit test takeover"})
	testassert.NoErr(t, err)
	_, err = f.coordinate.AggregateReview(t.Context(), singleBatch)
	pendingPublicationID(t, err)
	requests := f.requests()
	testassert.False(t, len(requests) != 1 || requests[0].TargetGeneration != grant.Claim.Generation, "current holder was not asked: %+v", requests)
}

// Executions on one client home share the replay records of published
// operations, and each still takes its own route.
func TestSharedClientHomeKeepsEachExecutionsRoute(t *testing.T) {
	sharedClientHomeRoutes(t, newSingleMember(t, "20261118-single-group", ""))
}

// The same holds when a second card of the batch left before the first write,
// so the batch keeps two cards and the publication has one member.
func TestSharedClientHomeRoutesAfterAMemberLeftTheBatch(t *testing.T) {
	sharedClientHomeRoutes(t, newSingleMemberOf(t, "20261118-single-group", "", true))
}

func sharedClientHomeRoutes(t *testing.T, f *singleMember) {
	t.Helper()
	const group = "20261118-single-group"
	coordinator := &remote.Session{Client: f.coordinate.Client, Project: f.coordinate.Project, Info: f.coordinate.Info, ServerURL: f.url, Home: f.holder.Home}
	as := func(execution, coordinating string) {
		t.Setenv(remote.EnvExecutionID, execution)
		t.Setenv(remote.EnvCoordinatorExecutionID, coordinating)
	}
	as("coordinator-execution", "coordinator-execution")
	request := board.CoordinatorClaim{GroupID: group, Owner: "coordinator", Token: "label", Basis: "shared home fixture", Members: f.planned}
	testassert.NoErr(t, testassert.ErrOf(coordinator.AcquireCoordinator(t.Context(), request, "")))
	_, err := coordinator.AggregateReview(t.Context(), singleBatch)
	id := pendingPublicationID(t, err)
	as(f.grant.Claim.ExecutionID, "")
	testassert.NoErr(t, testassert.ErrOf(f.holder.ConfirmReviewPublication(t.Context(), id, f.ids[0])))
	as("coordinator-execution", "coordinator-execution")
	testassert.NoErr(t, testassert.ErrOf(coordinator.AggregateReview(t.Context(), singleBatch)))

	f.log.take()
	as(f.grant.Claim.ExecutionID, "")
	testassert.NoErr(t, testassert.ErrOf(f.holder.AggregateReview(t.Context(), singleBatch)), "holder did not take its direct route")
	for _, record := range f.log.take() {
		testassert.False(t, strings.HasSuffix(record.Path, "/aggregate") && (record.Claims == "" || record.Publication != ""), "holder replayed the coordinator's publication: %+v", record)
	}
	as("stranger-execution", "")
	_, err = coordinator.AggregateReview(t.Context(), singleBatch)
	testassert.True(t, api.IsCode(err, api.CodeHeldByOther), "a process that is neither holder nor coordinator got: %v", err)
	writes := f.log.take()
	testassert.False(t, len(writes) != 0, "refused command wrote: %+v", writes)
}

// A retry of a published one-card operation still returns the saved result
// after the holder stopped and released its claim.
func TestPublishedSingleMemberOperationReplaysAfterHolderReleased(t *testing.T) {
	f := newSingleMember(t, "20261118-single-group", "20261118-single-group")
	_, err := f.coordinate.AggregateReview(t.Context(), singleBatch)
	f.awaitHolder(err)
	first, err := f.coordinate.AggregateReview(t.Context(), singleBatch)
	testassert.NoErr(t, err)
	own, found, err := f.holder.Credential(f.ids[0])
	testassert.False(t, err != nil || !found, "holder credential: %v", err)
	state, err := f.holder.Project.ExecutionState(t.Context(), f.ids[0], *own.Claim())
	testassert.NoErr(t, err)
	stopped := api.AgentObservation{Status: "stopped", Reason: "fixture agent exited"}
	update := api.ExecutionUpdate{Action: api.ExecutionRelease, ExpectedRevision: state.Task.Revision, ObservationTicket: state.ObservationTicket, Presence: &stopped, Decision: "fixture release"}
	testassert.NoErr(t, testassert.ErrOf(f.holder.Project.Execution(t.Context(), client.NewKey(), f.ids[0], update, *own.Claim())))
	task, err := f.holder.Project.Show(t.Context(), f.ids[0])
	testassert.False(t, err != nil || task.State != "working" || api.ClaimStands(task.Claim.Status), "fixture did not leave a working card with a lost claim: %+v %v", task, err)
	before := f.revision()
	again, err := f.coordinate.AggregateReview(t.Context(), singleBatch)
	testassert.False(t, err != nil || digest(t, again) != digest(t, first), "saved result was not replayed: %v", err)
	testassert.Eq(t, f.revision(), before, "replay changed the card")
}

// The holder's direct proof does not read or create the local directory of
// replay records.
func TestHolderRunsSingleMemberAggregateWithoutReplayRecords(t *testing.T) {
	f := newSingleMember(t, "20261118-single-group", "20261118-single-group")
	root, err := f.holder.LocalDataRoot()
	testassert.NoErr(t, err)
	testassert.NoErr(
		// A file where the directory belongs makes every replay lookup fail.
		t, os.RemoveAll(filepath.Join(root, "review-operations")))
	testassert.NoErr(t, os.WriteFile(filepath.Join(root, "review-operations"), nil, 0o600))
	testassert.NoErr(t, testassert.ErrOf(f.holder.AggregateReview(t.Context(), singleBatch)), "holder depended on the replay records")
}

type originCase struct {
	name    string
	urls    []string
	rewrite bool
}

func unsafeOriginCases() []originCase {
	return []originCase{
		{name: "password", urls: []string{"https://kander-secret-user:kander-secret-token@example.invalid/x.git"}},
		{name: "username", urls: []string{"https://kander-secret-token@example.invalid/x.git"}},
		{name: "query", urls: []string{"https://example.invalid/x.git?token=kander-secret-token"}},
		{name: "multiple", urls: []string{"https://example.invalid/x.git", "https://example.invalid/y.git"}},
		{name: "insteadOf", urls: []string{"https://example.invalid/x.git"}, rewrite: true},
	}
}
func (tc originCase) apply(t *testing.T, repo string) {
	t.Helper()
	localInitGit(t, "-C", repo, "config", "--replace-all", "remote.origin.url", tc.urls[0])
	for _, url := range tc.urls[1:] {
		localInitGit(t, "-C", repo, "config", "--add", "remote.origin.url", url)
	}
	if tc.rewrite {
		localInitGit(t, "-C", repo, "config", "url.https://kander-secret-user:kander-secret-token@example.invalid/.insteadOf", "https://example.invalid/")
	}
}
func (tc originCase) assertPrivate(t *testing.T, text string) {
	t.Helper()
	urls := tc.urls
	if tc.rewrite {
		urls = []string{"https://kander-secret-user:kander-secret-token@example.invalid/x.git"}
	}
	for _, value := range append(append([]string{}, urls...), "kander-secret-user", "kander-secret-token") {
		testassert.NotContains(t, text, value, "origin leaked")
	}
}

type originRequests struct {
	mu            sync.Mutex
	lines         []string
	registrations int
}

func originService(t *testing.T) (string, *originRequests) {
	t.Helper()
	service, err := server.Open(server.Options{DataDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	t.Cleanup(func() { service.Close() })
	requests := &originRequests{}
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			w.WriteHeader(500)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		requests.mu.Lock()
		requests.lines = append(requests.lines, r.Method+" "+r.URL.String()+" "+string(body))
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/projects" {
			requests.registrations++
		}
		requests.mu.Unlock()
		service.Handler().ServeHTTP(w, r)
	}))
	t.Cleanup(hs.Close)
	return hs.URL, requests
}
func (r *originRequests) reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lines = nil
	r.registrations = 0
}
func (r *originRequests) snapshot() (string, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.lines, "\n"), r.registrations
}

func originConfig(t *testing.T) *config.Config {
	t.Helper()
	cfg, err := config.Load(false)
	testassert.NoErr(t, err)
	return cfg
}

func TestUnsafeOriginLocalSessionsAndInit(t *testing.T) {
	for _, tc := range unsafeOriginCases() {
		t.Run(tc.name, func(t *testing.T) {
			localInitIsolation(t)
			url, requests := originService(t)
			pc := localInitClient(t, url, nil)
			repo := localInitRepository(t)
			localInitGit(t, "-C", repo, "remote", "remove", "origin")
			t.Chdir(repo)
			code, out, errOut := localInitCommand(remote.NewInitCommand, "--json")
			testassert.Eq(t, code, 0, "setup: %d %s %s", code, out, errOut)
			binding, err := remote.ResolveRepositoryBinding(t.Context(), pc.home, repo, true)
			testassert.NoErr(t, err)
			tc.apply(t, repo)
			requests.reset()
			cfg := originConfig(t)
			session, err := remote.Open(t.Context(), cfg, repo)
			testassert.False(t, err != nil || session.Info.Remote != binding.Local, "open: %+v %v", session, err)
			testassert.NoErr(t, testassert.ErrOf(remote.OpenReadOnly(t.Context(), cfg, repo)), "read-only")
			for _, args := range [][]string{{"--json"}, {"--local"}} {
				code, out, errOut = localInitCommand(remote.NewInitCommand, args...)
				testassert.Eq(t, code, 0, "init %v: %d %s %s", args, code, out, errOut)
				if args[0] == "--json" {
					var result struct {
						Binding string `json:"binding"`
					}
					err := json.Unmarshal([]byte(out), &result)
					testassert.False(t, err != nil || result.Binding != "local", "result %s: %v", out, err)
				}
				tc.assertPrivate(t, out+errOut)
			}
			text, _ := requests.snapshot()
			tc.assertPrivate(t, text)
		})
	}
}

func TestUnsafeOriginRefusesOtherBindings(t *testing.T) {
	for _, kind := range []string{"origin", "missing", "unbound", "other-local"} {
		for _, tc := range unsafeOriginCases() {
			t.Run(kind+"/"+tc.name, func(t *testing.T) {
				localInitIsolation(t)
				url, requests := originService(t)
				localInitClient(t, url, nil)
				repo := localInitRepository(t)
				t.Chdir(repo)
				c, err := client.New(url, "setup")
				testassert.NoErr(t, err)
				if kind != "missing" {
					req := api.RegisterProject{Name: "golf"}
					if kind == "origin" {
						req.Remote = "https://example.invalid/original.git"
					}
					if kind == "other-local" {
						req.Local = api.LocalRemote("other", strings.Repeat("a", 64))
					}
					testassert.NoErr(t, testassert.ErrOf(c.RegisterBinding(t.Context(), req)))
				}
				tc.apply(t, repo)
				requests.reset()
				cfg := originConfig(t)
				_, err = remote.Open(t.Context(), cfg, repo)
				if kind == "other-local" {
					testassert.False(t, !api.IsCode(err, api.CodeProjectMismatch) || !strings.Contains(err.Error(), "kander init --rebind --local"), "mismatch: %v", err)
					return
				}
				testassert.ErrIs(t, err, remote.ErrUnsafeOrigin, "open")
				if kind == "origin" {
					testassert.Eq(t, err.Error(), config.Text("remote.git_unsafe_origin"))
					testassert.ErrIs(t, testassert.ErrOf(remote.OpenReadOnly(t.Context(), cfg, repo)), remote.ErrUnsafeOrigin, "read-only origin")
				} else if !strings.Contains(err.Error(), "kander init --local") {
					t.Fatalf("missing hint: %v", err)
				}
				code, out, errOut := localInitCommand(remote.NewInitCommand)
				testassert.Eq(t, code, 1, "init: %d %s %s", code, out, errOut)
				tc.assertPrivate(t, out+errOut)
				text, posts := requests.snapshot()
				tc.assertPrivate(t, text)
				testassert.Eq(t, posts, 0, "refused origin sent")
				info, err := c.ProjectByName(t.Context(), "golf")
				if kind == "missing" {
					testassert.True(t, api.IsCode(err, api.CodeNotFound), "created project: %+v %v", info, err)
					requests.reset()
					code, out, errOut = localInitCommand(remote.NewInitCommand, "--local")
					testassert.Eq(t, code, 0, "explicit: %d %s %s", code, out, errOut)
					tc.assertPrivate(t, out+errOut)
					text, _ = requests.snapshot()
					tc.assertPrivate(t, text)
					info, err = c.ProjectByName(t.Context(), "golf")
					home, homeErr := remote.Home()
					testassert.NoErr(t, homeErr)
					binding, bindingErr := remote.ResolveRepositoryBinding(t.Context(), home, repo, true)
					testassert.False(t, err != nil || info.Remote != binding.Local || !errors.Is(bindingErr, remote.ErrUnsafeOrigin), "explicit binding %+v %+v: %v %v", info, binding, err, bindingErr)
				} else if kind == "unbound" && (err != nil || info.Remote != "") {
					t.Fatalf("bound project: %+v %v", info, err)
				}
			})
		}
	}
}

func TestUnsafeOriginInitLocalizedHint(t *testing.T) {
	for _, lang := range []string{"en", "cn", "ja"} {
		t.Run(lang, func(t *testing.T) {
			localInitIsolation(t)
			localInitClient(t, localInitService(t), func(cfg *config.Config) { cfg.Language = lang })
			repo := localInitRepository(t)
			unsafeOriginCases()[0].apply(t, repo)
			t.Chdir(repo)
			code, out, errOut := localInitCommand(remote.NewInitCommand)
			testassert.False(t, code != 1 || !strings.Contains(out+errOut, "kander init --local"), "hint: %d %s %s", code, out, errOut)
		})
	}
}

func TestUnsafeOriginRegistrationResponseRechecked(t *testing.T) {
	for _, next := range []string{"https://example.invalid/changed.git", ""} {
		t.Run(next, func(t *testing.T) {
			localInitIsolation(t)
			hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/v1/version" {
					_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: 6, MinProtocol: 5, ServerVersion: version.String()})
					return
				}
				info := api.Project{ID: api.ProjectID("golf"), Name: "golf", Remote: api.LocalRemote("host", strings.Repeat("a", 64))}
				if r.Method == http.MethodPost {
					info.Remote = next
				}
				_ = json.NewEncoder(w).Encode(info)
			}))
			defer hs.Close()
			localInitClient(t, hs.URL, nil)
			repo := localInitRepository(t)
			unsafeOriginCases()[0].apply(t, repo)
			testassert.ErrIs(t, testassert.ErrOf(remote.Open(t.Context(), originConfig(t), repo)), remote.ErrUnsafeOrigin, "changed binding accepted")
		})
	}
}

func TestLocalSessionsSSHOrigin(t *testing.T) {
	for _, origin := range []string{"ssh://git@example.invalid/x.git", "git@example.invalid:x.git"} {
		for _, local := range []bool{false, true} {
			t.Run(origin+map[bool]string{false: "/origin", true: "/local"}[local], func(t *testing.T) {
				localInitIsolation(t)
				url := localInitService(t)
				pc := localInitClient(t, url, nil)
				repo := localInitRepository(t)
				localInitGit(t, "-C", repo, "remote", "set-url", "origin", origin)
				req := api.RegisterProject{Name: "golf", Remote: origin}
				if local {
					binding, err := remote.ResolveRepositoryBinding(t.Context(), pc.home, repo, false)
					testassert.NoErr(t, err)
					req.Local, req.Mode = binding.Local, "local"
				}
				c, _ := client.New(url, "setup")
				testassert.NoErr(t, testassert.ErrOf(c.RegisterBinding(t.Context(), req)))
				testassert.NoErr(t, testassert.ErrOf(remote.Open(t.Context(), originConfig(t), repo)))
			})
		}
	}
}

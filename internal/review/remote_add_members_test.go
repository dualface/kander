//go:build unix

package review

import (
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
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
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

// add_members is a joint review write: the coordinator of the group asks for the
// confirmation of the holder of every started member, the new one included, and
// the plan takes the member only after the last confirmation.
func TestAddMembersWaitsForTheHolderOfTheNewMember(t *testing.T) {
	r := newCoordinatedRunOf(t, 2, 1)
	first, second := r.ids[0], r.ids[1]
	var plan board.ReviewPlan
	testassert.NoErr(t, readRemoteResource(t.Context(), r.coordinate, "plans", "coordinated-plan", &plan))
	request := board.ReviewPlanExtension{PlanID: plan.PlanID, ExpectedRevision: plan.Revision, AddMembers: []string{second, second}, Author: "coordinator", Basis: "the second card started"}
	data, err := json.Marshal(request)
	testassert.NoErr(t, err)
	input := filepath.Join(t.TempDir(), "extension.json")
	testassert.NoErr(t, os.WriteFile(input, data, 0o600))
	extend := func() error {
		_, err := remoteEvidenceAction(t.Context(), r.coordinate, "/host-b/clone", "extend-plan", input, nil)
		return err
	}
	current := func() board.ReviewPlan {
		var got board.ReviewPlan
		testassert.NoErr(t, readRemoteResource(t.Context(), r.coordinate, "plans", plan.PlanID, &got))
		return got
	}

	err = extend()
	testassert.True(t, api.IsCode(err, api.CodeEvidenceIncomplete), "want a wait for the holders: %v", err)
	id := regexp.MustCompile(`review-[0-9a-f]{64}`).FindString(err.Error())
	testassert.NotEq(t, id, "", "wait omits the publication: %v", err)
	testassert.NoErr(t, testassert.ErrOf(r.holder.ConfirmReviewPublication(t.Context(), id, first)))
	if err := extend(); !api.IsCode(err, api.CodeEvidenceIncomplete) {
		t.Fatalf("the holder of the new member has not confirmed: %v", err)
	}
	if got := current(); got.Revision != plan.Revision || !slices.Equal(got.TaskIDs, plan.TaskIDs) {
		t.Fatalf("the plan changed before the new holder confirmed: %+v", got)
	}
	testassert.NoErr(t, testassert.ErrOf(r.holder.ConfirmReviewPublication(t.Context(), id, second)))
	testassert.NoErr(t, extend(), "the confirmed addition was refused")
	if got := current(); got.Revision != plan.Revision+1 || !slices.Equal(got.TaskIDs, []string{first, second}) {
		t.Fatalf("plan: %+v", got)
	}
}

func TestRemoteHistoricalResolutionVerifiesGitAndBindsOriginals(t *testing.T) {
	w := newResolveWorld(t, stayOnHead, onStrayTarget)
	requestPath := w.request(t, w.fixed(w.cover))
	var extension board.ReviewPlanExtension
	testassert.NoErr(t, readArchiveJSON(requestPath, &extension))
	snapshot, err := board.ReadSnapshot(w.root, w.id)
	testassert.NoErr(t, err)
	text := strings.Replace(snapshot.Text, "- TASK_BRANCH: task\n", "- TASK_BRANCH: task\n- OWNER: codex\n- SESSION: codex legacy\n- WINDOW: foreground\n- STARTED_AT:\n", 1)
	text += "\n## EXPECTED_OUTCOME\n\nResolve historical review evidence.\n\n## ACCEPTANCE_CRITERIA\n\n- [ ] Historical originals remain intact.\n\n## OUT_OF_SCOPE\n\nNo unrelated changes.\n"
	originalPath := filepath.Join(snapshot.Entry.Path, "reviews", resolveRun, "report.md")
	originalReport := []byte(testkit.ReadFile(t, originalPath))
	testassert.NoErr(t, os.WriteFile(snapshot.Entry.Document, []byte(text), 0o600))
	dataDir := filepath.Join(t.TempDir(), "server")
	options := server.Options{DataDir: dataDir, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}
	srv, err := server.Open(options)
	testassert.NoErr(t, err)
	// Exercise the real explicit migration boundary. Unresolved historical
	// business work must retain its original evidence without becoming PASS.
	imported, err := srv.Import("historical-review", "", w.root)
	testassert.NoErr(t, err)
	info := imported.Project
	testassert.NoErr(t, srv.Close())
	srv, err = server.Open(options)
	testassert.NoErr(t, err)
	httpServer := httptest.NewServer(srv.Handler())
	t.Cleanup(func() { httpServer.Close(); _ = srv.Close() })
	connection, _ := client.New(httpServer.URL, "fixture-host")
	project := connection.Project(info.ID)
	copied, err := project.Document(t.Context(), w.id, "reviews/"+resolveRun+"/report.md")
	testassert.False(t, err != nil || copied.Text != string(originalReport), "migration changed original report: %v", err)
	sourceReport, err := os.ReadFile(originalPath)
	testassert.False(t, err != nil || string(sourceReport) != string(originalReport), "migration changed local backup: %v", err)
	grant, err := project.Takeover(t.Context(), "historical-takeover", w.id, api.ClaimRequest{BranchMode: "main-develop", ClientID: "fixture-host", ExecutionID: "historical-executor", Owner: "codex", Decision: "explicit recovery of historical storage"})
	testassert.NoErr(t, err)
	proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	testassert.NoErr(t, testassert.ErrOf(project.Execution(t.Context(), "confirm", w.id, api.ExecutionUpdate{Action: api.ExecutionConfirm}, proof)))
	home := filepath.Join(t.TempDir(), "client")
	t.Setenv(remote.EnvClientHome, home)
	identity, err := remote.ClientID(home)
	testassert.NoErr(t, err)
	testassert.NoErr(
		// Keep this fixture's private identity consistent with the granted holder.
		t, os.WriteFile(filepath.Join(home, "client-id"), []byte("fixture-host"), 0o600))
	_ = identity
	session := &remote.Session{Client: connection, Project: project, Info: info, ServerURL: httpServer.URL, Home: home}
	testassert.NoErr(t, session.SaveCredential(remote.Credential{ServerURL: session.ServerURL, ClientID: "fixture-host", ProjectID: info.ID, TaskID: w.id, ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token}))
	testassert.NoErr(
		// A loaded configuration may carry overlay or policy values; the scope file changes
		// through Update.
		t, testassert.ErrOf(config.Update(func(cfg *config.Config) error {
			cfg.Server.URL, cfg.Project.Name = httpServer.URL, info.Name
			return nil
		})))
	forbidden := filepath.Join(t.TempDir(), "forbidden-board")
	useServer(t)
	t.Setenv(board.EnvBoardDir, forbidden)
	t.Chdir(w.h.repo)
	raw, err := project.ReviewAction(t.Context(), "resolution-facts", "resolution-facts", extension, nil)
	testassert.NoErr(t, err)
	facts := testkit.UnmarshalJSON[board.ReviewResolutionFacts](t, raw)
	tampered := api.ReviewResolution{Extension: extension, Facts: facts, Git: board.ReviewResolutionGit{CWD: facts.CWD, Edges: facts.Edges}}
	tampered.Facts.BatchRevision++
	if _, err := project.ReviewAction(t.Context(), "tampered-facts", "resolve-batch", tampered, &proof); !api.IsCode(err, api.CodeEvidenceIncomplete) {
		t.Fatalf("changed originals were accepted: %v", err)
	}
	commandOK(t, "extend-plan", w.h.repo, requestPath)
	raw, err = project.ReviewResource(t.Context(), "plans", extension.PlanID)
	testassert.NoErr(t, err)
	plan := testkit.UnmarshalJSON[board.ReviewPlan](t, raw)
	testassert.False(t, len(plan.ResolvedBatches) != 1 || plan.ResolvedBatches[0].Git.CWD != w.h.repoReal || plan.ResolvedBatches[0].Runs[0].RunID != resolveRun, "resolution lost history: %+v", plan)
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(forbidden))), "resolution used a local board")
}

const (
	coordinatedGroup = "20261118-coordinated-group"
	coordinatedBase  = "1111111111111111111111111111111111111111"
	coordinatedHead  = "2222222222222222222222222222222222222222"
)

// coordinatedRemote is the Git remote the fixture registers its project with.
// A test that moves cards to review sets one, because the service accepts
// delivery facts only for a registered remote.
var coordinatedRemote string

// coordinatedClock, when set, is the clock of the fixture's server. A test that lapses a
// lease sets it and moves it past the lease.
var coordinatedClock func() time.Time

// coordinatedRun is a group review whose cards are held by a process on host a
// and whose reviewer runs on host b, the process that coordinates the group.
type coordinatedRun struct {
	t                  *testing.T
	holder, coordinate *remote.Session
	stranger           *remote.Session
	store              *remoteReviewStore
	ids                []string
	grants             map[string]api.ClaimGrant
}

// newCoordinatedRun plans one batch over members cards. A member after the
// first is trashed once the plan exists, so only the first stays live.
func newCoordinatedRun(t *testing.T, members int) *coordinatedRun {
	t.Helper()
	return newCoordinatedRunOf(t, members, members)
}

// newCoordinatedRunOf starts members cards of the group and plans the first
// planned of them; a started card the plan leaves out stays live and unplanned.
func newCoordinatedRunOf(t *testing.T, members, planned int) *coordinatedRun {
	t.Helper()
	return newCoordinatedRunKeeping(t, members, planned, false)
}

// newCoordinatedRunKeeping is newCoordinatedRunOf, and with keepLive the planned
// members after the first stay live, so a run can have several live members. The
// stranger session is a third host that holds no credential of the group.
func newCoordinatedRunKeeping(t *testing.T, members, planned int, keepLive bool) *coordinatedRun {
	t.Helper()
	t.Setenv(remote.EnvExecutionID, "")
	t.Setenv(remote.EnvCoordinatorExecutionID, "")
	t.Setenv(config.EnvLang, "en")
	t.Setenv(config.EnvLangCLI, "1")
	srv, err := server.Open(server.Options{DataDir: filepath.Join(t.TempDir(), "server"), Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Now: coordinatedClock})
	testassert.NoErr(t, err)
	httpServer := httptest.NewServer(srv.Handler())
	t.Cleanup(func() { httpServer.Close(); _ = srv.Close() })
	a, _ := client.New(httpServer.URL, "host-a")
	b, _ := client.New(httpServer.URL, "host-b")
	c, _ := client.New(httpServer.URL, "host-c")
	info, err := a.Register(t.Context(), "coordinated-run", coordinatedRemote)
	testassert.NoErr(t, err)
	open := func(c *client.Client) *remote.Session {
		return &remote.Session{Client: c, Project: c.Project(info.ID), Info: info, ServerURL: httpServer.URL, Home: t.TempDir()}
	}
	r := &coordinatedRun{t: t, holder: open(a), coordinate: open(b), stranger: open(c), grants: map[string]api.ClaimGrant{}}
	for i := range members {
		task, err := r.holder.Project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: []string{"first-member", "second-member"}[i], Title: "Run a coordinated review", Language: "en"})
		testassert.NoErr(t, err)
		text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
		text = strings.Replace(text, "- TASK_GROUP:", "- TASK_GROUP: "+coordinatedGroup, 1)
		text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
		text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
		text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\nCARD_REVIEW: PASS\n", 1)
		task, err = r.holder.Project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)
		testassert.NoErr(t, err)
		task, err = r.holder.Project.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil)
		testassert.NoErr(t, err)
		r.ids = append(r.ids, task.TaskID)
	}
	request := board.CoordinatorClaim{GroupID: coordinatedGroup, Owner: "coordinator", Token: "label", Basis: "coordinated run fixture", Members: r.ids}
	testassert.NoErr(t, testassert.ErrOf(r.coordinate.AcquireCoordinator(t.Context(), request, "")))
	for _, id := range r.ids {
		grant, err := r.holder.Project.Claim(t.Context(), "", id, api.ClaimRequest{BranchMode: "main-develop", ClientID: a.ClientID(), ExecutionID: "execution-" + id, Owner: "codex"})
		testassert.NoErr(t, err)
		credential := remote.Credential{ServerURL: httpServer.URL, ClientID: a.ClientID(), ProjectID: info.ID, TaskID: id, ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token}
		testassert.NoErr(t, r.holder.SaveCredential(credential))
		r.grants[id] = grant
	}
	plan := board.ReviewPlan{Schema: 1, PlanID: "coordinated-plan", Author: "coordinator", Basis: "coordinated run", CWD: "/host-a/clone", ReportLanguage: "en", TaskIDs: r.ids[:planned], Batches: []board.ReviewPlanBatch{{BatchID: "coordinated-batch", TaskIDs: r.ids[:planned], Base: coordinatedBase, TargetCommit: coordinatedHead, Requirements: map[string]string{"PMQA": "required", "Security": "N/A: repository policy"}}}}
	proof, err := r.holder.ReviewAuthority(t.Context(), "review-plan", plan, r.ids[:planned])
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(r.holder.Project.ReviewPlan(t.Context(), client.NewKey(), plan, proof)))
	for _, id := range r.ids[1:planned] {
		if keepLive {
			break
		}
		own, found, err := r.holder.Credential(id)
		testassert.False(t, err != nil || !found, "holder credential: %v", err)
		testassert.NoErr(t, testassert.ErrOf(r.holder.Project.Move(t.Context(), "", id, api.Move{State: "trash", Result: "trashed", Reason: "left the batch", Decision: "fixture decision"}, own.Claim())))
	}
	r.store, err = newRemoteReviewStore(r.coordinate)
	testassert.NoErr(t, err)
	return r
}

func (r *coordinatedRun) input() board.ReviewInput {
	return board.ReviewInput{RunID: "coordinated-run", BatchID: "coordinated-batch", TaskIDs: r.ids[:1], Role: "PMQA", Reviewer: "codex", Model: "test", Effort: "high", Base: coordinatedBase, Commit: coordinatedHead, ReportLanguage: "en"}
}

// awaitHolder checks that the wait names the run and its retry, then has the
// holder confirm the publication it names.
func (r *coordinatedRun) awaitHolder(err error) {
	r.t.Helper()
	testassert.True(r.t, api.IsCode(err, api.CodeEvidenceIncomplete), "want a wait for the holder: %v", err)
	for _, want := range []string{"coordinated-run", "--run-id coordinated-run"} {
		testassert.Contains(r.t, err.Error(), want, "wait omits")
	}
	id := regexp.MustCompile(`review-[0-9a-f]{64}`).FindString(err.Error())
	testassert.NotEq(r.t, id, "", "wait omits the publication: %v", err)
	testassert.NoErr(r.t, testassert.ErrOf(r.holder.ConfirmReviewPublication(r.t.Context(), id, r.ids[0])))
}

// assign runs the real assign command path of the coordinator for a published
// run: it waits for the holder once, then writes the assignment.
func (r *coordinatedRun) assign(run board.ReviewRun) {
	r.t.Helper()
	assignment := board.ReviewAssignment{RunID: run.RunID, BatchID: run.BatchID, Author: "coordinator", Basis: "single member fixture", Items: map[string][]string{}}
	data, err := json.Marshal(assignment)
	testassert.NoErr(r.t, err)
	input := filepath.Join(r.t.TempDir(), "assignment.json")
	testassert.NoErr(r.t, os.WriteFile(input, data, 0o600))
	_, err = remoteEvidenceAction(r.t.Context(), r.coordinate, "/host-b/clone", "assign", input, nil)
	testassert.True(r.t, api.IsCode(err, api.CodeEvidenceIncomplete), "want a wait for the holder: %v", err)
	id := regexp.MustCompile(`review-[0-9a-f]{64}`).FindString(err.Error())
	testassert.NoErr(r.t, testassert.ErrOf(r.holder.ConfirmReviewPublication(r.t.Context(), id, r.ids[0])))
	testassert.NoErr(r.t, testassert.ErrOf(remoteEvidenceAction(r.t.Context(), r.coordinate, "/host-b/clone", "assign", input, nil)), "confirmed assign")
}

func TestCoordinatorRunPublishesAfterHolderConfirmation(t *testing.T) {
	for _, members := range []int{1, 2} {
		t.Run(map[int]string{1: "one member", 2: "one live of two members"}[members], func(t *testing.T) {
			r := newCoordinatedRun(t, members)
			unlock, err := r.store.Lock("coordinated-run")
			testassert.NoErr(t, err)
			defer unlock()
			requirements := map[string]string{"PMQA": "required", "Security": "N/A: repository policy"}
			originals := map[string][]byte{"task-context.md": []byte("frozen task"), "review-context.md": []byte("context")}
			_, _, err = r.store.Prepare(r.input(), requirements, nil, originals, "test")
			r.awaitHolder(err)
			testassert.False(t, members == 2 && strings.Contains(err.Error(), r.ids[1]), "wait names the member that left the batch: %v", err)
			run, fresh, err := r.store.Prepare(r.input(), requirements, nil, originals, "test")
			testassert.False(t, err != nil || !fresh, "confirmed prepare: %+v %v", run, err)
			run.LaunchStatus, run.ExecutionStatus = "started", "ok"
			run, err = r.store.Finalize(run, []byte(emptyStructuredReview))
			testassert.NoErr(t, err)
			_, _, err = r.store.Publish(run.RunID)
			r.awaitHolder(err)
			published, _, err := r.store.Publish(run.RunID)
			testassert.False(t, err != nil || !published.Published[r.ids[0]], "confirmed publish: %+v %v", published, err)
			if members == 1 {
				r.assign(published)
			}
		})
	}
}

// inReview moves cards the holder started to review, with the delivery facts
// the service needs for that move.
func (r *coordinatedRun) inReview(ids ...string) {
	r.t.Helper()
	commit := strings.Repeat("c", 40)
	for _, id := range ids {
		own, found, err := r.holder.Credential(id)
		testassert.False(r.t, err != nil || !found, "holder credential: %v", err)
		card, err := r.holder.Project.Show(r.t.Context(), id)
		testassert.NoErr(r.t, err)
		text := strings.Replace(card.Text, "- TASK_BRANCH:", "- TASK_BRANCH: task/"+id, 1)
		if card, err = r.holder.Project.PutDocument(r.t.Context(), "", id, api.Document{Path: "spec.md", Text: text, ExpectedRevision: card.Revision}, own.Claim()); err != nil {
			r.t.Fatal(err)
		}
		evidence := api.DeliveryEvidence{TaskID: id, ExecutionID: own.ExecutionID, Generation: own.Generation, CardRevision: card.Revision, Commit: commit, Ref: api.DeliveryRef(r.holder.Info.ID, id, own.Generation, commit), Remote: r.holder.Info.Remote, ObservedAt: time.Now().UTC()}
		testassert.NoErr(r.t, testassert.ErrOf(r.holder.Project.PublishDelivery(r.t.Context(), "", evidence, *own.Claim())))
		testassert.NoErr(r.t, testassert.ErrOf(r.holder.Project.Move(r.t.Context(), "", id, api.Move{State: "review", DeliveryCommit: commit}, own.Claim())))
	}
}

// A coordinator that holds the group lease prepares and publishes a run of
// review members with the same run ID, once each, with no holder confirmation.
// The run's private writer secret is still required.
func TestCoordinatorRunNeedsNoConfirmationForReviewMembers(t *testing.T) {
	for _, members := range []int{1, 2} {
		t.Run(map[int]string{1: "one member", 2: "one live of two members"}[members], func(t *testing.T) {
			coordinatedRemote = "git@example.invalid:demo.git"
			t.Cleanup(func() { coordinatedRemote = "" })
			r := newCoordinatedRun(t, members)
			r.inReview(r.ids[0])
			unlock, err := r.store.Lock("coordinated-run")
			testassert.NoErr(t, err)
			defer unlock()
			requirements := map[string]string{"PMQA": "required", "Security": "N/A: repository policy"}
			originals := map[string][]byte{"task-context.md": []byte("frozen task"), "review-context.md": []byte("context")}
			run, fresh, err := r.store.Prepare(r.input(), requirements, nil, originals, "test")
			testassert.False(t, err != nil || !fresh, "prepare needed more than the coordinator: %+v %v", run, err)
			run.LaunchStatus, run.ExecutionStatus = "started", "ok"
			run, err = r.store.Finalize(run, []byte(emptyStructuredReview))
			testassert.NoErr(t, err)
			// The coordinator proof alone does not publish: the run's writer is not its secret.
			proof, err := r.coordinate.ReviewAuthority(t.Context(), "review-publish:"+run.RunID, run.RunID, run.TaskIDs)
			testassert.False(t, err != nil || len(proof.CoordinatorBasis) == 0, "the coordinator proof was not chosen: %+v %v", proof, err)
			proof.ReviewWriter = strings.Repeat("b", 64)
			_, err = r.coordinate.Project.ReviewRuntime(t.Context(), client.NewKey(), run.RunID, "publish", map[string]string{}, proof)
			testassert.True(t, api.IsCode(err, api.CodeHeldByOther), "a foreign writer secret published the run: %v", err)
			published, _, err := r.store.Publish(run.RunID)
			testassert.False(t, err != nil || !published.Published[r.ids[0]], "publish needed more than the coordinator: %+v %v", published, err)
			requests, err := r.holder.Project.Requests(t.Context(), r.ids[0])
			testassert.False(t, err != nil || len(requests) != 0, "a confirmation was requested from the holder: %+v %v", requests, err)
			r.assignWithoutConfirmation(published)
		})
	}
}

// assignWithoutConfirmation runs the assign command path of the coordinator:
// one command writes the assignment.
func (r *coordinatedRun) assignWithoutConfirmation(run board.ReviewRun) {
	r.t.Helper()
	assignment := board.ReviewAssignment{RunID: run.RunID, BatchID: run.BatchID, Author: "coordinator", Basis: "coordinator write", Items: map[string][]string{}}
	data, err := json.Marshal(assignment)
	testassert.NoErr(r.t, err)
	input := filepath.Join(r.t.TempDir(), "assignment.json")
	testassert.NoErr(r.t, os.WriteFile(input, data, 0o600))
	testassert.NoErr(r.t, testassert.ErrOf(remoteEvidenceAction(r.t.Context(), r.coordinate, "/host-b/clone", "assign", input, nil)), "assign needed more than the coordinator")
}

// A joint publication that was published while its members were in working (as
// before the coordinator write existed) still answers a retry after the members
// reached review and meet every condition: the saved result comes back, no new
// write happens, and no request is created.
func TestPublishedJointPublicationReplaysWhenMembersMeetCoordinatorConditions(t *testing.T) {
	for _, members := range []int{1, 2} {
		t.Run(map[int]string{1: "one member", 2: "two live members"}[members], func(t *testing.T) {
			coordinatedRemote = "git@example.invalid:demo.git"
			t.Cleanup(func() { coordinatedRemote = "" })
			r := newCoordinatedRunKeeping(t, members, members, true)
			live := r.ids[:members]
			_, err := r.coordinate.AggregateReview(t.Context(), "coordinated-batch")
			id := regexp.MustCompile(`review-[0-9a-f]{64}`).FindString(errString(err))
			testassert.False(t, !api.IsCode(err, api.CodeEvidenceIncomplete) || id == "", "want a joint publication: %v", err)
			for _, task := range live {
				testassert.NoErr(t, testassert.ErrOf(r.holder.ConfirmReviewPublication(t.Context(), id, task)))
			}
			first, err := r.coordinate.AggregateReview(t.Context(), "coordinated-batch")
			testassert.NoErr(t, err, "joint publication")
			r.inReview(live...)
			revisions := map[string]uint64{}
			requests := map[string]int{}
			for _, task := range live {
				card, err := r.holder.Project.Show(t.Context(), task)
				testassert.NoErr(t, err)
				list, err := r.holder.Project.Requests(t.Context(), task)
				testassert.NoErr(t, err)
				revisions[task], requests[task] = card.Revision, len(list)
			}
			again, err := r.coordinate.AggregateReview(t.Context(), "coordinated-batch")
			testassert.False(t, err != nil || !sameView(t, first, again), "the saved result was not replayed: %v", err)
			for _, task := range live {
				card, err := r.holder.Project.Show(t.Context(), task)
				testassert.NoErr(t, err)
				list, err := r.holder.Project.Requests(t.Context(), task)
				testassert.NoErr(t, err)
				if card.Revision != revisions[task] || len(list) != requests[task] {
					t.Fatalf("%s: the replay wrote: revision %d -> %d, requests %d -> %d", task, revisions[task], card.Revision, requests[task], len(list))
				}
			}
		})
	}
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// sameView compares two aggregate views by their digest: the saved result is
// stored compact, so its bytes differ from a freshly printed view.
func sameView(t *testing.T, a, b []byte) bool {
	t.Helper()
	var x, y board.ReviewBatchView
	testassert.NoErr(t, json.Unmarshal(a, &x))
	testassert.NoErr(t, json.Unmarshal(b, &y))
	return board.ReviewViewDigest(x) == board.ReviewViewDigest(y)
}

func TestRemoteArchiveCLIUsesServiceWithoutLocalBoard(t *testing.T) {
	t.Run("normal", func(t *testing.T) { remoteArchiveCLI(t, false) })
	t.Run("pending upload after outage", func(t *testing.T) { remoteArchiveCLI(t, true) })
}
func remoteArchiveCLI(t *testing.T, interrupted bool) {
	var failFinalize atomic.Bool
	failFinalize.Store(interrupted)
	h, session, task, requirements := remoteReviewHarness(t, func(w http.ResponseWriter, r *http.Request) bool {
		if failFinalize.Load() && strings.HasSuffix(r.URL.Path, "/finalize") {
			w.Header().Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"code":"not_ready","message":"injected upload outage"}`))
			return true
		}
		return false
	})
	report := "Remote report\n" + emptyStructuredReview
	t.Setenv("FAKE_CODEX_REPORT", report)
	args := []string{"codex", "--task", task.TaskID, "--run-id", "remote-run", "--batch-id", "remote-batch", "--requirements-file", requirements, h.repo, h.base, h.head, "PMQA", "Frozen remote task"}
	code, out, stderr := captureRun(t, args)
	if interrupted {
		testassert.False(t, code != 2 || out != report+"\n", "outage did not preserve the completed output: %d %q %s", code, out, stderr)
		testassert.NoErr(t, os.Remove(h.fake))
		failFinalize.Store(false)
		var recovered string
		code, recovered, stderr = captureRun(t, args)
		testassert.Eq(t, recovered, out, "recovery changed saved output")
	}
	testassert.False(t, code != 0 || out != report+"\n", "remote execution: %d %q %s", code, out, stderr)
	raw, err := session.Project.ReviewResource(t.Context(), "runs", "remote-run")
	testassert.NoErr(t, err)
	run := testkit.UnmarshalJSON[board.ReviewRun](t, raw)
	testassert.False(t, run.Phase != "finalized" || run.ExecutionStatus != "ok" || !run.Published[task.TaskID] || run.CWD != "project:"+session.Info.ID, "invalid service evidence: %+v", run)
	original, err := session.Project.ReviewEvidence(t.Context(), run.RunID, "original", "report.md")
	testassert.NoErr(t, err)
	var reportBytes []byte
	if err := json.Unmarshal(original, &reportBytes); err != nil || string(reportBytes) != out {
		t.Fatalf("original: %q %v", reportBytes, err)
	}
	published, err := session.Project.Show(t.Context(), task.TaskID)
	testassert.NoErr(t, err)
	if err := os.Remove(h.fake); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	// A manual retry gets the durable run. It cannot launch another reviewer.
	code, replayed, stderr := captureRun(t, args)
	testassert.False(t, code != 0 || replayed != out, "remote replay: %d %q %s", code, replayed, stderr)
	after, err := session.Project.Show(t.Context(), task.TaskID)
	testassert.False(t, err != nil || after.Revision != published.Revision, "retry republished the card")
	for _, path := range []string{os.Getenv(board.EnvBoardDir), filepath.Join(h.repo, "kanban")} {
		testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Lstat(path))), "created a local board: %s", path)
	}
}

// remoteHarnessGroup is the task group the card of remoteReviewHarness joins; empty for none.
var remoteHarnessGroup string

func remoteReviewHarness(t *testing.T, intercept func(http.ResponseWriter, *http.Request) bool, local ...bool) (*reviewHarness, *remote.Session, api.Task, string) {
	t.Helper()
	h := newCodexHarness(t)
	t.Chdir(h.repo)
	useServer(t)
	t.Setenv(board.EnvBoardDir, filepath.Join(h.root, "forbidden-board"))
	t.Setenv(remote.EnvClientHome, filepath.Join(h.root, "client"))
	srv, err := server.Open(server.Options{DataDir: filepath.Join(h.root, "server"), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = srv.Close() })
	handler := srv.Handler()
	httpServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if intercept == nil || !intercept(w, r) {
			handler.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(httpServer.Close)
	var cfg map[string]any
	configPath := os.Getenv(config.EnvConfig)
	testassert.NoErr(t, json.Unmarshal([]byte(readFile(t, configPath)), &cfg))
	cfg["server"] = map[string]string{"url": httpServer.URL}
	cfg["project"] = map[string]string{"name": "review-demo"}
	data := testkit.MarshalJSON(t, cfg)
	testassert.NoErr(t, os.WriteFile(configPath, data, 0600))
	effective, err := config.Load(false)
	testassert.NoErr(t, err)
	// Register outside the checkout to keep this fixture unbound. Its active
	// claim preserves that binding on subsequent checkout sessions (rule 7).
	registrationDir := h.root
	if len(local) > 0 && local[0] {
		registrationDir = h.repo
	}
	session, err := remote.Open(t.Context(), effective, registrationDir)
	testassert.NoErr(t, err)
	task, err := session.Project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: "remote-review", Title: "Remote review", Language: "en"})
	testassert.NoErr(t, err)
	text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n", 1)
	if remoteHarnessGroup != "" {
		text = strings.Replace(text, "- TASK_GROUP:", "- TASK_GROUP: "+remoteHarnessGroup, 1)
		text = strings.Replace(text, "SELF_REVIEW: PASS\n", "SELF_REVIEW: PASS\nCARD_REVIEW: PASS\n", 1)
	}
	testassert.NoErr(t, testassert.ErrOf(session.Project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)))
	testassert.NoErr(t, testassert.ErrOf(session.Project.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil)))
	grant, err := session.Project.Claim(t.Context(), "", task.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: session.Client.ClientID(), ExecutionID: "review-execution", Owner: "codex"})
	testassert.NoErr(t, err)
	credential := remote.Credential{ServerURL: session.ServerURL, ClientID: session.Client.ClientID(), ProjectID: session.Info.ID, TaskID: task.TaskID, ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token, RenewedAt: grant.Claim.RenewedAt, TTL: grant.TTL, RenewInterval: grant.RenewInterval}
	testassert.NoErr(t, session.SaveCredential(credential))
	requirements := filepath.Join(h.root, "requirements.json")
	testassert.NoErr(t, os.WriteFile(requirements, []byte(`{"PMQA":"required","Security":"N/A: project"}`), 0600))
	return h, session, task, requirements
}

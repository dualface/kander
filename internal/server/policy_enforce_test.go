package server_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/testassert"
)

type enforcedPolicy struct {
	mode               string
	smallPMQA, largePM string
	security           string

	retiredRules any
}

func putPolicy(t *testing.T, p *client.Project, values enforcedPolicy) uint64 {
	t.Helper()
	current, err := p.Policy(t.Context())
	testassert.NoErr(t, err)

	security := values.security
	if security == "" {
		security = "auto"
	}
	doc := map[string]any{
		"git":            map[string]string{"branch_mode": values.mode},
		"review_stages":  map[string]map[string]string{"small": {"PMQA": values.smallPMQA, "Security": security}, "large": {"PMQA": values.largePM, "Security": security}},
		"agent_language": "en",
		"issue":          map[string]string{"result_on_done": "auto"},
	}
	if values.retiredRules != nil {
		doc["rules"] = values.retiredRules
	}
	raw, err := json.Marshal(doc)
	testassert.NoErr(t, err)

	written, err := p.PutPolicy(t.Context(), client.NewKey(), api.PolicyWrite{ExpectedRevision: current.Revision, Values: raw})
	testassert.NoErr(t, err)

	return written.Revision
}

func requiredPMQA() enforcedPolicy {
	return enforcedPolicy{mode: "main-develop", smallPMQA: "required", largePM: "required"}
}

func claimFor(t *testing.T, p *client.Project, key, id, execution string, revision uint64, mode string) (api.ClaimGrant, error) {
	t.Helper()
	return p.Claim(t.Context(), key, id, api.ClaimRequest{ClientID: "host-a", ExecutionID: execution, Owner: "claude", PolicyRevision: revision, BranchMode: mode})
}

type reviewer struct {
	p     *client.Project
	task  string
	proof client.Claim
}

func newReviewer(t *testing.T, p *client.Project, slug string, revision uint64) reviewer {
	t.Helper()
	task := todoTask(t, p, slug)
	grant, err := claimFor(t, p, "", task.TaskID, "exec-"+slug, revision, "main-develop")
	testassert.NoErr(t, err)

	secret := strings.Repeat("c", 64)
	return reviewer{p: p, task: task.TaskID, proof: client.Claim{Token: grant.Token, Generation: grant.Claim.Generation, ReviewWriter: secret}}
}

func (r reviewer) request(run, batch string, requirements, decisions map[string]string, revision uint64) api.ReviewPrepare {
	role := "PMQA"
	if requirements["PMQA"] != "required" {
		role = "Security"
	}
	return api.ReviewPrepare{
		Input:        board.ReviewInput{RunID: run, BatchID: batch, TaskIDs: []string{r.task}, Role: role, Reviewer: "codex", Model: "test", Effort: "high", CWD: "/clone", Base: strings.Repeat("a", 40), Commit: strings.Repeat("b", 40), ReportLanguage: "en"},
		Requirements: requirements, RequirementDecisions: decisions, PolicyRevision: revision,
		Originals: map[string][]byte{"task-context.md": []byte("frozen task"), "review-context.md": []byte("context")},
		Version:   "test", WriterHash: board.ReviewDigest([]byte(r.proof.ReviewWriter)),
	}
}

func (r reviewer) prepare(t *testing.T, key string, request api.ReviewPrepare) (board.ReviewPreparation, error) {
	t.Helper()
	proof := r.proof
	raw, err := r.p.ReviewRuntime(t.Context(), key, request.Input.RunID, "prepare", request, &proof)
	var prepared board.ReviewPreparation
	if err == nil {
		err = json.Unmarshal(raw, &prepared)
	}
	return prepared, err
}

func (r reviewer) batch(t *testing.T, id string) (board.ReviewBatch, bool) {
	t.Helper()
	raw, err := r.p.ReviewResource(t.Context(), "batches", id)
	if missingReviewResource(err) {
		return board.ReviewBatch{}, false
	}
	var batch board.ReviewBatch
	if err == nil {
		err = json.Unmarshal(raw, &batch)
	}
	testassert.NoErr(t, err)

	return batch, true
}

func (r reviewer) runExists(t *testing.T, id string) bool {
	t.Helper()
	_, err := r.p.ReviewResource(t.Context(), "runs", id)
	if missingReviewResource(err) {
		return false
	}
	testassert.NoErr(t, err)

	return true
}

func missingReviewResource(err error) bool {
	var e *api.Error
	return errors.As(err, &e) && (e.Code == api.CodeNotFound || e.BoardCode == "board.review_evidence_invalid" && strings.Contains(e.Message, "missing"))
}

func (r reviewer) decide(t *testing.T) string {
	t.Helper()
	record, err := r.p.RecordDecision(t.Context(), "", r.task, api.DecisionHuman, humanDecision())
	testassert.NoErr(t, err)

	return record.ID
}

const naPMQA = "N/A: the user waived it"

func TestRetiredReviewSwitchDoesNotWaiveARequiredRole(t *testing.T) {
	english(t)
	p := newFixture(t).project("host-a")
	policy := requiredPMQA()
	policy.retiredRules = map[string]any{"review": false}
	revision := putPolicy(t, p, policy)
	r := newReviewer(t, p, "retired-review-off", revision)
	_, err := r.prepare(t, "", r.request("run", "batch", map[string]string{"PMQA": naPMQA, "Security": "required"}, nil, revision))
	refusal(t, err, api.CodePolicyRequirementUnmet, http.StatusBadRequest, "", "requires PMQA for small tasks")
}

func TestNewBatchMarkingARequiredRoleNAQuotesADecisionRecord(t *testing.T) {
	english(t)
	p := newFixture(t).project("host-a")
	revision := putPolicy(t, p, requiredPMQA())
	r := newReviewer(t, p, "required-na", revision)
	requirements := map[string]string{"PMQA": naPMQA, "Security": "required"}

	_, err := r.prepare(t, "missing", r.request("run-missing", "batch-na", requirements, nil, revision))
	refusal(t, err, api.CodePolicyRequirementUnmet, http.StatusBadRequest, "", "batch batch-na", "requires PMQA for small tasks")
	if _, found := r.batch(t, "batch-na"); found || r.runExists(t, "run-missing") {
		t.Fatal("a refused batch left a batch or run behind")
	}
	_, err = r.prepare(t, "unknown", r.request("run-unknown", "batch-na", requirements, map[string]string{"PMQA": "no-such-decision"}, revision))
	refusal(t, err, api.CodePolicyRequirementUnmet, http.StatusBadRequest, "", `decision record "no-such-decision" for PMQA does not exist`)

	decision := r.decide(t)
	prepared, err := r.prepare(t, "decided", r.request("run-decided", "batch-na", requirements, map[string]string{"PMQA": decision, "Security": "extra"}, revision))
	testassert.False(t, err != nil || !prepared.Fresh, "decided batch: %+v %v", prepared, err)

	batch, found := r.batch(t, "batch-na")
	testassert.False(t, !found || batch.PolicyRevision != revision || !reflect.DeepEqual(batch.RequirementDecisions, map[string]string{"PMQA": decision}), "batch record: %+v", batch)
}

func TestNewBatchRoleCombinationsThatNeedNoDecision(t *testing.T) {
	english(t)
	for _, tc := range []struct {
		name   string
		policy *enforcedPolicy
		pmqa   string
	}{
		{"skip role required", &enforcedPolicy{mode: "main-develop", smallPMQA: "skip", largePM: "skip"}, "required"},
		{"auto role required", &enforcedPolicy{mode: "main-develop", smallPMQA: "auto", largePM: "auto"}, "required"},
		{"self role N/A", &enforcedPolicy{mode: "main-develop", smallPMQA: "self", largePM: "self"}, "N/A: self-review by the executing agent"},
		{"auto role N/A", &enforcedPolicy{mode: "main-develop", smallPMQA: "auto", largePM: "auto"}, naPMQA},
		{"required role required", &enforcedPolicy{mode: "main-develop", smallPMQA: "required", largePM: "required"}, "required"},
		{"no policy", nil, naPMQA},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := newFixture(t).project("host-a")
			var revision uint64
			if tc.policy != nil {
				revision = putPolicy(t, p, *tc.policy)
			}
			r := newReviewer(t, p, "combination", revision)
			testassert.NoErr(t, testassert.ErrOf(r.prepare(t, "", r.request("run", "batch", map[string]string{"PMQA": tc.pmqa, "Security": "required"}, nil, revision))))

			batch, _ := r.batch(t, "batch")
			testassert.False(t, batch.PolicyRevision != revision || batch.RequirementDecisions != nil, "batch record: %+v", batch)
		})
	}
}

func TestNewBatchOfALargeCardUsesTheLargeStages(t *testing.T) {
	english(t)
	p := newFixture(t).project("host-a")
	revision := putPolicy(t, p, enforcedPolicy{mode: "main-develop", smallPMQA: "skip", largePM: "required"})
	task, err := p.NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: "large-card", Title: "Large", Language: "en", Large: true})
	testassert.NoErr(t, err)

	r := newReviewer(t, p, "small-card", revision)
	_, err = r.prepare(t, "", r.request("run", "batch", map[string]string{"PMQA": naPMQA, "Security": "required"}, nil, revision))
	testassert.NoErr(t, err, "small card under skip")

	large := todoLarge(t, p, task)
	lr := r
	lr.task = large.task
	lr.proof = large.proof
	_, err = lr.prepare(t, "", lr.request("run-large", "batch-large", map[string]string{"PMQA": naPMQA, "Security": "required"}, nil, revision))
	refusal(t, err, api.CodePolicyRequirementUnmet, http.StatusBadRequest, "", "requires PMQA for large tasks")
}

func todoLarge(t *testing.T, p *client.Project, task api.Task) reviewer {
	t.Helper()
	text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\nCARD_REVIEW: PASS\n", 1)
	task, err := p.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(p.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil)))

	current, err := p.Policy(t.Context())
	testassert.NoErr(t, err)

	grant, err := claimFor(t, p, "", task.TaskID, "exec-large", current.Revision, "main-develop")
	testassert.NoErr(t, err)

	return reviewer{p: p, task: task.TaskID, proof: client.Claim{Token: grant.Token, Generation: grant.Claim.Generation, ReviewWriter: strings.Repeat("d", 64)}}
}

func TestBatchRequestsCarryTheCurrentPolicyRevision(t *testing.T) {
	english(t)
	p := newFixture(t).project("host-a")
	first := putPolicy(t, p, enforcedPolicy{mode: "main-develop", smallPMQA: "auto", largePM: "auto"})
	r := newReviewer(t, p, "stale-batch", first)
	second := putPolicy(t, p, enforcedPolicy{mode: "main-develop", smallPMQA: "auto", largePM: "auto"})
	requirements := map[string]string{"PMQA": "required", "Security": "N/A: x"}
	_, err := r.prepare(t, "same-key", r.request("run", "batch", requirements, nil, first))
	refusal(t, err, api.CodePolicyRevisionStale, http.StatusConflict, "", "revision 2", "revision 1")
	if _, found := r.batch(t, "batch"); found || r.runExists(t, "run") {
		t.Fatal("a stale request left a batch or run behind")
	}
	prepared, err := r.prepare(t, "same-key", r.request("run", "batch", requirements, nil, second))
	testassert.False(t, err != nil || !prepared.Fresh, "resend with the current revision: %+v %v", prepared, err)

	third := putPolicy(t, p, requiredPMQA())
	again, err := r.prepare(t, "retry", r.request("run", "batch", requirements, nil, first))
	testassert.False(t, err != nil || again.Fresh || again.Run.RunID != "run", "retry of the prepared run after a policy change: %+v %v", again, err)
	testassert.NoErr(t, testassert.ErrOf(r.prepare(t, "second-run", r.request("run-two", "batch", requirements, nil, first))), "second run of an existing batch")

	if batch, _ := r.batch(t, "batch"); batch.PolicyRevision != second || third == second {
		t.Fatalf("existing batch changed: %+v", batch)
	}
}

func TestBatchCreatedBeforeThePolicyIsNotCheckedAgain(t *testing.T) {
	english(t)
	p := newFixture(t).project("host-a")
	r := newReviewer(t, p, "old-batch", 0)
	requirements := map[string]string{"PMQA": naPMQA, "Security": "required"}
	testassert.NoErr(t, testassert.ErrOf(r.prepare(t, "", r.request("run-old", "batch-old", requirements, nil, 0))))

	revision := putPolicy(t, p, requiredPMQA())
	testassert.NoErr(t, testassert.ErrOf(r.prepare(t, "", r.request("run-later", "batch-old", requirements, nil, revision))), "later run of an old batch")

	if batch, _ := r.batch(t, "batch-old"); batch.PolicyRevision != 0 || batch.RequirementDecisions != nil {
		t.Fatalf("old batch gained policy fields: %+v", batch)
	}
}

func TestPlanAndExtensionCheckTheBatchesTheyCreate(t *testing.T) {
	english(t)
	p := newFixture(t).project("host-a")
	revision := putPolicy(t, p, requiredPMQA())
	r := newReviewer(t, p, "planned", revision)
	proof := client.Claim{Token: r.proof.Token, Generation: r.proof.Generation}
	requirements := map[string]string{"PMQA": naPMQA, "Security": "required"}
	plan := board.ReviewPlan{Schema: 1, PlanID: "plan-policy", Author: "coordinator", Basis: "policy", CWD: "project:" + p.ID(), ReportLanguage: "en", TaskIDs: []string{r.task}, PolicyRevision: revision,
		Batches: []board.ReviewPlanBatch{{BatchID: "planned-batch", TaskIDs: []string{r.task}, Base: strings.Repeat("a", 40), TargetCommit: strings.Repeat("b", 40), Requirements: requirements}}}
	_, err := p.ReviewPlan(t.Context(), "plan-missing", plan, &proof)
	refusal(t, err, api.CodePolicyRequirementUnmet, http.StatusBadRequest, "", "batch planned-batch")
	stale := plan
	stale.PolicyRevision = revision - 1
	_, err = p.ReviewPlan(t.Context(), "plan-stale", stale, &proof)
	refusal(t, err, api.CodePolicyRevisionStale, http.StatusConflict, "")
	if _, found := r.batch(t, "planned-batch"); found {
		t.Fatal("a refused plan created its batch")
	}
	decision := r.decide(t)
	plan.Batches[0].RequirementDecisions = map[string]string{"PMQA": decision}
	testassert.NoErr(t, testassert.ErrOf(p.ReviewPlan(t.Context(), "plan-decided", plan, &proof)))

	if batch, _ := r.batch(t, "planned-batch"); batch.PolicyRevision != revision || batch.RequirementDecisions["PMQA"] != decision {
		t.Fatalf("planned batch: %+v", batch)
	}
	raw, err := p.ReviewProgress(t.Context(), r.task)
	testassert.False(t, err != nil || !strings.Contains(string(raw), `"batch_policies":{"planned-batch":{"policy_revision":`), "progress: %s %v", raw, err)

	extension := board.ReviewPlanExtension{PlanID: plan.PlanID, ExpectedRevision: 1, Author: "coordinator", Basis: "append", PolicyRevision: revision,
		Batch: &board.ReviewPlanBatch{BatchID: "appended-batch", PreviousBatchID: "planned-batch", TaskIDs: []string{r.task}, Base: strings.Repeat("b", 40), TargetCommit: strings.Repeat("c", 40), Requirements: requirements}}
	_, err = p.ReviewAction(t.Context(), "extend-missing", "extend-plan", extension, &proof)
	refusal(t, err, api.CodePolicyRequirementUnmet, http.StatusBadRequest, "", "batch appended-batch")
	extension.PolicyRevision = revision - 1
	_, err = p.ReviewAction(t.Context(), "extend-stale", "extend-plan", extension, &proof)
	refusal(t, err, api.CodePolicyRevisionStale, http.StatusConflict, "")
	if _, found := r.batch(t, "appended-batch"); found {
		t.Fatal("a refused extension created its batch")
	}
}

func TestNewBatchMarkingARequiredSecurityNAQuotesADecisionRecord(t *testing.T) {
	english(t)
	p := newFixture(t).project("host-a")
	revision := putPolicy(t, p, enforcedPolicy{mode: "main-develop", smallPMQA: "auto", largePM: "auto", security: "required"})
	r := newReviewer(t, p, "security-na", revision)
	requirements := map[string]string{"PMQA": "required", "Security": "N/A: no trust boundary changed"}
	_, err := r.prepare(t, "", r.request("run-missing", "batch-security", requirements, nil, revision))
	refusal(t, err, api.CodePolicyRequirementUnmet, http.StatusBadRequest, "", "requires Security for small tasks")
	if _, found := r.batch(t, "batch-security"); found || r.runExists(t, "run-missing") {
		t.Fatal("a refused batch was written")
	}
	decision := r.decide(t)
	testassert.NoErr(t, testassert.ErrOf(r.prepare(t, "", r.request("run-decided", "batch-security", requirements, map[string]string{"Security": decision}, revision))))

	if batch, _ := r.batch(t, "batch-security"); batch.PolicyRevision != revision || !reflect.DeepEqual(batch.RequirementDecisions, map[string]string{"Security": decision}) {
		t.Fatalf("batch record: %+v", batch)
	}
}

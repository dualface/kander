package review

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
)

type reviewChainFixture struct {
	remote.ProjectService
	task    api.Task
	review  board.HandoffReview
	results board.HandoffResults
}

func (f *reviewChainFixture) Show(context.Context, string) (api.Task, error) { return f.task, nil }
func (f *reviewChainFixture) TaskHandoff(context.Context, string) (api.TaskHandoffView, error) {
	return api.TaskHandoffView{Review: &f.review}, nil
}
func (f *reviewChainFixture) Document(context.Context, string, string) (api.Document, error) {
	data, err := json.Marshal(f.results)
	return api.Document{Text: string(data)}, err
}

func TestCumulativeReviewContext(t *testing.T) {
	o, h := strings.Repeat("a", 40), strings.Repeat("b", 40)
	ids := []string{"20261219-head-task", "20261219-tail-task"}
	f := &reviewChainFixture{task: api.Task{TaskID: ids[1], HandoffBase: o, Delivery: &api.DeliveryEvidence{Purpose: "baseline", Commit: h, Generation: 1}, Claim: &api.ClaimView{Generation: 1}}, review: board.HandoffReview{Head: ids[0], Tail: ids[1], Base: o, Size: "large"}, results: board.HandoffResults{Commit: h}}
	for i, id := range ids {
		digest := board.ReviewDigest([]byte(id))
		f.review.Cards = append(f.review.Cards, board.HandoffCard{TaskID: id, Digest: digest, Contract: map[string]string{board.SectionAcceptanceCriteria: "- [ ] check " + id}})
		f.results.Cards = append(f.results.Cards, board.HandoffAssessment{TaskID: id, Digest: digest, Verification: "checked", Risks: "none", Criteria: []board.HandoffCriterion{{Passed: i != 0, Evidence: "stage evidence"}}})
	}
	session := &remote.Session{Project: f}
	testassert.Eq(t, recordedSkipBaseline(session, f.task), o)
	store := &remoteReviewStore{session: session}
	opts := archiveOptions{tasks: ids[1:]}
	pin := reviewPinning{}
	args := []string{"/repo", o, h, "PMQA", "tail goal", "prior findings"}
	raw, err := json.Marshal(f.results)
	testassert.NoErr(t, err)
	_, err = f.review.CheckResults(raw, h, false)
	testassert.NoErr(t, err)
	_, err = f.review.CheckResults(raw, h, true)
	testassert.Err(t, err)
	_, err = opts.handoffArguments(store, args, &pin)
	testassert.Err(t, err)
	f.results.Cards[0].Criteria[0] = board.HandoffCriterion{Passed: true, Evidence: "initial failure resolved by tail"}
	got, err := opts.handoffArguments(store, args, &pin)
	testassert.NoErr(t, err)
	testassert.Eq(t, pin.scale, "large")
	testassert.Eq(t, got[4], string(f.review.Context()))
	testassert.Eq(t, got[5], args[5]+f.results.Context())
	testassert.Contains(t, got[5], "initial failure resolved by tail")
	f.results.Cards = f.results.Cards[1:]
	_, err = opts.handoffArguments(store, args, &pin)
	testassert.Err(t, err)
}

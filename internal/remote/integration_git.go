package remote

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/probe"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/statemachine/containment"
)

var IntegrationTargetTimeout = 10 * time.Second

func (s *Session) integrationTarget(ctx context.Context, dir, ref string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, IntegrationTargetTimeout)
	defer cancel()
	if !api.IntegrationTarget(ref) {
		return "", integrationFailure("remote.integration_input_required")
	}
	if err := s.transport().Verify(ctx, dir); err != nil {
		return "", err
	}
	if _, err := gitCommand(ctx, dir, "check-ref-format", ref); err != nil {
		return "", err
	}
	output, err := s.transport().ListRefs(ctx, dir, ref)
	if err != nil || output == "" {
		return "", err
	}
	commit, actual, ok := strings.Cut(output, "\t")
	if !ok || actual != ref || !api.CommitSHA(commit) {
		return "", integrationFailure("remote.git_ref_conflict")
	}
	return commit, nil
}

func (s *Session) integrationEdges(ctx context.Context, dir string, input api.IntegrationRequest) error {
	commits := map[string]bool{}
	for _, edge := range input.Edges {
		commits[edge.Ancestor], commits[edge.Descendant] = true, true
	}
	for commit := range commits {
		if commit == input.Commit {
			continue
		}
		if err := s.FetchCommit(ctx, dir, commit); err != nil {
			return err
		}
	}
	for _, edge := range input.Edges {
		if _, err := gitCommand(ctx, dir, "merge-base", "--is-ancestor", edge.Ancestor, edge.Descendant); err != nil {
			return errors.Join(err, integrationFailure("remote.integration_fast_forward_required"))
		}
	}
	return nil
}

func (s *Session) integrationContains(ctx context.Context, dir, source, target string) (bool, error) {
	if target == "" {
		return false, nil
	}
	if err := s.FetchCommit(ctx, dir, target); err != nil {
		return false, err
	}
	if source == target {
		return true, nil
	}

	return gitAncestor(ctx, dir, source, target)
}

func gitAncestor(ctx context.Context, dir, source, target string) (bool, error) {
	return gitAncestorEnv(ctx, dir, nil, source, target)
}

func gitAncestorEnv(ctx context.Context, dir string, extra []string, source, target string) (bool, error) {
	if !api.CommitSHA(source) || !api.CommitSHA(target) {
		return false, integrationFailure("remote.git_full_sha")
	}
	ctx, cancel := context.WithTimeout(ctx, GitCommandTimeout)
	defer cancel()
	result, err := probe.CaptureWithEnvDirLimit(ctx, "git", []string{"merge-base", "--is-ancestor", source, target}, append(append(process.Environ(), "GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never"), extra...), dir, 1<<20)
	if err != nil {
		return false, newGitTransportError(err)
	}
	if result.Overflow {
		return false, integrationFailure("remote.git_interrupted")
	}
	switch result.Code {
	case 0:
		return true, nil
	case 1:
		return false, nil
	default:
		return false, integrationFailure("remote.git_unverified")
	}
}

func (s *Session) integrationContainment(ctx context.Context, dir string, journal *ActionJournal, options IntegrationOptions, request *api.IntegrationRequest, carried *api.IntegrationRequest) (bool, error) {
	target := request.ExpectedTarget
	facts := containment.State{Deliver: options.Purpose == "deliver", Via: options.ViaCommit != ""}
	var replay *api.IntegrationReplay
	for {
		var err error
		switch containment.SelectRoute(facts, containment.Params{}) {
		case containment.RouteLegacy:
			request.AlreadyContained, err = s.integrationContains(ctx, dir, options.Commit, target)
			return false, err
		case containment.RouteCarrier:
			return s.viaContainment(ctx, dir, journal, options, request, carried)
		case containment.RouteCheckDirect:
			facts.Direct, err = ancestryAnswer(s.integrationContains(ctx, dir, options.Commit, target))
		case containment.RouteCheckForward:
			facts.Forward, err = ancestryAnswer(gitAncestor(ctx, dir, target, options.Commit))
		case containment.RouteCheckReplay:
			if s.tail != nil {
				facts.Replayed, err = ancestryAnswer(false, nil)
				continue
			}
			replay, err = s.reviewReplay(ctx, dir, request, target)
			facts.Replayed, err = ancestryAnswer(replay != nil, err)
		case containment.RouteContained:
			request.Containment, request.AlreadyContained = api.IntegrationContained, true
			return false, nil
		case containment.RouteForward:
			request.Containment = api.IntegrationFastForward
			return false, nil
		case containment.RouteReplay:
			request.Containment, request.AlreadyContained, request.Replay = api.IntegrationReplayed, true, replay
			return false, nil
		case containment.RouteMerge:
			return s.autoMerge(ctx, dir, journal, options, request, options.Commit, carried)
		default:
			return false, integrationFailure("remote.integration_input_required")
		}
		if err != nil {
			return false, err
		}
	}
}

func ancestryAnswer(found bool, err error) (containment.Answer, error) {
	if found {
		return containment.AnswerYes, err
	}
	return containment.AnswerNo, err
}

func (s *Session) viaContainment(ctx context.Context, dir string, journal *ActionJournal, options IntegrationOptions, request *api.IntegrationRequest, carried *api.IntegrationRequest) (bool, error) {
	via, target := options.ViaCommit, request.ExpectedTarget
	if err := s.FetchCommit(ctx, dir, target); err != nil {
		return false, err
	}

	if via != target {
		if err := s.FetchCommit(ctx, dir, via); err != nil {
			return false, errors.Join(err, s.transportFailure("integration_via_unavailable"))
		}
		if err := s.transport().Serves(ctx, dir, via); err != nil {
			return false, errors.Join(err, s.transportFailure("integration_via_unavailable"))
		}
	}
	var facts containment.State
	for {
		var err error
		switch containment.CarrierRoute(facts, containment.Params{}) {
		case containment.RouteCheckDirect:
			facts.Direct, err = ancestryAnswer(gitAncestor(ctx, dir, options.Commit, via))
		case containment.RouteCheckForward:
			facts.Forward, err = ancestryAnswer(gitAncestor(ctx, dir, target, via))
		case containment.RouteCheckKept:
			facts.Kept, err = ancestryAnswer(gitAncestor(ctx, dir, via, target))
		case containment.RouteForward:
			request.Containment, request.ViaCommit, request.AlreadyContained = api.IntegrationVia, via, via == target
			return false, nil
		case containment.RouteContained:
			request.Containment, request.ViaCommit, request.AlreadyContained, request.ViaSource = api.IntegrationVia, target, true, via
			return false, nil
		case containment.RouteMerge:
			return s.autoMerge(ctx, dir, journal, options, request, via, carried)
		default:
			return false, integrationFailure("remote.integration_via_invalid")
		}
		if err != nil {
			return false, err
		}
	}
}

func (s *Session) reviewReplay(ctx context.Context, dir string, request *api.IntegrationRequest, target string) (*api.IntegrationReplay, error) {
	var base string
	for _, member := range request.Members {
		if member.DeliveryCommit == "" {
			continue
		}
		span, err := s.Project.DispatchRange(ctx, member.TaskID)
		if err != nil {
			return nil, err
		}
		if span.Descendant != request.Commit || base != "" && base != span.Ancestor {
			return nil, nil
		}
		base = span.Ancestor
	}
	if !api.CommitSHA(base) {
		return nil, nil
	}
	if err := s.FetchCommit(ctx, dir, base); err != nil {
		return nil, err
	}
	return s.findReplay(ctx, dir, base, request.Commit, target)
}

func (s *Session) integrationMemberEdges(ctx context.Context, dir string, request api.IntegrationRequest, delivery string) ([]api.IntegrationEdge, error) {
	toReviewed := api.IntegrationEdge{Ancestor: delivery, Descendant: request.Commit}
	if request.Purpose != "deliver" {
		return []api.IntegrationEdge{toReviewed}, nil
	}
	final := request.FinalCommit()
	toFinal := api.IntegrationEdge{Ancestor: delivery, Descendant: final}
	if slices.Contains(request.Edges, toReviewed) || slices.Contains(request.Edges, toFinal) {
		return nil, nil
	}
	reviewed, err := gitAncestor(ctx, dir, delivery, request.Commit)
	if err != nil || reviewed {
		return []api.IntegrationEdge{toReviewed}, err
	}
	if final == request.Commit {
		return nil, integrationFailure("remote.integration_delivery_not_contained")
	}
	if err := s.FetchCommit(ctx, dir, final); err != nil {
		return nil, err
	}
	kept, err := gitAncestor(ctx, dir, delivery, final)
	if err != nil {
		return nil, err
	}
	if !kept {
		return nil, integrationFailure("remote.integration_delivery_not_contained")
	}
	return []api.IntegrationEdge{toFinal}, nil
}

func (s *Session) VerifyIntegration(ctx context.Context, dir string, value api.Integration) error {
	_, err := s.verifyIntegration(ctx, dir, value)
	return err
}

type WrapUpWitness struct {
	targetRef string
	head      string
	kept      []string
}

func (s *Session) verifyIntegration(ctx context.Context, dir string, value api.Integration) (WrapUpWitness, error) {
	if value.Phase != "integrated" || value.Status != api.ClaimReleased || value.Request.Purpose != "deliver" || value.ID != api.IntegrationID(value.Request.TargetRef) || !api.CommitSHA(value.Request.Commit) || !api.CommitSHA(value.ObservedTarget) {
		return WrapUpWitness{}, s.transportFailure("integration_recovery_required")
	}
	if err := s.fetchIntegrationSource(ctx, dir, value); err != nil {
		return WrapUpWitness{}, err
	}
	for _, member := range value.Request.Members {
		if member.DeliveryCommit != "" {
			if _, err := s.FetchDelivery(ctx, dir, member.TaskID, member.DeliveryCommit); err != nil {
				return WrapUpWitness{}, err
			}
		}
	}
	kept := []string{value.Request.ConfirmAncestor(), value.ObservedTarget}
	switch value.Request.EffectiveContainment() {
	case api.IntegrationVia:
		kept = append(kept, value.Request.ViaCommit)
	case api.IntegrationReplayed:
		replay := value.Request.Replay
		if replay == nil || replay.ReviewTarget != value.Request.Commit {
			return WrapUpWitness{}, s.transportFailure("integration_recovery_required")
		}
		if err := s.verifyReplay(ctx, dir, *replay); err != nil {
			return WrapUpWitness{}, err
		}
	}
	for _, commit := range kept {
		if err := s.FetchCommit(ctx, dir, commit); err != nil {
			return WrapUpWitness{}, err
		}
	}
	head, err := s.integrationTarget(ctx, dir, value.Request.TargetRef)
	if err != nil {
		return WrapUpWitness{}, err
	}
	if err := s.targetContains(ctx, dir, head, kept); err != nil {
		return WrapUpWitness{}, err
	}
	return WrapUpWitness{targetRef: value.Request.TargetRef, head: head, kept: kept}, nil
}

func (s *Session) targetContains(ctx context.Context, dir, head string, kept []string) error {
	for _, source := range kept {
		contained, err := s.integrationContains(ctx, dir, source, head)
		if err != nil {
			return err
		}
		if !contained {
			if head == "" {
				return s.transportFailure("integration_recovery_required")
			}
			return fmt.Errorf("git merge-base --is-ancestor %s %s: %w", source, head, s.transportFailure("integration_recovery_required"))
		}
	}
	return nil
}

func (s *Session) VerifyWrapUpIntegration(ctx context.Context, dir string, g board.DispatchIntegration) error {
	_, err := s.VerifyWrapUpIntegrationWitness(ctx, dir, g)
	return err
}

func (s *Session) VerifyWrapUpIntegrationWitness(ctx context.Context, dir string, g board.DispatchIntegration) (WrapUpWitness, error) {

	if missing := missingWrapUpReceiptFields(g); len(missing) != 0 {
		return WrapUpWitness{}, wrapUpEvidenceError("remote.wrap_up_receipt_fields_missing", strings.Join(missing, ", "), g.TargetRef)
	}
	if g.CWD != "project:"+s.Info.ID {
		return WrapUpWitness{}, wrapUpEvidenceError("remote.wrap_up_receipt_mismatch", "cwd=project:"+s.Info.ID, g.TargetRef)
	}
	value, err := s.Project.IntegrationExecution(ctx, g.IntegrationID, g.IntegrationExecution)
	if err != nil {
		return WrapUpWitness{}, err
	}
	if differences := wrapUpReceiptDifferences(g, value); len(differences) != 0 {
		return WrapUpWitness{}, wrapUpEvidenceError("remote.wrap_up_receipt_mismatch", strings.Join(differences, ", "), value.Request.TargetRef)
	}
	if g.ReviewTarget != g.SourceCommit || g.RebasedBase != "" {
		return WrapUpWitness{}, integrationFailure("remote.integration_members_changed")
	}
	witness, err := s.verifyIntegration(ctx, dir, value)
	if err != nil {
		return WrapUpWitness{}, err
	}
	if err := s.FetchCommit(ctx, dir, g.ReviewBase); err != nil {
		return WrapUpWitness{}, err
	}
	ancestor, err := gitAncestor(ctx, dir, g.ReviewBase, g.ReviewTarget)
	if err != nil {
		return WrapUpWitness{}, err
	}
	if !ancestor {
		return WrapUpWitness{}, fmt.Errorf("git merge-base --is-ancestor %s %s: %w", g.ReviewBase, g.ReviewTarget, integrationFailure("remote.integration_members_changed"))
	}
	return witness, nil
}

func (s *Session) RecheckWrapUpTarget(ctx context.Context, dir string, witness WrapUpWitness) error {
	if witness.head == "" {
		return s.transportFailure("integration_recovery_required")
	}
	head, err := s.integrationTarget(ctx, dir, witness.targetRef)
	if err != nil {
		return err
	}
	if head == witness.head {
		return nil
	}
	return s.targetContains(ctx, dir, head, witness.kept)
}

func missingWrapUpReceiptFields(g board.DispatchIntegration) []string {
	var missing []string
	if g.IntegrationID == "" {
		missing = append(missing, "integration_id")
	}
	if g.IntegrationExecution == "" {
		missing = append(missing, "integration_execution")
	}
	if g.IntegrationGeneration == 0 {
		missing = append(missing, "integration_generation")
	}
	return missing
}

func wrapUpReceiptDifferences(g board.DispatchIntegration, value api.Integration) []string {
	var differences []string
	for _, field := range []struct {
		name, evidence, receipt string
	}{
		{"integration_generation", strconv.FormatUint(g.IntegrationGeneration, 10), strconv.FormatUint(value.Generation, 10)},
		{"target_ref", g.TargetRef, value.Request.TargetRef},
		{"source_commit", g.SourceCommit, value.Request.Commit},
		{"target_commit", g.TargetCommit, value.ObservedTarget},
	} {
		if field.evidence != field.receipt {
			differences = append(differences, field.name+"="+field.receipt)
		}
	}
	return differences
}

func wrapUpEvidenceError(id, detail, targetRef string) error {
	if targetRef == "" {
		targetRef = "<target_ref>"
	}
	return &api.Error{Code: api.CodeEvidenceIncomplete, Message: config.Text(id, detail, targetRef)}
}

const (
	replayMaxCommits   = 256
	replayMaxChain     = 4096
	replayPatchMaxSize = 32 << 20
)

var patchHunk = regexp.MustCompile(`(?m)^@@ -[0-9]+(,[0-9]+)? \+[0-9]+(,[0-9]+)? @@`)

var patchIndex = regexp.MustCompile(`(?m)^index [0-9a-f]+\.\.[0-9a-f]+(?: [0-7]+)?\n`)

func NormalizePatch(patch string) string {
	return patchHunk.ReplaceAllString(patchIndex.ReplaceAllString(patch, ""), "@@ -x${1} +x${2} @@")
}

func commitPatch(ctx context.Context, dir, commit string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	env := append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never")
	args := []string{"diff", "--no-ext-diff", "--no-textconv", "--no-color", "--binary", "--full-index", "--no-renames", commit + "^1", commit, "--"}
	result, err := probe.CaptureWithEnvDirLimit(ctx, "git", args, env, dir, replayPatchMaxSize)
	if err != nil {
		return "", newGitTransportError(err)
	}
	if result.Code != 0 || result.Overflow {
		return "", integrationFailure("remote.git_unverified")
	}
	return NormalizePatch(result.Stdout), nil
}

func reviewCommits(ctx context.Context, dir, base, target string) ([]string, bool, error) {
	merges, err := gitCommand(ctx, dir, "rev-list", "--merges", "--max-count=1", base+".."+target)
	if err != nil || merges != "" {
		return nil, false, err
	}
	return revList(ctx, dir, base+".."+target, false)
}

func revList(ctx context.Context, dir, rng string, firstParent bool) ([]string, bool, error) {
	args := []string{"rev-list", "--reverse"}
	if firstParent {
		args = append(args, "--first-parent")
	}
	output, err := gitCommand(ctx, dir, append(args, "--max-count=4097", rng)...)
	if err != nil {
		return nil, false, err
	}
	commits := strings.Fields(output)
	return commits, len(commits) > 0 && len(commits) <= replayMaxChain, nil
}

func patchesEqual(ctx context.Context, dir string, reviewed, replayed []string) (bool, error) {
	if len(reviewed) != len(replayed) {
		return false, nil
	}
	for i := range reviewed {
		want, err := commitPatch(ctx, dir, reviewed[i])
		if err != nil {
			return false, err
		}
		got, err := commitPatch(ctx, dir, replayed[i])
		if err != nil {
			return false, err
		}
		if want != got {
			return false, nil
		}
	}
	return true, nil
}

func (s *Session) findReplay(ctx context.Context, dir, base, commit, target string) (*api.IntegrationReplay, error) {
	reviewed, ok, err := reviewCommits(ctx, dir, base, commit)
	if err != nil {
		return nil, err
	}

	if !s.evalReplayRangeOk(ok, len(reviewed) > 0, len(reviewed) <= replayMaxCommits, true) {
		return nil, nil
	}
	listing, err := gitCommand(ctx, dir, "rev-list", "--reverse", "--parents", "--max-count="+strconv.Itoa(replayMaxChain+1), base+".."+target)
	if err != nil {
		return nil, err
	}
	var candidates []string
	parent := map[string]string{}
	children := map[string][]string{}
	chainWithinMax := true
	for line := range strings.SplitSeq(listing, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if len(candidates) == replayMaxChain {
			chainWithinMax = false
			break
		}
		candidates = append(candidates, fields[0])
		if len(fields) == 2 {
			parent[fields[0]] = fields[1]
			children[fields[1]] = append(children[fields[1]], fields[0])
		}
	}
	if !s.evalReplayRangeOk(ok, len(reviewed) > 0, len(reviewed) <= replayMaxCommits, chainWithinMax) {
		return nil, nil
	}
	patches := map[string]string{}
	patch := func(c string) (string, error) {
		if value, found := patches[c]; found {
			return value, nil
		}
		value, err := commitPatch(ctx, dir, c)
		patches[c] = value
		return value, err
	}
	run := replayRuns{reviewed: reviewed, children: children, patch: patch, memo: map[runKey]string{}}
	for _, start := range candidates {
		if parent[start] == "" {
			continue
		}
		last, err := run.from(start, 0)
		if err != nil {
			return nil, err
		}
		if last != "" {
			return &api.IntegrationReplay{ReviewBase: base, ReviewTarget: commit, ReplayBase: parent[start], ReplayTarget: last}, nil
		}
	}
	return nil, nil
}

type runKey struct {
	commit string
	index  int
}

type replayRuns struct {
	reviewed []string
	children map[string][]string
	patch    func(string) (string, error)
	memo     map[runKey]string
}

func (r replayRuns) from(commit string, index int) (string, error) {
	key := runKey{commit, index}
	if last, seen := r.memo[key]; seen {
		return last, nil
	}
	r.memo[key] = ""
	want, err := r.patch(r.reviewed[index])
	if err != nil {
		return "", err
	}
	got, err := r.patch(commit)
	if err != nil || got != want {
		return "", err
	}
	if index == len(r.reviewed)-1 {
		r.memo[key] = commit
		return commit, nil
	}
	for _, child := range r.children[commit] {
		last, err := r.from(child, index+1)
		if err != nil {
			return "", err
		}
		if last != "" {
			r.memo[key] = last
			return last, nil
		}
	}
	return "", nil
}

func (s *Session) verifyReplay(ctx context.Context, dir string, replay api.IntegrationReplay) error {
	for _, commit := range []string{replay.ReviewBase, replay.ReviewTarget, replay.ReplayBase, replay.ReplayTarget} {
		if err := s.FetchCommit(ctx, dir, commit); err != nil {
			return err
		}
	}
	reviewed, ok, err := reviewCommits(ctx, dir, replay.ReviewBase, replay.ReviewTarget)
	if err != nil {
		return err
	}
	replayed, replayOK, err := revList(ctx, dir, replay.ReplayBase+".."+replay.ReplayTarget, true)
	if err != nil {
		return err
	}

	if !s.evalVerifyReplayOk(ok, replayOK, len(reviewed) <= replayMaxCommits, true) {
		return s.transportFailure("integration_recovery_required")
	}
	equal, err := patchesEqual(ctx, dir, reviewed, replayed)
	if err != nil {
		return err
	}
	if !s.evalVerifyReplayOk(ok, replayOK, len(reviewed) <= replayMaxCommits, equal) {
		return s.transportFailure("integration_recovery_required")
	}
	return nil
}

package remote

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	checks "github.com/dualface/kander/v2/internal/statemachine/clientpublicationchecks"
	route "github.com/dualface/kander/v2/internal/statemachine/clientpublicationroute"
)

func (s *Session) publicationPayload(operation string, value any) (json.RawMessage, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	normalized, err := decodeJSONUseNumber[any](raw)
	if err != nil {
		return nil, err
	}
	if object, ok := normalized.(map[string]any); ok {
		if operation == "review-prepare" {
			if input, ok := object["input"].(map[string]any); ok {
				input["cwd"] = "project:" + s.Info.ID
			}
		}
		if operation == "review-plan" {
			object["cwd"] = "project:" + s.Info.ID
		}
		if strings.HasPrefix(operation, "review-close:") {
			if evidence, ok := object["evidence"].(map[string]any); ok {
				evidence["cwd"] = "project:" + s.Info.ID
			}
		}
	}
	return json.Marshal(normalized)
}

type ConfirmationPending struct{ Cause *api.Error }

func (e *ConfirmationPending) Error() string { return e.Cause.Error() }

func (e *ConfirmationPending) Unwrap() error { return e.Cause }

func (s *Session) ReviewAuthority(ctx context.Context, operation string, payload any, tasks []string) (*client.Claim, error) {
	proof, _, err := s.reviewAuthority(ctx, operation, operation, payload, tasks, "")
	return proof, err
}

func (s *Session) PrepareReviewAuthority(ctx context.Context, request api.ReviewPrepare, tasks []string, recorded string) (*client.Claim, error) {
	proof, _, err := s.reviewAuthority(ctx, "review-prepare", "review-prepare", request, tasks, recorded)
	return proof, err
}

func (s *Session) reviewAuthority(ctx context.Context, operation, replay string, payload any, tasks []string, recorded string) (*client.Claim, bool, error) {
	raw, err := s.publicationPayload(operation, payload)
	if err != nil {
		return nil, false, err
	}
	var members []api.PublicationMember
	var shown map[string]api.Task
	read := false
	flow := newPublicationFlow()
	if len(tasks) == 1 {

		members, shown, err = s.liveReviewMembers(ctx, tasks)
		switch {
		case api.IsCode(err, api.CodeLeaseInvalid):

		case err != nil:
			return nil, false, err
		default:
			read = true
			if len(members) == 1 {
				proof, joint, err := s.singleMemberAuthority(&flow, operation, tasks, members, shown)
				if err != nil || !joint {
					return proof, false, err
				}
			}
		}
	}
	saved, publication, err := s.completedReviewPublication(ctx, operation, replay, raw, recorded)
	if err != nil {
		return nil, false, err
	}
	if saved != nil {

		if len(publication.Members) == 1 {
			if proof, direct, err := s.replayRoute(ctx, &flow, operation, tasks, publication.Members[0].TaskID); err != nil || direct {
				return proof, false, err
			}
		}
		if err := flow.advance(route.Replay{}); err != nil {
			return nil, false, err
		}
		return saved, true, nil
	}
	if !read {
		if members, shown, err = s.liveReviewMembers(ctx, tasks); err != nil {
			return nil, false, err
		}
	}
	if operation == "review-abandon" && len(members) > 1 {
		if err := s.requireAbandonCaller(members, shown); err != nil {
			return nil, false, err
		}
	}
	if len(members) <= 1 && flow.state.Phase != route.PhaseEligible {
		proof, joint, err := s.singleMemberAuthority(&flow, operation, tasks, members, shown)
		if err != nil || !joint {
			return proof, false, err
		}
	}
	proof, err := s.coordinatorAuthority(ctx, operation, members, shown)
	if err != nil {
		return nil, false, err
	}
	if err := flow.advance(route.Choose{Coordinator: proof != nil}); err != nil {
		return nil, false, err
	}
	if flow.state.Phase == route.PhaseCoordinator {
		return proof, false, nil
	}
	if err := flow.advance(route.Freeze{}); err != nil {
		return nil, false, err
	}
	raw, err = s.freezePublicationMaterial(operation, raw, members)
	if err != nil {
		return nil, false, err
	}
	id, err := publicationID(operation, raw, members)
	if err != nil {
		return nil, false, err
	}
	if err := flow.advance(route.Record{}); err != nil {
		return nil, false, err
	}
	if _, err := s.publicationHistory(operation, replay, raw, id); err != nil {
		return nil, false, err
	}
	prepared, err := s.Project.PreparePublication(ctx, api.PublicationPrepare{ID: id, Operation: operation, Payload: raw, Members: members})
	if err != nil {
		return nil, false, err
	}
	if err := flow.advance(route.Prepare{Published: prepared.Status == "published"}); err != nil {
		return nil, false, err
	}
	if flow.state.Phase == route.PhaseReplayed {
		return &client.Claim{PublicationID: id, PublicationPayload: raw}, true, nil
	}
	var pending []string
	for _, member := range members {
		credential, found, err := s.Credential(member.TaskID)
		if err != nil {
			return nil, false, err
		}
		current, err := publicationHolder(found, credential, member)
		if err != nil {
			return nil, false, err
		}
		approved, err := publicationApproval(prepared, member)
		if err != nil {
			return nil, false, err
		}
		action, err := publicationDecision(checks.Confirmation{Current: current, Approved: approved})
		if err != nil {
			return nil, false, err
		}
		if err := flow.advance(route.Member{Pending: action == checks.ResultAsk}); err != nil {
			return nil, false, err
		}
		switch action {
		case checks.ResultConfirm:
			prepared, err = s.Project.ConfirmPublication(ctx, id, api.PublicationApproval{TaskID: member.TaskID, Digest: prepared.Digest, Revision: member.Revision, Generation: member.Generation}, *credential.Claim())
			if err != nil {
				return nil, false, err
			}
		case checks.ResultAsk:
			if err := s.requestConfirmation(ctx, id, member); err != nil {
				return nil, false, err
			}
			pending = append(pending, member.TaskID)
		case checks.ResultSkip:
		default:
			return nil, false, publicationConflict()
		}
	}
	if !route.CanSubmit(flow.state, route.Params{}) {
		return nil, false, &ConfirmationPending{Cause: &api.Error{Code: api.CodeEvidenceIncomplete, Message: config.Text("remote.review_confirmation_pending", id, strings.Join(pending, ", "))}}
	}
	return &client.Claim{PublicationID: id, PublicationPayload: raw}, false, nil
}

func (s *Session) requestConfirmation(ctx context.Context, id string, member api.PublicationMember) error {
	requests, err := s.Project.Requests(ctx, member.TaskID)
	if err != nil {
		return err
	}
	for _, request := range requests {
		duplicate, err := publicationDecision(checks.Duplicate{
			Review: request.Kind == api.RequestReview, SameGeneration: request.TargetGeneration == member.Generation,
			Superseded: request.Status == api.RequestSuperseded, NamesPublication: strings.Contains(request.Message, id),
		})
		if err != nil {
			return err
		}
		if duplicate == checks.ResultAllow {
			return nil
		}
	}
	message := config.Text("remote.publication_confirmation_request", id, member.TaskID)
	key := sha256.Sum256([]byte(id + "\x00" + member.TaskID + "\x00" + message))
	_, err = s.Project.CreateRequest(ctx, "approval-"+hex.EncodeToString(key[:]), member.TaskID, api.NewCollabRequest{Kind: api.RequestReview, TargetGeneration: member.Generation, Message: message})
	return err
}

func publicationID(operation string, raw json.RawMessage, members []api.PublicationMember) (string, error) {
	identity, err := json.Marshal(struct {
		Operation string
		Payload   json.RawMessage
		Members   []api.PublicationMember
	}{operation, raw, members})
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(identity)
	return "review-" + hex.EncodeToString(digest[:]), nil
}

func (s *Session) replayRoute(ctx context.Context, flow *publicationFlow, operation string, tasks []string, member string) (proof *client.Claim, direct bool, err error) {
	members, shown, err := s.liveReviewMembers(ctx, tasks)
	released := api.IsCode(err, api.CodeLeaseInvalid)
	if err != nil && !released {
		return nil, false, err
	}
	decision, err := publicationDecision(checks.Recheck{Released: released, Single: len(members) == 1, SameMember: len(members) == 1 && members[0].TaskID == member})
	if err != nil || decision != checks.ResultAllow {
		return nil, false, err
	}
	proof, joint, err := s.singleMemberAuthority(flow, operation, tasks, members, shown)
	return proof, !joint, err
}

func (s *Session) liveReviewMembers(ctx context.Context, tasks []string) ([]api.PublicationMember, map[string]api.Task, error) {
	members := make([]api.PublicationMember, 0, len(tasks))
	shown := make(map[string]api.Task, len(tasks))
	for _, id := range slices.Sorted(slices.Values(tasks)) {
		task, err := s.Project.Show(ctx, id)
		if err != nil {
			return nil, nil, err
		}
		decision, err := publicationDecision(checks.Live{
			Active: task.State == "working" || task.State == "review", Standing: task.Claim != nil && api.ClaimStands(task.Claim.Status),
		})
		if err != nil {
			return nil, nil, err
		}
		if decision == checks.ResultSkip {
			continue
		}
		if decision != checks.ResultAllow {
			return nil, nil, &api.Error{Code: api.CodeLeaseInvalid, Message: "review member has no live execution: " + id}
		}
		members = append(members, api.PublicationMember{TaskID: id, Revision: task.Revision, Generation: task.Claim.Generation})
		shown[id] = task
	}
	return members, shown, nil
}

func (s *Session) singleMemberAuthority(flow *publicationFlow, operation string, tasks []string, members []api.PublicationMember, shown map[string]api.Task) (proof *client.Claim, joint bool, err error) {
	ids := tasks
	if len(tasks) > 1 {
		ids = make([]string, len(members))
		for i, member := range members {
			ids[i] = member.TaskID
		}
	}
	proof, err = s.ClaimsFor(ids)
	if err != nil {
		return nil, false, err
	}
	if len(members) == 0 {
		if err := flow.advance(route.Single{Direct: true}); err != nil {
			return nil, false, err
		}
		return proof, false, nil
	}
	member := members[0]
	var held uint64
	if proof != nil {
		held = proof.Members[member.TaskID].Generation
	}
	facts := route.Single{Direct: held == member.Generation, Stale: held != 0 && held != member.Generation, Disposition: operation == "review-disposition"}

	if !facts.Direct && !facts.Disposition {
		facts.Coordinator, err = s.coordinatesTask(shown[member.TaskID])
		if err != nil {
			return nil, false, err
		}
	}
	if err := flow.advance(facts); err != nil {
		return nil, false, err
	}
	switch flow.state.Phase {
	case route.PhaseDirect:
		return proof, false, nil
	case route.PhaseEligible:
		return nil, true, nil
	}
	claim := shown[member.TaskID].Claim
	return nil, false, &api.Error{Code: api.CodeHeldByOther, Message: config.Text("remote.review_member_held_by_other", member.TaskID, claim.ExecutionID, claim.Owner, claim.Generation)}
}

func (s *Session) requireAbandonCaller(members []api.PublicationMember, shown map[string]api.Task) error {
	for _, member := range members {
		credential, found, err := s.Credential(member.TaskID)
		if err != nil {
			return err
		}
		held, err := publicationHolder(found, credential, member)
		if err != nil {
			return err
		}
		var coordinator bool
		if !held {
			coordinator, err = s.coordinatesTask(shown[member.TaskID])
			if err != nil {
				return err
			}
		}
		decision, err := publicationDecision(checks.Abandon{Holder: held, Coordinator: coordinator})
		if err != nil {
			return err
		}
		if decision == checks.ResultAllow {
			return nil
		}
	}
	first := shown[members[0].TaskID].Claim
	return &api.Error{Code: api.CodeHeldByOther, Message: config.Text("remote.review_member_held_by_other", members[0].TaskID, first.ExecutionID, first.Owner, first.Generation)}
}

func (s *Session) coordinatesTask(task api.Task) (bool, error) {
	group := board.TaskGroupFrom(task.Text)
	if group == "" {
		return false, nil
	}
	credential, found, err := s.CoordinatorCredential(group)
	if err != nil {
		return false, err
	}
	return found && !credential.Lost && credential.ResourceKind == "group", nil
}

func (s *Session) ConfirmReviewPublication(ctx context.Context, id, task string) (api.Publication, error) {
	prepared, err := s.Project.Publication(ctx, id)
	if err != nil {
		return api.Publication{}, err
	}
	credential, found, err := s.Credential(task)
	if err != nil {
		return api.Publication{}, err
	}
	index := slices.IndexFunc(prepared.Members, func(member api.PublicationMember) bool { return member.TaskID == task })
	decision, err := publicationDecision(checks.ConfirmTarget{Available: found && !credential.Lost, Member: index >= 0})
	if err != nil {
		return api.Publication{}, err
	}
	switch decision {
	case checks.ResultDeny:
		return api.Publication{}, &api.Error{Code: api.CodeHeldByOther, Message: "this process does not hold the publication member"}
	case checks.ResultConfirm:
		member := prepared.Members[index]
		return s.Project.ConfirmPublication(ctx, id, api.PublicationApproval{TaskID: task, Digest: prepared.Digest, Revision: member.Revision, Generation: member.Generation}, *credential.Claim())
	}
	return api.Publication{}, &api.Error{Code: api.CodeInvalidRequest, Message: "task is not a publication member"}
}

const publicationHistoryLimit = 256

func publicationConflict() error { return errors.New(config.Text("remote.review_material_conflict")) }

type publicationFlow struct{ state route.State }

func newPublicationFlow() publicationFlow {
	return publicationFlow{state: route.Initial(route.Params{})}
}

func (f *publicationFlow) advance(event route.Event) error {
	next, ok := route.Step(f.state, event, route.Params{})
	if !ok {
		return publicationConflict()
	}
	f.state = next
	return nil
}

func publicationDecision(event checks.Event) (checks.Result, error) {
	params := checks.Params{Limit: publicationHistoryLimit}
	state, ok := checks.Step(checks.Initial(params), event, params)
	if !ok {
		return checks.ResultDeny, publicationConflict()
	}
	return state.Result, nil
}

func publicationHolder(found bool, c Credential, member api.PublicationMember) (bool, error) {
	result, err := publicationDecision(checks.Holder{Found: found, Lost: c.Lost, SameGeneration: c.Generation == member.Generation})
	return result == checks.ResultAllow, err
}

func publicationApproval(publication api.Publication, member api.PublicationMember) (bool, error) {
	a, found := publication.Approvals[member.TaskID]
	result, err := publicationDecision(checks.Approval{Found: found, SameDigest: a.Digest == publication.Digest, SameRevision: a.Revision == member.Revision, SameGeneration: a.Generation == member.Generation})
	return result == checks.ResultAllow, err
}

func verificationIdentity(operation string, raw json.RawMessage) (json.RawMessage, error) {
	return materialIdentity(operation, raw, false)
}

func replayIdentity(operation string, raw json.RawMessage) (json.RawMessage, error) {
	return materialIdentity(operation, raw, operation == "review-prepare")
}

func materialIdentity(operation string, raw json.RawMessage, dropVersion bool) (json.RawMessage, error) {
	value, err := decodeJSONUseNumber[any](raw)
	if err != nil {
		return nil, err
	}
	if object, ok := value.(map[string]any); ok {
		field := ""
		if strings.HasPrefix(operation, "review-close:") {
			field = "evidence"
		}
		if operation == "review-resolve-batch" {
			field = "git"
		}
		if nested, ok := object[field].(map[string]any); ok {
			delete(nested, "verified_at")
		}
		switch operation {
		case "review-plan":
			if batches, ok := object["batches"].([]any); ok {
				for _, item := range batches {
					if batch, ok := item.(map[string]any); ok {
						delete(batch, "delivery_stats")
					}
				}
			}
		case "review-extend-plan":
			if batch, ok := object["batch"].(map[string]any); ok {
				delete(batch, "delivery_stats")
			}
		}
		if dropVersion {
			delete(object, "version")
		}
	}
	return json.Marshal(value)
}

func withVersion(raw json.RawMessage, version string) (json.RawMessage, error) {
	object, err := decodeJSONUseNumber[map[string]any](raw)
	if err != nil {
		return nil, err
	}
	object["version"] = version
	return json.Marshal(object)
}

func (s *Session) freezePublicationMaterial(operation string, raw json.RawMessage, members []api.PublicationMember) (json.RawMessage, error) {
	logical, err := verificationIdentity(operation, raw)
	if err != nil {
		return nil, err
	}
	identity, err := json.Marshal(struct {
		Operation string
		Payload   json.RawMessage
		Members   []api.PublicationMember
	}{operation, logical, members})
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(identity)
	root, err := s.LocalDataRoot()
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(root, "review-material")
	if err := fs.EnsurePrivateDirectory(s.Home, dir, true); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, hex.EncodeToString(sum[:])+".json")
	var frozen json.RawMessage
	err = withExclusiveLock(s.Home, path+".lock", func() error {
		previous, found, err := fs.ReadRegularFileIfExists(s.Home, path)
		if err != nil {
			return err
		}
		same := false
		if found {
			old, err := verificationIdentity(operation, previous)
			same = err == nil && bytes.Equal(old, logical)
		}
		decision, err := publicationDecision(checks.Material{Locked: true, Found: found, Same: same})
		if err != nil {
			return err
		}
		switch decision {
		case checks.ResultReuse:
			frozen = json.RawMessage(previous)
			return nil
		case checks.ResultFreeze:
		default:
			return publicationConflict()
		}
		if err := fs.WriteTextAtomic(s.Home, path, string(raw), false); err != nil {
			return err
		}
		frozen = raw
		return nil
	})
	return frozen, err
}

const readOnlyClientID = "readonly-session"

func OpenReadOnly(ctx context.Context, cfg *config.Config, dir string) (*Session, error) {
	if cfg == nil || cfg.Project.Name == "" {
		return nil, ErrNotConfigured
	}
	c, err := client.New(config.ServerURL(cfg), readOnlyClientID)
	if err != nil {
		return nil, err
	}
	if _, err := c.CheckCompatible(ctx); err != nil {
		return nil, unreachableWithSources(err, cfg, dir)
	}
	info, err := c.ProjectByName(ctx, cfg.Project.Name)
	if err != nil {
		return nil, unreachableWithSources(err, cfg, dir)
	}
	var binding string
	if api.IsLocalRemote(info.Remote) {
		home, err := Home()
		if err != nil {
			return nil, err
		}
		repository, err := ResolveRepositoryBinding(ctx, home, dir, true)
		if err != nil && !errors.Is(err, ErrUnsafeOrigin) {
			return nil, err
		}
		binding = repository.Local
	} else {
		binding, err = ResolveGitRemote(ctx, dir)
		if err != nil {
			return nil, err
		}
	}
	if binding != "" && info.Remote != "" && info.Remote != binding {
		return nil, bindingMismatchError(info)
	}
	return &Session{ServerURL: config.ServerURL(cfg), Client: c, Project: c.Project(info.ID), Info: info}, nil
}

func MemberConfirmed(publication api.Publication, member api.PublicationMember) bool {
	approved, err := publicationApproval(publication, member)
	return err == nil && approved
}

func UnconfirmedMembers(publication api.Publication) []string {
	pending := []string{}
	for _, member := range publication.Members {
		if !MemberConfirmed(publication, member) {
			pending = append(pending, member.TaskID)
		}
	}
	slices.Sort(pending)
	return pending
}

func (s *Session) MemberStale(ctx context.Context, member api.PublicationMember) (bool, error) {
	task, err := s.Project.Show(ctx, member.TaskID)
	if err != nil {
		return false, err
	}
	decision, err := publicationDecision(checks.Current{
		Standing:     task.Claim != nil && api.ClaimStands(task.Claim.Status),
		SameRevision: task.Revision == member.Revision, SameGeneration: task.Claim != nil && task.Claim.Generation == member.Generation,
	})
	return decision != checks.ResultAllow, err
}

func (s *Session) historyPath(replay string, logical json.RawMessage) (string, error) {
	data, err := json.Marshal(struct {
		Operation string
		Material  json.RawMessage
	}{replay, logical})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(data)
	root, err := s.LocalDataRoot()
	if err != nil {
		return "", err
	}
	dir := filepath.Join(root, "review-operations")
	if err := fs.EnsurePrivateDirectory(s.Home, dir, true); err != nil {
		return "", err
	}
	return filepath.Join(dir, hex.EncodeToString(sum[:])+".json"), nil
}

func (s *Session) publicationHistory(operation, replay string, raw json.RawMessage, add string) (ids []string, err error) {
	logical, err := replayIdentity(operation, raw)
	if err != nil {
		return nil, err
	}
	path, err := s.historyPath(replay, logical)
	if err != nil {
		return nil, err
	}
	return s.lockedPublicationHistory(path, add)
}

func (s *Session) lockedPublicationHistory(path, add string) ([]string, error) {
	var ids []string
	err := withExclusiveLock(s.Home, path+".lock", func() error {
		previous, found, err := fs.ReadRegularFileIfExists(s.Home, path)
		if err != nil {
			return err
		}
		valid := !found || json.Unmarshal(previous, &ids) == nil
		decision, err := publicationDecision(checks.History{
			Count: uint64(len(ids)), Locked: true, Valid: valid, Add: add != "", Present: slices.Contains(ids, add),
		})
		if err != nil {
			return err
		}
		switch decision {
		case checks.ResultReuse:
			return nil
		case checks.ResultAppend:
			ids = append(ids, add)
			return writeJSON(s.Home, path, ids)
		default:
			return publicationConflict()
		}
	})
	if err != nil {
		return nil, err
	}
	return ids, nil
}

func (s *Session) legacyPrepareHistory(replay string, raw json.RawMessage, recorded string) ([]string, error) {
	legacy, err := withVersion(raw, recorded)
	if err != nil {
		return nil, err
	}
	logical, err := verificationIdentity("review-prepare", legacy)
	if err != nil {
		return nil, err
	}
	path, err := s.historyPath(replay, logical)
	if err != nil {
		return nil, err
	}
	return s.lockedPublicationHistory(path, "")
}

func (s *Session) completedReviewPublication(ctx context.Context, operation, replay string, raw json.RawMessage, recorded string) (*client.Claim, api.Publication, error) {
	logical, err := replayIdentity(operation, raw)
	if err != nil {
		return nil, api.Publication{}, err
	}
	ids, err := s.publicationHistory(operation, replay, raw, "")
	if err != nil {
		return nil, api.Publication{}, err
	}
	proof, publication, err := s.publishedAmong(ctx, operation, ids, logical)
	if err != nil {
		return nil, api.Publication{}, err
	}
	lookup, err := publicationDecision(checks.Legacy{Hit: proof != nil, Prepare: operation == "review-prepare", Recorded: recorded != ""})
	if err != nil {
		return nil, api.Publication{}, err
	}
	if lookup != checks.ResultAllow {
		return proof, publication, nil
	}
	ids, err = s.legacyPrepareHistory(replay, raw, recorded)
	if err != nil {
		return nil, api.Publication{}, err
	}
	proof, publication, err = s.publishedAmong(ctx, operation, ids, logical)
	if err != nil || proof == nil {
		return nil, api.Publication{}, err
	}

	if _, err := s.publicationHistory(operation, replay, raw, proof.PublicationID); err != nil {
		return nil, api.Publication{}, err
	}
	return proof, publication, nil
}

func (s *Session) publishedAmong(ctx context.Context, operation string, ids []string, logical json.RawMessage) (*client.Claim, api.Publication, error) {
	for _, id := range slices.Backward(ids) {
		publication, err := s.Project.Publication(ctx, id)
		if api.IsCode(err, api.CodeNotFound) {
			continue
		}
		if err != nil {
			return nil, api.Publication{}, err
		}
		material, materialErr := replayIdentity(operation, publication.Payload)
		decision, err := publicationDecision(checks.Candidate{
			SameOperation: publication.Operation == operation, SameMaterial: materialErr == nil && bytes.Equal(material, logical), Published: publication.Status == "published",
		})
		if err != nil {
			return nil, api.Publication{}, err
		}
		switch decision {
		case checks.ResultSkip:
			continue
		case checks.ResultReplay:
			return &client.Claim{PublicationID: id, PublicationPayload: publication.Payload}, publication, nil
		default:
			return nil, api.Publication{}, publicationConflict()
		}
	}
	return nil, api.Publication{}, nil
}

func (s *Session) AggregateReview(ctx context.Context, batch string) (json.RawMessage, error) {
	raw, err := s.Project.ReviewBatchView(ctx, batch)
	if err != nil {
		return nil, err
	}
	var current board.ReviewBatchView
	if err := json.Unmarshal(raw, &current); err != nil {
		return nil, err
	}
	viewHash := board.ReviewViewDigest(current)
	operation := "review-aggregate:" + batch
	proof, reused, err := s.reviewAuthority(ctx, operation, operation+"@view:"+viewHash, batch, current.Batch.TaskIDs, "")
	if err != nil {
		return nil, err
	}
	out, err := s.Project.ReviewAggregate(ctx, client.NewKey(), batch, proof)
	if err != nil || !reused {
		return out, err
	}
	var saved board.ReviewBatchView
	if err := json.Unmarshal(out, &saved); err != nil {
		return nil, err
	}
	if board.ReviewViewDigest(saved) != viewHash {
		return nil, errors.New(config.Text("remote.review_aggregate_stale", batch))
	}
	return out, nil
}

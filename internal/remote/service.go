package remote

import (
	"context"
	"encoding/json"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
)

type ProjectService interface {
	FinishHandoff(context.Context, string, string, api.HandoffFinishRequest) (api.HandoffFinish, error)
	TaskHandoff(context.Context, string) (api.TaskHandoffView, error)
	CommitHandoff(context.Context, string, string, api.HandoffCommitRequest, client.Claim) (api.HandoffCommitResult, error)
	ConfirmHandoffStopWriteWithToken(context.Context, string, string, api.HandoffStopWriteRequest, string) (api.HandoffStopWriteResult, error)
	Policy(context.Context) (api.ProjectPolicy, error)
	PutPolicy(context.Context, string, api.PolicyWrite) (api.ProjectPolicy, error)
	IssueResult(context.Context, api.IssueResultQuery) (api.IssueResultState, error)
	SaveIssueResult(context.Context, string, api.IssueResultWrite) (api.IssueResultState, error)
	Integration(context.Context, string) (api.Integration, error)
	TaskIntegration(context.Context, string) (api.Integration, error)
	TaskEvidenceCleanup(context.Context, string) (api.EvidenceCleanup, error)
	GroupEvidenceCleanup(context.Context, string) (api.EvidenceCleanup, error)
	IntegrationExecution(context.Context, string, string) (api.Integration, error)
	IntegrationObservation(context.Context, string) (api.IntegrationObservation, error)
	ClaimIntegration(context.Context, string, api.IntegrationRequest, client.Claim) (api.IntegrationGrant, error)
	IntegrationAction(context.Context, string, string, api.IntegrationCommand, client.Claim) (api.Integration, error)
	RenewIntegration(context.Context, string, client.Claim) (api.Renewal, error)
	ExecutionRecord(context.Context, string) (board.ExecutionRecord, error)
	Handoff(context.Context, string, string, api.ClaimRequest, client.Claim) (api.ClaimGrant, error)
	ExecutionState(context.Context, string, client.Claim) (api.ExecutionState, error)
	PublishDelivery(context.Context, string, api.DeliveryEvidence, client.Claim) (api.DeliveryEvidence, error)
	Delivery(context.Context, string, string) (api.DeliveryEvidence, error)
	Dispatch(context.Context, string, string) (board.Dispatch, error)
	DispatchAction(context.Context, string, string, string, api.DispatchCommand, client.Claim) (board.Dispatch, error)
	DispatchRange(context.Context, string) (board.ReviewGitEdge, error)
	ValidateDispatch(context.Context, string, string) error
	ObserveGroup(context.Context, string, string, api.AgentObservation, client.Claim) (api.Renewal, error)
	ReleaseGroup(context.Context, string, string, api.GroupRelease, client.Claim) (api.Renewal, error)
	Group(context.Context, string) (api.GroupView, error)
	ClaimGroup(context.Context, string, string, api.GroupClaim, *client.Claim) (api.GroupGrant, error)
	RenewGroup(context.Context, string, client.Claim) (api.Renewal, error)
	CoordinatorFacts(context.Context, string, board.CoordinatorReconcile) ([]board.CoordinatorGitFacts, error)
	CoordinatorAction(context.Context, string, string, string, any, client.Claim) (board.CoordinatorCheckpoint, error)
	Check(context.Context, api.CheckQuery) (api.CheckResult, error)
	Snapshot(context.Context, api.SnapshotQuery) (api.BoardSnapshot, error)
	ObserveAgent(context.Context, string, string, api.AgentObservation, client.Claim) (api.ClaimView, error)
	ReviewRuntime(context.Context, string, string, string, any, *client.Claim) (json.RawMessage, error)
	ReviewEvidence(context.Context, string, string, string) (json.RawMessage, error)
	ReviewRemaining(context.Context, []string) ([]string, error)
	PreparePublication(context.Context, api.PublicationPrepare) (api.Publication, error)
	Publication(context.Context, string) (api.Publication, error)
	ConfirmPublication(context.Context, string, api.PublicationApproval, client.Claim) (api.Publication, error)
	ReviewAction(context.Context, string, string, any, *client.Claim) (json.RawMessage, error)
	ReviewResource(context.Context, string, string) (json.RawMessage, error)
	ImportIssue(context.Context, string, api.IssueImport) (json.RawMessage, error)
	IssueIndex(context.Context) (json.RawMessage, error)
	ID() string
	List(context.Context, string) (api.TaskList, error)
	ListWithOptions(context.Context, api.TaskListOptions) (api.TaskList, error)
	Show(context.Context, string) (api.Task, error)
	NewTask(context.Context, string, api.NewTask) (api.Task, error)
	Assign(context.Context, string, string, api.Assign) (api.Task, error)
	Confirm(context.Context, string, string, api.Confirm) (api.Task, error)
	RecordDecision(context.Context, string, string, api.DecisionKind, api.DecisionInput) (api.DecisionRecord, error)
	Decisions(context.Context, string) (api.DecisionList, error)
	SetDecisionMode(context.Context, string, string, api.SetDecisionMode) (api.DecisionModeResult, error)
	Document(context.Context, string, string) (api.Document, error)
	PutDocument(context.Context, string, string, api.Document, *client.Claim) (api.Task, error)
	Move(context.Context, string, string, api.Move, *client.Claim) (api.Task, error)
	Claim(context.Context, string, string, api.ClaimRequest) (api.ClaimGrant, error)
	Takeover(context.Context, string, string, api.ClaimRequest) (api.ClaimGrant, error)
	Reclaim(context.Context, string, string, api.ClaimRequest) (api.ClaimGrant, error)
	Execution(context.Context, string, string, api.ExecutionUpdate, client.Claim) (api.Task, error)
	Renew(context.Context, string, client.Claim) (api.Renewal, error)
	Requests(context.Context, string) ([]api.CollabRequest, error)
	CreateRequest(context.Context, string, string, api.NewCollabRequest) (api.CollabRequest, error)
	AnswerRequest(context.Context, string, string, string, api.CollabAnswer, client.Claim) (api.CollabRequest, error)
	Events(context.Context, string, time.Duration) (api.EventPage, error)
	ReviewPlan(context.Context, string, any, *client.Claim) (json.RawMessage, error)
	ReviewAggregate(context.Context, string, string, *client.Claim) (json.RawMessage, error)
	ReviewBatchView(context.Context, string) (json.RawMessage, error)
	ReviewClose(context.Context, string, any, *client.Claim) (json.RawMessage, error)
	ReviewProgress(context.Context, string) (json.RawMessage, error)
	CreateStartOrder(context.Context, string, api.NewStartOrder) (api.StartOrder, error)
	StartOrder(context.Context, string) (api.StartOrder, error)
	AcceptStartOrder(context.Context, string, string) (api.StartOrder, error)
	FailStartOrder(context.Context, string, string, api.StartOrderFailure) (api.StartOrder, error)
	CancelStartOrder(context.Context, string, string) (api.StartOrder, error)
}

var _ ProjectService = (*client.Project)(nil)

func (s *Session) ClaimsFor(tasks []string) (*client.Claim, error) {
	proofs := map[string]api.ClaimProof{}
	for _, task := range tasks {
		credential, found, err := s.MutationCredential(task)
		if err != nil {
			return nil, err
		}
		if !found {
			continue
		}
		proofs[task] = api.ClaimProof{Token: credential.Token, Generation: credential.Generation}
	}
	if len(proofs) == 0 {
		return nil, nil
	}
	return &client.Claim{Members: proofs}, nil
}

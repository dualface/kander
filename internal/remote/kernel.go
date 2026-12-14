package remote

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/statemachine/clientcredential"
	"github.com/dualface/kander/v2/internal/statemachine/clientlocalguards"
	"github.com/dualface/kander/v2/internal/statemachine/clientrequestreceipt"
)

var (
	clientCredentialParams = clientcredential.Params{MaxGen: 2}
	clientReceiptParams    = clientrequestreceipt.Params{MaxKey: 2}
	clientLocalGuardParams = clientlocalguards.Params{}
)

// clientKernelTrace records one client-side kernel step for refinement tests.
type clientKernelTrace struct {
	Machine  string
	Event    any
	Accepted bool
	Before   any
	Expected any
}

var (
	clientKernelObserverMu sync.RWMutex
	clientKernelObserver   func(clientKernelTrace)
)

func setClientKernelObserver(fn func(clientKernelTrace)) func() {
	clientKernelObserverMu.Lock()
	prev := clientKernelObserver
	clientKernelObserver = fn
	clientKernelObserverMu.Unlock()
	return func() {
		clientKernelObserverMu.Lock()
		clientKernelObserver = prev
		clientKernelObserverMu.Unlock()
	}
}

func emitClientKernelTrace(machine string, before, event, expected any, accepted bool) {
	clientKernelObserverMu.RLock()
	fn := clientKernelObserver
	clientKernelObserverMu.RUnlock()
	if fn != nil {
		fn(clientKernelTrace{Machine: machine, Before: before, Event: event, Expected: expected, Accepted: accepted})
	}
}

func stepClientLocalGuards(ev clientlocalguards.Event) (clientlocalguards.State, bool) {
	before := clientlocalguards.Initial(clientLocalGuardParams)
	next, ok := clientlocalguards.Step(before, ev, clientLocalGuardParams)
	emitClientKernelTrace("clientlocalguards", before, ev, next, ok)
	return next, ok
}

func stepClientCredential(s clientcredential.State, ev clientcredential.Event) (clientcredential.State, bool) {
	next, ok := clientcredential.Step(s, ev, clientCredentialParams)
	emitClientKernelTrace("clientcredential", s, ev, next, ok)
	return next, ok
}

func stepClientRequestReceipt(s clientrequestreceipt.State, ev clientrequestreceipt.Event) (clientrequestreceipt.State, bool) {
	next, ok := clientrequestreceipt.Step(s, ev, clientReceiptParams)
	emitClientKernelTrace("clientrequestreceipt", s, ev, next, ok)
	return next, ok
}

// Credential store guards and projections.

// rankGenerations compresses two arbitrary uint64 generations into {0, 1, 2}
// while preserving zero-ness and strict ordering (<, =, >).
func rankGenerations(headGen, candGen uint64) (headRank, candRank uint64) {
	switch {
	case headGen == 0 && candGen == 0:
		return 0, 0
	case headGen == 0:
		return 0, 1
	case candGen == 0:
		return 1, 0
	case headGen < candGen:
		return 1, 2
	case headGen == candGen:
		return 1, 1
	default:
		return 2, 1
	}
}

func headGenRelOf(headGen, candGen uint64) clientlocalguards.HeadGenRel {
	switch {
	case headGen < candGen:
		return clientlocalguards.HeadGenRelLt
	case headGen == candGen:
		return clientlocalguards.HeadGenRelEq
	default:
		return clientlocalguards.HeadGenRelGt
	}
}

func sessStageOf(session string) clientcredential.SessStage {
	if session == "" {
		return clientcredential.SessStageEmpty
	}
	if _, ref, ok := strings.Cut(session, " "); ok && strings.TrimSpace(ref) != "" {
		return clientcredential.SessStageWithRef
	}
	return clientcredential.SessStageAgentOnly
}

func projectCredentialFileState(jsonExists, released bool) clientcredential.State {
	switch {
	case released:
		return clientcredential.State{File: clientcredential.CredFileReleased}
	case jsonExists:
		return clientcredential.State{File: clientcredential.CredFileActive}
	default:
		return clientcredential.State{File: clientcredential.CredFileAbsent}
	}
}

func evalCredentialHeadCheck(genZero, hasHead bool, headGen, candGen uint64, sameExec bool) bool {
	_, ok := stepClientLocalGuards(clientlocalguards.CredentialHeadCheck{
		GenZero:  genZero,
		HasHead:  hasHead,
		HeadRel:  headGenRelOf(headGen, candGen),
		SameExec: sameExec,
	})
	return ok
}

func evalCredentialSessionMerge(cur, old string) clientlocalguards.SessionMergeAction {
	st, _ := stepClientLocalGuards(clientlocalguards.CredentialSessionMerge{
		CurEmpty:       cur == "",
		OldEmpty:       old == "",
		Equal:          cur == old,
		OldAdvancesCur: sessionReferenceAdvances(cur, old),
		CurAdvancesOld: sessionReferenceAdvances(old, cur),
	})
	return st.SessionMerge
}

func evalStopUnfinishedCheck(c Credential) bool {
	_, ok := stepClientLocalGuards(clientlocalguards.StopUnfinishedCheck{
		Lost:                c.Lost,
		HasPid:              c.AgentPID != 0,
		HasWindowAndSession: c.Window != "" && c.Session != "",
		TargetAttempted:     slices.Contains(c.StopAttempts, c.StopTarget()),
	})
	return ok
}

// Request-call receipt projection and known-failure classifier.

func reqFailCodeOf(code string) clientlocalguards.ReqFailCode {
	switch code {
	case api.CodeInvalidRequest:
		return clientlocalguards.ReqFailCodeInvalidRequest
	case api.CodeNotFound:
		return clientlocalguards.ReqFailCodeNotFound
	case api.CodeRevisionConflict:
		return clientlocalguards.ReqFailCodeRevisionConflict
	case api.CodeHeldByOther:
		return clientlocalguards.ReqFailCodeHeldByOther
	case api.CodeLeaseInvalid, api.CodeTakenOver:
		// A superseded generation permanently invalidates the supplied lease.
		return clientlocalguards.ReqFailCodeLeaseInvalid
	case api.CodeLeaseActive:
		return clientlocalguards.ReqFailCodeLeaseActive
	case api.CodeClaimRequired:
		return clientlocalguards.ReqFailCodeClaimRequired
	case api.CodeEvidenceIncomplete:
		return clientlocalguards.ReqFailCodeEvidenceIncomplete
	case api.CodeProtocolIncompatible:
		return clientlocalguards.ReqFailCodeProtocolIncompatible
	case api.CodeIdempotencyMismatch:
		return clientlocalguards.ReqFailCodeIdempotencyMismatch
	case api.CodeProjectMismatch:
		return clientlocalguards.ReqFailCodeProjectMismatch
	case api.CodeProjectNotEmpty:
		return clientlocalguards.ReqFailCodeProjectNotEmpty
	case api.CodeBoardRejected:
		return clientlocalguards.ReqFailCodeBoardRejected
	default:
		return clientlocalguards.ReqFailCodeOther
	}
}

// RequestFailureKnown applies the request guard to a definitive refusal.
// A transient HTTP status overrides even an otherwise definitive error code.
func RequestFailureKnown(err error) bool {
	var failure *api.Error
	isAPI := errors.As(err, &failure)
	code := clientlocalguards.ReqFailCodeOther
	if isAPI && failure.Status != 408 && failure.Status != 429 && failure.Status < 500 {
		code = reqFailCodeOf(failure.Code)
	}
	_, ok := stepClientLocalGuards(clientlocalguards.RequestFailureCheck{
		IsApiErr: isAPI,
		Code:     code,
	})
	return ok
}

func requestInputDigest(taskID string, in api.NewCollabRequest) string {
	payload, _ := json.Marshal(struct {
		TaskID string               `json:"task_id"`
		Input  api.NewCollabRequest `json:"input"`
	}{TaskID: taskID, Input: in})
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

func receiptPhaseString(phase clientrequestreceipt.ReceiptPhase) string {
	switch phase {
	case clientrequestreceipt.ReceiptPhasePending:
		return "pending"
	case clientrequestreceipt.ReceiptPhaseComplete:
		return "complete"
	case clientrequestreceipt.ReceiptPhaseFailed:
		return "failed"
	default:
		return ""
	}
}

func projectReceiptState(exists bool, stored requestCall) clientrequestreceipt.State {
	if !exists {
		return clientrequestreceipt.Initial(clientReceiptParams)
	}
	switch stored.Phase {
	case "pending":
		return clientrequestreceipt.State{
			Phase:     clientrequestreceipt.ReceiptPhasePending,
			Call:      clientrequestreceipt.CallStepIdle,
			KeySlot:   1,
			InputSlot: 1,
		}
	case "complete":
		return clientrequestreceipt.State{
			Phase:           clientrequestreceipt.ReceiptPhaseComplete,
			Call:            clientrequestreceipt.CallStepIdle,
			KeySlot:         1,
			InputSlot:       1,
			ServerCommitted: true,
		}
	case "failed":
		return clientrequestreceipt.State{
			Phase:     clientrequestreceipt.ReceiptPhaseFailed,
			Call:      clientrequestreceipt.CallStepIdle,
			KeySlot:   1,
			InputSlot: 1,
		}
	default:
		return clientrequestreceipt.Initial(clientReceiptParams)
	}
}

// Retained execution and coordinator authorization guards.

func evalRetainedClaimCheck(task api.Task, clientID string) clientlocalguards.ClaimCheckVerdict {
	st, _ := stepClientLocalGuards(clientlocalguards.RetainedClaimCheck{
		HasClaim:       task.Claim != nil,
		TaskIdValid:    api.ValidIdentity(task.TaskID),
		ClaimExecValid: task.Claim != nil && api.ValidIdentity(task.Claim.ExecutionID),
		SameClient:     task.Claim != nil && task.Claim.ClientID == clientID,
	})
	return st.ClaimCheck
}

func evalRetainedBindingCheck(dismiss bool, bound, claimExec, coord string) clientlocalguards.BindingCheckVerdict {
	st, _ := stepClientLocalGuards(clientlocalguards.RetainedBindingCheck{
		Dismiss:           dismiss,
		HasBound:          bound != "",
		BoundMatchesClaim: bound != "" && bound == claimExec,
		HasCoord:          coord != "",
		CoordMatchesBound: coord != "" && coord == bound,
	})
	return st.BindingCheck
}

func evalCoordinatorGroupCheck(err error, found bool, resourceKind string, lost bool) clientlocalguards.CoordGroupVerdict {
	faultKind := clientlocalguards.CoordCredFaultNone
	var fault *credentialFault
	switch {
	case errors.As(err, &fault) && fault.kind == faultIdentity:
		faultKind = clientlocalguards.CoordCredFaultIdentityFault
	case errors.As(err, &fault):
		faultKind = clientlocalguards.CoordCredFaultDamagedFault
	case err != nil:
		faultKind = clientlocalguards.CoordCredFaultOtherErr
	}
	st, _ := stepClientLocalGuards(clientlocalguards.CoordinatorGroupCheck{
		CredFault:   faultKind,
		Found:       found,
		IsGroupKind: resourceKind == "group",
		Lost:        lost,
	})
	return st.CoordGroup
}

func evalCoordinatorStandaloneCheck(execIDValid, readErr, found, decoded, identityMatch, inPlan bool) clientlocalguards.CoordStandaloneVerdict {
	st, _ := stepClientLocalGuards(clientlocalguards.CoordinatorStandaloneCheck{
		ExecIdValid:   execIDValid,
		ReadErr:       readErr,
		Found:         found,
		Decoded:       decoded,
		IdentityMatch: identityMatch,
		InPlan:        inPlan,
	})
	return st.CoordStandalone
}

func evalRetainedSourceCheck(credFoundMatches, retainedFileDecoded, retainedFieldsMatch bool) clientlocalguards.RetainedSourceVerdict {
	st, _ := stepClientLocalGuards(clientlocalguards.RetainedSourceCheck{
		CredFoundMatches:    credFoundMatches,
		RetainedFileDecoded: retainedFileDecoded,
		RetainedFieldsMatch: retainedFieldsMatch,
	})
	return st.RetainedSource
}

// Host forget gates, probe classification, planner, and execution checks.

func evalForgetRunGate(yes, dryRun, jsonMode, isTerminal, targetConfigured, planEmpty bool) clientlocalguards.ForgetGateVerdict {
	st, _ := stepClientLocalGuards(clientlocalguards.ForgetRunGate{
		Yes:                yes,
		DryRun:             dryRun,
		JsonMode:           jsonMode,
		IsTerminal:         isTerminal,
		TargetIsConfigured: targetConfigured,
		PlanEmpty:          planEmpty,
	})
	return st.ForgetGate
}

func evalForgetDialFailure(isDialRefusal, resolved, isTimeout bool) bool {
	_, ok := stepClientLocalGuards(clientlocalguards.ForgetDialFailureCheck{
		IsDialRefusal: isDialRefusal,
		Resolved:      resolved,
		IsTimeout:     isTimeout,
	})
	return ok
}

func evalForgetProbeClassify(proxyConfigured, answered, connected, errNil bool, dnsState clientlocalguards.ProbeDnsState, dialStarted, allDialConfirmed bool) clientlocalguards.ForgetProbeVerdict {
	st, _ := stepClientLocalGuards(clientlocalguards.ForgetProbeClassify{
		ProxyConfigured:  proxyConfigured,
		Answered:         answered,
		Connected:        connected,
		ErrNil:           errNil,
		DnsState:         dnsState,
		DialStarted:      dialStarted,
		AllDialConfirmed: allDialConfirmed,
	})
	return st.ForgetProbe
}

func evalForgetPolicyFile(identified, matchesKnownPath, pathCanonical, hasDecodeError bool) clientlocalguards.ForgetPolicyVerdict {
	st, _ := stepClientLocalGuards(clientlocalguards.ForgetPolicyFile{
		Identified:       identified,
		MatchesKnownPath: matchesKnownPath,
		PathCanonical:    pathCanonical,
		HasDecodeError:   hasDecodeError,
	})
	return st.ForgetPolicy
}

func forgetTreeOf(tree string) clientlocalguards.ForgetTree {
	switch tree {
	case "executions":
		return clientlocalguards.ForgetTreeExecutions
	case "sessions":
		return clientlocalguards.ForgetTreeSessions
	case "cache":
		return clientlocalguards.ForgetTreeCache
	case "retained-executions":
		return clientlocalguards.ForgetTreeRetainedExecutions
	default:
		return clientlocalguards.ForgetTreeProjects
	}
}

func evalForgetRecordFile(tree string, headerValid, knownNS, ownedServer, nsMatches, bodyValid, stopUnfinished bool) clientlocalguards.ForgetRecordVerdict {
	st, _ := stepClientLocalGuards(clientlocalguards.ForgetRecordFile{
		Tree:             forgetTreeOf(tree),
		HeaderValid:      headerValid,
		KnownNamespace:   knownNS,
		OwnedServer:      ownedServer,
		NamespaceMatches: nsMatches,
		BodyValid:        bodyValid,
		StopUnfinished:   stopUnfinished,
	})
	return st.ForgetRecord
}

func evalForgetExecuteCheck(ownsServer, sameTask, sameProject, stopUnfinished bool) clientlocalguards.ForgetExecVerdict {
	st, _ := stepClientLocalGuards(clientlocalguards.ForgetExecuteCheck{
		OwnsServer:     ownsServer,
		SameTask:       sameTask,
		SameProject:    sameProject,
		StopUnfinished: stopUnfinished,
	})
	return st.ForgetExec
}

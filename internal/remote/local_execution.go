package remote

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/clientlocalguards"
)

// Refusal conditions of the retained-execution checks. Each names one catalog
// key below "remote.local_execution." that states the failed condition and
// the values it was judged on.
const (
	RefusalNoClaim               = "no_claim"
	RefusalInvalidIdentity       = "invalid_identity"
	RefusalForeignClient         = "foreign_client"
	RefusalBoundExecution        = "bound_execution"
	RefusalCoordinatorStandalone = "coordinator_standalone"
	RefusalCoordinatorHolder     = "coordinator_not_holder"
	RefusalRetainedMismatch      = "retained_mismatch"
	RefusalSceneMismatch         = "scene_mismatch"
	RefusalSelfClaimed           = "self_claimed"
	RefusalRecordMismatch        = "record_mismatch"
	RefusalSessionInvalid        = "session_invalid"
	RefusalTaskChanged           = "task_changed"
	RefusalPaneStale             = "pane_stale"
)

// Reasons a coordinator holds no valid group credential or cannot dismiss a
// standalone card, each one catalog key "remote.local_execution.reason_<name>".
const (
	reasonMissing           = "missing"
	reasonNotGroup          = "not_group"
	reasonLost              = "lost"
	reasonMismatch          = "mismatch"
	reasonDamaged           = "damaged"
	reasonUnreadable        = "unreadable"
	reasonSessionInvalidID  = "session_invalid_id"
	reasonSessionUnreadable = "session_unreadable"
	reasonSessionMissing    = "session_missing"
	reasonSessionDamaged    = "session_damaged"
	reasonSessionMismatch   = "session_mismatch"
	reasonNotInPlan         = "not_in_plan"
)

// RefusalText renders a fragment a refusal condition embeds, catalog key
// "remote.local_execution.<name>".
func RefusalText(name string, args ...any) string {
	return config.Text("remote.local_execution."+name, args...)
}

func reasonText(name string, args ...any) string {
	return RefusalText("reason_"+name, args...)
}

// LocalExecutionRefused builds the refusal of an operation that needs the
// exact retained execution on this host. It keeps the common sentence and
// appends the failed condition with its values; the values never include a
// credential token.
func LocalExecutionRefused(condition string, args ...any) error {
	return errors.New(config.Text("remote.local_execution_refused", config.Text("remote.local_execution_required"), RefusalText(condition, args...)))
}

// RefusalValue renders a value for a refusal, localizing the empty one.
func RefusalValue(value string) string {
	if value == "" {
		return RefusalText("value_empty")
	}
	return value
}

// allowCoordinator decides whether a process bound to another execution may
// resolve task: only a coordinator process, either for a member of a group
// whose valid group credential this host holds, or for a standalone card (no
// TASK_GROUP) listed in this coordinator's valid host-local ExecutionContext.
func (s *Session) allowCoordinator(task string, text string, claimExecution, bound string) error {
	coordinator := os.Getenv(EnvCoordinatorExecutionID)
	if coordinator == "" || coordinator != bound {
		return LocalExecutionRefused(RefusalBoundExecution, bound, claimExecution, RefusalValue(coordinator))
	}
	group := board.TaskGroupFrom(text)
	if group == "" {
		return s.allowCoordinatorStandalone(task, bound)
	}
	credential, found, err := s.credentialFor(group, bound)
	switch evalCoordinatorGroupCheck(err, found, credential.ResourceKind, credential.Lost) {
	case clientlocalguards.CoordGroupVerdictAllow:
		return nil
	case clientlocalguards.CoordGroupVerdictMismatch:
		return LocalExecutionRefused(RefusalCoordinatorHolder, group, bound, reasonText(reasonMismatch))
	case clientlocalguards.CoordGroupVerdictDamaged:
		return LocalExecutionRefused(RefusalCoordinatorHolder, group, bound, reasonText(reasonDamaged))
	case clientlocalguards.CoordGroupVerdictUnreadable:
		return LocalExecutionRefused(RefusalCoordinatorHolder, group, bound, reasonText(reasonUnreadable))
	case clientlocalguards.CoordGroupVerdictMissing:
		return LocalExecutionRefused(RefusalCoordinatorHolder, group, bound, reasonText(reasonMissing))
	case clientlocalguards.CoordGroupVerdictNotGroup:
		return LocalExecutionRefused(RefusalCoordinatorHolder, group, bound, reasonText(reasonNotGroup))
	default:
		return LocalExecutionRefused(RefusalCoordinatorHolder, group, bound, reasonText(reasonLost, RefusalValue(credential.LostReason)))
	}
}

func (s *Session) allowCoordinatorStandalone(task, bound string) error {
	execIDValid := api.ValidIdentity(bound)
	var data []byte
	var found bool
	var readErr error
	if execIDValid {
		path := executionContextPath(s.Home, s.ServerURL, s.Info.ID, bound)
		data, found, readErr = fs.ReadRegularFileIfExists(s.Home, path)
	}
	var ctx ExecutionContext
	decoded := execIDValid && readErr == nil && found && json.Unmarshal(data, &ctx) == nil
	identityMatch := decoded &&
		ctx.ServerURL == s.ServerURL &&
		ctx.ClientID == s.Client.ClientID() &&
		ctx.ProjectID == s.Info.ID &&
		ctx.ExecutionID == bound
	inPlan := identityMatch && slices.Contains(ctx.Tasks, task)
	switch evalCoordinatorStandaloneCheck(execIDValid, readErr != nil, found, decoded, identityMatch, inPlan) {
	case clientlocalguards.CoordStandaloneVerdictAllow:
		return nil
	case clientlocalguards.CoordStandaloneVerdictInvalidExecId:
		return LocalExecutionRefused(RefusalCoordinatorStandalone, task, bound, reasonText(reasonSessionInvalidID))
	case clientlocalguards.CoordStandaloneVerdictUnreadable:
		return LocalExecutionRefused(RefusalCoordinatorStandalone, task, bound, reasonText(reasonSessionUnreadable))
	case clientlocalguards.CoordStandaloneVerdictMissing:
		return LocalExecutionRefused(RefusalCoordinatorStandalone, task, bound, reasonText(reasonSessionMissing))
	case clientlocalguards.CoordStandaloneVerdictDamaged:
		return LocalExecutionRefused(RefusalCoordinatorStandalone, task, bound, reasonText(reasonSessionDamaged))
	case clientlocalguards.CoordStandaloneVerdictMismatch:
		return LocalExecutionRefused(RefusalCoordinatorStandalone, task, bound, reasonText(reasonSessionMismatch))
	default:
		return LocalExecutionRefused(RefusalCoordinatorStandalone, task, bound, reasonText(reasonNotInPlan))
	}
}

func quoted(value string) string { return fmt.Sprintf("%q", value) }

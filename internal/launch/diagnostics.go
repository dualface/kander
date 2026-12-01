package launch

import (
	"context"
	"errors"
	"time"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/issue"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/terminal"
	"github.com/dualface/kander/v2/internal/version"
)

const (
	phaseContainer      = "container"
	phaseBaselineReady  = "baseline-ready"
	phaseRenameReady    = "rename-ready"
	phaseRenameComplete = "rename-complete"
	phaseRenameWait     = "rename-wait"
	phaseBeforePrompt   = "before-prompt"
	phasePrompt         = "prompt"
	phaseLocation       = "location"
	phaseSession        = "session"
)

// launchDiagnostics is shared by the value copies of one launch plan. Only
// the launch goroutine writes it, including the final read before cleanup.
type launchDiagnostics struct {
	phase        string
	observations remote.LaunchObservations
	screen       remote.LaunchScreen
}

func (d *launchDiagnostics) at(phase string) {
	if d != nil {
		d.phase = phase
	}
}
func (d *launchDiagnostics) observe(err error) {
	if d == nil {
		return
	}
	d.observations.ObserveCount++
	if err != nil {
		d.observeError(err)
	}
}
func (d *launchDiagnostics) observeError(err error) {
	if d != nil && err != nil {
		d.observations.ObserveErrors++
		d.observations.LastObserveError = err.Error()
	}
}
func (d *launchDiagnostics) facts(facts terminal.PaneFacts, err error) {
	if d == nil {
		return
	}
	if err != nil {
		d.observeError(err)
		return
	}
	app := facts.AgentApp
	if app == "" {
		app = facts.Agent
	}
	d.observations.LastFacts = remote.LaunchPaneFacts{App: app, Status: facts.AgentStatus, Gone: facts.Gone}
}
func (d *launchDiagnostics) blocked(reason string) {
	if d != nil {
		d.observations.BlockedReason = reason
	}
}
func (d *launchDiagnostics) draft(visible bool) {
	if d != nil {
		d.observations.DraftVisible = visible
	}
}

func (d *launchDiagnostics) capture(plan LaunchPlan, outcome LaunchOutcome, cause error) {
	if d == nil {
		return
	}
	d.screen.CapturedAt = time.Now().UTC()
	var failure *Error
	if errors.As(cause, &failure) && failure.PaneOutput != "" {
		d.screen.Text, d.screen.Source = failure.PaneOutput, "error"
		return
	}
	if !plan.capabilities().Container || outcome.Container == "" || outcome.Pane == "" {
		d.screen.MissingReason = "no_container"
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	d.screen.Source = "read"
	output, err := plan.backend().ReadOutput(ctx, boundedSpawnConn(plan), outcome.Pane)
	switch {
	case ctx.Err() != nil || errors.Is(err, context.DeadlineExceeded):
		d.screen.MissingReason = "timeout"
	case err != nil:
		d.screen.MissingReason = "read_failed: " + err.Error()
	default:
		d.screen.Text = output
	}
}

func launchFailureIdentity(err error) (code, summary string) {
	var failure *Error
	if errors.As(err, &failure) && failure.Code != "" {
		summary = failure.Message
		if failure.Summary != "" {
			summary = failure.Summary
		}
		return failure.Code, summary
	}
	code, _ = command.Describe(err)
	if code == command.CodeFailed {
		code = "launch.unclassified"
	}
	return code, err.Error()
}

// diagnosticFailure preserves the launch error and its classification while
// carrying an advisory pointer for the CLI's final output line.
type diagnosticFailure struct {
	err        error
	code, path string
	dialog     string
}

func (e *diagnosticFailure) Error() string { return e.err.Error() }
func (e *diagnosticFailure) Unwrap() error { return e.err }
func (e *diagnosticFailure) notify() {
	if e == nil {
		return
	}
	if e.dialog != "" {
		command.Notify("launch_blocked_dialog", e.dialog)
	}
	if e.path != "" {
		command.Notify("launch_diagnostics", t("launch.failure_diagnostics", e.code, e.path))
	}
}

func (d *launchDiagnostics) rollbackReason(cause error) string {
	code, summary := launchFailureIdentity(cause)
	return issue.TruncateUTF8(issue.Sanitize(issue.RedactText(code+" ("+d.phase+"): "+summary)), 300)
}

func (d *launchDiagnostics) persist(session *remote.Session, credential remote.Credential, plan LaunchPlan, outcome LaunchOutcome, verb string, takeover bool, result string, cause error, warnings *[]string) *diagnosticFailure {
	dialog := d.classifyDialog(plan, credential.ProjectDir, result)
	code, summary := launchFailureIdentity(cause)
	window := credential.Window
	if outcome.Container != "" {
		window = locationOf(plan, outcome)
	}
	record := remote.LaunchFailureRecord{
		CreatedAt: time.Now().UTC(), TaskID: credential.TaskID, ExecutionID: credential.ExecutionID,
		Generation: credential.Generation, Verb: verb, Takeover: takeover, Agent: plan.agent,
		Launcher: plan.Launcher, Window: window, Outcome: result, Code: code, Phase: d.phase,
		Error: summary, Observations: d.observations, Screen: d.screen, KanderVersion: version.String(),
	}
	sanitizeLaunchRecord(&record)
	path, err := remote.WriteLaunchFailure(session, record)
	if err != nil {
		*warnings = append(*warnings, t("launch.failure_diagnostics_warning", issue.Sanitize(err.Error())))
	}
	return &diagnosticFailure{code: code, path: path, dialog: dialog}
}

// sanitizeLaunchRecord lives on this side of remote's dependency boundary:
// issue imports remote for its commands, so the writer cannot import issue.
func sanitizeLaunchRecord(r *remote.LaunchFailureRecord) {
	texts := []*string{&r.Verb, &r.Agent, &r.Launcher, &r.Window, &r.Outcome, &r.Code, &r.Phase, &r.Error, &r.KanderVersion, &r.Screen.Text, &r.Screen.Source, &r.Screen.MissingReason, &r.Observations.RenameSend.Error, &r.Observations.LastObserveError, &r.Observations.BlockedReason, &r.Observations.LastFacts.App, &r.Observations.LastFacts.Status}
	for _, text := range texts {
		*text = issue.RedactText(*text)
	}
}

// classifyDialog uses configured reasons and remedies, never terminal text in a hint.
// A dialog already reported by a readiness check needs no second hint.
func (d *launchDiagnostics) classifyDialog(plan LaunchPlan, root, outcome string) string {
	if d.observations.BlockedReason != "" || d.screen.Text == "" {
		return ""
	}
	seen := map[string]bool{}
	items := append([]config.PromptBlocked(nil), plan.rename.Blocked...)
	items = append(items, plan.PromptDelivery.Blocked...)
	for _, item := range items {
		if seen[item.Match] {
			continue
		}
		seen[item.Match] = true
		rules, err := compileBlockedRules([]config.PromptBlocked{item})
		if err != nil || !rules[0].match(d.screen.Text) {
			continue
		}
		d.observations.BlockedReason = item.Reason
		agent := config.AgentDisplayName(plan.agent)
		if outcome != "rolled_back" {
			return t("launch.failure_blocked_dialog_unresolved", item.Reason, agent, root)
		}
		if item.Remedy != "" {
			return t("launch.failure_blocked_dialog_remedy", item.Reason, item.Remedy)
		}
		return t("launch.failure_blocked_dialog", item.Reason, agent, root)
	}
	return ""
}

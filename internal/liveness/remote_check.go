package liveness

import (
	"context"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/cli"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
)

func init() {
	cli.Register(NewSubscribeCommand)
	cli.Register(func() *cobra.Command { return remote.NewListCommand(ObserveListAgents) })
	remote.RegisterExecutorProbe(ObserveExecutors)
	cli.Register(func() *cobra.Command { return remote.NewGCCommand(ObserveExecutors) })
}

func formatReport(rep Report) string {
	fields := []string{
		t("liveness.liveness", rep.TaskID),
		"Agent=" + rep.Agent,
		t("liveness.status", rep.Status),
		t("liveness.channel", rep.Channel),
		t("liveness.container", rep.Container),
		t("liveness.observation", rep.ObservedAt.Format(time.RFC3339Nano), rep.ObservationValid, rep.RuntimeState),
	}
	if rep.NewWindow != "" {
		fields = append(fields, t("liveness.new_address", rep.NewWindow))
	}
	if rep.Detail != "" {
		fields = append(fields, t("liveness.reason", rep.Detail))
	}
	switch rep.Status {
	case Stopped:
		fields = append(fields, t(
			"liveness.suggestion_kander_resume_agent_other_message_status", rep.TaskID,
		))
	case Drifted:
		fields = append(fields, t(
			"liveness.suggestion_kander_notify_message_status", rep.TaskID,
		))
	case AliveOrphaned:
		fields = append(fields, t("liveness.suggestion_orphaned", rep.TaskID))
	case IdentityMismatch, Unprobeable:
		fields = append(fields, t("liveness.suggestion_verify_by_hand"))
	}
	return strings.Join(fields, "\t")
}

func RunCheckRemote(tasks []string, all bool) int {
	cfg, err := config.Load(false)
	if err != nil {
		return command.Fail(err)
	}
	for _, warning := range config.AgentWarnings() {
		command.Notify("agent_warning", warning)
	}
	if err := remote.RequireBinding(cfg); err != nil {
		return command.Fail(err)
	}
	return runRemoteCheck(cfg, tasks, all)
}

type livenessEntry struct {
	TaskID           string    `json:"task_id"`
	Agent            string    `json:"agent"`
	Status           string    `json:"status"`
	Channel          string    `json:"channel"`
	Container        string    `json:"container"`
	Detail           string    `json:"detail,omitempty"`
	NewWindow        string    `json:"new_window,omitempty"`
	ObservedAt       time.Time `json:"observed_at"`
	RuntimeState     string    `json:"runtime_state"`
	ObservationValid bool      `json:"observation_valid"`
}

type checkReport struct {
	Flows    map[string]*api.TaskFlow `json:"flows,omitempty"`
	ExitCode int                      `json:"exit_code"`
	Output   string                   `json:"output"`
	Liveness []livenessEntry          `json:"liveness"`
}

func runRemoteCheck(cfg *config.Config, tasks []string, all bool) int {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cwd, err := os.Getwd()
	if err != nil {
		return command.Fail(err)
	}
	service, err := remote.Open(ctx, cfg, cwd)
	if err != nil {
		return command.Fail(err)
	}
	operationCtx, finishOperation := service.OperationContext(ctx)
	defer finishOperation()
	ctx = operationCtx
	result, err := service.Project.Check(ctx, api.CheckQuery{Tasks: tasks, All: all})
	if err != nil {
		return command.Fail(err)
	}
	notifyCheckFindings(result)
	list, err := checkTasks(ctx, service.Project, tasks)
	if err != nil {
		return command.Fail(err)
	}
	return printCheckReport(result, list)
}

func notifyCheckFindings(result api.CheckResult) {
	for _, line := range result.Diagnostics {
		command.Notify("check_diagnostic", line)
	}
	for _, line := range result.Warnings {
		if !command.JSON() {
			line = t("check.warning", line)
		}
		command.Notify("check_warning", line)
	}
}

func checkTasks(ctx context.Context, project remote.ProjectService, tasks []string) (api.TaskList, error) {
	if len(tasks) == 0 {
		list, err := project.List(ctx, "")
		if err == nil {
			list.Tasks = slices.DeleteFunc(list.Tasks, func(t api.TaskSummary) bool { return t.State != "working" && t.Flow == nil })
			slices.SortFunc(list.Tasks, func(a, b api.TaskSummary) int { return strings.Compare(a.TaskID, b.TaskID) })
			return list, nil
		}
		if !api.IsCode(err, api.CodeForbidden) {
			return api.TaskList{}, err
		}
	}
	snapshot, err := project.Snapshot(ctx, api.SnapshotQuery{Tasks: tasks})
	if err != nil {
		return api.TaskList{}, err
	}
	scanned, err := board.RestoreView(snapshot.View)
	if err != nil {
		return api.TaskList{}, err
	}
	list := api.TaskList{ObservedAt: snapshot.ObservedAt}
	for _, card := range snapshot.View.Cards {
		id := card.TaskID
		text, _ := scanned.Document(id)
		list.Tasks = append(list.Tasks, api.TaskSummary{TaskID: id, State: card.State, Owner: board.MetadataFrom(text, board.FieldOwner), Flow: snapshot.Flows[id], Claim: snapshot.Claims[id]})
	}
	return list, nil
}

func printCheckReport(result api.CheckResult, list api.TaskList) int {
	observedAt := time.Now().UTC()
	report := checkReport{Flows: map[string]*api.TaskFlow{}, ExitCode: result.Code, Output: result.Output, Liveness: []livenessEntry{}}
	for _, card := range list.Tasks {
		if f := card.Flow; f != nil {
			report.Flows[card.TaskID] = f
			if !command.JSON() {
				fmt.Printf("%s\t%s\n", card.TaskID, remote.FlowText(f))
			}
			if f.Role != board.HandoffRoleStandalone {
				continue
			}
		}
		if card.State != "working" {
			continue
		}
		observation := claimObservation(card.TaskID, card.Owner, card.Claim, list.ObservedAt, observedAt)
		if command.JSON() {
			report.Liveness = append(report.Liveness, livenessEntry{
				TaskID: observation.TaskID, Agent: observation.Agent, Status: observation.Status, Channel: observation.Channel,
				Container: observation.Container, Detail: observation.Detail, NewWindow: observation.NewWindow,
				ObservedAt: observation.ObservedAt, RuntimeState: observation.RuntimeState, ObservationValid: observation.ObservationValid,
			})
			continue
		}
		fmt.Println(formatReport(observation))
	}
	if command.JSON() {
		return command.ResultStatus(report, result.Code)
	}
	_, _ = os.Stdout.WriteString(result.Output)
	return result.Code
}

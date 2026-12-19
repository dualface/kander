package remote

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"text/tabwriter"
	"time"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
)

type commandOutput struct{ diagnostic bool }

func (out commandOutput) Write(data []byte) (int, error) {
	if out.diagnostic {
		return os.Stderr.Write(data)
	}
	return os.Stdout.Write(data)
}

var stdout io.Writer = commandOutput{}

var stderr io.Writer = commandOutput{diagnostic: true}

func remark(code, text string) {
	if command.JSON() {
		command.Notify(code, text)
		return
	}
	fmt.Fprintln(stderr, text)
}

func emitRemark(sink func(code, text string), code, text string) {
	if sink != nil {
		sink(code, text)
		return
	}
	remark(code, text)
}

func fail(err error) error { return command.Exit(command.Fail(err)) }

func init() { command.RegisterClassifier(classify) }

func classify(err error) (code, message string, ok bool) {
	var e *api.Error
	switch {
	case errors.As(err, &e):
		switch e.Code {
		case api.CodeIndexRebuilding:
			return e.Code, config.Text("remote.error_index_rebuilding"), true
		case api.CodeDecisionReserved:
			return e.Code, config.Text("board.decision_reserved"), true
		case api.CodeConfirmationRequired:
			return e.Code, config.Text("board.confirmation_required"), true
		}
		if e.BoardCode != "" {
			return e.BoardCode, e.Message, true
		}
		if notCarried := (*staleNotCarried)(nil); errors.As(err, &notCarried) {
			return e.Code, e.Message, true
		}
		return e.Code, config.Text("remote.error_"+e.Code) + ": " + e.Message, true
	case client.IsUnreachable(err):
		return CodeUnreachable, config.Text("remote.unreachable", err.Error()), true
	case errors.Is(err, ErrNotConfigured):
		return CodeNotConfigured, config.Text("remote.not_configured"), true
	}
	return "", "", false
}

const (
	CodeUnreachable   = "unreachable"
	CodeNotConfigured = "not_configured"
)

func open(ctx context.Context) (*Session, *config.Config, error) {
	cfg, err := config.Load(false)
	if err != nil {
		return nil, nil, err
	}
	dir, _ := os.Getwd()
	s, err := Open(ctx, cfg, dir)
	return s, cfg, err
}

var commandContext = func() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 2*time.Minute)
}

func openOperationSessionWithConfig() (ctx context.Context, s *Session, cfg *config.Config, release func(), err error) {
	base, cancel := commandContext()
	s, cfg, err = open(base)
	if err != nil {
		cancel()
		return nil, nil, nil, nil, err
	}
	ctx, finish := s.OperationContext(base)
	return ctx, s, cfg, func() { finish(); cancel() }, nil
}

func openOperationSession() (ctx context.Context, s *Session, release func(), err error) {
	ctx, s, _, release, err = openOperationSessionWithConfig()
	return ctx, s, release, err
}

func withOperationSession(fn func(context.Context, *Session) error) error {
	ctx, s, release, err := openOperationSession()
	if err != nil {
		return fail(err)
	}
	defer release()
	return fn(ctx, s)
}

func withOperationSessionConfig(fn func(context.Context, *Session, *config.Config) error) error {
	ctx, s, cfg, release, err := openOperationSessionWithConfig()
	if err != nil {
		return fail(err)
	}
	defer release()
	return fn(ctx, s, cfg)
}

func emitResult(value any) error { return command.Exit(command.Result(value)) }

func jsonOrLine(value any, line any) error {
	if command.JSON() {
		return emitResult(value)
	}
	_, err := fmt.Fprintln(stdout, line)
	return err
}

func location(s *Session, task string) string {
	return "kander-server:" + s.Info.Name + "/" + task
}

func NewListCommand(observe board.AgentStatusFunc) *cobra.Command {
	var agentStatus bool
	var options api.TaskListOptions
	var limit string
	c := command.RequireProject(&cobra.Command{
		Use:     "list [state]",
		Aliases: []string{"ls"},
		Args: func(c *cobra.Command, args []string) error {
			if err := command.Args(0, 1)(c, args); err != nil {
				return err
			}
			if len(args) == 1 && !slices.Contains(board.States, args[0]) {
				return command.Usage("board.unknown_state", command.Escape(args[0]))
			}
			return nil
		},
		RunE: func(_ *cobra.Command, args []string) error {
			if len(args) == 1 {
				options.State = args[0]
			}
			return runList(options, agentStatus, observe)
		},
	})
	c.PreRunE = func(*cobra.Command, []string) error {
		if agentStatus && !command.JSON() {
			return command.Usage("cli.error_flag_needs", "--agent-status", "--json")
		}
		if options.Cursor != "" && limit == "" {
			return command.Usage("cli.error_flag_needs", "--cursor", "--limit")
		}
		if limit != "" {
			n, err := strconv.Atoi(limit)
			if err != nil || n < 1 || n > api.MaxTaskListLimit {
				return command.Usage("server.index_list_limit", api.MaxTaskListLimit)
			}
			options.Limit = n
		}
		for _, value := range []string{options.Assignee, options.Submitter, options.Group, options.Search} {
			if len(value) > 1024 || !utf8.ValidString(value) {
				return command.Usage("server.index_list_invalid_query")
			}
		}
		return nil
	}
	c.Flags().BoolVar(&agentStatus, "agent-status", false, "")
	command.OnceNonEmpty(c.Flags(), &options.Assignee, "assignee", "")
	command.OnceNonEmpty(c.Flags(), &options.Submitter, "submitter", "")
	command.OnceNonEmpty(c.Flags(), &options.Group, "group", "")
	command.OnceNonEmpty(c.Flags(), &options.Search, "search", "")
	command.OnceNonEmpty(c.Flags(), &limit, "limit", "")
	command.OnceNonEmpty(c.Flags(), &options.Cursor, "cursor", "")
	return c
}

func runList(options api.TaskListOptions, agentStatus bool, observe board.AgentStatusFunc) error {
	return withOperationSession(func(ctx context.Context, s *Session) error {
		list, err := s.Project.ListWithOptions(ctx, options)
		if err != nil {
			return fail(err)
		}
		if command.JSON() {
			if !agentStatus {
				observe = nil
			}
			snapshot, err := s.machineList(ctx, list, observe)
			if err != nil {
				return fail(err)
			}
			return emitResult(snapshot)
		}
		w := tabwriter.NewWriter(stdout, 0, 2, 2, ' ', 0)
		for _, t := range list.Tasks {
			owner := t.Owner
			if t.Claim != nil && t.Claim.Status != api.ClaimReleased {
				owner = t.Claim.Owner + "@" + t.Claim.ClientID + " g" + strconv.FormatUint(t.Claim.Generation, 10) + " " + t.Claim.Status
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", t.State, t.TaskID, t.Title, cmp.Or(owner, "-"))
		}
		w.Flush()
		if list.NextCursor != "" {
			fmt.Fprintln(stderr, config.Text("remote.list_next_cursor", list.NextCursor))
		}
		return nil
	})
}

func emit(value any) error { return command.Exit(command.Object(value)) }

func NewShowCommand() *cobra.Command {
	var document string
	c := command.RequireProject(&cobra.Command{
		Use:  "show <task-id>",
		Args: command.Args(1, 1),
	})
	c.RunE = func(_ *cobra.Command, args []string) error {
		return runShow(args[0], document, c.Flags().Changed("document"))
	}
	command.Once(c.Flags(), &document, "document", "")
	return c
}

func runShow(task, document string, withDocument bool) error {
	return withOperationSession(func(ctx context.Context, s *Session) error {
		if withDocument {
			d, err := s.Project.Document(ctx, task, document)
			if err != nil {
				return fail(err)
			}
			if command.JSON() {
				return emitResult(d)
			}
			io.WriteString(stdout, d.Text)
			return nil
		}
		t, err := s.Project.Show(ctx, task)
		if err != nil {
			return fail(err)
		}
		if command.JSON() {
			return emitResult(t)
		}
		fmt.Fprintln(stdout, config.Text("board.show_location", t.State, location(s, t.TaskID)))
		if t.Claim != nil {
			fmt.Fprintln(stdout, config.Text("remote.claim_line", t.Claim.Owner, t.Claim.ClientID, t.Claim.Generation, t.Claim.Status, t.Claim.ExpiresAt.Local().Format(time.DateTime)))
		}
		fmt.Fprintln(stdout)
		io.WriteString(stdout, t.Text)
		return nil
	})
}

func NewNewCommand() *cobra.Command {
	var large bool
	var language, descriptionFile string
	var difficulty, risk, scale string
	c := command.RequireProject(&cobra.Command{
		Use: "new <feature|bug|chore|research> <slug> <title...>",
		Args: func(c *cobra.Command, args []string) error {
			if err := command.Args(3, -1)(c, args); err != nil {
				return err
			}
			if !slices.Contains(board.TaskTypes(), args[0]) {
				return command.Usage("board.unknown_task_type", command.Escape(args[0]))
			}
			if large {
				if derived, decided := board.DeriveSize(difficulty, scale); decided && derived != "large" {
					return command.Usage("board.size_conflicts_assessment", "large", derived)
				}
			}
			return nil
		},
	})
	c.RunE = func(_ *cobra.Command, args []string) error {
		var description string
		if descriptionFile != "" {
			var err error
			description, err = readDescriptionFile(descriptionFile)
			if err != nil {
				return fail(err)
			}
		}
		return runNew(args[0], args[1], strings.Join(args[2:], " "), large, difficulty, risk, scale, language, c.Flags().Changed("language"), description)
	}
	c.Flags().BoolVar(&large, "large", false, "")
	command.Checked(c.Flags(), &difficulty, "difficulty", "", func(value string) error {
		if !board.ValidDifficulty(value) {
			return command.Usage("remote.assessment_value_invalid", "--difficulty", command.Escape(value), strings.Join(board.Difficulties, ", "))
		}
		return nil
	})
	command.Checked(c.Flags(), &risk, "risk", "", func(value string) error {
		if !board.ValidRisk(value) {
			return command.Usage("remote.assessment_value_invalid", "--risk", command.Escape(value), strings.Join(board.Risks, ", "))
		}
		return nil
	})
	command.Checked(c.Flags(), &scale, "scale", "", func(value string) error {
		if !board.ValidScale(value) {
			return command.Usage("remote.assessment_value_invalid", "--scale", command.Escape(value), strings.Join(board.Scales, ", "))
		}
		return nil
	})
	c.Flags().StringVar(&language, "language", "", "")
	command.OnceNonEmpty(c.Flags(), &descriptionFile, "description-file", "")
	return c
}

func readDescriptionFile(path string) (string, error) {
	data, err := command.ReadInput(path, command.MaxDescriptionInputBytes)
	if errors.Is(err, command.ErrInputTooLarge) {
		return "", errors.New(config.Text("remote.request_description_file_invalid", command.MaxDescriptionInputBytes))
	}
	if err != nil {
		return "", errors.New(config.Text("remote.request_description_file_read"))
	}
	if !utf8.Valid(data) || len(bytes.TrimSpace(data)) == 0 {
		return "", errors.New(config.Text("remote.request_description_file_invalid", command.MaxDescriptionInputBytes))
	}
	return string(data), nil
}

func runNew(kind, slug, title string, large bool, difficulty, risk, scale, language string, languageGiven bool, description string) error {
	return withOperationSessionConfig(func(ctx context.Context, s *Session, cfg *config.Config) error {
		if !languageGiven {
			language = cfg.AgentLanguage
		}
		var err error
		if language, err = config.ValidateAgentLanguage(language); err != nil {
			if languageGiven {
				return command.UsageText(err.Error())
			}
			return fail(err)
		}
		if (difficulty != "" || risk != "" || scale != "") && s.Client.Protocol() < api.AssessmentProtocolVersion {
			return fail(&api.Error{Code: api.CodeProtocolIncompatible, Message: config.Text("remote.assessment_server_old")})
		}
		t, err := s.Project.NewTask(ctx, client.NewKey(), api.NewTask{
			Type: kind, Slug: slug, Title: title, Language: language, Large: large,
			Difficulty: difficulty, Risk: risk, Scale: scale,
			Submitter: GitSubmitter(ctx), Description: description,
		})
		if err != nil {
			return fail(err)
		}
		return printTask(s, t)
	})
}

func claimFor(s *Session, task string) (*client.Claim, error) {
	c, found, err := s.MutationCredential(task)
	if err != nil || !found {
		return nil, err
	}
	return c.Claim(), nil
}

func NewUpdateCommand() *cobra.Command {
	var o updateOptions
	c := command.RequireProject(&cobra.Command{
		Use:  "update <task-id>",
		Args: command.Args(1, 1),
		PreRunE: func(c *cobra.Command, _ []string) error {
			return command.First(
				command.Required(c, "document", "file", "expect-revision"),
				command.Together(c, "dispatch-id", "execution-epoch"),
				command.ValidateSingleStdin(o.file, o.decisionFile),
			)
		},
		RunE: func(_ *cobra.Command, args []string) error { return runUpdate(args[0], o) },
	})
	command.Once(c.Flags(), &o.document, "document", "")
	command.Once(c.Flags(), &o.file, "file", "")
	c.Flags().Uint64Var(&o.revision, "expect-revision", 0, "")
	command.Once(c.Flags(), &o.decisionFile, "contract-decision-file", "")
	command.Once(c.Flags(), &o.dispatchID, "dispatch-id", "")
	c.Flags().Uint64Var(&o.epoch, "execution-epoch", 0, "")
	return c
}

type updateOptions struct {
	document, file, decisionFile, dispatchID string
	revision, epoch                          uint64
}

func runUpdate(task string, o updateOptions) error {
	authorization, authErr := executionAuthorization(o.dispatchID, o.epoch)
	if authErr != nil {
		return command.UsageText(authErr.Error())
	}
	text, err := readUTF8(o.file, command.MaxDocumentInputBytes)
	if err != nil {
		return fail(err)
	}
	decision := ""
	if path := o.decisionFile; path != "" {
		if decision, err = readUTF8(path, command.MaxJSONInputBytes); err != nil {
			return fail(err)
		}
	}
	return withOperationSession(func(ctx context.Context, s *Session) error {
		claim, err := claimFor(s, task)
		if err != nil {
			return fail(err)
		}
		t, err := s.Project.PutDocument(ctx, client.NewKey(), task, api.Document{Path: o.document, Text: text, ExpectedRevision: o.revision, ContractDecision: decision, Authorization: authorization}, claim)
		if err != nil {
			return fail(err)
		}
		return jsonOrLine(updateResult{TaskID: t.TaskID, Document: o.document, Revision: t.Revision}, t.Revision)
	})
}

func readUTF8(path string, maxBytes int64) (string, error) {
	data, err := command.ReadInput(path, maxBytes)
	if err != nil {
		return "", err
	}
	if !utf8.Valid(data) {
		return "", errors.New(config.Text("board.task_document_is_not_valid_utf_8", path))
	}
	return string(data), nil
}

func NewMoveCommand() *cobra.Command {
	var o moveOptions
	c := command.RequireProject(&cobra.Command{
		Use:  "move <task-id> <state>",
		Args: command.Args(2, 2),
		PreRunE: func(c *cobra.Command, args []string) error {
			if err := command.Together(c, "dispatch-id", "execution-epoch"); err != nil {
				return err
			}
			return validateMoveFlags(o, args[1])
		},
	})
	c.RunE = func(_ *cobra.Command, args []string) error { return runMove(args[0], args[1], o) }
	flags := c.Flags()
	flags.StringVar(&o.owner, "owner", "", "")
	flags.StringVar(&o.result, "result", "", "")
	flags.StringVar(&o.reason, "reason", "", "")
	flags.StringVar(&o.decision, "decision", "", "")
	flags.StringVar(&o.duplicateOf, "duplicate-of", "", "")
	flags.Uint64Var(&o.revision, "expect-revision", 0, "")
	command.Once(flags, &o.dispatchID, "dispatch-id", "")
	flags.Uint64Var(&o.epoch, "execution-epoch", 0, "")
	flags.StringVar(&o.deliveryCommit, "delivery-commit", "", "")
	flags.StringVar(&o.disposition, "disposition", "", "")
	o.cmd = c
	return c
}

type moveOptions struct {
	cmd                                                      *cobra.Command
	owner, result, reason, decision, duplicateOf, dispatchID string
	deliveryCommit, disposition                              string
	revision, epoch                                          uint64
}

var claimFlags = []string{"expect-revision", "result", "reason", "duplicate-of", "delivery-commit", "disposition"}

func claimFlagConflict(c *cobra.Command, state string) error {
	if !c.Flags().Changed("owner") {
		return nil
	}
	if state != "working" {
		return command.Usage("cli.error_flag_needs", "--owner", "target state working")
	}
	for _, name := range claimFlags {
		if c.Flags().Changed(name) {
			return command.Usage("cli.error_flags_exclusive", "--owner, --"+name)
		}
	}
	return nil
}

func validateMoveFlags(o moveOptions, state string) error {
	authorization, err := executionAuthorization(o.dispatchID, o.epoch)
	if err != nil {
		return command.UsageText(err.Error())
	}
	if authorization.DispatchID != "" && o.owner != "" {
		return command.Usage("cli.error_flags_exclusive", "--dispatch-id, --owner")
	}
	return claimFlagConflict(o.cmd, state)
}

func runMove(task, state string, o moveOptions) error {
	authorization, _ := executionAuthorization(o.dispatchID, o.epoch)

	return withOperationSessionConfig(func(ctx context.Context, s *Session, cfg *config.Config) error {
		if state == "working" && o.owner != "" {
			return claim(ctx, s, cfg, task, o.owner, o.decision, o.cmd.Flags().Changed("decision"))
		}
		req := api.Move{Authorization: authorization, DeliveryCommit: o.deliveryCommit, State: state, Result: o.result, Reason: o.reason, Decision: o.decision, DuplicateOf: o.duplicateOf}
		if path := o.disposition; path != "" {
			id, err := board.NormalizeTaskID(task)
			if err != nil {
				return fail(err)
			}
			req.Disposition = &board.ArtifactReference{TaskID: id, Path: path}
		}
		if o.cmd.Flags().Changed("expect-revision") {
			v := o.revision
			req.ExpectedRevision = &v
		}
		before, err := s.Project.Show(ctx, task)
		if err != nil {
			return fail(err)
		}
		notices := observeServiceMove(ctx, s, before, state)
		var recorded string
		if state == "done" {
			recorded = s.recordedWorktree(task)
		}
		t, err := s.MoveTask(ctx, task, req)
		if err != nil {
			return fail(err)
		}
		replayed := t.MoveReceipt != nil && t.MoveReceipt.Replayed
		var report string
		if !replayed {
			report = board.CompletionReportSnapshot(t.TaskID, t.State, t.Text, location(s, t.TaskID), cfg, command.NoticeWriter("rules_embedded_fallback"))
			if report != "" && !command.JSON() {
				io.WriteString(stderr, report)
				report = ""
			}
			for _, notice := range notices {
				var text bytes.Buffer
				notice(&text, t)
				if text.Len() > 0 {
					remark("issue_result_handoff", strings.TrimRight(text.String(), "\n"))
				}
			}
		}
		if reclaimsAfterMove(t.State, authorization.DispatchID, replayed) {
			reclaimAfterDone(ctx, s, cfg, t)
		}
		if t.State == "done" {
			if warning := cleanTaskEvidence(s, ctx, t.TaskID, recorded).Warning(); warning != "" {
				remark("evidence_cleanup", warning)
			}
		}
		if authorization.DispatchID != "" {
			if t.MoveReceipt == nil || t.MoveReceipt.Dispatch == nil {
				return fail(&api.Error{Code: api.CodeEvidenceIncomplete, Message: config.Text("remote.dispatch_receipt_missing")})
			}
			return emit(boundMoveResult{MoveReceipt: t.MoveReceipt, CompletionReport: report})
		}
		if command.JSON() {
			return emitResult(moveResult{taskRef: newTaskRef(s, t), Replayed: replayed, CompletionReport: report})
		}
		return printTask(s, t)
	})
}

func reclaimRefusal(current *api.ClaimView, execution string) error {
	if current == nil || current.ExecutionID != execution {
		return nil
	}
	key := "remote.execution_cannot_reclaim"
	if api.ClaimStands(current.Status) {
		key = "remote.execution_already_holder"
	}
	return &api.Error{Code: api.CodeLeaseInvalid, Message: config.Text(key)}
}

func claim(ctx context.Context, s *Session, cfg *config.Config, task, owner, decision string, decisionGiven bool) error {
	execution := os.Getenv(EnvExecutionID)
	if execution == "" {
		execution = NewExecutionID()
	}
	req := api.ClaimRequest{ClientID: s.Client.ClientID(), ExecutionID: execution, Owner: owner, Decision: decision}
	var grant api.ClaimGrant
	var err error
	send := s.Project.Claim
	var current api.Task
	var cwd string
	if decisionGiven {
		if strings.TrimSpace(decision) == "" {
			return fail(&api.Error{Code: api.CodeInvalidRequest, Message: config.Text("remote.reclaim_decision_required")})
		}
		if s.Client.Protocol() < 7 {
			return fail(&api.Error{Code: api.CodeProtocolIncompatible, Message: config.Text("remote.reclaim_server_old")})
		}
		var serr error
		current, serr = s.Project.Show(ctx, task)
		if serr != nil {
			return fail(serr)
		}
		if current.SharedWorktreeID != "" || board.HandoffToFrom(current.Text) != "" || current.State == "handed_off" {
			return fail(&api.Error{Code: api.CodeHandoffInvalid, Message: config.Text("launch.handoff_start_not_enabled", current.TaskID)})
		}
		req.ExpectedRevision = current.Revision
		if current.Claim != nil {
			req.ExpectedGeneration = current.Claim.Generation
		}
		if err := reclaimRefusal(current.Claim, execution); err != nil {
			return fail(err)
		}
		send = s.Project.Reclaim
	} else {
		var serr error
		current, serr = s.Project.Show(ctx, task)
		if serr != nil {
			return fail(serr)
		}
		if current.SharedWorktreeID != "" || board.HandoffToFrom(current.Text) != "" || current.State == "handed_off" {
			return fail(&api.Error{Code: api.CodeHandoffInvalid, Message: config.Text("launch.handoff_start_not_enabled", current.TaskID)})
		}
		req.ExpectedRevision = current.Revision
		if board.TaskGroupFrom(current.Text) == "" {
			var cwdErr error
			cwd, cwdErr = os.Getwd()
			if cwdErr != nil {
				return fail(cwdErr)
			}
		}
	}
	key := client.NewKey()
	err = s.WithCurrentPolicy(ctx, func(revision uint64, branchMode string) error {
		req.PolicyRevision, req.BranchMode = revision, branchMode
		if !decisionGiven && board.TaskGroupFrom(current.Text) == "" {
			effCfg := *cfg
			if branchMode != "" {
				effCfg.Git.BranchMode = branchMode
			}
			attest, verr := s.VerifyStandalonePrerequisites(ctx, cwd, &effCfg, current)
			if verr != nil {
				return verr
			}
			if s.Client.Protocol() >= api.PrerequisiteProtocolVersion {
				req.PrerequisiteCheck = attest
			}
		}
		var sendErr error
		grant, sendErr = send(ctx, key, task, req)
		return sendErr
	}, nil)
	if err != nil {
		return fail(err)
	}
	credential := Credential{
		ServerURL: s.ServerURL, ClientID: s.Client.ClientID(), ProjectID: s.Info.ID, TaskID: grant.Task.TaskID,
		ExecutionID: execution, Generation: grant.Claim.Generation, Token: grant.Token,
		RenewInterval: grant.RenewInterval, TTL: grant.TTL, RenewedAt: time.Now().UTC(),
	}
	if err := s.SaveCredential(credential); err != nil {
		return fail(err)
	}
	if notice, err := EnsureWorkerChecked(s.Home); err != nil {
		remark("worker_start_failed", config.Text("remote.worker_start_failed", err.Error()))
	} else if notice != "" {
		remark("worker_version_warning", notice)
	}
	if command.JSON() {
		return emitResult(claimResult{taskRef: newTaskRef(s, grant.Task), Generation: grant.Claim.Generation, ExecutionID: execution})
	}
	fmt.Fprintln(stdout, location(s, grant.Task.TaskID))
	fmt.Fprintln(stderr, config.Text("remote.claimed", grant.Task.TaskID, grant.Claim.Generation, execution))
	return nil
}

func NewPickCommand() *cobra.Command {
	return command.RequireProject(&cobra.Command{
		Use:  "pick [task-id]",
		Args: command.Args(0, 1),

		PreRunE: func(_ *cobra.Command, args []string) error {
			if len(args) == 0 && command.JSON() {
				return command.Interactive(config.Text("remote.interactive_select_task"))
			}
			return nil
		},
		RunE: func(_ *cobra.Command, args []string) error { return runPick(args) },
	})
}

func runPick(args []string) error {
	return withOperationSession(func(ctx context.Context, session *Session) error {
		var task api.TaskSummary
		var err error
		if len(args) == 0 {
			task, err = SelectTask(ctx, session, "backlog", os.Stdin, stdout)
		} else {
			var current api.Task
			current, err = session.Project.Show(ctx, args[0])
			task = api.TaskSummary{TaskID: current.TaskID, Revision: current.Revision, State: current.State}
		}
		if err != nil {
			return fail(err)
		}
		revision := task.Revision
		moved, err := session.MoveTask(ctx, task.TaskID, api.Move{State: "todo", ExpectedRevision: &revision})
		if err != nil {
			return fail(err)
		}
		return printTask(session, moved)
	})
}

func executionAuthorization(id string, epoch uint64) (board.ExecutionAuthorization, error) {
	if id == "" && epoch == 0 {
		return board.ExecutionAuthorization{}, nil
	}
	if id == "" || epoch == 0 || !api.ValidIdentity(id) {
		return board.ExecutionAuthorization{}, errors.New("invalid dispatch authorization")
	}
	return board.ExecutionAuthorization{DispatchID: id, Epoch: epoch}, nil
}

type MoveObserver func(context.Context, *Session, api.Task, string) func(io.Writer, api.Task)

var moveNotices struct {
	sync.Mutex
	observers []MoveObserver
}

func RegisterMoveObserver(observer MoveObserver) {
	moveNotices.Lock()
	defer moveNotices.Unlock()
	moveNotices.observers = append(moveNotices.observers, observer)
}

func observeServiceMove(ctx context.Context, s *Session, task api.Task, target string) []func(io.Writer, api.Task) {
	moveNotices.Lock()
	observers := slices.Clone(moveNotices.observers)
	moveNotices.Unlock()
	var notices []func(io.Writer, api.Task)
	for _, observer := range observers {
		if notice := observer(ctx, s, task, target); notice != nil {
			notices = append(notices, notice)
		}
	}
	return notices
}

type taskRef struct {
	TaskID   string `json:"task_id"`
	State    string `json:"state"`
	Location string `json:"location"`
	Revision uint64 `json:"revision"`
}

func newTaskRef(s *Session, t api.Task) taskRef {
	return taskRef{TaskID: t.TaskID, State: t.State, Location: location(s, t.TaskID), Revision: t.Revision}
}

func printTask(s *Session, t api.Task) error {
	return jsonOrLine(newTaskRef(s, t), location(s, t.TaskID))
}

type updateResult struct {
	TaskID   string `json:"task_id"`
	Document string `json:"document"`
	Revision uint64 `json:"revision"`
}

type moveResult struct {
	taskRef
	Replayed         bool   `json:"replayed"`
	CompletionReport string `json:"completion_report,omitempty"`
}

type boundMoveResult struct {
	*api.MoveReceipt
	CompletionReport string `json:"completion_report,omitempty"`
}

type claimResult struct {
	taskRef
	Generation  uint64 `json:"generation"`
	ExecutionID string `json:"execution_id"`
}

type bindResult struct {
	Binding     string `json:"binding"`
	ProjectName string `json:"project_name"`
	ProjectID   string `json:"project_id"`
	ServerURL   string `json:"server_url"`
	BoardPath   string `json:"board_path,omitempty"`

	RulesFiles []string `json:"rules_files,omitempty"`

	Registration *registrationResult `json:"host_registration,omitempty"`
}

type registrationResult struct {
	Root     string `json:"root,omitempty"`
	Replaced string `json:"replaced,omitempty"`
	Skipped  string `json:"skipped,omitempty"`
}

type guardResult struct {
	Path    string `json:"path"`
	Allowed bool   `json:"allowed"`
}

type requestList struct {
	Requests []api.CollabRequest `json:"requests"`
}

func SelectTask(ctx context.Context, session *Session, state string, input io.Reader, output io.Writer) (api.TaskSummary, error) {
	list, err := session.Project.List(ctx, state)
	if err != nil {
		return api.TaskSummary{}, err
	}
	if len(list.Tasks) == 0 {
		return api.TaskSummary{}, errors.New(config.Text("board.no_tasks_in", state))
	}
	for i, task := range list.Tasks {
		if _, err := fmt.Fprintf(output, "%d. %s\t%s\n", i+1, task.TaskID, task.Title); err != nil {
			return api.TaskSummary{}, err
		}
	}
	reader := bufio.NewReader(io.LimitReader(input, 65536))
	for {
		if _, err := fmt.Fprint(output, config.Text("board.choose_a_task_number")); err != nil {
			return api.TaskSummary{}, err
		}
		line, err := reader.ReadString('\n')
		if err != nil {
			return api.TaskSummary{}, errors.New(config.Text("board.no_task_selected_specify_task_id"))
		}
		choice, err := strconv.Atoi(strings.TrimSpace(line))
		if err == nil && choice >= 1 && choice <= len(list.Tasks) {
			return list.Tasks[choice-1], nil
		}
		if _, err := fmt.Fprintln(output, config.Text("board.enter_a_number_from_1_to", strconv.Itoa(len(list.Tasks)))); err != nil {
			return api.TaskSummary{}, err
		}
	}
}

func ClaimAgent(claim *api.ClaimView, serverNow, localNow time.Time) board.ListAgent {
	result := board.ListAgent{Status: "unknown", RuntimeState: "unknown", Reason: config.Text("remote.agent_observation_pending"), ObservedAt: localNow.Format(time.RFC3339Nano)}
	if claim == nil {
		return result
	}
	switch claim.Status {
	case api.ClaimLost:
		result.Reason = config.Text("remote.lease_lost_agent_unknown")
	case api.ClaimLapsed:
		result.Reason = config.Text("remote.lease_lapsed_agent_unknown", serverNow.Sub(claim.ExpiresAt).Round(time.Second).String())
	}
	observation := claim.Observation
	if observation == nil {
		return result
	}
	if serverNow.IsZero() {
		serverNow = localNow
	}
	result.ObservedAt = localNow.Add(observation.ObservedAt.Sub(serverNow)).Format(time.RFC3339Nano)
	result.Reason = observation.Reason
	if observation.Status == "stopped" {
		result.Status = "stopped"
		result.RuntimeState = "stopped"
		result.Valid = true
		return result
	}
	ttl := claim.ExpiresAt.Sub(claim.RenewedAt)
	age := serverNow.Sub(observation.ObservedAt)
	if !api.ClaimStands(claim.Status) || age < 0 || age > ttl {
		result.Reason = config.Text("remote.agent_observation_stale")
		return result
	}
	if observation.Status == "alive" {
		result.Status = "alive"
		result.RuntimeState = observation.RuntimeState
		result.Valid = true
	}
	return result
}

func (s *Session) ResolveStartBase(ctx context.Context, dir, branch string) (string, error) {
	if err := s.transport().Verify(ctx, dir); err != nil {
		return "", err
	}
	ref := "refs/heads/" + branch

	text, err := s.transport().ListRefs(ctx, dir, ref)
	if err != nil {
		return "", err
	}
	commit := ""
	for line := range strings.SplitSeq(text, "\n") {
		sha, name, found := strings.Cut(strings.TrimSpace(line), "\t")
		if !found || name != ref {
			continue
		}
		if commit != "" || !api.CommitSHA(sha) {
			return "", errors.New(config.Text("remote.git_full_sha"))
		}
		commit = sha
	}
	if commit == "" {
		return "", s.transportFailure("start_branch_missing", branch)
	}
	if err := s.FetchCommit(ctx, dir, commit); err != nil {
		return "", err
	}
	return commit, nil
}

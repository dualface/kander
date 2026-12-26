package issue

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
)

type RepositoryResolver interface {
	ResolveRepository(ctx context.Context, directory string, explicit string) (Repository, error)
}

var (
	importCard      = importThroughServer
	startTriage     = triageThroughServer
	openResultBoard = openResultBoardThroughServer
)

func importThroughServer(ctx context.Context, provider IssueProvider, repository Repository, number int, options ImportOptions) (ImportResult, error) {
	session, _, finish, err := openServerSession(ctx, true)
	if err != nil {
		return ImportResult{}, err
	}
	defer finish()
	if options.languageFromConfig {
		options.Language = session.cfg.AgentLanguage
	}
	return ImportRemote(session.ctx, session.session, provider, repository, number, options)
}

func triageThroughServer(ctx context.Context, provider IssueProvider, repository Repository, number int, options TriageOptions) (TriageOutcome, error) {
	session, cwd, finish, err := openServerSession(ctx, true)
	if err != nil {
		return TriageOutcome{}, err
	}
	defer finish()
	return StartRemoteTriage(session.ctx, session.session, provider, remote.ProjectDir(cwd), repository, number, options, false)
}

func openResultBoardThroughServer(ctx context.Context) (context.Context, string, func(), error) {
	session, cwd, finish, err := openServerSession(ctx, false)
	if err != nil {
		return ctx, "", func() {}, err
	}
	root, err := session.session.LocalDataRoot()
	if err != nil {
		finish()
		return ctx, "", func() {}, err
	}
	return WithRemoteResult(session.ctx, session.session, cwd), root, finish, nil
}

type serverSession struct {
	ctx     context.Context
	session *remote.Session
	cfg     *config.Config
}

func openServerSession(ctx context.Context, missingOK bool) (serverSession, string, func(), error) {
	cfg, err := config.Load(missingOK)
	if err != nil {
		return serverSession{}, "", nil, err
	}
	if err := remote.RequireBinding(cfg); err != nil {
		return serverSession{}, "", nil, err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return serverSession{}, "", nil, err
	}
	session, err := remote.Open(ctx, cfg, cwd)
	if err != nil {
		return serverSession{}, "", nil, err
	}
	operationCtx, finish := session.OperationContext(ctx)
	return serverSession{ctx: operationCtx, session: session, cfg: cfg}, cwd, finish, nil
}

func NewCommand(factory func() IssueProvider) *cobra.Command {
	return newCommand(factory, os.Stdout, os.Stderr)
}

func newCommand(factory func() IssueProvider, stdout, stderr io.Writer) *cobra.Command {
	return command.Group("issue",
		newRepoCommand(factory, stdout, stderr),
		newListCommand(factory, stdout, stderr),
		newShowCommand(factory, stdout, stderr),
		command.RequireProject(newImportCommand(factory, stdout, stderr)),
		command.RequireProject(newResultCommand(factory, stdout, stderr), "schema"),
		command.RequireProject(newTriageCommand(factory, stdout, stderr)),
	)
}

func nonBlank(name string) func(string) error {
	return func(value string) error {
		if strings.TrimSpace(value) == "" {
			return command.Usage("issue.error_missing_value", "--"+name)
		}
		return nil
	}
}

func addRepoFlag(c *cobra.Command, repository *string) {
	command.Checked(c.Flags(), repository, "repo", "", nonBlank("repo"))
}

func numberArgs(c *cobra.Command, args []string) error {
	if err := command.Args(1, 1)(c, args); err != nil {
		return err
	}
	if number, err := strconv.Atoi(strings.TrimSpace(args[0])); err != nil || number <= 0 {
		return command.Usage("issue.error_invalid_value", "NUMBER", args[0])
	}
	return nil
}

func issueNumber(args []string) int {
	number, _ := strconv.Atoi(strings.TrimSpace(args[0]))
	return number
}

type repoOptions struct {
	repository string
	hasRepo    bool
}

func newRepoCommand(factory func() IssueProvider, stdout, stderr io.Writer) *cobra.Command {
	var options repoOptions
	c := &cobra.Command{Use: "repo", Args: command.Args(0, 0)}
	c.RunE = func(*cobra.Command, []string) error {
		options.hasRepo = c.Flags().Changed("repo")
		return command.Exit(runRepo(factory, options, stdout, stderr))
	}
	addRepoFlag(c, &options.repository)
	return c
}

func runRepo(factory func() IssueProvider, options repoOptions, stdout, stderr io.Writer) int {
	repository, code := resolveRepository(factory(), options.repository, options.hasRepo, stderr)
	if code != 0 {
		return code
	}
	if command.JSON() {
		return command.Result(repositoryView(repository))
	}
	writeRepositoryText(stdout, repository)
	return 0
}

type triageCommandOptions struct {
	repository string
	hasRepo    bool
	number     int
	card       string
	agent      string
	launcher   string
}

func newTriageCommand(factory func() IssueProvider, stdout, stderr io.Writer) *cobra.Command {
	var options triageCommandOptions
	c := &cobra.Command{Use: "triage NUMBER", Args: numberArgs}
	c.RunE = func(_ *cobra.Command, args []string) error {
		options.hasRepo, options.number = c.Flags().Changed("repo"), issueNumber(args)
		return command.Exit(runTriage(factory, options, stdout, stderr))
	}
	addRepoFlag(c, &options.repository)
	command.Checked(c.Flags(), &options.card, "card", "", nonBlank("card"))
	command.Checked(c.Flags(), &options.agent, "agent", "", nonBlank("agent"))
	command.Checked(c.Flags(), &options.launcher, "launcher", "", nonBlank("launcher"))
	return c
}

func runTriage(factory func() IssueProvider, options triageCommandOptions, stdout, stderr io.Writer) int {
	if err := gateLauncher(options.launcher); err != nil {
		return failTriage(stderr, err, 1)
	}
	provider := factory()
	repository, code := resolveRepository(provider, options.repository, options.hasRepo, stderr)
	if code != 0 {
		return code
	}

	ctx, cancel := commandContext()
	defer cancel()
	triageOptions := TriageOptions{CardID: options.card, Agent: options.agent, Launcher: options.launcher}
	outcome, err := startTriage(ctx, provider, repository, options.number, triageOptions)
	if err != nil {
		return failTriage(stderr, err, 1)
	}
	identity := triageIdentity(repository, options.number)
	if command.JSON() {
		for _, warning := range outcome.Warnings {
			command.Notify("launch_warning", warning)
		}
		return command.Result(triageView{Agent: outcome.Agent, Launcher: outcome.Launcher, Issue: identity, Address: outcome.Address})
	}
	if outcome.Address == "" {
		fmt.Fprintln(stdout, config.Text("issue.triage_started_no_address", outcome.Agent, outcome.Launcher, identity))
	} else {
		fmt.Fprintln(stdout, config.Text("issue.triage_started", outcome.Agent, outcome.Launcher, identity, outcome.Address))
	}
	for _, warning := range outcome.Warnings {
		fmt.Fprintln(stdout, warning)
	}
	return 0
}

type triageView struct {
	Agent    string `json:"agent"`
	Launcher string `json:"launcher"`
	Issue    string `json:"issue"`
	Address  string `json:"address"`
}

func triageIdentity(repository Repository, number int) string {
	return repository.Owner + "/" + repository.Name + "#" + strconv.Itoa(number)
}

func formatTriageError(err error) string {
	return "kander issue: " + TriageError(err)
}

func commandContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 60*time.Second)
}

func resolveRepository(provider IssueProvider, explicit string, hasRepo bool, stderr io.Writer) (Repository, int) {
	directory, err := os.Getwd()
	if err != nil {
		return Repository{}, fail(stderr, err, 1)
	}
	ctx, cancel := commandContext()
	defer cancel()
	if provider == nil {
		return Repository{}, fail(stderr, errors.New(config.Text("issue.error_cli_unavailable", "no repository provider is registered")), 1)
	}
	value := explicit
	if !hasRepo {
		value = ""
	}
	repository, err := provider.ResolveRepository(ctx, directory, value)
	if err != nil {
		return Repository{}, fail(stderr, err, 1)
	}
	return repository, 0
}

type repositoryJSON struct {
	Host    string `json:"host"`
	Owner   string `json:"owner"`
	Name    string `json:"name"`
	URL     string `json:"url"`
	Private bool   `json:"private"`
	Remote  string `json:"remote"`
}

func repositoryView(repository Repository) repositoryJSON {
	return repositoryJSON{
		Host:    repository.Host,
		Owner:   repository.Owner,
		Name:    repository.Name,
		URL:     repository.URL,
		Private: repository.Private,
		Remote:  repository.Remote,
	}
}

func writeRepositoryText(w io.Writer, repository Repository) {
	fmt.Fprintln(w, config.Text("issue.repo_identity", repository.Host, repository.Owner, repository.Name, repository.URL))
	visibility := config.Text("issue.repo_visibility_public")
	if repository.Private {
		visibility = config.Text("issue.repo_visibility_private")
	}
	fmt.Fprintln(w, config.Text("issue.repo_visibility", visibility))
	if repository.Remote != "" {
		fmt.Fprintln(w, config.Text("issue.repo_remote", repository.Remote))
	}
}

func formatError(err error) string {
	return "kander issue: " + Message(err)
}

func init() { command.RegisterClassifier(classify) }

func classify(err error) (code, message string, ok bool) {
	var structured *Error
	if !errors.As(err, &structured) {
		return "", "", false
	}
	return "issue_" + strings.ReplaceAll(string(structured.Kind), "-", "_"), Message(err), true
}

func fail(stderr io.Writer, err error, status int) int {
	return failWith(stderr, err, status, Message)
}

func failTriage(stderr io.Writer, err error, status int) int {
	return failWith(stderr, err, status, TriageError)
}

func failWith(stderr io.Writer, err error, status int, text func(error) string) int {
	status = explicitStatus(err, status)
	msg := text(err)
	if command.JSON() {
		return command.FailStatus(status, &command.Failure{Err: err, Status: status, Code: codeOf(err), Message: msg})
	}
	fmt.Fprintln(stderr, "kander issue: "+msg)
	return status
}

func explicitStatus(err error, status int) int {
	var failure *command.Failure
	if errors.As(err, &failure) && failure.Status != 0 {
		return failure.Status
	}
	return status
}

func codeOf(err error) string {
	code, _ := command.Describe(err)
	return code
}

package remote

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/servicectl"
)

func NewProjectCommand(listOffline func(dataDir string) ([]api.Project, error)) *cobra.Command {
	return command.Group("project",
		newProjectListCommand(listOffline),
		newProjectShowCommand(),
		newProjectRenameCommand(),
		newProjectRebindCommand(),
		newProjectSetServerCommand(),
		newPolicyCommand(),
	)
}

type projectTarget struct {
	server, project           string
	serverGiven, projectGiven bool
}

func (t projectTarget) apply(cfg *config.Config) error {
	if t.projectGiven && !api.ValidProjectName(t.project) {
		return command.Usage("project.invalid_name", command.Escape(t.project))
	}
	before := *cfg
	if t.serverGiven {
		cfg.Server.URL = strings.TrimRight(strings.TrimSpace(t.server), "/")
		if cfg.Server.URL == "" {
			return command.Usage("project.invalid_server", command.Escape(t.server))
		}
	}
	if t.projectGiven {
		cfg.Project.Name = t.project
	}
	if !sameServer(config.ServerURL(&before), config.ServerURL(cfg)) || before.Project.Name != cfg.Project.Name {
		cfg.Project.ID = ""
	}
	return nil
}

func sameServer(a, b string) bool { return config.PolicyOrigin(a) == config.PolicyOrigin(b) }

type projectClient struct {
	*client.Client
	ctx       context.Context
	release   func()
	home      string
	serverURL string
}

func openProjectClient(cfg *config.Config, dir string) (*projectClient, error) {
	ctx, cancel := commandContext()
	p, err := connectProjectClient(ctx, cfg)
	if err != nil {
		cancel()
		return nil, unreachableWithSources(err, cfg, dir)
	}
	finish := p.release
	p.release = func() { finish(); cancel() }
	return p, nil
}

func connectProjectClient(ctx context.Context, cfg *config.Config) (*projectClient, error) {
	home, err := Home()
	if err != nil {
		return nil, err
	}
	id, err := existingClientID(home)
	if err != nil {
		return nil, err
	}
	c, err := client.New(config.ServerURL(cfg), cmp.Or(id, client.NewKey()))
	if err != nil {
		return nil, err
	}
	prompted, err := prepareServerWith(ctx, c, cfg, OpenOptions{})
	if err != nil {
		return nil, err
	}
	release := func() {}
	if prompted {
		ctx, release = servicectl.FreshTimeoutContext(ctx, 2*time.Minute)
	}
	return &projectClient{Client: c, ctx: ctx, release: release, home: home, serverURL: config.ServerURL(cfg)}, nil
}

func (p *projectClient) identify() error {
	id, err := ClientID(p.home)
	if err != nil {
		return err
	}
	c, err := p.Client.WithIdentity(id)
	if err != nil {
		return err
	}
	p.Client = c
	return nil
}

func (p *projectClient) renewBudget() {
	previous := p.release
	ctx, cancel := servicectl.FreshTimeoutContext(p.ctx, 2*time.Minute)
	p.ctx, p.release = ctx, func() { cancel(); previous() }
}

func newProjectListCommand(listOffline func(dataDir string) ([]api.Project, error)) *cobra.Command {
	var target projectTarget
	var data string
	c := &cobra.Command{Use: "list", Args: command.Args(0, 0)}
	c.RunE = func(*cobra.Command, []string) error {
		target.serverGiven = c.Flags().Changed("server")
		if !c.Flags().Changed("data") {
			return runProjectList(target)
		}
		if target.serverGiven {
			return command.Usage("cli.error_flags_exclusive", "--data, --server")
		}
		if strings.TrimSpace(data) == "" {
			return command.Usage("project.data_empty")
		}
		projects, err := listOffline(data)
		if err != nil {
			return fail(err)
		}
		return printProjects(projects)
	}
	c.Flags().StringVar(&target.server, "server", "", "")
	c.Flags().StringVar(&data, "data", "", "")
	return c
}

func runProjectList(target projectTarget) error {
	cfg, err := config.Load(false)
	if err != nil {
		return fail(err)
	}
	if err := target.apply(cfg); err != nil {
		return err
	}
	dir, _ := os.Getwd()
	p, err := openProjectClient(cfg, dir)
	if err != nil {
		return fail(err)
	}
	defer p.release()
	list, err := p.Projects(p.ctx)
	if err != nil {
		return fail(unreachableWithSources(err, cfg, dir))
	}
	return printProjects(list.Projects)
}

func printProjects(projects []api.Project) error {
	if command.JSON() {
		if projects == nil {
			projects = []api.Project{}
		}
		return emitResult(api.ProjectList{Projects: projects})
	}
	for _, p := range projects {
		binding := cmp.Or(p.Remote, "-")
		if clientID, digest, local := api.ParseLocalRemote(p.Remote); local {
			binding = fmt.Sprintf("local (client %s, repository %s)", clientID, digest[:12])
		}
		fmt.Fprintf(stdout, "%s\n  id:      %s\n  remote:  %s\n  created: %s\n  board:   %s\n", p.Name, p.ID, binding, p.CreatedAt.Format(time.RFC3339), p.BoardPath)
	}
	return nil
}

func newProjectShowCommand() *cobra.Command {
	var target projectTarget
	c := &cobra.Command{Use: "show [name]", Args: command.Args(0, 1)}
	c.RunE = func(_ *cobra.Command, args []string) error {
		target.serverGiven = c.Flags().Changed("server")
		if len(args) == 1 {
			target.project, target.projectGiven = args[0], true
		}
		return runProjectShow(target)
	}
	c.Flags().StringVar(&target.server, "server", "", "")
	return c
}

func runProjectShow(target projectTarget) error {
	cfg, err := config.Load(false)
	if err != nil {
		return fail(err)
	}
	if err := target.apply(cfg); err != nil {
		return err
	}
	if err := RequireBinding(cfg); err != nil {
		return fail(err)
	}
	if target.projectGiven {
		cfg.Project.ID = ""
	}
	dir, _ := os.Getwd()
	p, err := openProjectClient(cfg, dir)
	if err != nil {
		return fail(err)
	}
	defer p.release()
	info, err := p.boundProject(cfg)
	if err != nil {
		return fail(unreachableWithSources(err, cfg, dir))
	}
	if info.Name != cfg.Project.Name {
		remark("project_renamed", config.Text("remote.project_renamed", cfg.Project.Name, info.ID, info.Name))
	}
	if command.JSON() {
		return emitResult(info)
	}
	fmt.Fprintln(stdout, config.Text("project.show_name", info.Name))
	fmt.Fprintln(stdout, config.Text("project.show_id", info.ID))
	fmt.Fprintln(stdout, config.Text("remote.project_repository_binding", ReadableBinding(info.Remote)))
	if info.BoardPath != "" {
		fmt.Fprintln(stdout, config.Text("remote.project_board_path", info.BoardPath))
	}
	return printPolicySummary(info.Policy)
}

func (p *projectClient) boundProject(cfg *config.Config) (api.Project, error) {
	if cfg.Project.ID == "" {
		return p.ProjectByName(p.ctx, cfg.Project.Name)
	}
	info, status, err := fetchProjectByID(p.ctx, p.Client, cfg.Project.ID, false)
	if status == ProjectLookupNotFound {
		return api.Project{}, projectIDMissingError(cfg, err)
	}
	return info, err
}

func printPolicySummary(policy *api.ProjectPolicy) error {
	switch {
	case policy == nil:
		fmt.Fprintln(stdout, config.Text("project.show_policy_unsupported"))
	case policy.Revision == 0:
		fmt.Fprintln(stdout, config.Text("policy.show_unset"))
	default:
		return printPolicy(*policy)
	}
	return nil
}

func projectDirectory(args []string) (string, error) {
	if len(args) == 0 {
		return os.Getwd()
	}
	return filepath.Abs(args[0])
}

func confirmChange(ctx context.Context, prompt string, yes bool) bool {
	if yes {
		return true
	}
	if cancelled(ctx) {
		return false
	}
	fmt.Fprint(stderr, prompt)
	return confirmAnswer(ctx, policyPromptIn)
}

func cancelled(ctx context.Context) bool { return errors.Is(ctx.Err(), context.Canceled) }

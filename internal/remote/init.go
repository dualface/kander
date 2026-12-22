package remote

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/statemachine/clientrebind"
)

func NewInitCommand() *cobra.Command {
	var url, name string
	var local bool
	c := &cobra.Command{
		Use:  "init [project-path]",
		Args: command.Args(0, 1),
	}
	c.RunE = func(_ *cobra.Command, args []string) error {
		return runInit(args, url, c.Flags().Changed("server"), name, c.Flags().Changed("project"), local)
	}
	c.Flags().StringVar(&url, "server", "", "")
	c.Flags().StringVar(&name, "project", "", "")
	c.Flags().BoolVar(&local, "local", false, "")
	return c
}

func runInit(args []string, url string, urlGiven bool, name string, nameGiven, local bool) error {
	dir, err := projectDirectory(args)
	if err != nil {
		return fail(err)
	}
	location, err := config.ResolveOverlayLocation(dir)
	if err != nil {
		return fail(err)
	}
	baseline, err := config.ReadOverlayFile(location.Path)
	if err != nil {
		return fail(err)
	}
	raw, err := config.LoadScopeDocument(false)
	if err != nil {
		return fail(err)
	}
	overlay := config.CloneOverlay(baseline)
	if urlGiven {
		config.OverlaySet(overlay, url, "server", "url")
	}
	if nameGiven {
		config.OverlaySet(overlay, name, "project", "name")
	}
	retarget := (urlGiven || nameGiven) && bindingTargetChanged(raw, baseline, overlay)
	if retarget {
		config.OverlayDelete(overlay, "project", "id")
	}
	cfg, err := config.MergeOverlayOnRaw(raw, overlay)
	if err != nil {
		return fail(err)
	}
	if retarget {
		cfg.Project.ID = ""
	}
	ctx, cancel := commandContext()
	defer cancel()
	session, err := OpenWith(ctx, cfg, dir, OpenOptions{QuietPolicy: true, LocalBinding: local, ReplaceMissingProject: true})
	if err != nil {
		return fail(err)
	}
	if session.localBindingDeferred {
		remark("local_binding_deferred", config.Text("remote.local_binding_deferred"))
	}

	if urlGiven || nameGiven || cfg.Project.ID != session.Info.ID {
		config.OverlaySet(overlay, session.Info.Name, "project", "name")
		config.OverlaySet(overlay, session.Info.ID, "project", "id")
		if _, err := config.SaveOverlayIfUnchanged(location.Path, overlay, baseline); err != nil {
			return fail(err)
		}
	}
	registration, err := registerCheckout(session.Home, session.ServerURL, session.Info, dir)
	if err != nil {
		return fail(err)
	}
	if command.JSON() {
		rules := writeProjectReferences(dir, cfg)
		rules.report(bindingKind(session.Info.Remote) != "origin")
		initPolicyStep(ctx, session, cfg)
		return command.Exit(command.Result(bindResult{Binding: bindingKind(session.Info.Remote), ProjectName: session.Info.Name, ProjectID: session.Info.ID, ServerURL: session.ServerURL, BoardPath: session.Info.BoardPath, RulesFiles: rules.Written, Registration: &registration}))
	}
	fmt.Fprintln(stdout, config.Text("remote.project_bound", session.Info.Name, session.Info.ID, session.ServerURL))
	fmt.Fprintln(stdout, config.Text("remote.project_repository_binding", ReadableBinding(session.Info.Remote)))
	if session.Info.BoardPath != "" {
		fmt.Fprintln(stdout, config.Text("remote.project_board_path", session.Info.BoardPath))
	}
	registration.report()
	writeProjectReferences(dir, cfg).report(bindingKind(session.Info.Remote) != "origin")
	initPolicyStep(ctx, session, cfg)
	return nil
}

func bindingTargetChanged(raw, baseline, overlay map[string]any) bool {
	previous, err := config.MergeOverlayOnRaw(raw, baseline)
	if err != nil {
		return true
	}
	target := config.CloneOverlay(overlay)
	config.OverlayDelete(target, "project", "id")
	next, err := config.MergeOverlayOnRaw(raw, target)
	return err != nil || config.ServerURL(previous) != config.ServerURL(next) || previous.Project.Name != next.Project.Name
}

func registerCheckout(home, serverURL string, info api.Project, dir string) (registrationResult, error) {
	root, ok := RegistrationRoot(dir)
	if !ok {
		return registrationResult{Skipped: config.Text("host.registration_not_git", dir)}, nil
	}
	previous, err := RegisterProject(home, serverURL, info.ID, info.Name, root, time.Now())
	if err != nil {
		return registrationResult{}, err
	}
	return registrationResult{Root: root, Replaced: previous}, nil
}

func (r registrationResult) report() {
	switch {
	case r.Skipped != "":
		remark("host_registration_skipped", r.Skipped)
	case r.Replaced != "":
		fmt.Fprintln(stdout, config.Text("host.registration_replaced", r.Root, r.Replaced))
	default:
		fmt.Fprintln(stdout, config.Text("host.registration_written", r.Root))
	}
}

func initPolicyStep(ctx context.Context, session *Session, cfg *config.Config) {
	policy := session.Info.Policy
	if policy != nil && policy.Revision > 0 {
		return
	}
	if policy == nil || !policyInteractive() {
		remark(config.NoticePolicyUnset, config.Text("policy.unset"))
		return
	}
	written, err := initializePolicy(ctx, session, config.LocalPolicyValues(cfg), true)
	switch {
	case err != nil:
		remark("project_policy_init_failed", config.Text("policy.init_failed", err.Error()))
	case written != nil:
		fmt.Fprintln(stdout, config.Text("policy.written", written.Revision, written.Epoch))
	}
}

const (
	noticeRulesCommit            = "project_rules_commit"
	noticeRulesNotGit            = "project_rules_not_git"
	noticeRulesNotWritten        = "project_rules_not_written"
	noticeRulesFallbackUnloaded  = "project_rules_fallback_unloaded"
	noticeRulesReferenceInactive = "project_rules_reference_inactive"
	noticeRulesImportInactive    = "project_rules_import_inactive"
	noticeRulesDuplicateLeft     = "project_rules_duplicate_left"
)

type initRules struct {
	Written []string

	Present []string

	Via []initRulesVia

	Fallback []initRulesFallback
}

type initRulesFallback struct {
	Declared string
	Target   string
}

type initRulesVia struct {
	Target  string
	Imports string
}

func writeProjectReferences(dir string, cfg *config.Config) initRules {
	var out initRules
	main, err := config.MainWorktree(dir)
	if err != nil {
		remark(noticeRulesNotWritten, config.Text("projectrules.init_failed", dir, err.Error()))
		return out
	}
	if main == "" {
		remark(noticeRulesNotGit, config.Text("projectrules.init_not_git", dir))
		return out
	}
	paths, err := config.GlobalInstallPaths()
	if err == nil {
		var project install.ProjectRules
		if project, err = install.NewProjectRules(main, paths); err == nil {
			out.collect(install.EnsureProjectReferences(project, cfg))
			return out
		}
	}
	remark(noticeRulesNotWritten, config.Text("projectrules.init_failed", main, err.Error()))
	return out
}

func (r *initRules) collect(results []install.AgentIntegration) {
	for _, item := range results {
		label := install.AgentLabelList([]string{item.Agent})
		if item.Err != nil {
			remark(noticeRulesNotWritten, config.Text("projectrules.init_failed", item.Target, item.Err.Error()))
			continue
		}
		r.add(label, item.IntegrationOutcome)
		if item.Override != nil {
			r.add(label, *item.Override)
		}
	}
}

func (r *initRules) add(label string, outcome install.IntegrationOutcome) {
	switch outcome.Status {
	case install.IntegrationPresent:
		r.Present = append(r.Present, outcome.Target)
	case install.IntegrationFallback:

		if outcome.Inactive {
			remark(noticeRulesFallbackUnloaded, config.Text("projectrules.init_fallback_unloaded", filepath.Clean(outcome.Declared), filepath.Clean(outcome.Target)))
			return
		}
		r.Fallback = append(r.Fallback, initRulesFallback{Declared: outcome.Declared, Target: outcome.Target})
		return
	case install.IntegrationDelegated:
		r.Present = append(r.Present, outcome.Target)
		r.Via = append(r.Via, initRulesVia{Target: outcome.Target, Imports: outcome.Imports})
	default:
		r.Written = append(r.Written, outcome.Target)
	}
	if outcome.Inactive {
		remark(noticeRulesReferenceInactive, config.Text("menu.rules_reference_inactive", label, outcome.Target))
	}

	if outcome.Kept {
		remark(noticeRulesImportInactive, config.Text("projectrules.init_import_inactive", filepath.Clean(outcome.Target), filepath.Clean(outcome.Imports)))
	}
	if outcome.Duplicate {
		remark(noticeRulesDuplicateLeft, config.Text("projectrules.init_duplicate_left", filepath.Clean(outcome.Target), filepath.Clean(outcome.Imports)))
	}
}

func (r initRules) report(local bool) {
	if !command.JSON() {
		if len(r.Written) == 0 {
			for _, path := range r.Present {
				if !slices.ContainsFunc(r.Via, func(item initRulesVia) bool { return item.Target == path }) {
					fmt.Fprintln(stdout, config.Text("projectrules.init_present", filepath.Clean(path)))
				}
			}
		} else {
			for _, path := range r.Written {
				fmt.Fprintln(stdout, config.Text("projectrules.init_written", filepath.Clean(path)))
			}
		}
		for _, item := range r.Via {
			fmt.Fprintln(stdout, config.Text("projectrules.init_via", filepath.Clean(item.Target), filepath.Clean(item.Imports)))
		}
		for _, item := range r.Fallback {
			fmt.Fprintln(stdout, config.Text("projectrules.init_fallback", filepath.Clean(item.Declared), filepath.Clean(item.Target)))
		}
	}
	if len(r.Written) > 0 {
		id := "projectrules.init_commit_hint"
		if local {
			id += "_local"
		}
		remark(noticeRulesCommit, config.Text(id))
	}
}

type RepositoryBinding struct{ Origin, Local string }

func ResolveRepositoryBinding(ctx context.Context, home, dir string, readOnly bool) (RepositoryBinding, error) {
	origin, err := ResolveGitRemote(ctx, dir)
	result := RepositoryBinding{Origin: origin}
	if err != nil && !errors.Is(err, ErrUnsafeOrigin) {
		return result, err
	}
	originErr := err
	done := func(err error) (RepositoryBinding, error) {
		if err == nil {
			err = originErr
		}
		return result, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	out, err := gitProcess(ctx, "-C", dir, "rev-parse", "--is-bare-repository").Output()
	if err != nil {
		if ctx.Err() != nil {
			return result, ctx.Err()
		}
		return done(nil)
	}
	if strings.TrimSpace(string(out)) != "false" {
		return done(nil)
	}
	out, err = gitProcess(ctx, "-C", dir, "rev-parse", "--path-format=absolute", "--git-common-dir").Output()
	if err != nil {
		return done(err)
	}
	common, err := filepath.EvalSymlinks(strings.TrimSpace(string(out)))
	if err != nil {
		return result, err
	}
	common, err = filepath.Abs(common)
	if err != nil {
		return result, err
	}
	var id string
	params := clientrebind.Params{}
	if _, allocate := clientrebind.Step(clientrebind.Initial(params), clientrebind.Identity{ReadOnly: readOnly}, params); !allocate {
		id, err = existingClientID(home)
	} else {
		id, err = ClientID(home)
	}
	if err != nil || id == "" {
		return done(err)
	}
	result.Local = api.LocalRemote(id, repositoryPathDigest(common, runtime.GOOS))
	return done(nil)
}

func repositoryPathDigest(path, goos string) string {
	path = filepath.Clean(path)
	if goos == "windows" || goos == "darwin" {
		path = strings.ToLower(path)
	}
	digest := sha256.Sum256([]byte(path))
	return hex.EncodeToString(digest[:])
}

func localizedBindingMismatch(ctx context.Context, c *client.Client, cfg *config.Config, err error) error {
	if !api.IsCode(err, api.CodeProjectMismatch) {
		return err
	}
	info, readErr := configuredProject(ctx, c, cfg)
	if api.IsCode(readErr, api.CodeProjectMismatch) {
		return readErr
	}
	if readErr != nil || info.Remote == "" {
		return err
	}
	return bindingMismatchError(info)
}

func bindingKind(remote string) string {
	if api.IsLocalRemote(remote) {
		return "local"
	}
	if remote != "" {
		return "origin"
	}
	return ""
}

func bindingMismatchError(info api.Project) error {
	return &api.Error{Code: api.CodeProjectMismatch, Message: config.Text("remote.binding_mismatch_"+bindingKind(info.Remote), info.Name, info.Remote)}
}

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

type InitPolicyMode int

const (
	InitPolicyDefault InitPolicyMode = iota
	InitPolicyAuto
	InitPolicySkip
)

type InitOptions struct {
	Dir          string
	ServerURL    string
	ServerURLSet bool
	ProjectName  string
	ProjectSet   bool
	Local        bool
	PolicyMode   InitPolicyMode
	OnRemark     func(code, text string)
	BeforePolicy func(InitOutcome)
}

type InitRulesFallback struct {
	Declared string
	Target   string
}

type InitRulesVia struct {
	Target  string
	Imports string
}

type InitRegistration struct {
	Root     string
	Replaced string
	Skipped  string
}

type InitOutcome struct {
	Binding              string
	ProjectName          string
	ProjectID            string
	ServerURL            string
	BoardPath            string
	Remote               string
	ReadableBinding      string
	LocalBindingDeferred bool
	Registration         InitRegistration
	RulesWritten         []string
	RulesPresent         []string
	RulesVia             []InitRulesVia
	RulesFallback        []InitRulesFallback
	PolicyWritten        *api.ProjectPolicy
	PolicyUnset          bool
}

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

func RunInit(ctx context.Context, opts InitOptions) (InitOutcome, error) {
	dir := opts.Dir
	if dir == "" {
		var err error
		dir, err = projectDirectory(nil)
		if err != nil {
			return InitOutcome{}, err
		}
	}
	emit := func(code, text string) {
		if opts.OnRemark != nil {
			opts.OnRemark(code, text)
		}
	}
	location, err := config.ResolveOverlayLocation(dir)
	if err != nil {
		return InitOutcome{}, err
	}
	baseline, err := config.ReadOverlayFile(location.Path)
	if err != nil {
		return InitOutcome{}, err
	}
	raw, err := config.LoadScopeDocument(false)
	if err != nil {
		return InitOutcome{}, err
	}
	overlay := config.CloneOverlay(baseline)
	if opts.ServerURLSet {
		config.OverlaySet(overlay, opts.ServerURL, "server", "url")
	}
	if opts.ProjectSet {
		config.OverlaySet(overlay, opts.ProjectName, "project", "name")
	}
	retarget := (opts.ServerURLSet || opts.ProjectSet) && bindingTargetChanged(raw, baseline, overlay)
	if retarget {
		config.OverlayDelete(overlay, "project", "id")
	}
	cfg, err := config.MergeOverlayOnRaw(raw, overlay)
	if err != nil {
		return InitOutcome{}, err
	}
	if retarget {
		cfg.Project.ID = ""
	}
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = commandContext()
		defer cancel()
	}
	session, err := OpenWith(ctx, cfg, dir, OpenOptions{QuietPolicy: true, LocalBinding: opts.Local, ReplaceMissingProject: true, OnRemark: opts.OnRemark})
	if err != nil {
		return InitOutcome{}, err
	}
	if session.localBindingDeferred {
		emit("local_binding_deferred", config.Text("remote.local_binding_deferred"))
	}

	if opts.ServerURLSet || opts.ProjectSet || cfg.Project.ID != session.Info.ID {
		config.OverlaySet(overlay, session.Info.Name, "project", "name")
		config.OverlaySet(overlay, session.Info.ID, "project", "id")
		if _, err := config.SaveOverlayIfUnchanged(location.Path, overlay, baseline); err != nil {
			return InitOutcome{}, err
		}
	}
	registration, err := registerCheckout(session.Home, session.ServerURL, session.Info, dir)
	if err != nil {
		return InitOutcome{}, err
	}
	rules := writeProjectReferencesWith(dir, cfg, emit)
	local := bindingKind(session.Info.Remote) != "origin"
	if len(rules.Written) > 0 {
		id := "projectrules.init_commit_hint"
		if local {
			id += "_local"
		}
		emit(noticeRulesCommit, config.Text(id))
	}
	outcome := InitOutcome{
		Binding:              bindingKind(session.Info.Remote),
		ProjectName:          session.Info.Name,
		ProjectID:            session.Info.ID,
		ServerURL:            session.ServerURL,
		BoardPath:            session.Info.BoardPath,
		Remote:               session.Info.Remote,
		ReadableBinding:      ReadableBinding(session.Info.Remote),
		LocalBindingDeferred: session.localBindingDeferred,
		Registration: InitRegistration{
			Root:     registration.Root,
			Replaced: registration.Replaced,
			Skipped:  registration.Skipped,
		},
		RulesWritten:  rules.Written,
		RulesPresent:  rules.Present,
		RulesVia:      rules.Via,
		RulesFallback: rules.Fallback,
	}
	if opts.BeforePolicy != nil {
		opts.BeforePolicy(outcome)
	}
	writtenPolicy, policyUnset := initPolicyStepWith(ctx, session, cfg, opts.PolicyMode, emit)
	outcome.PolicyWritten = writtenPolicy
	outcome.PolicyUnset = policyUnset
	return outcome, nil
}

func runInit(args []string, url string, urlGiven bool, name string, nameGiven, local bool) error {
	dir, err := projectDirectory(args)
	if err != nil {
		return fail(err)
	}
	if warning := GitVersionWarning(); warning != "" {
		remark("git_version_warning", warning)
	}
	ctx, cancel := commandContext()
	defer cancel()
	isJSON := command.JSON()
	var prePolicyRemarks []struct{ code, text string }
	var postPolicyRemarks []struct{ code, text string }
	beforePolicyCalled := false
	emitCollected := func(items []struct{ code, text string }, skipCode string) {
		for _, item := range items {
			if skipCode != "" && item.code == skipCode {
				continue
			}
			remark(item.code, item.text)
		}
	}
	outcome, err := RunInit(ctx, InitOptions{
		Dir:          dir,
		ServerURL:    url,
		ServerURLSet: urlGiven,
		ProjectName:  name,
		ProjectSet:   nameGiven,
		Local:        local,
		PolicyMode:   InitPolicyDefault,
		OnRemark: func(code, text string) {
			entry := struct{ code, text string }{code: code, text: text}
			if beforePolicyCalled {
				postPolicyRemarks = append(postPolicyRemarks, entry)
			} else {
				prePolicyRemarks = append(prePolicyRemarks, entry)
			}
		},
		BeforePolicy: func(o InitOutcome) {
			beforePolicyCalled = true
			if isJSON {
				return
			}
			for _, item := range prePolicyRemarks {
				if item.code == "local_binding_deferred" {
					remark(item.code, item.text)
				}
			}
			fmt.Fprintln(stdout, config.Text("remote.project_bound", o.ProjectName, o.ProjectID, o.ServerURL))
			fmt.Fprintln(stdout, config.Text("remote.project_repository_binding", o.ReadableBinding))
			if o.BoardPath != "" {
				fmt.Fprintln(stdout, config.Text("remote.project_board_path", o.BoardPath))
			}
			reg := registrationResult{
				Root:     o.Registration.Root,
				Replaced: o.Registration.Replaced,
				Skipped:  o.Registration.Skipped,
			}
			reg.report()
			rules := initRules{
				Written:  o.RulesWritten,
				Present:  o.RulesPresent,
				Via:      o.RulesVia,
				Fallback: o.RulesFallback,
			}
			rules.printReport()
			emitCollected(prePolicyRemarks, "local_binding_deferred")
		},
	})
	if err != nil {
		return fail(err)
	}
	reg := registrationResult{
		Root:     outcome.Registration.Root,
		Replaced: outcome.Registration.Replaced,
		Skipped:  outcome.Registration.Skipped,
	}
	if isJSON {
		emitCollected(prePolicyRemarks, "")
		emitCollected(postPolicyRemarks, "")
		return command.Exit(command.Result(bindResult{
			Binding:      outcome.Binding,
			ProjectName:  outcome.ProjectName,
			ProjectID:    outcome.ProjectID,
			ServerURL:    outcome.ServerURL,
			BoardPath:    outcome.BoardPath,
			RulesFiles:   outcome.RulesWritten,
			Registration: &reg,
		}))
	}
	emitCollected(postPolicyRemarks, "")
	if outcome.PolicyWritten != nil {
		fmt.Fprintln(stdout, config.Text("policy.written", outcome.PolicyWritten.Revision, outcome.PolicyWritten.Epoch))
	}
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

func initPolicyStepWith(ctx context.Context, session *Session, cfg *config.Config, mode InitPolicyMode, emit func(code, text string)) (*api.ProjectPolicy, bool) {
	policy := session.Info.Policy
	if policy != nil && policy.Revision > 0 {
		return nil, false
	}
	if policy == nil {
		emit(config.NoticePolicyUnset, config.Text("policy.unset"))
		return nil, true
	}
	switch mode {
	case InitPolicySkip:
		emit(config.NoticePolicyUnset, config.Text("policy.unset"))
		return nil, true
	case InitPolicyAuto:
		written, err := initializePolicy(ctx, session, config.LocalPolicyValues(cfg), false)
		if err != nil {
			emit("project_policy_init_failed", config.Text("policy.init_failed", err.Error()))
			return nil, true
		}
		return written, written == nil
	default:
		if !policyInteractive() {
			emit(config.NoticePolicyUnset, config.Text("policy.unset"))
			return nil, true
		}
		written, err := initializePolicy(ctx, session, config.LocalPolicyValues(cfg), true)
		if err != nil {
			emit("project_policy_init_failed", config.Text("policy.init_failed", err.Error()))
			return nil, true
		}
		return written, written == nil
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
	Written  []string
	Present  []string
	Via      []InitRulesVia
	Fallback []InitRulesFallback
}

func writeProjectReferencesWith(dir string, cfg *config.Config, emit func(code, text string)) initRules {
	var out initRules
	main, err := config.MainWorktree(dir)
	if err != nil {
		emit(noticeRulesNotWritten, config.Text("projectrules.init_failed", dir, err.Error()))
		return out
	}
	if main == "" {
		emit(noticeRulesNotGit, config.Text("projectrules.init_not_git", dir))
		return out
	}
	paths, err := config.GlobalInstallPaths()
	if err == nil {
		var project install.ProjectRules
		if project, err = install.NewProjectRules(main, paths); err == nil {
			out.collect(install.EnsureProjectReferences(project, cfg), emit)
			return out
		}
	}
	emit(noticeRulesNotWritten, config.Text("projectrules.init_failed", main, err.Error()))
	return out
}

func (r *initRules) collect(results []install.AgentIntegration, emit func(code, text string)) {
	for _, item := range results {
		label := install.AgentLabelList([]string{item.Agent})
		if item.Err != nil {
			emit(noticeRulesNotWritten, config.Text("projectrules.init_failed", item.Target, item.Err.Error()))
			continue
		}
		r.add(label, item.IntegrationOutcome, emit)
		if item.Override != nil {
			r.add(label, *item.Override, emit)
		}
	}
}

func (r *initRules) add(label string, outcome install.IntegrationOutcome, emit func(code, text string)) {
	switch outcome.Status {
	case install.IntegrationPresent:
		r.Present = append(r.Present, outcome.Target)
	case install.IntegrationFallback:
		if outcome.Inactive {
			emit(noticeRulesFallbackUnloaded, config.Text("projectrules.init_fallback_unloaded", filepath.Clean(outcome.Declared), filepath.Clean(outcome.Target)))
			return
		}
		r.Fallback = append(r.Fallback, InitRulesFallback{Declared: outcome.Declared, Target: outcome.Target})
		return
	case install.IntegrationDelegated:
		r.Present = append(r.Present, outcome.Target)
		r.Via = append(r.Via, InitRulesVia{Target: outcome.Target, Imports: outcome.Imports})
	default:
		r.Written = append(r.Written, outcome.Target)
	}
	if outcome.Inactive {
		emit(noticeRulesReferenceInactive, config.Text("menu.rules_reference_inactive", label, outcome.Target))
	}
	if outcome.Kept {
		emit(noticeRulesImportInactive, config.Text("projectrules.init_import_inactive", filepath.Clean(outcome.Target), filepath.Clean(outcome.Imports)))
	}
	if outcome.Duplicate {
		emit(noticeRulesDuplicateLeft, config.Text("projectrules.init_duplicate_left", filepath.Clean(outcome.Target), filepath.Clean(outcome.Imports)))
	}
}

func (r initRules) printReport() {
	if len(r.Written) == 0 {
		for _, path := range r.Present {
			if !slices.ContainsFunc(r.Via, func(item InitRulesVia) bool { return item.Target == path }) {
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
	args := append([]string{"-C", dir}, gitPathArgs("--git-common-dir")...)
	out, err = gitProcess(ctx, args...).Output()
	if err != nil {
		return done(err)
	}
	common, err := canonicalGitCommonDir(dir, strings.TrimSuffix(strings.TrimSuffix(string(out), "\n"), "\r"))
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

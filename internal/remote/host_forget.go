package remote

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/clientlocalguards"
)

type forgetOptions struct {
	dryRun, yes, allowNonKander bool
	terminal                    func() bool
	confirm                     func(context.Context) (bool, error)
	probe                       func(context.Context, string, time.Duration) ForgetProbe
	timeout                     time.Duration
}

func newHostForgetCommand() *cobra.Command {
	o := forgetOptions{terminal: func() bool { return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stderr.Fd())) }, confirm: askForget, probe: probeForgetServer, timeout: 5 * time.Second}
	return hostForgetCommand(o)
}

func hostForgetCommand(o forgetOptions) *cobra.Command {
	c := &cobra.Command{
		Use: "forget <server-url>",
		Args: func(c *cobra.Command, args []string) error {
			if err := command.Args(1, 1)(c, args); err != nil {
				return err
			}
			if _, err := client.New(args[0], forgetProbeClientID); err != nil {
				return command.Usage("host.forget_invalid_url", command.Escape(args[0]))
			}
			return nil
		},
		RunE: func(c *cobra.Command, args []string) error {
			return command.Exit(runHostForget(c.Context(), args[0], o, stdout))
		},
	}
	c.Flags().BoolVar(&o.dryRun, "dry-run", false, "")
	c.Flags().BoolVar(&o.yes, "yes", false, "")
	c.Flags().BoolVar(&o.allowNonKander, "allow-non-kander", false, "")
	return c
}

func runHostForget(ctx context.Context, target string, o forgetOptions, out io.Writer) int {
	jsonMode := command.JSON()
	isTerminal := false
	if !o.yes && !o.dryRun && !jsonMode {
		isTerminal = o.terminal()
	}
	if evalForgetRunGate(o.yes, o.dryRun, jsonMode, isTerminal, false, false) == clientlocalguards.ForgetGateVerdictRefuseInteractive {
		return command.FailStatus(2, command.Interactive(config.Text("host.forget_interactive")))
	}
	restoreOverlay := config.KeepEmptyOverlay()
	defer restoreOverlay()
	cfg, err := config.Load(false)
	if err != nil {
		return command.Fail(err)
	}
	config.BindConfigLanguage(cfg)
	targetConfigured := config.PolicyOrigin(config.ServerURL(cfg)) == config.PolicyOrigin(target)
	if evalForgetRunGate(o.yes, o.dryRun, jsonMode, isTerminal, targetConfigured, false) == clientlocalguards.ForgetGateVerdictRefuseConfigured {
		return command.Fail(command.Coded("server_configured", fmt.Errorf("%s", config.Text("host.forget_configured", target))))
	}
	home, err := Home()
	if err != nil {
		return command.Fail(err)
	}
	plan, err := PlanServerForget(home, target)
	if err != nil {
		return command.Fail(err)
	}
	plan.DryRun = o.dryRun
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()
	probe := func() bool {
		result := o.probe(ctx, target, o.timeout)
		plan.Probe = &result

		if ctx.Err() != nil {
			command.Fail(command.Coded("cancelled", fmt.Errorf("%s", config.Text("host.forget_cancelled"))))
			return false
		}
		if evalForgetProbeAllow(forgetProbeVerdictOf(result.Result), o.allowNonKander) {
			return true
		}
		if result.Result == "non_kander" {
			command.Fail(command.Coded("server_reachable", fmt.Errorf("%s", config.Text("host.forget_non_kander", target, result.Error))))
			return false
		}
		command.Fail(command.Coded("server_reachable", fmt.Errorf("%s", config.Text("host.forget_reachable", target, result.Result, result.Error))))
		return false
	}
	gate := evalForgetRunGate(o.yes, o.dryRun, jsonMode, isTerminal, false, plan.empty())
	switch gate {
	case clientlocalguards.ForgetGateVerdictOutputEmpty:
		return outputForget(out, plan)
	case clientlocalguards.ForgetGateVerdictProbeThenOutput:
		if !probe() {
			return 1
		}
		return outputForget(out, plan)
	case clientlocalguards.ForgetGateVerdictProbeThenExecute:
		if !probe() {
			return 1
		}
		if !jsonMode {
			printForget(out, plan, true)
		}
	case clientlocalguards.ForgetGateVerdictProbeConfirmProbeExecute:
		if !probe() {
			return 1
		}
		if !jsonMode {
			printForget(out, plan, true)
		}
		yes, err := o.confirm(ctx)
		if err != nil {
			return command.Fail(err)
		}
		if !yes || ctx.Err() != nil {
			fmt.Fprintln(os.Stderr, config.Text("host.forget_cancelled"))
			return 1
		}
		if !probe() {
			return 1
		}
	}
	plan.Execute(ctx)
	return outputForget(out, plan)
}

func outputForget(w io.Writer, p *ServerForgetPlan) int {
	if command.JSON() {
		return command.ResultStatus(p, p.status())
	}
	printForget(w, p, p.DryRun)
	return p.status()
}

func printForget(w io.Writer, p *ServerForgetPlan, plan bool) {
	key := "host.forget_result"
	if plan {
		key = "host.forget_plan"
	}
	fmt.Fprintln(w, config.Text(key, oneLine(p.ServerURL), oneLine(p.CanonicalURL)))
	if p.Probe != nil {
		fmt.Fprintln(w, config.Text("host.forget_probe", p.Probe.Result, oneLine(p.Probe.Error)))
	}
	fmt.Fprintln(w, config.Text("host.forget_risk"))
	for _, c := range []struct {
		key   string
		value ForgetCategory
	}{{"credentials", p.Credentials}, {"host_scans", p.HostScans}, {"host_renames", p.HostRenames}, {"sessions", p.Sessions}, {"policy_cache", p.PolicyCache}, {"view_cache", p.ViewCache}} {
		fmt.Fprintln(w, config.Text("host.forget_category", config.Text("host.forget_"+c.key), c.value.Count, c.value.Removed))
		for _, e := range c.value.Entries {
			printForgetEntry(w, e)
		}
	}
	fmt.Fprintln(w, config.Text("host.forget_category", config.Text("host.forget_registrations"), p.HostRegistrations.Count, p.HostRegistrations.Removed))
	for _, r := range p.HostRegistrations.Entries {
		fmt.Fprintln(w, config.Text("host.forget_registration", oneLine(r.Project), oneLine(r.Root), r.StillBound, oneLine(r.Reason)))
		if r.StillBound {
			fmt.Fprintln(w, config.Text("host.forget_rebind", oneLine(r.Root)))
		}
	}
	for _, e := range p.Kept {
		fmt.Fprintln(w, config.Text("host.forget_kept"))
		printForgetEntry(w, e)
	}
	for _, d := range p.KeptDirectories {
		fmt.Fprintln(w, config.Text("host.forget_directory", oneLine(d.Path), d.Worktrees))
	}
	fmt.Fprintln(w, config.Text("host.forget_retained", p.RetainedExecutions))
	for _, err := range p.Errors {
		fmt.Fprintln(w, config.Text("host.forget_error", oneLine(err)))
	}
	if p.empty() {
		fmt.Fprintln(w, config.Text("host.forget_nothing"))
	}
}

func printForgetEntry(w io.Writer, e ForgetEntry) {
	fmt.Fprintln(w, "  "+oneLine(e.Path))
	if e.ExecutionID != "" {
		fmt.Fprintln(w, config.Text("host.forget_credential", oneLine(e.TaskID), e.ExecutionID, e.Generation, e.ResourceKind, e.Lost, oneLine(e.LostReason), e.StopTarget, oneLine(e.StopResult), oneLine(e.Worktree), oneLine(e.Branch), e.AgentPID, oneLine(e.Window)))
		if strings.HasPrefix(e.StopResult, "pending: ") {
			fmt.Fprintln(w, config.Text("host.forget_pending"))
		}
	}
	if e.Reason != "" {
		fmt.Fprintln(w, config.Text("host.forget_reason", oneLine(e.Reason)))
	}
	if e.NextStep != "" {
		fmt.Fprintln(w, config.Text("host.forget_next", oneLine(e.NextStep)))
	}
}

func askForget(ctx context.Context) (bool, error) {
	return askYesNo(ctx, os.Stdin, os.Stderr, config.Text("host.forget_question"), false)
}

type ForgetEntry struct {
	Path         string `json:"path"`
	TaskID       string `json:"task_id,omitempty"`
	ExecutionID  string `json:"execution_id,omitempty"`
	Generation   uint64 `json:"generation,omitzero"`
	ResourceKind string `json:"resource_kind,omitempty"`
	Lost         bool   `json:"lost"`
	LostReason   string `json:"lost_reason,omitempty"`
	StopTarget   string `json:"stop_target,omitempty"`
	StopResult   string `json:"stop_result,omitempty"`
	Worktree     string `json:"worktree,omitempty"`
	Branch       string `json:"branch,omitempty"`
	AgentPID     int    `json:"agent_pid,omitzero"`
	Window       string `json:"window,omitempty"`
	Reason       string `json:"reason,omitempty"`
	NextStep     string `json:"next_step,omitempty"`
	credential   *Credential
	policy       *config.PolicyCacheFile
}

type ForgetCategory struct {
	Count   int           `json:"count"`
	Entries []ForgetEntry `json:"entries"`
	Removed int           `json:"removed"`
}

type ForgetRegistration struct {
	Project    string `json:"project"`
	Root       string `json:"root"`
	StillBound bool   `json:"still_bound"`
	Reason     string `json:"reason,omitempty"`
}

type ForgetDirectory struct {
	Path      string `json:"path"`
	Worktrees bool   `json:"worktrees"`
}

type ServerForgetPlan struct {
	ServerURL         string         `json:"server_url"`
	CanonicalURL      string         `json:"canonical_url"`
	DryRun            bool           `json:"dry_run"`
	Probe             *ForgetProbe   `json:"probe,omitempty"`
	Credentials       ForgetCategory `json:"credentials"`
	HostRegistrations struct {
		Count   int                  `json:"count"`
		Entries []ForgetRegistration `json:"entries"`
		Removed int                  `json:"removed"`
	} `json:"host_registrations"`
	HostScans          ForgetCategory    `json:"host_scans"`
	HostRenames        ForgetCategory    `json:"host_renames"`
	Sessions           ForgetCategory    `json:"sessions"`
	PolicyCache        ForgetCategory    `json:"policy_cache"`
	ViewCache          ForgetCategory    `json:"view_cache"`
	Kept               []ForgetEntry     `json:"kept"`
	KeptDirectories    []ForgetDirectory `json:"kept_directories"`
	RetainedExecutions int               `json:"retained_executions"`
	Errors             []string          `json:"errors"`
	home               string
	namespaces         map[string]bool
	v1Imports          int
}

func (p *ServerForgetPlan) categories() []*ForgetCategory {
	return []*ForgetCategory{&p.Credentials, &p.HostScans, &p.HostRenames, &p.Sessions, &p.PolicyCache, &p.ViewCache}
}

func (p *ServerForgetPlan) empty() bool {
	if p.HostRegistrations.Count != 0 || p.v1Imports != 0 {
		return false
	}
	return !slices.ContainsFunc(p.categories(), func(c *ForgetCategory) bool { return c.Count > 0 })
}

func (p *ServerForgetPlan) status() int {
	if len(p.Kept) > 0 || len(p.Errors) > 0 {
		return 1
	}
	return 0
}

func (p *ServerForgetPlan) owns(raw string) bool {
	return raw != "" && config.PolicyOrigin(raw) == p.CanonicalURL
}

func (p *ServerForgetPlan) identify(raw, project string) bool {
	if !p.owns(raw) || project == "" {
		return false
	}
	p.namespaces[projectNamespace(raw, project)] = true
	return true
}

func (c *ForgetCategory) add(e ForgetEntry) { c.Entries = append(c.Entries, e); c.Count++ }

func PlanServerForget(home, serverURL string) (*ServerForgetPlan, error) {
	restoreOverlay := config.KeepEmptyOverlay()
	defer restoreOverlay()
	p := &ServerForgetPlan{ServerURL: serverURL, CanonicalURL: config.PolicyOrigin(serverURL), home: home, namespaces: map[string]bool{}, Kept: []ForgetEntry{}, KeptDirectories: []ForgetDirectory{}, Errors: []string{}}
	p.HostRegistrations.Entries = []ForgetRegistration{}
	for _, c := range p.categories() {
		c.Entries = []ForgetEntry{}
	}
	exists, err := fs.DirectoryExists(filepath.Dir(home), home)
	if err != nil || !exists {
		return p, err
	}
	host, err := ReadHostRecord(home)
	if err != nil {
		return nil, err
	}
	for _, r := range host.Projects {
		if !p.owns(r.ServerURL) {
			continue
		}
		p.identify(r.ServerURL, r.EffectiveProjectID())
		entry := ForgetRegistration{Project: r.Project, Root: r.Root}
		exists, readErr := fs.DirectoryExists(filepath.VolumeName(r.Root)+string(filepath.Separator), r.Root)
		if readErr == nil && exists {
			var cfg *config.Config
			cfg, readErr = config.LoadFor(r.Root)
			if readErr == nil {
				entry.StillBound = p.owns(config.ServerURL(cfg))
			}
		} else if readErr == nil {
			readErr = errors.New(config.Text("host.forget_missing_root"))
		}
		if readErr != nil {
			entry.Reason = readErr.Error()
		}
		p.HostRegistrations.Entries = append(p.HostRegistrations.Entries, entry)
	}
	p.HostRegistrations.Count = len(p.HostRegistrations.Entries)
	if host.Scan != nil {
		for _, s := range host.Scan.Projects {
			if p.owns(s.ServerURL) {
				p.identify(s.ServerURL, s.EffectiveProjectID())
				p.HostScans.add(ForgetEntry{Path: filepath.Join(home, HostRecordName), TaskID: s.Project})
			}
		}
	}
	for _, r := range host.Renames {
		if p.owns(r.ServerURL) {
			p.identify(r.ServerURL, r.ProjectID)
			p.HostRenames.add(ForgetEntry{Path: filepath.Join(home, HostRecordName), TaskID: r.NewName})
		}
	}
	for _, imp := range host.V1Imports {
		if imp.Status == V1ImportStatusImported && p.owns(imp.ServerURL) {
			p.identify(imp.ServerURL, imp.ProjectID)
			p.v1Imports++
		}
	}
	var files []forgetFile
	for _, tree := range []struct {
		name  string
		depth int
	}{{"executions", 3}, {"sessions", 2}, {"retained-executions", 3}, {"cache", 1}, {"projects", 2}} {
		if err := p.readFiles(tree.name, filepath.Join(home, tree.name), tree.depth, &files); err != nil {
			return nil, err
		}
	}

	for _, f := range files {
		if f.valid {
			p.identify(f.server, f.project)
		}
	}
	policies, err := config.ListPolicyCacheFiles(home)
	if err != nil {
		return nil, err
	}
	for _, f := range policies {
		identified := p.identify(f.Origin, f.ProjectID)
		known := false
		if !identified {
			for _, record := range files {
				if record.valid && p.owns(record.server) && config.PolicyCachePath(home, record.server, record.project) == f.Path {
					known = true
					break
				}
			}
			for _, reg := range host.Projects {
				if p.owns(reg.ServerURL) && config.PolicyCachePath(home, reg.ServerURL, reg.EffectiveProjectID()) == f.Path {
					known = true
				}
			}
		}
		pathCanonical := identified && f.Path == config.PolicyCachePath(home, f.Origin, f.ProjectID)
		entry := ForgetEntry{Path: f.Path, policy: &f}
		switch evalForgetPolicyFile(identified, known, pathCanonical, f.DecodeError != "") {
		case clientlocalguards.ForgetPolicyVerdictKeepDamaged:
			p.keepDamaged(ForgetEntry{Path: f.Path})
		case clientlocalguards.ForgetPolicyVerdictKeepDecodeError:
			entry.Reason = f.DecodeError
			entry.NextStep = config.Text("host.forget_inspect")
			p.Kept = append(p.Kept, entry)
		case clientlocalguards.ForgetPolicyVerdictRemovePolicy:
			p.PolicyCache.add(entry)
		}
	}
	for _, f := range files {
		if err := p.planFile(f); err != nil {
			return nil, err
		}
	}

	dirs, err := fs.ListDirectory(home, filepath.Join(home, "projects"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, dir := range dirs {
		if dir.Kind != fs.KindDirectory || !p.namespaces[dir.Name] {
			continue
		}
		path := filepath.Join(home, "projects", dir.Name)
		if slices.ContainsFunc(p.KeptDirectories, func(d ForgetDirectory) bool { return d.Path == path }) {
			continue
		}
		if err := p.keepProjectDir(path); err != nil {
			return nil, err
		}
	}
	return p, nil
}

type forgetFile struct {
	tree, path, namespace, server, project string
	data                                   []byte
	valid                                  bool
}

func (p *ServerForgetPlan) readFiles(tree, dir string, depth int, files *[]forgetFile) error {
	entries, err := fs.ListDirectory(p.home, dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, e := range entries {
		path := filepath.Join(dir, e.Name)
		if e.Kind == fs.KindDirectory && depth > 1 {
			if err := p.readFiles(tree, path, depth-1, files); err != nil {
				return err
			}
			continue
		}
		if e.Kind != fs.KindFile || !strings.HasSuffix(e.Name, ".json") {
			continue
		}
		if tree == "cache" {
			_, suffix, _ := strings.Cut(e.Name, ".")
			if suffix != "json" {
				version, ok := strings.CutPrefix(strings.TrimSuffix(suffix, ".json"), "v")
				n, err := strconv.Atoi(version)
				if !ok || err != nil || n < 0 {
					continue
				}
			}
		}
		if tree == "projects" && e.Name != "project.json" {
			continue
		}
		if tree == "executions" {
			released, err := fs.RegularFileExists(p.home, strings.TrimSuffix(path, ".json")+".released")
			if err != nil {
				return err
			}
			if released {
				continue
			}
		}
		data, found, err := fs.ReadRegularFileIfExists(p.home, path)
		if err != nil {
			return err
		}
		if !found {
			continue
		}
		var identity struct {
			ServerURL string `json:"server_url"`
			Server    string `json:"server"`
			ProjectID string `json:"project_id"`
			Project   string `json:"project"`
		}
		decodeErr := json.Unmarshal(data, &identity)
		raw, project := identity.ServerURL, identity.ProjectID
		if tree == "cache" {
			raw, project = identity.Server, identity.Project
		}
		rel, _ := filepath.Rel(filepath.Join(p.home, tree), path)
		ns, _, _ := strings.Cut(rel, string(filepath.Separator))
		if tree == "cache" {
			ns, _, _ = strings.Cut(e.Name, ".")
		}
		*files = append(*files, forgetFile{tree: tree, path: path, namespace: ns, server: raw, project: project, data: data, valid: decodeErr == nil && raw != "" && project != ""})
	}
	return nil
}

func (p *ServerForgetPlan) planFile(f forgetFile) error {
	if !f.valid {
		if evalForgetRecordFile(f.tree, false, p.namespaces[f.namespace], false, false, false, false) == clientlocalguards.ForgetRecordVerdictKeepDamaged {
			p.keepDamaged(ForgetEntry{Path: f.path})
		}
		return nil
	}
	if !p.owns(f.server) {
		evalForgetRecordFile(f.tree, true, p.namespaces[f.namespace], false, false, false, false)
		return nil
	}
	if f.namespace != projectNamespace(f.server, f.project) {
		if evalForgetRecordFile(f.tree, true, true, true, false, false, false) == clientlocalguards.ForgetRecordVerdictKeepIdentityMismatch {
			p.Kept = append(p.Kept, ForgetEntry{Path: f.path, Reason: config.Text("host.forget_identity"), NextStep: config.Text("host.forget_inspect")})
		}
		return nil
	}
	entry := ForgetEntry{Path: f.path}
	bodyValid := false
	stopUnfinished := false
	switch f.tree {
	case "executions":
		var c Credential
		if err := json.Unmarshal(f.data, &c); err == nil && api.ValidIdentity(c.TaskID) && api.ValidIdentity(c.ExecutionID) && api.ValidIdentity(c.ProjectID) && (c.ResourceKind == "" || c.ResourceKind == "group" || c.ResourceKind == "integration") && filepath.Join(credentialDir(p.home, c.ServerURL, c.ProjectID, c.TaskID), c.ExecutionID+".json") == f.path {
			bodyValid = true
			entry = forgetCredentialEntry(f.path, c)
			stopUnfinished = c.StopUnfinished()
		}
	case "sessions":
		var c ExecutionContext
		bodyValid = json.Unmarshal(f.data, &c) == nil && api.ValidIdentity(c.ExecutionID) && executionContextPath(p.home, c.ServerURL, c.ProjectID, c.ExecutionID) == f.path
	case "cache":
		var c cachedList
		bodyValid = json.Unmarshal(f.data, &c) == nil
	case "retained-executions":
		var c RetainedExecution
		bodyValid = json.Unmarshal(f.data, &c) == nil
	case "projects":
		var marker struct {
			Schema int `json:"schema"`
		}
		bodyValid = json.Unmarshal(f.data, &marker) == nil && marker.Schema == 1
	}
	switch evalForgetRecordFile(f.tree, true, true, true, true, bodyValid, stopUnfinished) {
	case clientlocalguards.ForgetRecordVerdictKeepDamaged:
		p.keepDamaged(entry)
	case clientlocalguards.ForgetRecordVerdictKeepStopUnfinished:
		p.keepUnfinished(entry)
	case clientlocalguards.ForgetRecordVerdictRemoveCredential:
		p.Credentials.add(entry)
	case clientlocalguards.ForgetRecordVerdictRemoveSession:
		p.Sessions.add(entry)
	case clientlocalguards.ForgetRecordVerdictRemoveViewCache:
		p.ViewCache.add(entry)
	case clientlocalguards.ForgetRecordVerdictCountRetained:
		p.RetainedExecutions++
	case clientlocalguards.ForgetRecordVerdictKeepDamagedAndProjectDir:
		p.keepDamaged(entry)
		return p.keepProjectDir(filepath.Dir(f.path))
	case clientlocalguards.ForgetRecordVerdictKeepProjectDirOnly:
		return p.keepProjectDir(filepath.Dir(f.path))
	}
	return nil
}

func (p *ServerForgetPlan) keepProjectDir(dir string) error {
	worktrees, err := fs.DirectoryExists(p.home, filepath.Join(dir, "worktrees"))
	if err != nil {
		return err
	}
	p.KeptDirectories = append(p.KeptDirectories, ForgetDirectory{Path: dir, Worktrees: worktrees})
	return nil
}

func (p *ServerForgetPlan) keepWith(e ForgetEntry, reason, next string) {
	e.Reason, e.NextStep = reason, next
	p.Kept = append(p.Kept, e)
}

func (p *ServerForgetPlan) keepDamaged(e ForgetEntry) {
	p.keepWith(e, config.Text("host.forget_damaged"), config.Text("host.forget_inspect"))
}

func forgetCredentialEntry(path string, c Credential) ForgetEntry {
	return ForgetEntry{Path: path, TaskID: c.TaskID, ExecutionID: c.ExecutionID, Generation: c.Generation, ResourceKind: cmp.Or(c.ResourceKind, "task"), Lost: c.Lost, LostReason: c.LostReason, StopTarget: c.StopTarget(), StopResult: c.StopResult, Worktree: c.Worktree, Branch: c.Branch, AgentPID: c.AgentPID, Window: c.Window, credential: &c}
}

func (p *ServerForgetPlan) keepUnfinished(e ForgetEntry) {
	p.keepWith(e, config.Text("host.forget_stop_unfinished"), config.Text("host.forget_stop_next"))
}

func (p *ServerForgetPlan) Execute(ctx context.Context) {
	for _, category := range []*ForgetCategory{&p.Credentials, &p.Sessions, &p.PolicyCache, &p.ViewCache} {
		for i := range category.Entries {
			e := &category.Entries[i]
			var err error
			switch {
			case e.credential != nil:
				err = RemoveCredential(p.home, *e.credential, CredentialRemovalOptions{PreserveRetained: true, Check: func(current Credential) error {
					switch evalForgetExecuteCheck(p.owns(current.ServerURL), current.TaskID == e.TaskID, current.ProjectID == e.credential.ProjectID, current.StopUnfinished()) {
					case clientlocalguards.ForgetExecVerdictRefuseIdentity:
						return errors.New(config.Text("host.forget_identity"))
					case clientlocalguards.ForgetExecVerdictRefuseStopUnfinished:
						*e = forgetCredentialEntry(e.Path, current)
						return errors.New(config.Text("host.forget_stop_unfinished"))
					default:
						return nil
					}
				}})
			case e.policy != nil:
				bounded, cancel := context.WithTimeout(ctx, 10*time.Second)
				err = config.RemovePolicyCache(bounded, p.home, e.policy.Origin, e.policy.ProjectID)
				cancel()
			default:
				_, err = fs.RemoveRegularFileIfExists(p.home, e.Path)
			}
			if err != nil {
				kept := *e
				kept.Reason = err.Error()
				kept.NextStep = config.Text("host.forget_inspect")
				if e.credential != nil && e.credential.StopUnfinished() {
					kept.NextStep = config.Text("host.forget_stop_next")
				}
				p.Kept = append(p.Kept, kept)
				p.Errors = append(p.Errors, err.Error())
			} else {
				category.Removed++
			}
		}
	}
	if p.HostRegistrations.Count+p.HostScans.Count+p.HostRenames.Count+p.v1Imports > 0 {
		if err := ForgetHostServer(p.home, p.ServerURL); err != nil {
			p.Kept = append(p.Kept, ForgetEntry{Path: filepath.Join(p.home, HostRecordName), Reason: err.Error(), NextStep: config.Text("host.forget_inspect")})
			p.Errors = append(p.Errors, err.Error())
		} else {
			p.HostRegistrations.Removed = p.HostRegistrations.Count
			p.HostScans.Removed = p.HostScans.Count
			p.HostRenames.Removed = p.HostRenames.Count
		}
	}
	p.RetainedExecutions = 0
	var retained []forgetFile
	if err := p.readFiles("retained-executions", filepath.Join(p.home, "retained-executions"), 3, &retained); err != nil {
		p.Errors = append(p.Errors, err.Error())
	} else {
		for _, f := range retained {
			if f.valid && p.owns(f.server) {
				p.RetainedExecutions++
			}
		}
	}

	for _, e := range p.Sessions.Entries {
		dir := filepath.Dir(e.Path)
		entries, err := fs.ListDirectory(p.home, dir)
		if err == nil && len(entries) == 0 {
			_, err = fs.RemoveEmptyDirectoryIfExists(p.home, dir)
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			p.Kept = append(p.Kept, ForgetEntry{Path: dir, Reason: err.Error(), NextStep: config.Text("host.forget_inspect")})
		}
	}
}

const forgetProbeClientID = "c-forget-probe"

type ForgetProbe struct {
	Result string `json:"result"`
	Error  string `json:"error,omitempty"`
}

type forgetTrace struct {
	connected, answered, incompleteAnswer, kanderAnswer, resolved, started bool
	dialErrors                                                             []error
	dnsError                                                               error
}

func classifyForgetProbe(t forgetTrace, err error) string {
	dnsState := clientlocalguards.ProbeDnsStateNone
	var dns *net.DNSError
	if errors.As(t.dnsError, &dns) || errors.As(err, &dns) {
		if dns.IsNotFound {
			dnsState = clientlocalguards.ProbeDnsStateNotFound
		} else {
			dnsState = clientlocalguards.ProbeDnsStateOther
		}
	}
	allDialConfirmed := false
	if !t.answered && !t.connected && err != nil && dnsState == clientlocalguards.ProbeDnsStateNone && t.started {
		allDialConfirmed = forgetDialFailure(err, t.resolved)
		for _, e := range t.dialErrors {
			if !allDialConfirmed || !forgetDialFailure(e, t.resolved) {
				allDialConfirmed = false
				break
			}
		}
	}
	return forgetProbeString(evalForgetProbeClassify(false, t.answered, t.incompleteAnswer, t.kanderAnswer, t.connected, err == nil, dnsState, t.started, allDialConfirmed))
}

func forgetProbeString(v clientlocalguards.ForgetProbeVerdict) string {
	switch v {
	case clientlocalguards.ForgetProbeVerdictReachable:
		return "reachable"
	case clientlocalguards.ForgetProbeVerdictConnected:
		return "connected"
	case clientlocalguards.ForgetProbeVerdictNotConnected:
		return "not_connected"
	case clientlocalguards.ForgetProbeVerdictNonKander:
		return "non_kander"
	default:
		return "refused"
	}
}

func forgetProbeVerdictOf(result string) clientlocalguards.ForgetProbeVerdict {
	switch result {
	case "reachable":
		return clientlocalguards.ForgetProbeVerdictReachable
	case "connected":
		return clientlocalguards.ForgetProbeVerdictConnected
	case "not_connected":
		return clientlocalguards.ForgetProbeVerdictNotConnected
	case "non_kander":
		return clientlocalguards.ForgetProbeVerdictNonKander
	default:
		return clientlocalguards.ForgetProbeVerdictRefused
	}
}

func forgetDialFailure(err error, resolved bool) bool {
	var timeout net.Error
	isTimeout := errors.Is(err, context.DeadlineExceeded) || errors.As(err, &timeout) && timeout.Timeout()
	return evalForgetDialFailure(isForgetDialRefusal(err), resolved, isTimeout)
}

func probeForgetServer(ctx context.Context, raw string, timeout time.Duration) ForgetProbe {
	target, err := url.Parse(raw)
	if err != nil {
		return ForgetProbe{Result: "refused", Error: err.Error()}
	}

	target.User = nil
	c, err := client.New(target.String(), forgetProbeClientID)
	if err != nil {
		return ForgetProbe{Result: "refused", Error: err.Error()}
	}
	proxy, err := c.ProxyConfigured()
	if err != nil {
		return ForgetProbe{Result: "refused", Error: err.Error()}
	}
	if proxy {
		verdict := evalForgetProbeClassify(true, false, false, false, false, false, clientlocalguards.ProbeDnsStateNone, false, false)
		return ForgetProbe{Result: forgetProbeString(verdict), Error: config.Text("host.forget_proxy")}
	}
	c.Retries = 0
	state := forgetTrace{resolved: net.ParseIP(target.Hostname()) != nil}
	var mu sync.Mutex
	trace := &httptrace.ClientTrace{
		DNSDone: func(info httptrace.DNSDoneInfo) {
			mu.Lock()
			defer mu.Unlock()
			state.dnsError = info.Err
			state.resolved = info.Err == nil
		},
		ConnectStart: func(_, _ string) { mu.Lock(); defer mu.Unlock(); state.started = true },
		ConnectDone: func(_, _ string, err error) {
			mu.Lock()
			defer mu.Unlock()
			if err == nil {
				state.connected = true
			} else {
				state.dialErrors = append(state.dialErrors, err)
			}
		},
		GotConn:              func(httptrace.GotConnInfo) { mu.Lock(); defer mu.Unlock(); state.connected = true },
		GotFirstResponseByte: func() { mu.Lock(); defer mu.Unlock(); state.answered = true },
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	res, err := c.ProbeVersion(httptrace.WithClientTrace(ctx, trace))
	mu.Lock()
	defer mu.Unlock()
	var probeDetail string
	if err == nil {
		state.answered = true
		var v api.VersionInfo
		var apiErr api.Error
		switch {
		case res.Status == http.StatusOK && json.Unmarshal(res.Body, &v) == nil && client.IsValidVersionInfo(v):
			state.kanderAnswer = true
		case json.Unmarshal(res.Body, &apiErr) == nil && strings.TrimSpace(apiErr.Code) != "":
			state.kanderAnswer = true
			apiErr.Status = res.Status
			probeDetail = apiErr.Error()
		default:
			if msg := strings.TrimSpace(string(res.Body)); msg != "" {
				probeDetail = fmt.Sprintf("HTTP %d: %s", res.Status, msg)
			} else if res.Status == http.StatusOK {
				probeDetail = config.Text("host.forget_non_kander_response")
			} else {
				probeDetail = fmt.Sprintf("HTTP %d", res.Status)
			}
		}
	} else if res.Status > 0 || state.answered {
		state.answered = true
		state.incompleteAnswer = true
	}
	result := ForgetProbe{Result: classifyForgetProbe(state, err)}
	if err != nil {
		result.Error = err.Error()
	} else if probeDetail != "" {
		result.Error = probeDetail
	}
	return result
}

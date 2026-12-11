package remote

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/clientlocalguards"
)

// ForgetEntry is a secret-free item planned for removal or retained for attention.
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

// ForgetCategory holds the candidates, with Removed counting successful removals only.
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

// ServerForgetPlan contains the plan and, after Execute, the result for one server.
// The private home is fixed at planning; Execute never contacts a server or runs Git.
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
	Sessions           ForgetCategory    `json:"sessions"`
	PolicyCache        ForgetCategory    `json:"policy_cache"`
	ViewCache          ForgetCategory    `json:"view_cache"`
	Kept               []ForgetEntry     `json:"kept"`
	KeptDirectories    []ForgetDirectory `json:"kept_directories"`
	RetainedExecutions int               `json:"retained_executions"`
	Errors             []string          `json:"errors"`
	home               string
	namespaces         map[string]bool
}

func (p *ServerForgetPlan) categories() []*ForgetCategory {
	return []*ForgetCategory{&p.Credentials, &p.HostScans, &p.Sessions, &p.PolicyCache, &p.ViewCache}
}
func (p *ServerForgetPlan) empty() bool {
	if p.HostRegistrations.Count != 0 {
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

// PlanServerForget reads only no-follow local records. It does not create the home or client ID.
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
		p.identify(r.ServerURL, api.ProjectID(r.Project))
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
				p.identify(s.ServerURL, api.ProjectID(s.Project))
				p.HostScans.add(ForgetEntry{Path: filepath.Join(home, HostRecordName), TaskID: s.Project})
			}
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
	// Discover all ownership before assigning undecodable records to a namespace.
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
				if p.owns(reg.ServerURL) && config.PolicyCachePath(home, reg.ServerURL, api.ProjectID(reg.Project)) == f.Path {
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
	// A namespace can be identified by credentials even without a project marker.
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
		worktrees, err := fs.DirectoryExists(home, filepath.Join(path, "worktrees"))
		if err != nil {
			return nil, err
		}
		p.KeptDirectories = append(p.KeptDirectories, ForgetDirectory{Path: path, Worktrees: worktrees})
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
		worktrees, err := fs.DirectoryExists(p.home, filepath.Join(filepath.Dir(f.path), "worktrees"))
		if err != nil {
			return err
		}
		p.KeptDirectories = append(p.KeptDirectories, ForgetDirectory{Path: filepath.Dir(f.path), Worktrees: worktrees})
	case clientlocalguards.ForgetRecordVerdictKeepProjectDirOnly:
		worktrees, err := fs.DirectoryExists(p.home, filepath.Join(filepath.Dir(f.path), "worktrees"))
		if err != nil {
			return err
		}
		p.KeptDirectories = append(p.KeptDirectories, ForgetDirectory{Path: filepath.Dir(f.path), Worktrees: worktrees})
	}
	return nil
}
func (p *ServerForgetPlan) keepDamaged(e ForgetEntry) {
	e.Reason = config.Text("host.forget_damaged")
	e.NextStep = config.Text("host.forget_inspect")
	p.Kept = append(p.Kept, e)
}
func forgetCredentialEntry(path string, c Credential) ForgetEntry {
	kind := c.ResourceKind
	if kind == "" {
		kind = "task"
	}
	return ForgetEntry{Path: path, TaskID: c.TaskID, ExecutionID: c.ExecutionID, Generation: c.Generation, ResourceKind: kind, Lost: c.Lost, LostReason: c.LostReason, StopTarget: c.StopTarget(), StopResult: c.StopResult, Worktree: c.Worktree, Branch: c.Branch, AgentPID: c.AgentPID, Window: c.Window, credential: &c}
}
func (p *ServerForgetPlan) keepUnfinished(e ForgetEntry) {
	e.Reason = config.Text("host.forget_stop_unfinished")
	e.NextStep = config.Text("host.forget_stop_next")
	p.Kept = append(p.Kept, e)
}

// Execute removes the planned candidates through their owning stores. Call only after probing
// and confirmation. A newly unfinished stop is preserved using the record under its lock.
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
	if p.HostRegistrations.Count+p.HostScans.Count > 0 {
		if err := ForgetHostServer(p.home, p.ServerURL); err != nil {
			p.Kept = append(p.Kept, ForgetEntry{Path: filepath.Join(p.home, HostRecordName), Reason: err.Error(), NextStep: config.Text("host.forget_inspect")})
			p.Errors = append(p.Errors, err.Error())
		} else {
			p.HostRegistrations.Removed = p.HostRegistrations.Count
			p.HostScans.Removed = p.HostScans.Count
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
	// Empty session directories are optional; retain the namespace itself when another writer
	// has added a file. There is no recursive removal.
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

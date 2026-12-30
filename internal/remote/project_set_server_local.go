package remote

import (
	"cmp"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/clientcredential"
)

func findTargetRegistrationConflict(record HostRecord, targetServerURL, projectID, mainRoot string) (ProjectRegistration, bool) {
	for _, reg := range record.Projects {
		if sameServer(reg.ServerURL, targetServerURL) && reg.EffectiveProjectID() == projectID && !sameDirectory(reg.Root, mainRoot) {
			return reg, true
		}
	}
	return ProjectRegistration{}, false
}

func collectSourceServerURLs(record HostRecord, oldServerURL, newServerURL, projectID, mainRoot string) []string {
	urls := []string{oldServerURL}
	for _, reg := range record.Projects {
		if reg.EffectiveProjectID() != projectID {
			continue
		}
		if sameServer(reg.ServerURL, oldServerURL) {
			urls = append(urls, reg.ServerURL)
			continue
		}
		if sameServer(oldServerURL, newServerURL) && sameDirectory(reg.Root, mainRoot) && !sameServer(reg.ServerURL, newServerURL) {
			urls = append(urls, reg.ServerURL)
		}
	}
	slices.Sort(urls)
	return slices.Compact(urls)
}

func matchesAnyServer(candidate string, servers []string) bool {
	return slices.ContainsFunc(servers, func(s string) bool {
		return sameServer(candidate, s)
	})
}

func inspectProjectLocalBlockers(home string, serverURLs []string, projectID string) ([]setServerBlocker, error) {
	var blockers []setServerBlocker
	seen := map[string]struct{}{}
	add := func(b setServerBlocker) {
		key := b.Kind + "\x00" + config.PolicyOrigin(b.ServerURL) + "\x00" + b.TaskID + "\x00" + b.ExecutionID + "\x00" + b.Detail
		if _, dup := seen[key]; dup {
			return
		}
		seen[key] = struct{}{}
		blockers = append(blockers, b)
	}

	namespaces := map[string]string{}
	for _, u := range serverURLs {
		trimmed := strings.TrimRight(strings.TrimSpace(u), "/")
		if trimmed == "" {
			continue
		}
		namespaces[projectNamespace(trimmed, projectID)] = trimmed
		namespaces[projectNamespace(u, projectID)] = u
	}

	exists, err := fs.DirectoryExists(filepath.Dir(home), home)
	if err != nil || !exists {
		return nil, err
	}

	projectsRoot := filepath.Join(home, "projects")
	projDirs, err := fs.ListDirectory(home, projectsRoot)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, d := range projDirs {
		if d.Kind != fs.KindDirectory {
			continue
		}
		if identity, ok, idErr := readProjectIdentity(home, filepath.Join(projectsRoot, d.Name)); idErr == nil && ok {
			if identity.ProjectID == projectID && matchesAnyServer(identity.ServerURL, serverURLs) {
				namespaces[d.Name] = identity.ServerURL
			}
		}
	}

	execRoot := filepath.Join(home, "executions")
	execProjDirs, err := fs.ListDirectory(home, execRoot)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, pDir := range execProjDirs {
		if pDir.Kind != fs.KindDirectory {
			continue
		}
		nsURL, knownNS := namespaces[pDir.Name]
		taskDirs, err := fs.ListDirectory(home, filepath.Join(execRoot, pDir.Name))
		if err != nil {
			return nil, err
		}
		for _, tDir := range taskDirs {
			if tDir.Kind != fs.KindDirectory {
				continue
			}
			dir := filepath.Join(execRoot, pDir.Name, tDir.Name)
			files, err := fs.ListDirectory(home, dir)
			if err != nil {
				return nil, err
			}
			for _, f := range files {
				if f.Kind != fs.KindFile || !strings.HasSuffix(f.Name, ".json") {
					continue
				}
				released, err := fs.RegularFileExists(home, filepath.Join(dir, strings.TrimSuffix(f.Name, ".json")+".released"))
				if err != nil {
					return nil, err
				}
				if clientcredential.IsReleased(projectCredentialFileState(true, released), clientCredentialParams) {
					continue
				}
				data, err := readSharedFile(home, filepath.Join(dir, f.Name))
				if err != nil {
					if knownNS {
						add(setServerBlocker{Kind: "damaged", ServerURL: nsURL, Detail: f.Name})
					}
					continue
				}
				var cred Credential
				if err := json.Unmarshal(data, &cred); err != nil {
					if knownNS {
						add(setServerBlocker{Kind: "damaged", ServerURL: nsURL, Detail: f.Name})
					}
					continue
				}
				if cred.ProjectID != projectID || !matchesAnyServer(cred.ServerURL, serverURLs) {
					continue
				}
				kind := "execution"
				if cred.ResourceKind == "integration" {
					kind = "integration"
				}
				add(setServerBlocker{
					Kind:        kind,
					ServerURL:   cred.ServerURL,
					TaskID:      cred.TaskID,
					ExecutionID: cred.ExecutionID,
				})
			}
		}
	}

	for ns, srvURL := range namespaces {
		reg := ProjectRegistration{ServerURL: srvURL, ProjectID: projectID}
		if projectNamespace(srvURL, projectID) != ns {
			handoffs, err := pendingMarkersAtNamespace(home, ns, "scheduled-handoffs")
			if err != nil {
				return nil, err
			}
			for _, id := range handoffs {
				add(setServerBlocker{Kind: "handoff", ServerURL: srvURL, ExecutionID: id})
			}
			finishes, err := pendingMarkersAtNamespace(home, ns, "scheduled-finishes")
			if err != nil {
				return nil, err
			}
			for _, id := range finishes {
				add(setServerBlocker{Kind: "finish", ServerURL: srvURL, ExecutionID: id})
			}
			continue
		}
		handoffs, err := PendingScheduledHandoffs(home, reg)
		if err != nil {
			return nil, err
		}
		for _, id := range handoffs {
			add(setServerBlocker{Kind: "handoff", ServerURL: srvURL, ExecutionID: id})
		}
		finishes, err := PendingScheduledFinishes(home, reg)
		if err != nil {
			return nil, err
		}
		for _, id := range finishes {
			add(setServerBlocker{Kind: "finish", ServerURL: srvURL, ExecutionID: id})
		}
	}

	slices.SortFunc(blockers, func(a, b setServerBlocker) int {
		return cmp.Or(
			cmp.Compare(a.Kind, b.Kind),
			cmp.Compare(a.ServerURL, b.ServerURL),
			cmp.Compare(a.TaskID, b.TaskID),
			cmp.Compare(a.ExecutionID, b.ExecutionID),
			cmp.Compare(a.Detail, b.Detail),
		)
	})
	return blockers, nil
}

func pendingMarkersAtNamespace(home, namespace, subdir string) ([]string, error) {
	dir := filepath.Join(home, "projects", namespace, subdir)
	items, err := fs.ListDirectory(home, dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, item := range items {
		if id, ok := strings.CutSuffix(item.Name, ".json"); ok && item.Kind == fs.KindFile && api.ValidIdentity(id) {
			out = append(out, id)
		}
	}
	return out, nil
}

func formatSetServerBlockers(blockers []setServerBlocker) string {
	lines := make([]string, 0, len(blockers))
	for _, b := range blockers {
		switch b.Kind {
		case "integration":
			lines = append(lines, "  - "+config.Text("project.set_server_blocker_integration", b.ExecutionID, b.TaskID, b.ServerURL))
		case "handoff":
			lines = append(lines, "  - "+config.Text("project.set_server_blocker_handoff", b.ExecutionID, b.ServerURL))
		case "finish":
			lines = append(lines, "  - "+config.Text("project.set_server_blocker_finish", b.ExecutionID, b.ServerURL))
		case "damaged":
			lines = append(lines, "  - "+config.Text("project.set_server_blocker_damaged", b.Detail, b.ServerURL))
		default:
			lines = append(lines, "  - "+config.Text("project.set_server_blocker_execution", b.ExecutionID, b.TaskID, b.ServerURL))
		}
	}
	return strings.Join(lines, "\n")
}

type hostServerSnapshot struct {
	Projects  []ProjectRegistration
	Scans     []ProjectScan
	V1Imports []V1ImportRecord
}

func captureHostServerSnapshot(record HostRecord, sourceServerURLs []string, newServerURL, projectID, projectName, mainRoot string) hostServerSnapshot {
	var snap hostServerSnapshot
	relevantServer := func(raw string) bool {
		return sameServer(raw, newServerURL) || matchesAnyServer(raw, sourceServerURLs)
	}
	for _, p := range record.Projects {
		if p.EffectiveProjectID() == projectID && relevantServer(p.ServerURL) {
			snap.Projects = append(snap.Projects, p)
		}
	}
	if record.Scan != nil {
		for _, s := range record.Scan.Projects {
			if s.EffectiveProjectID() == projectID && relevantServer(s.ServerURL) {
				snap.Scans = append(snap.Scans, s)
			}
		}
	}
	for _, imp := range record.V1Imports {
		if imp.Status == V1ImportStatusImported && relevantServer(imp.ServerURL) && v1ImportMatchesProjectRoot(imp, projectID, projectName, mainRoot) {
			snap.V1Imports = append(snap.V1Imports, imp)
		}
	}
	return snap
}

func hostServerSnapshotsEqual(a, b hostServerSnapshot) bool {
	ab, errA := json.Marshal(a)
	bb, errB := json.Marshal(b)
	return errA == nil && errB == nil && string(ab) == string(bb)
}

func hostRecordNeedsServerSwitch(record HostRecord, sourceServerURLs []string, newServerURL, projectID, projectName, mainRoot string) bool {
	cloned := cloneHostRecordForCheck(record)
	return applyHostServerSwitch(&cloned, sourceServerURLs, newServerURL, projectID, projectName, mainRoot, time.Now().UTC())
}

func cloneHostRecordForCheck(record HostRecord) HostRecord {
	cloned := record
	cloned.Projects = slices.Clone(record.Projects)
	cloned.V1Imports = slices.Clone(record.V1Imports)
	if record.Scan != nil {
		scanCopy := *record.Scan
		scanCopy.Projects = slices.Clone(record.Scan.Projects)
		cloned.Scan = &scanCopy
	}
	return cloned
}

func applyHostServerSwitch(r *HostRecord, sourceServerURLs []string, newServerURL, projectID, projectName, mainRoot string, now time.Time) bool {
	changed := false
	isSourceOld := func(raw string) bool {
		return !sameServer(raw, newServerURL) && matchesAnyServer(raw, sourceServerURLs)
	}

	remainingOld := map[string]bool{}
	keptProjects := make([]ProjectRegistration, 0, len(r.Projects)+1)
	foundTarget := false
	for _, p := range r.Projects {
		if p.EffectiveProjectID() == projectID && isSourceOld(p.ServerURL) {
			if sameDirectory(p.Root, mainRoot) {
				changed = true
				continue
			}
			remainingOld[config.PolicyOrigin(p.ServerURL)] = true
			keptProjects = append(keptProjects, p)
			continue
		}
		if p.EffectiveProjectID() == projectID && sameServer(p.ServerURL, newServerURL) && sameDirectory(p.Root, mainRoot) {
			foundTarget = true
			if p.ServerURL != newServerURL || p.ProjectID != projectID || p.Project != projectName || p.Root != mainRoot {
				p.ServerURL = newServerURL
				p.ProjectID = projectID
				p.Project = projectName
				p.Root = mainRoot
				p.RegisteredAt = now.UTC()
				changed = true
			}
			keptProjects = append(keptProjects, p)
			continue
		}
		keptProjects = append(keptProjects, p)
	}
	if !foundTarget {
		keptProjects = append(keptProjects, ProjectRegistration{
			ServerURL:    newServerURL,
			ProjectID:    projectID,
			Project:      projectName,
			Root:         mainRoot,
			RegisteredAt: now.UTC(),
		})
		changed = true
	}
	if changed {
		slices.SortFunc(keptProjects, func(a, b ProjectRegistration) int {
			return strings.Compare(a.ServerURL+"\x00"+a.Project, b.ServerURL+"\x00"+b.Project)
		})
		r.Projects = keptProjects
	}

	if r.Scan != nil {
		hasTargetScan := slices.ContainsFunc(r.Scan.Projects, func(s ProjectScan) bool {
			return sameServer(s.ServerURL, newServerURL) && s.EffectiveProjectID() == projectID
		})
		keptScans := make([]ProjectScan, 0, len(r.Scan.Projects))
		for _, s := range r.Scan.Projects {
			if s.EffectiveProjectID() == projectID && isSourceOld(s.ServerURL) && !remainingOld[config.PolicyOrigin(s.ServerURL)] {
				changed = true
				if !hasTargetScan {
					s.ServerURL = newServerURL
					s.ProjectID = projectID
					s.Project = projectName
					keptScans = append(keptScans, s)
					hasTargetScan = true
				}
				continue
			}
			if s.EffectiveProjectID() == projectID && sameServer(s.ServerURL, newServerURL) {
				if s.ServerURL != newServerURL || s.ProjectID != projectID || s.Project != projectName {
					s.ServerURL = newServerURL
					s.ProjectID = projectID
					s.Project = projectName
					changed = true
				}
			}
			keptScans = append(keptScans, s)
		}
		r.Scan.Projects = keptScans
	}

	for i, imp := range r.V1Imports {
		if imp.Status != V1ImportStatusImported {
			continue
		}
		if !v1ImportMatchesProjectRoot(imp, projectID, projectName, mainRoot) {
			continue
		}
		if isSourceOld(imp.ServerURL) || (sameServer(imp.ServerURL, newServerURL) && (imp.ServerURL != newServerURL || imp.ProjectID != projectID || imp.Project != projectName)) {
			r.V1Imports[i].ServerURL = newServerURL
			r.V1Imports[i].ProjectID = projectID
			r.V1Imports[i].Project = projectName
			changed = true
		}
	}
	return changed
}

func v1ImportMatchesProjectRoot(imp V1ImportRecord, projectID, projectName, mainRoot string) bool {
	if imp.BoardPath == "" {
		return false
	}
	idMatches := imp.ProjectID == projectID || (imp.ProjectID == "" && imp.Project == projectName)
	if !idMatches {
		return false
	}
	return pathWithinRoot(imp.BoardPath, mainRoot)
}

func pathWithinRoot(candidate, root string) bool {
	cleanRoot := resolveComparablePath(root)
	cleanCandidate := resolveComparablePath(candidate)
	if sameHostPath(cleanCandidate, cleanRoot) {
		return true
	}
	if runtime.GOOS == "windows" {
		cleanRoot = strings.ToLower(cleanRoot)
		cleanCandidate = strings.ToLower(cleanCandidate)
	}
	rel, err := filepath.Rel(cleanRoot, cleanCandidate)
	if err != nil {
		return false
	}
	if rel == "." || rel == "" {
		return true
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return false
	}
	return !filepath.IsAbs(rel)
}

func resolveComparablePath(p string) string {
	cleaned := filepath.Clean(p)
	if abs, err := filepath.Abs(cleaned); err == nil {
		cleaned = abs
	}
	if realPath, err := filepath.EvalSymlinks(cleaned); err == nil {
		return realPath
	}
	parent := filepath.Dir(cleaned)
	if parent != cleaned {
		if realParent, err := filepath.EvalSymlinks(parent); err == nil {
			return filepath.Join(realParent, filepath.Base(cleaned))
		}
	}
	return cleaned
}

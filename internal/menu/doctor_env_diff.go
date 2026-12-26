package menu

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
)

// The doctor report of the interactive snapshot: the comparison of this terminal's environment
// with the base environment of the worker, and the hints about the snapshot file. They only
// inform: no line changes the health of the report, and no line holds the value of a variable;
// only names and PATH entries are printed.

// envDiff is what differs between the terminal environment and the worker's base environment.
type envDiff struct {
	terminalOnly, workerOnly, values []string
	// valuesSkipped is the message key that says why values were not compared; empty when they
	// were.
	valuesSkipped string
	// pathTerminalOnly and pathWorkerOnly are PATH entries one side has and the other lacks;
	// pathService are the entries the worker's merge added after its own PATH that the terminal
	// lacks, which are no difference.
	pathTerminalOnly, pathWorkerOnly, pathService []string
}

func (d envDiff) consistent() bool {
	return len(d.terminalOnly)+len(d.workerOnly)+len(d.values)+len(d.pathTerminalOnly)+len(d.pathWorkerOnly) == 0
}

// envNamePlatform holds what the comparison depends on, so the Windows rules run on every
// platform in tests.
type envNamePlatform struct {
	separator string
	foldCase  bool
}

var nativeEnvNames = envNamePlatform{separator: string(os.PathListSeparator), foldCase: runtime.GOOS == "windows"}

func (p envNamePlatform) key(name string) string {
	if p.foldCase {
		return strings.ToUpper(name)
	}
	return name
}

// comparedName reports whether a variable takes part in the name and value comparison: PATH is
// compared by entries, and the names the exclusion table and the kept sets cover take their value
// in the worker from the service environment.
func (p envNamePlatform) comparedName(name string) bool {
	return p.key(name) != "PATH" && !process.SessionOrServiceVariable(name, p.foldCase)
}

// compareEnvironment compares the terminal environment with the worker record. key is the digest
// key of this client home, nil when it cannot be read.
func compareEnvironment(p envNamePlatform, terminal []string, r remote.WorkerRecord, key []byte) envDiff {
	var d envDiff
	terminalEntries := map[string]string{}
	terminalNames := map[string]string{}
	terminalPath := ""
	for _, entry := range process.FilterResolvedEnvironment(terminal, p.foldCase) {
		name, value, _ := strings.Cut(entry, "=")
		if p.key(name) == "PATH" {
			terminalPath = value
		}
		if !p.comparedName(name) {
			continue
		}
		terminalNames[p.key(name)], terminalEntries[p.key(name)] = name, value
	}
	workerNames := map[string]string{}
	for _, name := range r.EnvNames {
		if p.comparedName(name) {
			workerNames[p.key(name)] = name
		}
	}
	for k, name := range terminalNames {
		if _, found := workerNames[k]; !found {
			d.terminalOnly = append(d.terminalOnly, name)
		}
	}
	for k, name := range workerNames {
		if _, found := terminalNames[k]; !found {
			d.workerOnly = append(d.workerOnly, name)
		}
	}
	switch {
	case len(r.EnvDigest) == 0:
		d.valuesSkipped = "envsnapshot.diff_values_no_digest"
	case key == nil || remote.EnvDigestKeyID(key) != r.EnvDigestKeyID:
		d.valuesSkipped = "envsnapshot.diff_values_other_key"
	default:
		for k, name := range workerNames {
			value, found := terminalEntries[k]
			if found && remote.EnvDigest(key, name+"="+value) != r.EnvDigest[name] {
				d.values = append(d.values, name)
			}
		}
	}
	d.comparePath(p, terminalPath, r)
	slices.Sort(d.terminalOnly)
	slices.Sort(d.workerOnly)
	slices.Sort(d.values)
	return d
}

// comparePath compares the PATH entries. The first EnvPathPrimary entries of the worker are its
// own PATH; the rest are what the merge added, which the terminal may well lack.
func (d *envDiff) comparePath(p envNamePlatform, terminalPath string, r remote.WorkerRecord) {
	dirKey := func(dir string) string { return p.key(filepath.Clean(dir)) }
	worker := map[string]bool{}
	for _, dir := range r.EnvPath {
		worker[dirKey(dir)] = true
	}
	terminal := map[string]bool{}
	for dir := range strings.SplitSeq(terminalPath, p.separator) {
		if dir == "" || terminal[dirKey(dir)] {
			continue
		}
		terminal[dirKey(dir)] = true
		if !worker[dirKey(dir)] {
			d.pathTerminalOnly = append(d.pathTerminalOnly, dir)
		}
	}
	primary := min(max(r.EnvPathPrimary, 0), len(r.EnvPath))
	for i, dir := range r.EnvPath {
		if terminal[dirKey(dir)] {
			continue
		}
		if i < primary {
			d.pathWorkerOnly = append(d.pathWorkerOnly, dir)
		} else {
			d.pathService = append(d.pathService, dir)
		}
	}
}

// reportEnvDiff writes the comparison of this terminal's environment with the worker that record
// describes; a nil record is a worker that does not run.
func reportEnvDiff(record *remote.WorkerRecord) {
	switch {
	case record == nil:
		note(config.Text("envsnapshot.diff_skipped_not_running"))
		return
	case len(record.EnvNames) == 0:
		note(config.Text("envsnapshot.diff_skipped_no_names"))
		return
	}
	var key []byte
	if home, err := remote.Home(); err == nil {
		key, _ = remote.LoadEnvDigestKey(home, false)
	}
	d := compareEnvironment(nativeEnvNames, os.Environ(), *record, key)
	if d.consistent() {
		note(config.Text("envsnapshot.diff_consistent"))
	} else {
		note(config.Text("envsnapshot.diff_heading"))
		for _, item := range []struct {
			id    string
			items []string
		}{
			{"envsnapshot.diff_terminal_only", d.terminalOnly},
			{"envsnapshot.diff_worker_only", d.workerOnly},
			{"envsnapshot.diff_values", d.values},
			{"envsnapshot.diff_path_terminal_only", d.pathTerminalOnly},
			{"envsnapshot.diff_path_worker_only", d.pathWorkerOnly},
			{"envsnapshot.diff_path_service", d.pathService},
		} {
			if len(item.items) > 0 {
				note(config.Text(item.id, strings.Join(item.items, ", ")))
			}
		}
	}
	if d.valuesSkipped != "" {
		note(config.Text(d.valuesSkipped))
	}
}

// reportInteractiveSnapshot hints at what the snapshot file of this client home says about its
// safety and its use: a mode wider than 0600, and a recording outside the home directory.
func reportInteractiveSnapshot() {
	home, err := remote.Home()
	if err != nil {
		return
	}
	if mode, open := remote.InteractiveEnvTooOpen(home); open {
		warning(config.Text("envsnapshot.too_open", remote.InteractiveEnvPath(home), fmt.Sprintf("%04o", uint32(mode))))
	}
	if snapshot, ok, _ := remote.ReadInteractiveEnv(home); ok && !snapshot.CwdIsHome {
		hint(config.Text("envsnapshot.cwd_not_home", snapshot.Command))
	}
}

// recordInteractiveEnv records the interactive snapshot at the end of the install steps of
// doctor and install. A failure is one hint and never fails the steps.
func (r *SetupResult) recordInteractiveEnv(home string, source SetupSource) {
	command := remote.InteractiveEnvDoctor
	if source == SetupInstall {
		command = remote.InteractiveEnvInstall
	}
	path := remote.InteractiveEnvPath(home)
	op := FileUpdate
	if !fileExists(path) {
		op = FileCreate
	}
	recorded, err := remote.RecordInteractiveEnv(home, command)
	if err != nil {
		hint(config.Text("envsnapshot.record_failed", err.Error()))
		return
	}
	if recorded {
		r.add(fileGroupState, op, path, config.Text("envsnapshot.note_recorded", command))
	}
}

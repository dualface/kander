package remote

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
)

func (r *gcRun) collectLaunchFailures() {
	dir := filepath.Join(r.root, "launch-failures")
	tasks, err := fs.ListDirectory(r.s.Home, dir)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		r.fail(err)
		return
	}
	for _, task := range tasks {
		if task.Kind != fs.KindDirectory || !api.ValidIdentity(task.Name) {
			continue
		}
		path := filepath.Join(dir, task.Name)
		entries, err := fs.ListDirectory(r.s.Home, path)
		if err != nil {
			r.report.Journal.keep("launch-failures/"+task.Name, err.Error())
			continue
		}
		for _, entry := range entries {
			if !strings.HasSuffix(entry.Name, ".json") {
				continue
			}
			id := "launch-failures/" + task.Name + "/" + entry.Name
			r.collectLaunchFailure(id, filepath.Join(path, entry.Name), task.Name, strings.TrimSuffix(entry.Name, ".json"))
		}
		if !r.opts.DryRun {
			remaining, err := fs.ListDirectory(r.s.Home, path)
			if err != nil {
				r.report.Journal.keep("launch-failures/"+task.Name, err.Error())
				continue
			}
			if len(remaining) == 0 {
				if _, err := fs.RemoveEmptyDirectoryIfExists(r.s.Home, path); err != nil {
					r.report.Journal.keep("launch-failures/"+task.Name, err.Error())
				}
			}
		}
	}
}

func (r *gcRun) collectLaunchFailure(id, path, task, execution string) {
	data, found, err := fs.ReadRegularFileIfExists(r.s.Home, path)
	if err != nil {
		r.report.Journal.keep(id, err.Error())
		return
	}
	if !found {
		return
	}
	var record LaunchFailureRecord
	if err = json.Unmarshal(data, &record); err != nil {
		r.report.Journal.keep(id, fmt.Sprintf("%s: %v", path, err))
		return
	}
	if record.Schema != 1 || record.CreatedAt.IsZero() || record.TaskID != task || record.ExecutionID != execution {
		r.report.Journal.keep(id, config.Text("gc.launch_failure_invalid"))
		return
	}
	if _, terminal := r.terminalTask(task); !terminal || !record.CreatedAt.Before(r.cutoff) {
		return
	}
	if !r.opts.DryRun {
		if _, err := fs.RemoveRegularFileIfExists(r.s.Home, path); err != nil {
			r.report.Journal.keep(id, config.Text("gc.client_remove_failed", err.Error()))
			return
		}
	}
	r.report.Journal.add(int64(len(data)))
	r.report.journalRemoved = append(r.report.journalRemoved, id)
}

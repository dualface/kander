package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/server/eventstore"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/version"
)

type maintenanceRequest struct {
	Project      string
	Acknowledged bool
}

// MaintenanceResult reports one explicit offline form migration. The board
// journal retains its exact before/after images; import originals stay intact.
type MaintenanceResult struct {
	Project      api.Project `json:"project"`
	ChangedTasks int         `json:"changed_tasks"`
	Snapshot     string      `json:"snapshot"`
}

// ResetEventsResult reports one explicit offline event store reset and outbox
// drain.
type ResetEventsResult struct {
	BackupPath      string `json:"backup_path,omitempty"`
	Epoch           string `json:"epoch"`
	DrainedProjects int    `json:"drained_projects"`
	DrainedEvents   int    `json:"drained_events"`
}

// Maintain holds the server's exclusive data-directory lock while the board's
// existing migration producer recovers and converts legacy file cards. It
// never serves requests, prunes archived evidence or changes the import source.
func Maintain(options Options, project string, acknowledged bool) (result MaintenanceResult, err error) {
	if !api.ValidProjectName(project) {
		return result, apiError(api.CodeInvalidRequest, "invalid maintenance project name: "+api.ProjectNameRule)
	}
	options.maintenance = &maintenanceRequest{Project: project, Acknowledged: acknowledged}
	service, err := Open(options)
	if err != nil {
		return result, err
	}
	defer func() { err = errors.Join(err, service.Close()) }()
	info, err := service.projectByName(project)
	if err != nil {
		return result, err
	}
	p, err := service.project(info.ID)
	if err != nil {
		return result, err
	}
	result = MaintenanceResult{Project: info, ChangedTasks: service.maintenanceChanged}
	code, _, problems, checkErr := board.CheckBoardForImport(p.board)
	if checkErr != nil {
		return result, checkErr
	}
	if code != 0 {
		return result, fmt.Errorf("maintained board requires repair: %s", strings.Join(problems, "; "))
	}
	_, digest, err := snapshotTree(p.board)
	if err != nil {
		return result, err
	}
	result = MaintenanceResult{Project: info, ChangedTasks: service.maintenanceChanged, Snapshot: digest}
	return result, nil
}

const eventResetStateFile = "events-reset-in-progress.json"

type eventResetProgress struct {
	Schema     int    `json:"schema"`
	BackupPath string `json:"backup_path,omitempty"`
	Epoch      string `json:"epoch"`
}

func readEventResetProgress(dataDir string) (eventResetProgress, bool, error) {
	data, found, err := fs.ReadRegularFileIfExists(dataDir, filepath.Join(dataDir, eventResetStateFile))
	if err != nil || !found {
		return eventResetProgress{}, found, err
	}
	var p eventResetProgress
	if err := json.Unmarshal(data, &p); err != nil {
		return eventResetProgress{}, true, err
	}
	if p.Schema != 1 || p.Epoch == "" {
		return eventResetProgress{}, true, fmt.Errorf("invalid %s", eventResetStateFile)
	}
	return p, true, nil
}

func writeEventResetProgress(dataDir string, p eventResetProgress) error {
	p.Schema = 1
	data, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return fs.WriteTextAtomicPrivate(dataDir, filepath.Join(dataDir, eventResetStateFile), string(data), true)
}

// ResetEvents bypasses Server.Open, acquires the exclusive server.lock
// directly, backs up a corrupt events.sqlite to events.sqlite.corrupt-<ts>,
// initializes a fresh event database with a new epoch, and drains committed
// serviceGroup/outbox/*.json files across all registered projects. Progress is
// persisted in events-reset-in-progress.json so an interrupted run resumes
// filling the same epoch without re-archiving already drained batches.
func ResetEvents(options Options) (result ResetEventsResult, err error) {
	if !filepath.IsAbs(options.DataDir) {
		return result, errors.New("server data directory must be an absolute path")
	}
	dir := options.DataDir
	exists, err := fs.DirectoryExists(filepath.Dir(dir), dir)
	if err != nil {
		return result, err
	}
	if !exists {
		return result, errors.New("server data directory " + dir + " does not exist")
	}
	if err := fs.EnsurePrivateDirectory(filepath.Dir(dir), dir, false); err != nil {
		return result, err
	}
	file, err := fs.OpenLockFile(dir, filepath.Join(dir, servicectl.DataLockName))
	if err != nil {
		return result, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	lock, err := fs.LockExclusiveContext(ctx, file)
	cancel()
	if err != nil {
		file.Close()
		return result, fmt.Errorf("server data directory %s is in use by another kander server: %w", dir, ErrDataDirInUse)
	}
	defer func() {
		err = errors.Join(err, lock.Unlock(), file.Close())
	}()

	now := options.Now
	if now == nil {
		now = time.Now
	}

	var store *eventstore.Store
	progress, found, readErr := readEventResetProgress(dir)
	if readErr != nil {
		return result, fmt.Errorf("read %s: %w (preserving active event store and reset progress)", eventResetStateFile, readErr)
	}
	if found {
		opened, openErr := eventstore.Open(dir, now)
		if openErr != nil {
			return result, fmt.Errorf("resume event store reset for epoch %s: %w (preserving active event store and reset progress)", progress.Epoch, openErr)
		}
		if opened.Epoch() != progress.Epoch {
			activeEpoch := opened.Epoch()
			_ = opened.Close()
			return result, fmt.Errorf("resume event store reset: active epoch %q does not match recorded progress epoch %q (preserving active event store and reset progress)", activeEpoch, progress.Epoch)
		}
		store = opened
		result = ResetEventsResult{BackupPath: progress.BackupPath, Epoch: progress.Epoch}
	} else {
		backupPath, freshEpoch, resetErr := eventstore.ResetCorrupt(dir, now().UTC())
		if resetErr != nil {
			return result, resetErr
		}
		if writeErr := writeEventResetProgress(dir, eventResetProgress{
			BackupPath: backupPath,
			Epoch:      freshEpoch,
		}); writeErr != nil {
			return result, writeErr
		}
		opened, openErr := eventstore.Open(dir, now)
		if openErr != nil {
			return result, openErr
		}
		store = opened
		result = ResetEventsResult{BackupPath: backupPath, Epoch: freshEpoch}
	}

	storeClosed := false
	defer func() {
		if !storeClosed && store != nil {
			err = errors.Join(err, store.Close())
		}
	}()

	projects, err := readRegistry(dir)
	if err != nil {
		return result, err
	}
	slices.SortFunc(projects, func(a, b api.Project) int { return strings.Compare(a.ID, b.ID) })
	for _, info := range projects {
		drained, drainErr := drainProjectOutboxOffline(dir, info, store, options.resetEventsFault)
		if drainErr != nil {
			return result, fmt.Errorf("drain outbox for project %s: %w", info.Name, drainErr)
		}
		if drained > 0 {
			result.DrainedProjects++
			result.DrainedEvents += drained
		}
	}
	storeClosed = true
	if err := store.Close(); err != nil {
		return result, err
	}
	if _, err := fs.RemoveRegularFileIfExists(dir, filepath.Join(dir, eventResetStateFile)); err != nil {
		return result, err
	}
	return result, nil
}

func drainProjectOutboxOffline(dataDir string, info api.Project, store *eventstore.Store, fault func(stage, name string) error) (int, error) {
	root := projectRoot(dataDir, info.Name)
	outboxDir := filepath.Join(root, servicePath("outbox"))
	exists, err := fs.DirectoryExists(root, outboxDir)
	if err != nil || !exists {
		return 0, err
	}
	entries, err := fs.ListDirectory(root, outboxDir)
	if err != nil {
		return 0, err
	}
	var names []string
	for _, entry := range entries {
		if entry.Kind == fs.KindFile && strings.HasSuffix(entry.Name, ".json") {
			names = append(names, entry.Name)
		}
	}
	slices.Sort(names)
	if len(names) == 0 {
		return 0, nil
	}
	boardPath := projectBoardPath(dataDir, info.Name)
	drained := 0
	for _, name := range names {
		rel := servicePath("outbox", name)
		var batch stagedOutboxBatch
		found, err := readJSON(root, rel, &batch)
		if err != nil {
			return drained, fmt.Errorf("read outbox batch %s: %w", name, err)
		}
		if !found {
			continue
		}
		opID := cmp.Or(batch.OpID, strings.TrimSuffix(name, ".json"))
		if err := board.RequirePublishedOperation(boardPath, opID); err != nil {
			var be *board.Error
			if errors.As(err, &be) && be.Code == "board.transaction_pending" {
				continue
			}
			return drained, fmt.Errorf("verify journal operation %s for outbox batch %s: %w", opID, name, err)
		}
		if fault != nil {
			if err := fault("before-append", name); err != nil {
				return drained, err
			}
		}
		if len(batch.Events) > 0 {
			records := make([]eventstore.Record, len(batch.Events))
			for i, ev := range batch.Events {
				if ev.ProjectID == "" {
					ev.ProjectID = info.ID
				}
				if ev.ProjectName == "" {
					ev.ProjectName = info.Name
				}
				if ev.Source == "" {
					ev.Source = "api"
				}
				ev.Data = compactEventData(ev.Data)
				records[i] = eventstore.Record{
					OutboxID: fmt.Sprintf("%s:%s:%d", info.ID, opID, i),
					Event:    ev,
				}
			}
			inserted, err := store.AppendBatch(context.Background(), records)
			if err != nil {
				return drained, fmt.Errorf("append outbox batch %s: %w", name, err)
			}
			drained += len(inserted)
		}
		if _, err := fs.RemoveRegularFileIfExists(root, filepath.Join(root, rel)); err != nil {
			return drained, fmt.Errorf("remove drained outbox batch %s: %w", name, err)
		}
		if fault != nil {
			if err := fault("after-unlink", name); err != nil {
				return drained, err
			}
		}
	}
	return drained, nil
}

// NewMaintainCommand builds `kander server maintain`, the offline form migration
// of one project or explicit event store reset.
func NewMaintainCommand() *cobra.Command {
	var data, project string
	var maintenance, resetEvents bool
	c := &cobra.Command{
		Use:  "maintain",
		Args: command.Args(0, 0),
		RunE: func(*cobra.Command, []string) error {
			return command.Exit(runMaintain(data, project, maintenance, resetEvents))
		},
	}
	c.PreRunE = func(*cobra.Command, []string) error {
		hasProject := c.Flags().Changed("project") || strings.TrimSpace(project) != ""
		if resetEvents && hasProject {
			return command.UsageText("--reset-events and --project cannot be used together")
		}
		if !resetEvents && !hasProject {
			return command.Required(c, "project")
		}
		if resetEvents && !maintenance {
			return command.UsageText("--reset-events requires --maintenance")
		}
		return nil
	}
	c.Flags().StringVar(&data, "data", "", "")
	c.Flags().StringVar(&project, "project", "", "")
	c.Flags().BoolVar(&maintenance, "maintenance", false, "")
	c.Flags().BoolVar(&resetEvents, "reset-events", false, "")
	return c
}

func runMaintain(data, project string, maintenance, resetEvents bool) int {
	dir, err := dataDir(data)
	if err != nil {
		return command.Fail(err)
	}
	// With --json the result or the error object says it all, so the log goes nowhere.
	logOutput := io.Writer(os.Stderr)
	if command.JSON() {
		logOutput = io.Discard
	}
	logger := slog.New(slog.NewJSONHandler(logOutput, nil))
	if resetEvents {
		result, err := ResetEvents(Options{DataDir: dir, Logger: logger, Version: version.String()})
		if err != nil {
			logger.Error("offline event store reset failed", "error", err)
			if command.JSON() {
				return command.Fail(err)
			}
			return 1
		}
		return command.Object(result)
	}
	result, err := Maintain(Options{DataDir: dir, Logger: logger, Version: version.String()}, project, maintenance)
	if err != nil {
		logger.Error("offline maintenance failed", "project_name", project, "changed_tasks", result.ChangedTasks, "error", err)
		if command.JSON() {
			return command.Fail(err)
		}
		return 1
	}
	return command.Object(result)
}

package server

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	pubclient "github.com/dualface/kander/v2/client"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/testassert"
	_ "modernc.org/sqlite"
)

func TestProjectRenameLifecycleAndEvents(t *testing.T) {
	t.Parallel()
	f := newPolicyFixture(t, Hooks{})

	renamed, err := f.project.Rename(t.Context(), "k-rename-1", api.ProjectRename{
		ExpectedName: "golf",
		NewName:      "golf-v2",
	})
	testassert.NoErr(t, err)
	testassert.Eq(t, renamed.ID, f.info.ID)
	testassert.Eq(t, renamed.Name, "golf-v2")
	testassert.Eq(t, renamed.BoardPath, f.info.BoardPath)
	testassert.Eq(t, f.srv.renameRevisions[f.info.ID], uint64(1))

	byID, err := f.project.Info(t.Context())
	testassert.NoErr(t, err)
	testassert.Eq(t, byID.Name, "golf-v2")

	byNewName, err := f.client.ProjectByName(t.Context(), "golf-v2")
	testassert.NoErr(t, err)
	testassert.Eq(t, byNewName.ID, f.info.ID)

	_, err = f.client.ProjectByName(t.Context(), "golf")
	requireAPICode(t, err, api.CodeNotFound, http.StatusNotFound)

	requireGolfRenameEvent(t, f)

	rawReg, err := os.ReadFile(filepath.Join(f.data, "projects.json"))
	testassert.NoErr(t, err)
	testassert.Contains(t, string(rawReg), `"dir"`)
	testassert.Contains(t, string(rawReg), `"rename_revisions"`)

	restartFixtureByID(t, f, f.info.ID)

	afterRestart, err := f.client.ProjectByName(t.Context(), "golf-v2")
	testassert.NoErr(t, err)
	testassert.Eq(t, afterRestart.ID, f.info.ID)
	testassert.Eq(t, afterRestart.BoardPath, f.info.BoardPath)
	testassert.Eq(t, f.srv.renameRevisions[f.info.ID], uint64(1))
}

func requireGolfRenameEvent(t *testing.T, f *policyFixture) {
	t.Helper()
	hist, err := f.project.EventsHistory(t.Context(), api.EventHistoryOptions{
		Types: []string{api.EventTypeProjectRenamed},
	})
	testassert.NoErr(t, err)
	testassert.Eq(t, len(hist.Events), 1)
	ev := hist.Events[0]
	testassert.Eq(t, ev.Type, api.EventTypeProjectRenamed)
	testassert.Eq(t, ev.Kind, api.EventProjectChanged)
	testassert.Eq(t, ev.ProjectID, f.info.ID)
	testassert.Eq(t, ev.ProjectName, "golf-v2")
	testassert.Eq(t, ev.Revision, uint64(1))
	var payload struct {
		RenameRevision uint64 `json:"rename_revision"`
		OldName        string `json:"old_name"`
		NewName        string `json:"new_name"`
	}
	testassert.NoErr(t, json.Unmarshal(ev.Data, &payload))
	testassert.Eq(t, payload.RenameRevision, uint64(1))
	testassert.Eq(t, payload.OldName, "golf")
	testassert.Eq(t, payload.NewName, "golf-v2")
}

func TestProjectRenameReceiptRetriesPendingEvent(t *testing.T) {
	t.Parallel()
	f := newPolicyFixture(t, Hooks{})
	p := f.policyProject()
	var attempts atomic.Int32
	f.srv.publicationFault = func(stage string) error {
		if stage == "outbox-before-drain" && attempts.Add(1) <= 2 {
			return errors.New("temporary event store outage")
		}
		return nil
	}
	const key = "rename-retry"
	req := api.ProjectRename{ExpectedName: "golf", NewName: "golf-v2"}
	first, err := f.project.Rename(t.Context(), key, req)
	testassert.NoErr(t, err)
	testassert.Eq(t, first.Name, req.NewName)
	testassert.Eq(t, attempts.Load(), int32(1))
	pending := pendingControlFiles(t, p)
	testassert.Eq(t, len(pending), 1)
	testassert.Eq(t, registryEvents(t, f, api.EventTypeProjectRenamed), 0)

	replay := func() {
		t.Helper()
		got, err := f.project.Rename(t.Context(), key, req)
		testassert.NoErr(t, err)
		testassert.DeepEq(t, got, first)
	}
	replay()
	testassert.Eq(t, attempts.Load(), int32(2))
	testassert.DeepEq(t, pendingControlFiles(t, p), pending)
	testassert.Eq(t, registryEvents(t, f, api.EventTypeProjectRenamed), 0)

	_, err = f.project.Rename(t.Context(), key, api.ProjectRename{ExpectedName: "golf", NewName: "other"})
	requireAPICode(t, err, api.CodeIdempotencyMismatch, http.StatusUnprocessableEntity)
	failed := receiptScope{key: "rename-error"}
	testassert.NoErr(t, p.writeReceipt(failed.receipt(renameOperation), receipt{
		Schema: receiptSchema, Key: failed.key, Operation: renameOperation, Digest: requestDigest(renameOperation, req),
		Status: receiptDone, HTTP: http.StatusConflict, Body: json.RawMessage(`{"code":"project_exists","message":"name taken"}`), CreatedAt: f.srv.now(),
	}))
	_, err = f.project.Rename(t.Context(), failed.key, req)
	requireAPICode(t, err, api.CodeProjectExists, http.StatusConflict)
	for range 2 {
		_, err = f.project.Rename(t.Context(), "rename-noop", api.ProjectRename{ExpectedName: first.Name, NewName: first.Name})
		testassert.NoErr(t, err)
	}
	testassert.DeepEq(t, pendingControlFiles(t, p), pending)
	testassert.Eq(t, registryEvents(t, f, api.EventTypeProjectRenamed), 0)

	replay()
	testassert.Eq(t, pendingControlEvents(t, p), 0)
	requireGolfRenameEvent(t, f)
	replay()
	requireGolfRenameEvent(t, f)
	records, err := p.readRenameAudit()
	testassert.NoErr(t, err)
	testassert.Eq(t, len(records), 1)
	testassert.Eq(t, records[0].Revision, uint64(1))
}

func TestProjectRenameReceiptAfterEventAppend(t *testing.T) {
	t.Parallel()
	for _, recovery := range []string{"replay", "restart"} {
		t.Run(recovery, func(t *testing.T) {
			f := newPolicyFixture(t, Hooks{})
			f.srv.publicationFault = func(stage string) error {
				if stage == "outbox-before-unlink" {
					return errors.New("interrupted after append")
				}
				return nil
			}
			req := api.ProjectRename{ExpectedName: "golf", NewName: "golf-v2"}
			first, err := f.project.Rename(t.Context(), "rename-unlink", req)
			testassert.NoErr(t, err)
			requireGolfRenameEvent(t, f)
			testassert.Eq(t, pendingControlEvents(t, f.policyProject()), 1)
			if recovery == "restart" {
				restartFixtureByID(t, f, first.ID)
			} else {
				f.srv.publicationFault = nil
				got, err := f.project.Rename(t.Context(), "rename-unlink", req)
				testassert.NoErr(t, err)
				testassert.DeepEq(t, got, first)
			}
			testassert.Eq(t, pendingControlEvents(t, f.policyProject()), 0)
			requireGolfRenameEvent(t, f)
		})
	}
}

func restartFixtureByID(t *testing.T, f *policyFixture, projectID string) {
	t.Helper()
	f.close()
	srv, err := Open(Options{
		DataDir: f.data,
		Hooks:   f.hooks,
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Now:     func() time.Time { return time.Date(2026, 11, 27, 12, 0, 0, 0, time.UTC) },
	})
	testassert.NoErr(t, err)
	f.srv = srv
	f.http = httptest.NewUnstartedServer(srv.IndexDifferentialHandler(t))
	f.http.Config.ErrorLog = log.New(io.Discard, "", 0)
	f.http.Config.SetKeepAlivesEnabled(false)
	f.http.Start()
	c, err := client.New(f.http.URL, "policy-client")
	testassert.NoErr(t, err)
	c.Retries = 0
	f.client = c
	f.project = c.Project(projectID)
	info, err := f.project.Info(t.Context())
	testassert.NoErr(t, err)
	f.info = info
}

func TestProjectRenameValidationCASConflictAndNoop(t *testing.T) {
	t.Parallel()
	f := newPolicyFixture(t, Hooks{})
	other, err := f.client.Register(t.Context(), "tennis", "")
	testassert.NoErr(t, err)
	testassert.True(t, other.ID != f.info.ID)

	_, err = f.project.Rename(t.Context(), "k-bad-name", api.ProjectRename{ExpectedName: "golf", NewName: "bad.name"})
	requireAPICode(t, err, api.CodeInvalidRequest, http.StatusBadRequest)

	_, err = f.project.Rename(t.Context(), "k-empty-exp", api.ProjectRename{ExpectedName: "", NewName: "golf-v2"})
	requireAPICode(t, err, api.CodeInvalidRequest, http.StatusBadRequest)

	_, err = f.project.Rename(t.Context(), "k-cas", api.ProjectRename{ExpectedName: "wrong", NewName: "golf-v2"})
	requireAPICode(t, err, api.CodeRevisionConflict, http.StatusConflict)

	_, err = f.project.Rename(t.Context(), "k-conflict-open", api.ProjectRename{ExpectedName: "golf", NewName: "tennis"})
	requireAPICode(t, err, api.CodeProjectExists, http.StatusConflict)

	f.srv.mu.Lock()
	f.srv.unopened["p-abcdef0123456789"] = &unopenedProject{
		info: api.Project{ID: "p-abcdef0123456789", Name: "blocked-unopened"},
		dir:  "blocked-unopened-abcdef0123456789",
		err:  errors.New("simulated open failure"),
	}
	f.srv.unopenedByName["blocked-unopened"] = "p-abcdef0123456789"
	f.srv.mu.Unlock()

	_, err = f.project.Rename(t.Context(), "k-conflict-unopened", api.ProjectRename{ExpectedName: "golf", NewName: "blocked-unopened"})
	requireAPICode(t, err, api.CodeProjectExists, http.StatusConflict)

	taskID := f.todo("working-card")
	_, err = f.project.Claim(t.Context(), "k-claim-noop", taskID, api.ClaimRequest{
		ClientID: "c-1", ExecutionID: "e-1", Owner: "codex", BranchMode: "main-develop",
	})
	testassert.NoErr(t, err)

	noop, err := f.project.Rename(t.Context(), "k-noop-with-blocker", api.ProjectRename{ExpectedName: "golf", NewName: "golf"})
	testassert.NoErr(t, err)
	testassert.Eq(t, noop.Name, "golf")
	testassert.Eq(t, f.srv.renameRevisions[f.info.ID], uint64(0))

	_, err = f.project.Rename(t.Context(), "k-real-with-blocker", api.ProjectRename{ExpectedName: "golf", NewName: "golf-v2"})
	requireAPICode(t, err, api.CodeBindingBusy, http.StatusConflict)
}

func TestProjectRenameAndRebindBlockOnActiveScheduledAuthorization(t *testing.T) {
	t.Parallel()
	f := newRebindFixture(t)
	taskID := f.todo("sched-blocker")

	now := f.srv.now()
	auth := board.StartAuthorization{
		ID:             "sa-active-sched",
		ProjectID:      f.info.ID,
		TargetClientID: "host-a",
		TargetHost:     "box-a",
		Status:         board.AuthorizationStatusActive,
		CreatedAt:      now,
		UpdatedAt:      now,
		Schedule: map[string]board.ScheduledStart{
			taskID: {State: board.ScheduleWaiting, Revision: 1, Attempt: 1, UpdatedAt: now},
		},
	}
	testassert.NoErr(t, f.policyProject().writeTx(t.Context(), func(tx *board.Tx) error {
		return tx.PutStartAuthorization(auth)
	}))

	_, err := f.project.Rename(t.Context(), "k-rename-sched", api.ProjectRename{ExpectedName: "golf", NewName: "golf-v2"})
	requireAPICode(t, err, api.CodeBindingBusy, http.StatusConflict)
	testassert.Contains(t, err.Error(), "sa-active-sched")

	_, err = f.project.Rebind(t.Context(), "k-rebind-sched", api.ProjectBindingUpdate{
		ExpectedRemote: rebindOldRemote,
		Remote:         "https://example.invalid/team/new.git",
	})
	requireAPICode(t, err, api.CodeBindingBusy, http.StatusConflict)
	testassert.Contains(t, err.Error(), "sa-active-sched")

	auth.Schedule[taskID] = board.ScheduledStart{State: board.ScheduleConfirmed, Revision: 1, Attempt: 1, UpdatedAt: now}
	testassert.NoErr(t, f.policyProject().writeTx(t.Context(), func(tx *board.Tx) error {
		return tx.PutStartAuthorization(auth)
	}))

	renamed, err := f.project.Rename(t.Context(), "k-rename-after-confirmed", api.ProjectRename{ExpectedName: "golf", NewName: "golf-v2"})
	testassert.NoErr(t, err)
	testassert.Eq(t, renamed.Name, "golf-v2")

	rebound, err := f.project.Rebind(t.Context(), "k-rebind-after-confirmed", api.ProjectBindingUpdate{
		ExpectedRemote: rebindOldRemote,
		Remote:         "https://example.invalid/team/new.git",
	})
	testassert.NoErr(t, err)
	testassert.Eq(t, rebound.Remote, "https://example.invalid/team/new.git")
}

func TestOldNameReuseSaltedIdentityAndOfflineToolsAfterRename(t *testing.T) {
	t.Parallel()
	dir := FastTempDir(t)
	s := openIdentityServer(t, dir, nil)
	h := httptest.NewServer(s.Handler())
	c, err := client.New(h.URL, "reuse-client")
	testassert.NoErr(t, err)
	c.Backoff = time.Millisecond

	orig, err := c.Register(t.Context(), "golf", "https://example.invalid/team/golf.git")
	testassert.NoErr(t, err)
	task, err := c.Project(orig.ID).NewTask(t.Context(), "k-task-orig", api.NewTask{
		Type: "chore", Slug: "kept", Title: "Kept after rename", Language: "en",
	})
	testassert.NoErr(t, err)

	renamed, err := c.Project(orig.ID).Rename(t.Context(), "k-rename-orig", api.ProjectRename{
		ExpectedName: "golf",
		NewName:      "golf-legacy",
	})
	testassert.NoErr(t, err)
	testassert.Eq(t, renamed.ID, orig.ID)
	testassert.Eq(t, renamed.BoardPath, orig.BoardPath)

	reused, err := c.Register(t.Context(), "golf", "")
	testassert.NoErr(t, err)
	testassert.True(t, api.ValidProjectID(reused.ID))
	testassert.True(t, reused.ID != orig.ID, "reused ID collided with renamed project: %s", reused.ID)
	testassert.True(t, reused.BoardPath != orig.BoardPath, "reused board path collided: %s", reused.BoardPath)
	testassert.True(t, strings.HasPrefix(filepath.Base(filepath.Dir(reused.BoardPath)), "golf-"))

	keptTask, err := c.Project(orig.ID).Show(t.Context(), task.TaskID)
	testassert.NoErr(t, err)
	testassert.Eq(t, keptTask.TaskID, task.TaskID)

	onlineGCReport := gcRun{
		data: dir, version: "2.0.0-test", now: s.now, targets: s.gcTargets("golf-legacy"),
		events: s.events, eventMaxRows: s.eventMaxRows,
	}.run(t.Context(), gcOptions{project: "golf-legacy", dryRun: true, olderThan: time.Hour, logKeep: 1 << 20})
	testassert.Eq(t, len(onlineGCReport.Projects), 1)
	testassert.Eq(t, onlineGCReport.Projects[0].ID, orig.ID)
	testassert.Eq(t, onlineGCReport.Projects[0].Name, "golf-legacy")
	testassert.Eq(t, len(onlineGCReport.Projects[0].Errors), 0)

	h.Close()
	testassert.NoErr(t, s.Close())

	exportDir := filepath.Join(FastTempDir(t), "export-out")
	expRes, err := ExportProject(t.Context(), ExportOptions{
		DataDir: dir, Project: "golf-legacy", Out: exportDir,
	})
	testassert.NoErr(t, err)
	testassert.Eq(t, expRes.Project.ID, orig.ID)
	testassert.Eq(t, expRes.TaskCount, 1)

	offlineGC, err := OpenOfflineGC(dir, "2.0.0-test")
	testassert.NoErr(t, err)
	offReport, err := offlineGC.Run(t.Context(), api.ServerGCRequest{
		Project: "golf-legacy", DryRun: true, OlderThan: "1h", LogKeep: 1 << 20,
	})
	testassert.NoErr(t, err)
	testassert.NoErr(t, offlineGC.Close())
	testassert.Eq(t, len(offReport.Projects), 1)
	testassert.Eq(t, offReport.Projects[0].ID, orig.ID)
	testassert.Eq(t, offReport.Projects[0].Name, "golf-legacy")
	testassert.Eq(t, len(offReport.Projects[0].Errors), 0)

	maintRes, err := Maintain(Options{
		DataDir: dir, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}, "golf-legacy", false)
	testassert.NoErr(t, err)
	testassert.Eq(t, maintRes.Project.ID, orig.ID)

	resetRes, err := ResetEvents(Options{
		DataDir: dir, Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	})
	testassert.NoErr(t, err)
	testassert.True(t, resetRes.Epoch != "")

	reopened := openIdentityServer(t, dir, nil)
	defer reopened.Close()
	gotLegacy, err := reopened.projectByName("golf-legacy")
	testassert.NoErr(t, err)
	testassert.Eq(t, gotLegacy.ID, orig.ID)
	gotReused, err := reopened.projectByName("golf")
	testassert.NoErr(t, err)
	testassert.Eq(t, gotReused.ID, reused.ID)
}

func TestImportUploadStagingAvoidsRenamedProjectDirectoryCollision(t *testing.T) {
	t.Parallel()
	dir := FastTempDir(t)
	s := openIdentityServer(t, dir, nil)
	defer s.Close()

	orig, _, err := s.register(api.RegisterProject{Name: "alpha"})
	testassert.NoErr(t, err)
	p, err := s.project(orig.ID)
	testassert.NoErr(t, err)
	out := p.rename(receiptScope{key: "k-r-upload"}, api.ProjectRename{ExpectedName: "alpha", NewName: "alpha-renamed"}, "upload-client")
	testassert.NoErr(t, out.err)

	testassert.Eq(t, s.uploadStageParent("alpha-renamed"), filepath.Join("projects", api.ProjectDirName("alpha")))
	testassert.Eq(t, s.uploadStageParent("alpha"), "uploads")
	testassert.Eq(t, s.uploadStageParent("brand-new"), filepath.Join("projects", api.ProjectDirName("brand-new")))

	leftover := filepath.Join(dir, "uploads", uploadPrefix+"stale")
	testassert.NoErr(t, os.MkdirAll(leftover, 0o700))
	testassert.NoErr(t, s.cleanupUploads())
	_, statErr := os.Lstat(leftover)
	testassert.True(t, errors.Is(statErr, os.ErrNotExist), "expected uploads leftover to be removed: %v", statErr)
}

func TestRenameAuthorizationAndPublicClientSDK(t *testing.T) {
	t.Parallel()
	var seen []Request
	denyRename := false
	f := newPolicyFixture(t, Hooks{
		Authorize: func(_ context.Context, r Request) error {
			seen = append(seen, r)
			if denyRename && r.Pattern == "POST /api/v1/projects/{project}/rename" {
				return errors.New("denied rename")
			}
			return nil
		},
	})

	pub, err := pubclient.New(f.http.URL, "sdk-client")
	testassert.NoErr(t, err)
	proj := pub.Project(f.info.ID)

	denyRename = true
	_, err = proj.Rename(t.Context(), "k-sdk-denied", api.ProjectRename{ExpectedName: "golf", NewName: "golf-sdk"})
	requireAPICode(t, err, api.CodeForbidden, http.StatusForbidden)
	testassert.True(t, len(seen) > 0)
	last := seen[len(seen)-1]
	testassert.Eq(t, last.Pattern, "POST /api/v1/projects/{project}/rename")
	testassert.Eq(t, last.ProjectID, f.info.ID)
	testassert.Eq(t, last.Project, "golf")

	denyRename = false
	renamed, err := proj.Rename(t.Context(), "k-sdk-ok", api.ProjectRename{ExpectedName: "golf", NewName: "golf-sdk"})
	testassert.NoErr(t, err)
	testassert.Eq(t, renamed.Name, "golf-sdk")

	_, err = f.client.Register(t.Context(), "golf-sdk", "https://example.invalid/team/old.git")
	testassert.NoErr(t, err)
	rebound, err := proj.Rebind(t.Context(), "k-sdk-rebind", api.ProjectBindingUpdate{
		ExpectedRemote: "https://example.invalid/team/old.git",
		Remote:         "https://example.invalid/team/new.git",
	})
	testassert.NoErr(t, err)
	testassert.Eq(t, rebound.Remote, "https://example.invalid/team/new.git")

	req := httptest.NewRequest(http.MethodPost, "/api/v1/projects/golf-sdk/import", nil)
	req.Pattern = "POST " + api.ImportUploadRoute
	req.SetPathValue("name", "golf-sdk")
	scope := f.srv.requestScope(req)
	testassert.Eq(t, scope.Project, "golf-sdk")
	testassert.Eq(t, scope.ProjectID, f.info.ID)
}

func TestLegacySchema1StoreWithoutRenameAuditUpgradesSafely(t *testing.T) {
	t.Parallel()
	dir := FastTempDir(t)
	s := openIdentityServer(t, dir, nil)
	orig := registerName(t, s, "golf")
	testassert.NoErr(t, s.Close())

	db, err := sql.Open("sqlite", orig.BoardPath)
	testassert.NoErr(t, err)
	_, err = db.ExecContext(t.Context(), `DROP TABLE rename_audit`)
	testassert.NoErr(t, err)
	testassert.NoErr(t, db.Close())

	err = board.WithReadOnlySnapshot(orig.BoardPath, func(r *board.ReadTx) error {
		rows, err := r.ListRenameAudit()
		if err != nil {
			return err
		}
		if len(rows) != 0 {
			return errors.New("expected empty rename audit on legacy snapshot")
		}
		return nil
	})
	testassert.NoErr(t, err)

	reopened := openIdentityServer(t, dir, nil)
	defer reopened.Close()
	p, err := reopened.project(orig.ID)
	testassert.NoErr(t, err)
	out := p.rename(receiptScope{key: "k-legacy-rename"}, api.ProjectRename{ExpectedName: "golf", NewName: "golf-upgraded"}, "upgrade-client")
	testassert.NoErr(t, out.err)
	testassert.Eq(t, p.info.Name, "golf-upgraded")
}

func TestHostProjectIDValidationAndMatching(t *testing.T) {
	t.Parallel()
	f := newRebindFixture(t)
	taskID := f.todo("host-match")

	hc, err := client.New(f.http.URL, "host-a")
	testassert.NoErr(t, err)
	hc.Retries = 0

	_, err = hc.Heartbeat(t.Context(), api.HostHeartbeat{
		ClientID: "host-a", WorkerID: "w-1", Version: "2.0.0-test", Name: "box-a",
		Accepting: true, OrderProtocol: api.StartOrderProtocol,
		Projects: []api.HostProject{{Project: "golf", ProjectID: "bad-id"}},
	}, 0)
	requireAPICode(t, err, api.CodeInvalidRequest, http.StatusBadRequest)

	_, err = hc.Heartbeat(t.Context(), api.HostHeartbeat{
		ClientID: "host-a", WorkerID: "w-1", Version: "2.0.0-test", Name: "box-a",
		Accepting: true, OrderProtocol: api.StartOrderProtocol,
		Projects: []api.HostProject{
			{Project: "golf", ProjectID: f.info.ID},
			{Project: "other", ProjectID: f.info.ID},
		},
	}, 0)
	requireAPICode(t, err, api.CodeInvalidRequest, http.StatusBadRequest)

	_, err = f.project.Rename(t.Context(), "k-host-rename", api.ProjectRename{ExpectedName: "golf", NewName: "golf-v2"})
	testassert.NoErr(t, err)

	_, err = hc.Heartbeat(t.Context(), api.HostHeartbeat{
		ClientID: "host-a", WorkerID: "w-1", Version: "2.0.0-test", Name: "box-a",
		Accepting: true, OrderProtocol: api.StartOrderProtocol,
		Projects: []api.HostProject{{Project: "golf", ProjectID: f.info.ID, Agents: []string{"codex"}, Launchers: []string{"tmux"}}},
	}, 0)
	testassert.NoErr(t, err)

	order, err := f.project.CreateStartOrder(t.Context(), "k-order-by-id", api.NewStartOrder{
		TaskID: taskID, Host: "box-a", Agent: "codex", Launcher: "tmux",
	})
	testassert.NoErr(t, err)
	testassert.Eq(t, order.ProjectID, f.info.ID)
	testassert.Eq(t, order.TargetClientID, "host-a")

	_, err = f.project.CancelStartOrder(t.Context(), "k-cancel-order", order.ID)
	testassert.NoErr(t, err)

	_, err = hc.Heartbeat(t.Context(), api.HostHeartbeat{
		ClientID: "host-a", WorkerID: "w-1", Version: "2.0.0-test", Name: "box-a",
		Accepting: true, OrderProtocol: api.StartOrderProtocol,
		Projects: []api.HostProject{{Project: "golf-v2", ProjectID: "p-0000000000000001"}},
	}, 0)
	testassert.NoErr(t, err)

	_, err = f.project.CreateStartOrder(t.Context(), "k-order-wrong-id", api.NewStartOrder{TaskID: taskID, Host: "box-a"})
	requireAPICode(t, err, api.CodeHostProjectMissing, http.StatusUnprocessableEntity)

	_, err = hc.Heartbeat(t.Context(), api.HostHeartbeat{
		ClientID: "host-a", WorkerID: "w-1", Version: "2.0.0-test", Name: "box-a",
		Accepting: true, OrderProtocol: api.StartOrderProtocol,
		Projects: []api.HostProject{{Project: "golf-v2"}},
	}, 0)
	requireAPICode(t, err, api.CodeInvalidRequest, http.StatusBadRequest)
}

func TestRegisterRefusesAnIDThatNoLongerOwnsTheName(t *testing.T) {
	t.Parallel()
	f := newRebindFixture(t)
	testassert.NoErr(t, testassert.ErrOf(f.project.Rename(t.Context(), "k-register-rename", api.ProjectRename{ExpectedName: "golf", NewName: "tennis"})))
	c, err := client.New(f.http.URL, "register-client")
	testassert.NoErr(t, err)
	for _, request := range []api.RegisterProject{{Name: "golf", ProjectID: f.info.ID}, {Name: "tennis", ProjectID: "p-0000000000000001"}} {
		_, err = c.RegisterBinding(t.Context(), request)
		requireAPICode(t, err, api.CodeProjectMismatch, http.StatusConflict)
	}
	_, err = c.RegisterBinding(t.Context(), api.RegisterProject{Name: "tennis", ProjectID: "bad"})
	requireAPICode(t, err, api.CodeInvalidRequest, http.StatusBadRequest)
	info, err := c.RegisterBinding(t.Context(), api.RegisterProject{Name: "tennis", ProjectID: f.info.ID})
	testassert.NoErr(t, err)
	testassert.Eq(t, info.ID, f.info.ID)
}

func TestProjectRenameConcurrentReadsNoRace(t *testing.T) {
	t.Parallel()
	f := newPolicyFixture(t, Hooks{})

	var wg sync.WaitGroup
	stop := make(chan struct{})
	wg.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
				p := f.policyProject()
				_ = p.currentName()
				if err := p.tryLockBoard(); err == nil {
					p.unlockBoard()
				}
				_ = p.readTx(t.Context(), func(r *board.ReadTx) error {
					_, err := r.ListRenameAudit()
					return err
				})
				_, _ = f.client.Projects(t.Context())
				_, _ = f.project.Info(t.Context())
			}
		}
	})

	cur := "golf"
	for i := range 5 {
		next := "golf-r" + string(rune('a'+i))
		got, err := f.project.Rename(t.Context(), "k-race-"+next, api.ProjectRename{ExpectedName: cur, NewName: next})
		testassert.NoErr(t, err)
		testassert.Eq(t, got.Name, next)
		cur = next
	}
	close(stop)
	wg.Wait()
	testassert.Eq(t, f.policyProject().currentName(), cur)
}

func TestProjectReopenPreservesDirAndRenameRevision(t *testing.T) {
	t.Parallel()
	dir := FastTempDir(t)
	s := openIdentityServer(t, dir, nil)
	orig := registerName(t, s, "golf")
	p, err := s.project(orig.ID)
	testassert.NoErr(t, err)
	out := p.rename(receiptScope{key: "k-reopen-rename"}, api.ProjectRename{ExpectedName: "golf", NewName: "golf-v2"}, "reopen-client")
	testassert.NoErr(t, out.err)
	testassert.NoErr(t, s.Close())

	failOnce := true
	reopened, err := Open(Options{
		DataDir: dir,
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		openRetryDelay: func(int, time.Duration) time.Duration {
			return 5 * time.Millisecond
		},
		openFault: func(*project) error {
			if failOnce {
				failOnce = false
				return errors.New("transient open fault")
			}
			return nil
		},
	})
	testassert.NoErr(t, err)
	defer reopened.Close()

	deadline := time.Now().Add(5 * time.Second)
	for {
		got, err := reopened.projectByName("golf-v2")
		if err == nil {
			testassert.Eq(t, got.ID, orig.ID)
			testassert.Eq(t, got.BoardPath, orig.BoardPath)
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("renamed project did not reopen: %v", err)
		}
		time.Sleep(10 * time.Millisecond)
	}

	reopened.mu.Lock()
	_, stillUnopened := reopened.unopenedByName["golf-v2"]
	rp := reopened.projects[orig.ID]
	reopened.mu.Unlock()
	testassert.False(t, stillUnopened, "unopenedByName still holds golf-v2 after reopen")
	testassert.Eq(t, rp.dir, api.ProjectDirName("golf"))
	testassert.Eq(t, rp.renameRevision, uint64(1))
	testassert.Eq(t, rp.committedRenameRev.Load(), uint64(1))
	_ = bytes.Buffer{}
}

func TestImportUploadAuthorizeScopeAfterRename(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var scopes []Request
	f := newPolicyFixture(t, Hooks{
		Authorize: func(_ context.Context, r Request) error {
			mu.Lock()
			scopes = append(scopes, r)
			mu.Unlock()
			return nil
		},
	})
	legacyID := f.info.ID

	_, err := f.project.Rename(t.Context(), "k-auth-upload-rename", api.ProjectRename{
		ExpectedName: "golf",
		NewName:      "golf-legacy",
	})
	testassert.NoErr(t, err)

	mu.Lock()
	scopes = nil
	mu.Unlock()

	source := v1Board(t)
	created, err := uploadTestBoard(t, f.http.URL, api.ImportRequest{Project: "golf", From: source})
	testassert.NoErr(t, err)
	testassert.Eq(t, created.Project.Name, "golf")
	testassert.True(t, api.ValidProjectID(created.Project.ID) && created.Project.ID != legacyID, "new golf ID = %q, legacyID = %q", created.Project.ID, legacyID)

	mu.Lock()
	createScopes := append([]Request(nil), scopes...)
	scopes = nil
	mu.Unlock()
	testassert.Eq(t, len(createScopes), 1)
	testassert.Eq(t, createScopes[0].Pattern, http.MethodPost+" "+api.ImportUploadRoute)
	testassert.Eq(t, createScopes[0].Project, "golf")
	testassert.Eq(t, createScopes[0].ProjectID, "")

	merged, err := uploadTestBoard(t, f.http.URL, api.ImportRequest{Project: "golf-legacy", From: v1Board(t)})
	testassert.NoErr(t, err)
	testassert.Eq(t, merged.Project.ID, legacyID)
	testassert.Eq(t, merged.Project.Name, "golf-legacy")

	mu.Lock()
	existingScopes := append([]Request(nil), scopes...)
	mu.Unlock()
	testassert.Eq(t, len(existingScopes), 1)
	testassert.Eq(t, existingScopes[0].Pattern, http.MethodPost+" "+api.ImportUploadRoute)
	testassert.Eq(t, existingScopes[0].Project, "golf-legacy")
	testassert.Eq(t, existingScopes[0].ProjectID, legacyID)

	createDriftCtx := context.WithValue(t.Context(), requestScopeKey{}, Request{
		Pattern: http.MethodPost + " " + api.ImportUploadRoute,
		Method:  http.MethodPost,
		Project: "golf",
	})
	_, _, err = f.srv.register(api.RegisterProject{Name: "golf"}, registerMeta{ctx: createDriftCtx})
	requireAPICode(t, err, api.CodeForbidden, http.StatusForbidden)

	existingDriftCtx := context.WithValue(t.Context(), requestScopeKey{}, Request{
		Pattern:   http.MethodPost + " " + api.ImportUploadRoute,
		Method:    http.MethodPost,
		Project:   "golf",
		ProjectID: legacyID,
	})
	_, _, err = f.srv.register(api.RegisterProject{Name: "golf"}, registerMeta{ctx: existingDriftCtx})
	requireAPICode(t, err, api.CodeForbidden, http.StatusForbidden)

	renamedAwayCtx := context.WithValue(t.Context(), requestScopeKey{}, Request{
		Pattern:   http.MethodPost + " " + api.ImportUploadRoute,
		Method:    http.MethodPost,
		Project:   "absent-project",
		ProjectID: legacyID,
	})
	_, _, err = f.srv.register(api.RegisterProject{Name: "absent-project"}, registerMeta{ctx: renamedAwayCtx})
	requireAPICode(t, err, api.CodeForbidden, http.StatusForbidden)
}

func TestRegisterDuringConcurrentRenameCreatesNewProject(t *testing.T) {
	t.Parallel()
	f := newPolicyFixture(t, Hooks{})
	origID := f.info.ID

	arrived := make(chan struct{}, 1)
	release := make(chan struct{})
	f.policyProject().bindingFaultHook = func(stage string) {
		if stage == "before-lock" {
			select {
			case arrived <- struct{}{}:
			default:
			}
			<-release
		}
	}

	type regResult struct {
		info api.Project
		err  error
	}
	done := make(chan regResult, 1)
	const wantRemote = "https://example.invalid/team/new-golf.git"
	go func() {
		info, err := f.client.Register(t.Context(), "golf", wantRemote)
		done <- regResult{info: info, err: err}
	}()

	<-arrived

	renamed, err := f.project.Rename(t.Context(), "k-concurrent-reg-rename", api.ProjectRename{
		ExpectedName: "golf",
		NewName:      "golf-legacy",
	})
	testassert.NoErr(t, err)
	testassert.Eq(t, renamed.ID, origID)
	testassert.Eq(t, renamed.Name, "golf-legacy")
	testassert.Eq(t, renamed.Remote, "")

	close(release)
	res := <-done
	testassert.NoErr(t, res.err)
	testassert.Eq(t, res.info.Name, "golf")
	testassert.True(t, api.ValidProjectID(res.info.ID) && res.info.ID != origID, "reused golf ID = %q, origID = %q", res.info.ID, origID)
	testassert.Eq(t, res.info.Remote, wantRemote)

	legacy, err := f.project.Info(t.Context())
	testassert.NoErr(t, err)
	testassert.Eq(t, legacy.ID, origID)
	testassert.Eq(t, legacy.Name, "golf-legacy")
	testassert.Eq(t, legacy.Remote, "")
}

func TestStartupBackfillsMissingDirOnSealedLegacyRegistry(t *testing.T) {
	t.Parallel()
	dir := FastTempDir(t)
	s := openIdentityServer(t, dir, nil)
	orig := registerName(t, s, "golf")
	testassert.NoErr(t, s.Close())

	raw, err := json.Marshal(retiredRegistry{
		Format: retiredFormat,
		Entries: []registryProject{{
			ID:        orig.ID,
			Name:      orig.Name,
			CreatedAt: orig.CreatedAt,
		}},
	})
	testassert.NoErr(t, err)
	testassert.NoErr(t, writeJSON(dir, "projects.json", registryWire{Projects: raw}))

	beforeBytes, err := os.ReadFile(filepath.Join(dir, "projects.json"))
	testassert.NoErr(t, err)
	testassert.False(t, bytes.Contains(beforeBytes, []byte(`"dir"`)), "precondition failed: dir already present: %s", beforeBytes)

	reopened := openIdentityServer(t, dir, nil)
	defer reopened.Close()

	afterBytes, err := os.ReadFile(filepath.Join(dir, "projects.json"))
	testassert.NoErr(t, err)
	var wire registryWire
	testassert.NoErr(t, json.Unmarshal(afterBytes, &wire))
	var sealed retiredRegistry
	testassert.NoErr(t, json.Unmarshal(wire.Projects, &sealed))
	testassert.Eq(t, sealed.Format, retiredFormat)
	testassert.Eq(t, len(sealed.Entries), 1)
	testassert.Eq(t, sealed.Entries[0].ID, orig.ID)
	testassert.Eq(t, sealed.Entries[0].Name, "golf")
	testassert.Eq(t, sealed.Entries[0].Dir, api.ProjectDirName("golf"))

	got, err := reopened.projectByName("golf")
	testassert.NoErr(t, err)
	testassert.Eq(t, got.ID, orig.ID)
	testassert.Eq(t, got.BoardPath, orig.BoardPath)
}

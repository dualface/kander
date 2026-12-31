package worker

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/rulespack"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestRulesUpdateVersionSkewRouteNotFoundAndReconnect(t *testing.T) {
	stubWorkerVersion(t, "2.0.8")
	home := filepath.Join(t.TempDir(), "client")
	rulesDir := seedEmbeddedRulesDir(t)
	pkgName, archive, sum := buildWorkerRulesArchive(t, "2.0.8", 1, "2.0.8", "r1", map[string]string{
		"KANDER-CODE-RULES.md": "# r1\n",
	})

	var (
		mu              sync.Mutex
		phase           int
		offersBeforeErr int
		offersAfterErr  int
		events          []string
		installedReport *api.HostRulesReport
	)
	doneCh := make(chan struct{}, 1)

	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mu.Lock()
		curPhase := phase
		mu.Unlock()

		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/version":
			_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: "2.0.8"})
		case r.Method == http.MethodGet && r.URL.Path == api.RulesOfferRoute:
			mu.Lock()
			events = append(events, "offer")
			if curPhase < 3 {
				offersBeforeErr++
				mu.Unlock()
				w.WriteHeader(http.StatusNotFound)
				_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeRouteNotFound, Message: "route not found"})
				return
			}
			offersAfterErr++
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.RulesOffer{
				Enabled: true,
				Status:  api.RulesOfferAvailable,
				Package: &api.RulesPackageSummary{Name: pkgName, RulesVersion: "2.0.8", Revision: 1, MinKanderVersion: "2.0.8", Size: int64(len(archive)), SHA256: sum},
			})
		case r.Method == http.MethodGet && r.URL.Path == api.RulesPackagesRoute+"/"+pkgName:
			mu.Lock()
			events = append(events, "download")
			mu.Unlock()
			w.Header().Set("Content-Type", "application/gzip")
			_, _ = w.Write(archive)
		case r.Method == http.MethodPost && r.URL.Path == api.HostRulesRoute:
			var rep api.HostRulesReport
			_ = json.NewDecoder(r.Body).Decode(&rep)
			mu.Lock()
			events = append(events, "report:"+rep.Result)
			repCopy := rep
			installedReport = &repCopy
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.HostRulesRecord{
				ClientID:     rep.ClientID,
				Name:         rep.Name,
				Package:      rep.Package,
				Result:       rep.Result,
				Installed:    rep.Installed,
				ChangedFiles: rep.ChangedFiles,
			})
		case r.Method == http.MethodPost && r.URL.Path == api.HostHeartbeatRoute:
			mu.Lock()
			phase++
			step := phase
			if step == 3 {
				events = append(events, "heartbeat:fail")
				mu.Unlock()
				w.WriteHeader(http.StatusServiceUnavailable)
				_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeNotReady, Message: "disconnect"})
				return
			}
			events = append(events, "heartbeat:ok")
			shouldStop := step >= 4
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(api.HostHeartbeatResult{})
			if shouldStop {
				select {
				case doneCh <- struct{}{}:
				default:
				}
			}
		default:
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeRouteNotFound, Message: "route not found"})
		}
	}))
	defer hs.Close()

	agent := newTestRulesHost(t, home, rulesDir, func(o *Options) {
		o.After = func(time.Duration) <-chan time.Time {
			ch := make(chan time.Time, 1)
			ch <- time.Now()
			return ch
		}
	})

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	agent.wg.Add(1)
	go agent.heartbeats(ctx, hs.URL)

	select {
	case <-doneCh:
		cancel()
	case <-time.After(10 * time.Second):
		cancel()
		t.Fatal("heartbeats loop did not finish reconnect sequence")
	}
	agent.wg.Wait()

	mu.Lock()
	defer mu.Unlock()
	testassert.Eq(t, offersBeforeErr, 1, "expected exactly 1 offer query before disconnect, events=%v", events)
	testassert.True(t, offersAfterErr >= 1, "expected offer query after reconnect, events=%v", events)
	testassert.NotNil(t, installedReport, "expected installed report after reconnect, events=%v", events)
	testassert.Eq(t, installedReport.Result, api.RulesResultInstalled)
	testassert.Eq(t, installedReport.Package, pkgName)

	wantPrefix := []string{
		"offer",
		"heartbeat:ok",
		"heartbeat:ok",
		"heartbeat:fail",
		"offer",
		"download",
		"report:installed",
		"heartbeat:ok",
	}
	testassert.True(t, len(events) >= len(wantPrefix), "events=%v", events)
	testassert.DeepEq(t, events[:len(wantPrefix)], wantPrefix)
}

func TestRulesUpdateNotificationsFilteringDedupRejectionAndTruncation(t *testing.T) {
	stubWorkerVersion(t, "2.0.8")
	home := filepath.Join(t.TempDir(), "client")
	testassert.NoErr(t, os.MkdirAll(home, 0o700))
	rulesDir := seedEmbeddedRulesDir(t)

	const secretChangelog = "UNTRUSTED_SERVER_CHANGELOG_DO_NOT_FORWARD"
	pkgName, archive, sum := buildWorkerRulesArchive(t, "2.0.8", 1, "2.0.8", secretChangelog, map[string]string{
		"KANDER-CODE-RULES.md": "# updated\n",
		"leader/README.md":     "# leader only\n",
		"templates/note.md":    "# template only\n",
	})

	srv, hs := newFakeRulesServer(t)
	srv.pkgData[pkgName] = archive
	srv.offer = api.RulesOffer{
		Enabled: true,
		Status:  api.RulesOfferAvailable,
		Package: &api.RulesPackageSummary{Name: pkgName, RulesVersion: "2.0.8", Revision: 1, MinKanderVersion: "2.0.8", Size: int64(len(archive)), SHA256: sum, Changelog: secretChangelog},
	}
	srv.taskStates["20261231-working-task"] = "working"
	srv.taskStates["20261231-review-task"] = "review"
	srv.taskStates["20261231-done-task"] = "done"
	srv.taskStates["20261231-missing-route-task"] = "working"
	srv.taskStates["20261231-rejected-task"] = "working"
	srv.rejectTasks["20261231-rejected-task"] = true

	writeCred := func(task, kind, win, sess string, lost bool) {
		testassert.NoErr(t, remote.WriteCredential(home, remote.Credential{
			ServerURL:    hs.URL,
			ClientID:     "c-host",
			ProjectID:    "p-1",
			ResourceKind: kind,
			TaskID:       task,
			ExecutionID:  "ex-" + task,
			Generation:   1,
			Token:        "tok",
			Window:       win,
			Session:      sess,
			Lost:         lost,
		}))
	}
	writeCred("20261231-working-task", "", "herdr-core:t1p1", "agyc s1", false)
	writeCred("20261231-review-task", "", "herdr-core:t1p2", "agyc s2", false)
	writeCred("20261231-done-task", "", "herdr-core:t1p3", "agyc s3", false)
	writeCred("20261231-missing-route-task", "", "", "agyc s4", false)
	writeCred("20261231-rejected-task", "", "herdr-core:t1p5", "agyc s5", false)
	writeCred("20261231-integration-task", "integration", "herdr-core:t1p6", "agyc s6", false)

	agent := newTestRulesHost(t, home, rulesDir, nil)
	_, _, err := agent.beat(t.Context(), hs.URL)
	testassert.NoErr(t, err)
	agent.rules.notifyPending(t.Context())

	notes := srv.getNotes()
	testassert.Len(t, notes, 2)
	for _, n := range notes {
		testassert.Eq(t, n.Kind, api.RequestNote)
		testassert.True(t, strings.Contains(n.Message, "2.0.8-r1"), "missing version: %s", n.Message)
		testassert.True(t, strings.Contains(n.Message, "KANDER-CODE-RULES.md"), "missing changed file: %s", n.Message)
		testassert.False(t, strings.Contains(n.Message, "leader/"), "must filter leader/: %s", n.Message)
		testassert.False(t, strings.Contains(n.Message, "templates/"), "must filter templates/: %s", n.Message)
		testassert.False(t, strings.Contains(n.Message, secretChangelog), "must not forward changelog: %s", n.Message)
		testassert.True(t, strings.Contains(n.Message, "already read"), "missing selective re-read instruction: %s", n.Message)
	}

	agentRestarted := newTestRulesHost(t, home, rulesDir, nil)
	agentRestarted.rules.notifyPending(t.Context())
	testassert.Len(t, srv.getNotes(), 2, "must not duplicate notification after restart")

	homeLeader := filepath.Join(t.TempDir(), "client-leader")
	testassert.NoErr(t, os.MkdirAll(homeLeader, 0o700))
	rulesDirLeader := seedEmbeddedRulesDir(t)
	leaderPkg, leaderArch, leaderSum := buildWorkerRulesArchive(t, "2.0.8", 1, "2.0.8", "leader", map[string]string{
		"leader/KANDER-LEADER.md": "# leader change\n",
		"templates/foo.md":        "# template change\n",
	})
	srvLeader, hsLeader := newFakeRulesServer(t)
	srvLeader.pkgData[leaderPkg] = leaderArch
	srvLeader.taskStates["20261231-working-task"] = "working"
	srvLeader.offer = api.RulesOffer{
		Enabled: true,
		Status:  api.RulesOfferAvailable,
		Package: &api.RulesPackageSummary{Name: leaderPkg, RulesVersion: "2.0.8", Revision: 1, MinKanderVersion: "2.0.8", Size: int64(len(leaderArch)), SHA256: leaderSum},
	}
	testassert.NoErr(t, remote.WriteCredential(homeLeader, remote.Credential{
		ServerURL:   hsLeader.URL,
		ClientID:    "c-host",
		ProjectID:   "p-1",
		TaskID:      "20261231-working-task",
		ExecutionID: "ex-1",
		Generation:  1,
		Token:       "tok",
		Window:      "herdr-core:t1p1",
		Session:     "agyc s1",
	}))
	agentLeader := newTestRulesHost(t, homeLeader, rulesDirLeader, nil)
	_, _, err = agentLeader.beat(t.Context(), hsLeader.URL)
	testassert.NoErr(t, err)
	agentLeader.rules.notifyPending(t.Context())
	testassert.Len(t, srvLeader.getNotes(), 0)

	var many []string
	for i := range 55 {
		many = append(many, fmt.Sprintf("file-%02d.md", i))
	}
	msg := formatRulesNotifyMessage("2.0.8-r1", many)
	testassert.True(t, strings.Contains(msg, "- file-49.md\n"), msg)
	testassert.False(t, strings.Contains(msg, "- file-50.md\n"), msg)
	testassert.True(t, strings.Contains(msg, "... and 5 more files"), msg)
}

func TestRulesUpdateUnsupportedInstallsDevAndStore(t *testing.T) {
	home := filepath.Join(t.TempDir(), "client")
	rulesDir := seedEmbeddedRulesDir(t)
	pkgName, archive, sum := buildWorkerRulesArchive(t, "2.0.8", 1, "2.0.8", "r1", map[string]string{
		"KANDER-CODE-RULES.md": "# r1\n",
	})
	srv, hs := newFakeRulesServer(t)
	srv.pkgData[pkgName] = archive
	srv.offer = api.RulesOffer{
		Enabled: true,
		Status:  api.RulesOfferAvailable,
		Package: &api.RulesPackageSummary{Name: pkgName, RulesVersion: "2.0.8", Revision: 1, MinKanderVersion: "2.0.8", Size: int64(len(archive)), SHA256: sum},
	}

	stubWorkerVersion(t, "2.0.8-3-gabcdef1")
	devAgent := newTestRulesHost(t, home, rulesDir, func(o *Options) {
		o.rulesSupportsUpdate = install.SupportsOnlineRulesUpdate
	})
	_, _, err := devAgent.beat(t.Context(), hs.URL)
	testassert.NoErr(t, err)
	testassert.DeepEq(t, srv.getRequests(), []string{
		"GET /api/v1/version",
		"POST " + api.HostHeartbeatRoute,
	})
	testassert.Len(t, srv.getReports(), 0)

	stubWorkerVersion(t, "2.0.8")
	srv.clearRequests()
	storeAgent := newTestRulesHost(t, home, rulesDir, func(o *Options) {
		o.rulesSupportsUpdate = func() (bool, string) {
			return false, "Microsoft Store installations update rules through the Store"
		}
	})
	_, _, err = storeAgent.beat(t.Context(), hs.URL)
	testassert.NoErr(t, err)
	testassert.DeepEq(t, srv.getRequests(), []string{
		"GET /api/v1/version",
		"GET " + api.RulesOfferRoute,
		"POST " + api.HostRulesRoute,
		"POST " + api.HostHeartbeatRoute,
	})
	reports := srv.getReports()
	testassert.Len(t, reports, 1)
	testassert.Eq(t, reports[0].Result, api.RulesResultUnsupportedInstall)
	testassert.Eq(t, reports[0].Code, "")
	testassert.Eq(t, reports[0].Package, pkgName)

	srv.clearRequests()
	_, _, err = storeAgent.beat(t.Context(), hs.URL)
	testassert.NoErr(t, err)
	testassert.Len(t, srv.getReports(), 1)
}

func TestRulesUpdatePendingNotificationsMergeAcrossConsecutivePackages(t *testing.T) {
	stubWorkerVersion(t, "2.0.8")
	home := filepath.Join(t.TempDir(), "client")
	testassert.NoErr(t, os.MkdirAll(home, 0o700))
	rulesDir := seedEmbeddedRulesDir(t)

	pkg1Name, archive1, sum1 := buildWorkerRulesArchive(t, "2.0.8", 1, "2.0.8", "r1", map[string]string{
		"KANDER-CODE-RULES.md": "# r1 code\n",
	})
	pkg2Name, archive2, sum2 := buildWorkerRulesArchive(t, "2.0.8", 2, "2.0.8", "r2", map[string]string{
		"KANDER-CODE-RULES.md": "# r1 code\n",
		"KANDER-GIT-RULES.md":  "# r2 git\n",
	})

	srv, hs := newFakeRulesServer(t)
	srv.pkgData[pkg1Name] = archive1
	srv.pkgData[pkg2Name] = archive2
	srv.taskStates["20261231-notified-task"] = "working"
	srv.taskStates["20261231-deferred-task"] = "working"
	srv.transientFailTasks["20261231-deferred-task"] = true
	srv.offer = api.RulesOffer{
		Enabled: true,
		Status:  api.RulesOfferAvailable,
		Package: &api.RulesPackageSummary{Name: pkg1Name, RulesVersion: "2.0.8", Revision: 1, MinKanderVersion: "2.0.8", Size: int64(len(archive1)), SHA256: sum1},
	}

	for _, taskID := range []string{"20261231-notified-task", "20261231-deferred-task"} {
		testassert.NoErr(t, remote.WriteCredential(home, remote.Credential{
			ServerURL:   hs.URL,
			ClientID:    "c-host",
			ProjectID:   "p-1",
			TaskID:      taskID,
			ExecutionID: "ex-" + taskID,
			Generation:  1,
			Token:       "tok",
			Window:      "herdr-core:t1",
			Session:     "agyc s-" + taskID,
		}))
	}

	agent := newTestRulesHost(t, home, rulesDir, nil)
	_, _, err := agent.beat(t.Context(), hs.URL)
	testassert.NoErr(t, err)
	agent.rules.notifyPending(t.Context())

	testassert.Len(t, srv.getTaskNotes("20261231-notified-task"), 1)
	testassert.True(t, strings.Contains(srv.getTaskNotes("20261231-notified-task")[0].Message, "KANDER-CODE-RULES.md"))
	testassert.Len(t, srv.getTaskNotes("20261231-deferred-task"), 0)

	srv.mu.Lock()
	srv.offer = api.RulesOffer{
		Enabled: true,
		Status:  api.RulesOfferAvailable,
		Package: &api.RulesPackageSummary{Name: pkg2Name, RulesVersion: "2.0.8", Revision: 2, MinKanderVersion: "2.0.8", Size: int64(len(archive2)), SHA256: sum2},
	}
	srv.mu.Unlock()

	_, _, err = agent.beat(t.Context(), hs.URL)
	testassert.NoErr(t, err)

	reports := srv.getReports()
	testassert.Len(t, reports, 2)
	testassert.DeepEq(t, reports[1].ChangedFiles, []string{"KANDER-GIT-RULES.md"})

	srv.mu.Lock()
	srv.transientFailTasks["20261231-deferred-task"] = false
	srv.mu.Unlock()

	agent.rules.notifyPending(t.Context())

	deferredNotes := srv.getTaskNotes("20261231-deferred-task")
	testassert.Len(t, deferredNotes, 1)
	testassert.True(t, strings.Contains(deferredNotes[0].Message, "2.0.8-r2"), deferredNotes[0].Message)
	testassert.True(t, strings.Contains(deferredNotes[0].Message, "KANDER-CODE-RULES.md"), "missing r1 change: %s", deferredNotes[0].Message)
	testassert.True(t, strings.Contains(deferredNotes[0].Message, "KANDER-GIT-RULES.md"), "missing r2 change: %s", deferredNotes[0].Message)

	notifiedNotes := srv.getTaskNotes("20261231-notified-task")
	testassert.Len(t, notifiedNotes, 2)
	testassert.True(t, strings.Contains(notifiedNotes[1].Message, "2.0.8-r2"), notifiedNotes[1].Message)
	testassert.True(t, strings.Contains(notifiedNotes[1].Message, "KANDER-GIT-RULES.md"), notifiedNotes[1].Message)
	testassert.False(t, strings.Contains(notifiedNotes[1].Message, "KANDER-CODE-RULES.md"), "already-notified task must not re-receive r1 file: %s", notifiedNotes[1].Message)
}

func TestRulesUpdateCredentialScanFailureRetainsPendingNotifyUntilRecovery(t *testing.T) {
	stubWorkerVersion(t, "2.0.8")
	pkgName, archive, sum := buildWorkerRulesArchive(t, "2.0.8", 1, "2.0.8", "r1", map[string]string{
		"KANDER-CODE-RULES.md": "# r1 code\n",
	})

	t.Run("recovers after pre and post scan failures", func(t *testing.T) {
		home := filepath.Join(t.TempDir(), "client")
		testassert.NoErr(t, os.MkdirAll(home, 0o700))
		rulesDir := seedEmbeddedRulesDir(t)

		srv, hs := newFakeRulesServer(t)
		srv.pkgData[pkgName] = archive
		srv.taskStates["20261231-active-task"] = "working"
		srv.offer = api.RulesOffer{
			Enabled: true,
			Status:  api.RulesOfferAvailable,
			Package: &api.RulesPackageSummary{Name: pkgName, RulesVersion: "2.0.8", Revision: 1, MinKanderVersion: "2.0.8", Size: int64(len(archive)), SHA256: sum},
		}
		testassert.NoErr(t, remote.WriteCredential(home, remote.Credential{
			ServerURL:   hs.URL,
			ClientID:    "c-host",
			ProjectID:   "p-1",
			TaskID:      "20261231-active-task",
			ExecutionID: "ex-1",
			Generation:  1,
			Token:       "tok",
			Window:      "herdr-core:t1",
			Session:     "agyc s1",
		}))

		var failScan atomic.Bool
		failScan.Store(true)
		agent := newTestRulesHost(t, home, rulesDir, nil)
		agent.rules.scanFn = func(h string) ([]remote.Credential, error) {
			if failScan.Load() {
				return nil, errors.New("simulated credential read error")
			}
			return remote.Credentials(h)
		}

		_, _, err := agent.beat(t.Context(), hs.URL)
		testassert.NoErr(t, err)

		agent.rules.mu.Lock()
		testassert.NotNil(t, agent.rules.state.Installed)
		testassert.False(t, agent.rules.state.Installed.NotifyCompleted, "NotifyCompleted must remain false when both credential scans fail")
		agent.rules.mu.Unlock()

		agent.rules.notifyPending(t.Context())
		testassert.Len(t, srv.getNotes(), 0)

		failScan.Store(false)
		agent.rules.notifyPending(t.Context())

		notes := srv.getTaskNotes("20261231-active-task")
		testassert.Len(t, notes, 1)
		testassert.True(t, strings.Contains(notes[0].Message, "KANDER-CODE-RULES.md"), notes[0].Message)
		agent.rules.mu.Lock()
		testassert.True(t, agent.rules.state.Installed.NotifyCompleted)
		agent.rules.mu.Unlock()
	})

	t.Run("marks completed when no active tasks exist", func(t *testing.T) {
		home := filepath.Join(t.TempDir(), "client-empty")
		testassert.NoErr(t, os.MkdirAll(home, 0o700))
		rulesDir := seedEmbeddedRulesDir(t)

		srv, hs := newFakeRulesServer(t)
		srv.pkgData[pkgName] = archive
		srv.offer = api.RulesOffer{
			Enabled: true,
			Status:  api.RulesOfferAvailable,
			Package: &api.RulesPackageSummary{Name: pkgName, RulesVersion: "2.0.8", Revision: 1, MinKanderVersion: "2.0.8", Size: int64(len(archive)), SHA256: sum},
		}

		agent := newTestRulesHost(t, home, rulesDir, nil)
		_, _, err := agent.beat(t.Context(), hs.URL)
		testassert.NoErr(t, err)

		agent.rules.mu.Lock()
		testassert.NotNil(t, agent.rules.state.Installed)
		testassert.True(t, agent.rules.state.Installed.NotifyCompleted)
		agent.rules.mu.Unlock()
	})
}

func TestRulesUpdateActiveSourceErrorRespectsBackoffAndLogDedup(t *testing.T) {
	stubWorkerVersion(t, "2.0.8")
	home := filepath.Join(t.TempDir(), "client")
	rulesDir := seedEmbeddedRulesDir(t)
	pkgName, archive, sum := buildWorkerRulesArchive(t, "2.0.8", 1, "2.0.8", "r1", map[string]string{
		"KANDER-CODE-RULES.md": "# r1\n",
	})

	t0 := time.Date(2026, 12, 31, 10, 0, 0, 0, time.UTC)
	now := t0
	var nowMu sync.Mutex
	getNow := func() time.Time { nowMu.Lock(); defer nowMu.Unlock(); return now }
	advance := func(d time.Duration) { nowMu.Lock(); now = now.Add(d); nowMu.Unlock() }

	srv, hs := newFakeRulesServer(t)
	srv.pkgData[pkgName] = archive
	srv.offer = api.RulesOffer{
		Enabled: true,
		Status:  api.RulesOfferAvailable,
		Package: &api.RulesPackageSummary{Name: pkgName, RulesVersion: "2.0.8", Revision: 1, MinKanderVersion: "2.0.8", Size: int64(len(archive)), SHA256: sum},
	}

	var (
		logBuf     syncBuffer
		failActive atomic.Bool
	)
	failActive.Store(true)

	logger := slog.New(slog.NewTextHandler(&logBuf, nil))
	agent := newTestRulesHost(t, home, rulesDir, func(o *Options) {
		o.Now = getNow
		o.Logger = logger
		o.rulesActiveSource = func(paths config.InstallPaths) (install.RulesSource, error) {
			if failActive.Load() {
				return install.RulesSource{Kind: install.RulesSourceEmbedded}, errors.New("rules state unreadable")
			}
			return install.ActiveRulesSource(paths)
		}
	})
	agent.log = logger
	agent.rules.log = logger

	_, _, err := agent.beat(t.Context(), hs.URL)
	testassert.NoErr(t, err)

	failKey := rulesFailureKey{packageName: pkgName, sha256: sum, runningVersion: "2.0.8"}
	for range 8 {
		advance(5 * time.Second)
		_, _, err = agent.beat(t.Context(), hs.URL)
		testassert.NoErr(t, err)
	}

	logged := logBuf.String()
	warnCount := strings.Count(logged, "rules package update failed")
	testassert.Eq(t, warnCount, 1, "expected 1 warning during backoff window, got %d:\n%s", warnCount, logged)

	agent.rules.mu.Lock()
	entry := agent.rules.failures[failKey]
	agent.rules.mu.Unlock()
	testassert.Eq(t, entry.backoff, time.Minute)
	testassert.Eq(t, entry.nextRetry, t0.Add(time.Minute))

	failActive.Store(false)
	advance(10 * time.Second)
	_, _, err = agent.beat(t.Context(), hs.URL)
	testassert.NoErr(t, err)
	activeBefore, err := install.ActiveRulesSource(config.InstallPaths{RulesDir: rulesDir})
	testassert.NoErr(t, err)
	testassert.Eq(t, activeBefore.Kind, install.RulesSourceEmbedded)

	advance(10 * time.Second)
	_, _, err = agent.beat(t.Context(), hs.URL)
	testassert.NoErr(t, err)

	activeAfter, err := install.ActiveRulesSource(config.InstallPaths{RulesDir: rulesDir})
	testassert.NoErr(t, err)
	testassert.Eq(t, activeAfter.Kind, install.RulesSourcePackage)
	testassert.Eq(t, activeAfter.Version.DisplayVersion(), "2.0.8-r1")
}

func TestRulesUpdateCredentialScanFailureCarryOverAcrossConsecutivePackages(t *testing.T) {
	stubWorkerVersion(t, "2.0.8")
	pkg1Name, archive1, sum1 := buildWorkerRulesArchive(t, "2.0.8", 1, "2.0.8", "r1", map[string]string{
		"KANDER-CODE-RULES.md": "# r1 code\n",
	})
	pkg2LeaderName, archive2Leader, sum2Leader := buildWorkerRulesArchive(t, "2.0.8", 2, "2.0.8", "r2 leader only", map[string]string{
		"KANDER-CODE-RULES.md":    "# r1 code\n",
		"leader/KANDER-LEADER.md": "# r2 leader\n",
	})
	pkg2RelevantName, archive2Relevant, sum2Relevant := buildWorkerRulesArchive(t, "2.0.8", 2, "2.0.8", "r2 git", map[string]string{
		"KANDER-CODE-RULES.md": "# r1 code\n",
		"KANDER-GIT-RULES.md":  "# r2 git\n",
	})

	runCase := func(t *testing.T, pkg2Name string, archive2 []byte, sum2 string, wantReport2 []string, wantInNote []string, forbidInNote []string) {
		t.Helper()
		home := filepath.Join(t.TempDir(), "client")
		testassert.NoErr(t, os.MkdirAll(home, 0o700))
		rulesDir := seedEmbeddedRulesDir(t)

		srv, hs := newFakeRulesServer(t)
		srv.pkgData[pkg1Name] = archive1
		srv.pkgData[pkg2Name] = archive2
		srv.taskStates["20261231-active-task"] = "working"
		srv.offer = api.RulesOffer{
			Enabled: true,
			Status:  api.RulesOfferAvailable,
			Package: &api.RulesPackageSummary{Name: pkg1Name, RulesVersion: "2.0.8", Revision: 1, MinKanderVersion: "2.0.8", Size: int64(len(archive1)), SHA256: sum1},
		}
		testassert.NoErr(t, remote.WriteCredential(home, remote.Credential{
			ServerURL:   hs.URL,
			ClientID:    "c-host",
			ProjectID:   "p-1",
			TaskID:      "20261231-active-task",
			ExecutionID: "ex-1",
			Generation:  1,
			Token:       "tok",
			Window:      "herdr-core:t1",
			Session:     "agyc s1",
		}))

		var failScan atomic.Bool
		failScan.Store(true)
		agent := newTestRulesHost(t, home, rulesDir, nil)
		agent.rules.scanFn = func(h string) ([]remote.Credential, error) {
			if failScan.Load() {
				return nil, errors.New("simulated credential read error")
			}
			return remote.Credentials(h)
		}

		_, _, err := agent.beat(t.Context(), hs.URL)
		testassert.NoErr(t, err)

		srv.mu.Lock()
		srv.offer = api.RulesOffer{
			Enabled: true,
			Status:  api.RulesOfferAvailable,
			Package: &api.RulesPackageSummary{Name: pkg2Name, RulesVersion: "2.0.8", Revision: 2, MinKanderVersion: "2.0.8", Size: int64(len(archive2)), SHA256: sum2},
		}
		srv.mu.Unlock()

		_, _, err = agent.beat(t.Context(), hs.URL)
		testassert.NoErr(t, err)

		reports := srv.getReports()
		testassert.Len(t, reports, 2)
		testassert.DeepEq(t, reports[1].ChangedFiles, wantReport2)

		agent.rules.mu.Lock()
		testassert.NotNil(t, agent.rules.state.Installed)
		testassert.False(t, agent.rules.state.Installed.NotifyCompleted)
		testassert.True(t, agent.rules.state.Installed.NotifyNeedsScan)
		agent.rules.mu.Unlock()

		failScan.Store(false)
		agent.rules.notifyPending(t.Context())

		notes := srv.getTaskNotes("20261231-active-task")
		testassert.Len(t, notes, 1)
		testassert.True(t, strings.Contains(notes[0].Message, "2.0.8-r2"), notes[0].Message)
		for _, want := range wantInNote {
			testassert.True(t, strings.Contains(notes[0].Message, want), "missing %s in note:\n%s", want, notes[0].Message)
		}
		for _, forbid := range forbidInNote {
			testassert.False(t, strings.Contains(notes[0].Message, forbid), "unexpected %s in note:\n%s", forbid, notes[0].Message)
		}

		agent.rules.mu.Lock()
		testassert.True(t, agent.rules.state.Installed.NotifyCompleted)
		testassert.False(t, agent.rules.state.Installed.NotifyNeedsScan)
		testassert.Len(t, agent.rules.state.Installed.PendingScanFiles, 0)
		agent.rules.mu.Unlock()
	}

	t.Run("r2 only leader change preserves r1 unscanned files", func(t *testing.T) {
		runCase(t, pkg2LeaderName, archive2Leader, sum2Leader,
			[]string{"leader/KANDER-LEADER.md"},
			[]string{"KANDER-CODE-RULES.md"},
			[]string{"leader/"})
	})

	t.Run("r2 relevant change with scan failure merges r1 and r2 files", func(t *testing.T) {
		runCase(t, pkg2RelevantName, archive2Relevant, sum2Relevant,
			[]string{"KANDER-GIT-RULES.md"},
			[]string{"KANDER-CODE-RULES.md", "KANDER-GIT-RULES.md"},
			nil)
	})
}

func TestRulesUpdateSamePackageRetryPreservesPendingNotify(t *testing.T) {
	stubWorkerVersion(t, "2.0.8")
	pkgName, archive, sum := buildWorkerRulesArchive(t, "2.0.8", 1, "2.0.8", "r1", map[string]string{
		"KANDER-CODE-RULES.md":    "# r1 code\n",
		"leader/KANDER-LEADER.md": "# r1 leader\n",
		"templates/note.md":       "# r1 template\n",
	})

	runRetryCase := func(t *testing.T, writeBeforeFail []string, failMsg string, recoverBeforeRetry bool) {
		t.Helper()
		home := filepath.Join(t.TempDir(), "client")
		testassert.NoErr(t, os.MkdirAll(home, 0o700))
		rulesDir := seedEmbeddedRulesDir(t)

		srv, hs := newFakeRulesServer(t)
		srv.pkgData[pkgName] = archive
		srv.taskStates["20261231-active-task"] = "working"
		srv.offer = api.RulesOffer{
			Enabled: true,
			Status:  api.RulesOfferAvailable,
			Package: &api.RulesPackageSummary{Name: pkgName, RulesVersion: "2.0.8", Revision: 1, MinKanderVersion: "2.0.8", Size: int64(len(archive)), SHA256: sum},
		}
		testassert.NoErr(t, remote.WriteCredential(home, remote.Credential{
			ServerURL:   hs.URL,
			ClientID:    "c-host",
			ProjectID:   "p-1",
			TaskID:      "20261231-active-task",
			ExecutionID: "ex-1",
			Generation:  1,
			Token:       "tok",
			Window:      "herdr-core:t1",
			Session:     "agyc s1",
		}))

		var failScan atomic.Bool
		failScan.Store(true)
		scanFn := func(h string) ([]remote.Credential, error) {
			if failScan.Load() {
				return nil, errors.New("simulated credential read error")
			}
			return remote.Credentials(h)
		}

		agent1 := newTestRulesHost(t, home, rulesDir, func(o *Options) {
			o.rulesInstallPackage = func(_ context.Context, paths config.InstallPaths, pkg *rulespack.Package) (install.RulesPackageInstallResult, error) {
				for _, name := range writeBeforeFail {
					testkit.WriteFile(t, filepath.Join(paths.RulesDir, filepath.FromSlash(name)), string(pkg.Files[name]))
				}
				return install.RulesPackageInstallResult{}, errors.New(failMsg)
			}
		})
		agent1.rules.scanFn = scanFn

		_, _, err := agent1.beat(t.Context(), hs.URL)
		testassert.NoErr(t, err)

		agent1.rules.mu.Lock()
		testassert.NotNil(t, agent1.rules.state.Staging)
		testassert.True(t, agent1.rules.state.Staging.NotifyNeedsScan)
		agent1.rules.mu.Unlock()

		if recoverBeforeRetry {
			failScan.Store(false)
		}
		agent2 := newTestRulesHost(t, home, rulesDir, nil)
		agent2.rules.scanFn = scanFn

		_, _, err = agent2.beat(t.Context(), hs.URL)
		testassert.NoErr(t, err)

		active, err := install.ActiveRulesSource(config.InstallPaths{RulesDir: rulesDir})
		testassert.NoErr(t, err)
		testassert.Eq(t, active.Kind, install.RulesSourcePackage)
		testassert.Eq(t, active.Version.DisplayVersion(), "2.0.8-r1")

		if recoverBeforeRetry {
			agent2.rules.mu.Lock()
			testassert.NotNil(t, agent2.rules.state.Installed)
			testassert.False(t, agent2.rules.state.Installed.NotifyCompleted)
			testassert.False(t, agent2.rules.state.Installed.NotifyNeedsScan)
			testassert.Len(t, agent2.rules.state.Installed.PendingNotifications, 1)
			agent2.rules.mu.Unlock()
		} else {
			agent2.rules.mu.Lock()
			testassert.NotNil(t, agent2.rules.state.Installed)
			testassert.False(t, agent2.rules.state.Installed.NotifyCompleted, "NotifyCompleted must remain false when scan never succeeded")
			testassert.True(t, agent2.rules.state.Installed.NotifyNeedsScan, "NotifyNeedsScan must remain true when scan never succeeded")
			testassert.DeepEq(t, agent2.rules.state.Installed.PendingScanFiles, []string{"KANDER-CODE-RULES.md"})
			agent2.rules.mu.Unlock()

			agent2.rules.notifyPending(t.Context())
			testassert.Len(t, srv.getNotes(), 0)

			failScan.Store(false)
		}
		agent2.rules.notifyPending(t.Context())

		notes := srv.getTaskNotes("20261231-active-task")
		testassert.Len(t, notes, 1)
		testassert.True(t, strings.Contains(notes[0].Message, "2.0.8-r1"), notes[0].Message)
		testassert.True(t, strings.Contains(notes[0].Message, "KANDER-CODE-RULES.md"), notes[0].Message)
		testassert.False(t, strings.Contains(notes[0].Message, "leader/"), notes[0].Message)
		testassert.False(t, strings.Contains(notes[0].Message, "templates/"), notes[0].Message)

		agent2.rules.mu.Lock()
		testassert.True(t, agent2.rules.state.Installed.NotifyCompleted)
		testassert.False(t, agent2.rules.state.Installed.NotifyNeedsScan)
		testassert.Len(t, agent2.rules.state.Installed.PendingScanFiles, 0)
		agent2.rules.mu.Unlock()

		_, _, err = agent2.beat(t.Context(), hs.URL)
		testassert.NoErr(t, err)
		agent2.rules.notifyPending(t.Context())

		agent3 := newTestRulesHost(t, home, rulesDir, nil)
		agent3.rules.scanFn = scanFn
		_, _, err = agent3.beat(t.Context(), hs.URL)
		testassert.NoErr(t, err)
		agent3.rules.notifyPending(t.Context())
		testassert.Len(t, srv.getTaskNotes("20261231-active-task"), 1, "must not duplicate notification for same package and generation")
	}

	t.Run("templates only remaining after mid-install failure", func(t *testing.T) {
		runRetryCase(t,
			[]string{"KANDER-CODE-RULES.md", "leader/KANDER-LEADER.md"},
			"simulated template write failure",
			false,
		)
	})

	t.Run("templates only remaining with scan recovered before retry", func(t *testing.T) {
		runRetryCase(t,
			[]string{"KANDER-CODE-RULES.md", "leader/KANDER-LEADER.md"},
			"simulated template write failure",
			true,
		)
	})

	t.Run("version file only remaining after all rules written", func(t *testing.T) {
		runRetryCase(t,
			[]string{"KANDER-CODE-RULES.md", "leader/KANDER-LEADER.md", "templates/note.md"},
			"simulated version file write failure",
			false,
		)
	})

	t.Run("scan succeeds with no eligible tasks on retry", func(t *testing.T) {
		for _, recoverBeforeRetry := range []bool{true, false} {
			name := "recover_after_retry"
			if recoverBeforeRetry {
				name = "recover_before_retry"
			}
			t.Run(name, func(t *testing.T) {
				home := filepath.Join(t.TempDir(), "client")
				testassert.NoErr(t, os.MkdirAll(home, 0o700))
				rulesDir := seedEmbeddedRulesDir(t)

				srv, hs := newFakeRulesServer(t)
				srv.pkgData[pkgName] = archive
				srv.offer = api.RulesOffer{
					Enabled: true,
					Status:  api.RulesOfferAvailable,
					Package: &api.RulesPackageSummary{Name: pkgName, RulesVersion: "2.0.8", Revision: 1, MinKanderVersion: "2.0.8", Size: int64(len(archive)), SHA256: sum},
				}

				var (
					failScan       atomic.Bool
					retryScanCalls atomic.Int32
				)
				failScan.Store(true)
				scanFn := func(h string) ([]remote.Credential, error) {
					if failScan.Load() {
						return nil, errors.New("simulated credential read error")
					}
					retryScanCalls.Add(1)
					return remote.Credentials(h)
				}

				agent1 := newTestRulesHost(t, home, rulesDir, func(o *Options) {
					o.rulesInstallPackage = func(_ context.Context, paths config.InstallPaths, pkg *rulespack.Package) (install.RulesPackageInstallResult, error) {
						testkit.WriteFile(t, filepath.Join(paths.RulesDir, "KANDER-CODE-RULES.md"), string(pkg.Files["KANDER-CODE-RULES.md"]))
						return install.RulesPackageInstallResult{}, errors.New("simulated template write failure")
					}
				})
				agent1.rules.scanFn = scanFn
				_, _, err := agent1.beat(t.Context(), hs.URL)
				testassert.NoErr(t, err)

				if recoverBeforeRetry {
					failScan.Store(false)
				}
				agent2 := newTestRulesHost(t, home, rulesDir, nil)
				agent2.rules.scanFn = scanFn
				_, _, err = agent2.beat(t.Context(), hs.URL)
				testassert.NoErr(t, err)

				if !recoverBeforeRetry {
					agent2.rules.mu.Lock()
					testassert.False(t, agent2.rules.state.Installed.NotifyCompleted)
					testassert.True(t, agent2.rules.state.Installed.NotifyNeedsScan)
					agent2.rules.mu.Unlock()
					failScan.Store(false)
					agent2.rules.notifyPending(t.Context())
				}

				testassert.True(t, retryScanCalls.Load() >= 1, "expected an actual credential scan before marking notification completed")
				testassert.Len(t, srv.getNotes(), 0)
				agent2.rules.mu.Lock()
				testassert.NotNil(t, agent2.rules.state.Installed)
				testassert.True(t, agent2.rules.state.Installed.NotifyCompleted)
				testassert.False(t, agent2.rules.state.Installed.NotifyNeedsScan)
				testassert.Len(t, agent2.rules.state.Installed.PendingScanFiles, 0)
				agent2.rules.mu.Unlock()
			})
		}
	})
}

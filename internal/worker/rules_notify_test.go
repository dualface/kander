package worker

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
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

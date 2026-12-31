package server

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestRulesHostInstalledEventFailureBackfillsOnHeartbeat(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s, err := Open(Options{
		DataDir:         dir,
		Version:         "2.1.0",
		RulesAutoUpdate: false,
	})
	testassert.NoErr(t, err)
	defer s.Close()

	p1, _, err := s.register(api.RegisterProject{Name: "alpha"})
	testassert.NoErr(t, err)
	p2, _, err := s.register(api.RegisterProject{Name: "beta"})
	testassert.NoErr(t, err)

	hb := api.HostHeartbeat{
		ClientID:      "c-host-1",
		Name:          "host-1",
		WorkerID:      "w-1",
		Version:       "2.1.0",
		Accepting:     true,
		OrderProtocol: api.StartOrderProtocol,
		Projects: []api.HostProject{
			{Project: p1.Name, ProjectID: p1.ID},
			{Project: p2.Name, ProjectID: p2.ID},
		},
	}
	recHB := doRulesHTTP(t, s.Handler(), http.MethodPost, api.HostHeartbeatRoute, hb)
	testassert.Eq(t, recHB.Code, http.StatusOK)

	s.events.mu.Lock()
	s.events.closed = true
	s.events.mu.Unlock()

	pkgName := "kander-rules-2.1.0-r1.tar.gz"
	recInstalled := doRulesHTTP(t, s.Handler(), http.MethodPost, api.HostRulesRoute, api.HostRulesReport{
		ClientID:      "c-host-1",
		Name:          "host-1",
		WorkerID:      "w-1",
		KanderVersion: "2.1.0",
		Package:       pkgName,
		Result:        api.RulesResultInstalled,
		Installed:     &api.RulesInstalledVersion{RulesVersion: "2.1.0", Revision: 1},
		ChangedFiles:  []string{"KANDER-CODE-RULES.md"},
	})
	testassert.Eq(t, recInstalled.Code, http.StatusOK)

	recCurrent := doRulesHTTP(t, s.Handler(), http.MethodPost, api.HostRulesRoute, api.HostRulesReport{
		ClientID:      "c-host-1",
		Name:          "host-1",
		WorkerID:      "w-1",
		KanderVersion: "2.1.0",
		Package:       pkgName,
		Result:        api.RulesResultCurrent,
		Installed:     &api.RulesInstalledVersion{RulesVersion: "2.1.0", Revision: 1},
	})
	testassert.Eq(t, recCurrent.Code, http.StatusOK)

	recHBStillDown := doRulesHTTP(t, s.Handler(), http.MethodPost, api.HostHeartbeatRoute, hb)
	testassert.Eq(t, recHBStillDown.Code, http.StatusOK)

	s.events.mu.Lock()
	s.events.closed = false
	s.events.mu.Unlock()

	recHBRecovered := doRulesHTTP(t, s.Handler(), http.MethodPost, api.HostHeartbeatRoute, hb)
	testassert.Eq(t, recHBRecovered.Code, http.StatusOK)

	assertOneEvent := func(proj api.Project) {
		t.Helper()
		evRec := doRulesHTTP(t, s.Handler(), http.MethodGet, "/api/v1/projects/"+proj.ID+"/events/history?types=rules.updated", nil)
		testassert.Eq(t, evRec.Code, http.StatusOK)
		var page api.EventHistoryPage
		testassert.NoErr(t, json.Unmarshal(evRec.Body.Bytes(), &page))
		testassert.Len(t, page.Events, 1, "project %s events: %+v", proj.Name, page.Events)
		var data api.RulesUpdatedEventData
		testassert.NoErr(t, json.Unmarshal(page.Events[0].Data, &data))
		testassert.Eq(t, data.HostName, "host-1")
		testassert.Eq(t, data.Package, pkgName)
		testassert.Eq(t, data.RulesVersion, "2.1.0")
		testassert.Eq(t, data.Revision, 1)
		testassert.DeepEq(t, data.ChangedFiles, []string{"KANDER-CODE-RULES.md"})
	}
	assertOneEvent(p1)
	assertOneEvent(p2)

	recCurrent2 := doRulesHTTP(t, s.Handler(), http.MethodPost, api.HostRulesRoute, api.HostRulesReport{
		ClientID:      "c-host-1",
		Name:          "host-1",
		WorkerID:      "w-1",
		KanderVersion: "2.1.0",
		Package:       pkgName,
		Result:        api.RulesResultCurrent,
		Installed:     &api.RulesInstalledVersion{RulesVersion: "2.1.0", Revision: 1},
	})
	testassert.Eq(t, recCurrent2.Code, http.StatusOK)
	recHB2 := doRulesHTTP(t, s.Handler(), http.MethodPost, api.HostHeartbeatRoute, hb)
	testassert.Eq(t, recHB2.Code, http.StatusOK)
	assertOneEvent(p1)
	assertOneEvent(p2)

	s.rules.mu.Lock()
	testassert.Eq(t, len(s.rules.state.PendingEvents), 0)
	s.rules.mu.Unlock()
}

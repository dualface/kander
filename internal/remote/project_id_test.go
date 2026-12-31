package remote

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestHostRecordKeysProjectsByID(t *testing.T) {
	home := filepath.Join(t.TempDir(), "client")
	url, renamed := "http://hosts:7878", "p-00000000000000aa"
	testassert.NoErr(t, testassert.ErrOf(RegisterProject(home, url, api.ProjectID("golf"), "golf", "/w/golf", time.Now())))
	path := filepath.Join(home, HostRecordName)
	writeFile(t, path, `{"schema":1,"projects":[{"server_url":"`+url+`","project":"golf","root":"/w/golf"},{"server_url":"`+url+`","project_id":"`+renamed+`","project":"tennis","root":"/w/tennis"}]}`)
	record, err := ReadHostRecord(home)
	testassert.NoErr(t, err)
	testassert.Eq(t, record.Projects[0].ProjectID, api.ProjectID("golf"))

	testassert.NoErr(t, StoreHostScan(home, HostScan{ScannedAt: time.Now(), Projects: []ProjectScan{
		{ServerURL: url, ProjectID: renamed, Project: "tennis-old"},
		{ServerURL: url, Project: "golf"},
		{ServerURL: url, Project: "tennis"},
	}}))
	record, err = ReadHostRecord(home)
	testassert.NoErr(t, err)
	testassert.Len(t, record.Scan.Projects, 2)
	_, ok := record.ScanOf(url, renamed)
	testassert.True(t, ok, "the scan of the renamed project was dropped")

	testassert.NoErr(t, testassert.ErrOf(RegisterProject(home, url, renamed, "golf-two", "/w/tennis", time.Now())))
	record, err = ReadHostRecord(home)
	testassert.NoErr(t, err)
	testassert.Len(t, record.Projects, 2)
	reg, ok := record.Registration(url, renamed)
	testassert.True(t, ok && reg.Project == "golf-two", "%+v", reg)
	testassert.Contains(t, readFile(t, path), `"project_id": "`+api.ProjectID("golf")+`"`)
}

func TestSelfStartFindsTheBoardThroughTheRegistry(t *testing.T) {
	const id = "p-00000000000000aa"
	for name, tc := range map[string]struct {
		registry string
		project  config.Project
		starts   int32
	}{
		"renamed by id":    {`[{"id":"` + id + `","name":"tennis","dir":"golf-old"}]`, config.Project{Name: "golf", ID: id}, 1},
		"by name":          {`[{"id":"` + id + `","name":"tennis","dir":"golf-old"}]`, config.Project{Name: "tennis"}, 1},
		"retired registry": {`{"format":"retired-groups-v1","entries":[{"id":"` + id + `","name":"tennis","dir":"golf-old"}]}`, config.Project{Name: "tennis"}, 1},
		"name of another":  {`[{"id":"` + id + `","name":"tennis","dir":"golf-old"}]`, config.Project{Name: "tennis", ID: "p-00000000000000bb"}, 0},
		"escaping dir":     {`[{"id":"` + id + `","name":"tennis","dir":"../projects/golf-old"}]`, config.Project{Name: "tennis"}, 0},
		"corrupt":          {`[{`, config.Project{Name: "tennis"}, 0},
		"missing":          {"", config.Project{Name: "tennis"}, 0},
		"no bound project": {`[{"id":"` + id + `","name":"tennis","dir":"golf-old"}]`, config.Project{}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			cfg, _, _, _ := serverGateFixture(t)
			cfg.Project = tc.project
			dir, err := servicectl.DataDir("")
			testassert.NoErr(t, err)
			testassert.NoErr(t, os.MkdirAll(filepath.Join(dir, "projects", "golf-old", "board"), 0o700))
			if tc.registry != "" {
				writeProjectRegistry(t, dir, tc.registry)
			}
			starts := countStarts()
			serverTerminal = func() bool { return false }
			_, err = prepareServer(t.Context(), gateClient(t, cfg), cfg)
			testassert.Eq(t, starts.Load(), tc.starts, "%v", err)
			testassert.Eq(t, err == nil, tc.starts == 1, "%v", err)
		})
	}
}

func TestLocalDataOfARenamedProjectIsFoundByID(t *testing.T) {
	home := filepath.Join(t.TempDir(), "client")
	const url, id = "http://hosts:7878", "p-00000000000000aa"
	root := t.TempDir()
	testassert.NoErr(t, testassert.ErrOf(RegisterProject(home, url, id, "tennis", root, time.Now())))
	testassert.Eq(t, registeredRoot(&Session{Home: home, ServerURL: url, Info: api.Project{ID: id, Name: "renamed-again"}}), root)
	plan, err := PlanServerForget(home, url)
	testassert.NoErr(t, err)
	testassert.True(t, plan.namespaces[projectNamespace(url, id)] && !plan.namespaces[projectNamespace(url, api.ProjectID("tennis"))], "%v", plan.namespaces)
	reg := ProjectRegistration{ServerURL: url, ProjectID: id, Project: "tennis"}
	writeFile(t, filepath.Join(home, "projects", projectNamespace(url, id), "scheduled-handoffs", "x-1.json"), "{}")
	pending, err := PendingScheduledHandoffs(home, reg)
	testassert.NoErr(t, err)
	testassert.DeepEq(t, pending, []string{"x-1"})
}

func TestRegistrationUndecidedSeparatesOutagesFromMismatches(t *testing.T) {
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	for _, tc := range []struct {
		ctx  context.Context
		err  error
		want bool
	}{
		{t.Context(), nil, false},
		{canceled, nil, false},
		{canceled, errors.New("git interrupted"), true},
		{t.Context(), &api.Error{Code: api.CodeNotReady}, true},
		{t.Context(), &api.Error{Code: api.CodeNotFound}, false},
		{t.Context(), RegistrationError{Reason: "renamed", Renamed: true}, false},
		{t.Context(), ErrUnsafeOrigin, false},
	} {
		testassert.Eq(t, RegistrationUndecided(tc.ctx, tc.err), tc.want, "%v", tc.err)
	}
}

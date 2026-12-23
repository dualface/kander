package menu

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/dualface/kander/v2/internal/version"
)

func setupRealHostStepEnv(t *testing.T) setupEnv {
	t.Helper()
	origHost := setupHost
	env := newSetupEnv(t)
	setupHost = origHost
	t.Cleanup(func() { setupHost = origHost })
	stubServices(t, &fakeServices{})
	return env
}

func TestInstallStepsRecordVersionDespiteAdvisoryHostWarnings(t *testing.T) {
	for _, source := range []SetupSource{SetupInstall, SetupDoctor} {
		t.Run(string(source), func(t *testing.T) {
			env := setupRealHostStepEnv(t)
			stubRunningVersion(t, "2.0.0-beta.32")

			const id, origin = "p-00000000000000cc", "https://example.invalid/app.git"
			staleSrv := testkit.NewJSONServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v1/hosts":
					_ = json.NewEncoder(w).Encode(api.HostList{})
				case "/api/v1/projects/" + id:
					_ = json.NewEncoder(w).Encode(api.Project{ID: id, Name: "quicktui", Remote: origin})
				default:
					w.WriteHeader(http.StatusNotFound)
					_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeNotFound, Message: r.URL.Path})
				}
			}))
			activeSrv := testkit.NewJSONServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/api/v1/version":
					_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: "2.0.0-beta.32"})
				case "/api/v1/hosts":
					_ = json.NewEncoder(w).Encode(api.HostList{})
				case "/api/v1/projects/" + id:
					_ = json.NewEncoder(w).Encode(api.Project{ID: id, Name: "quicktui", Remote: origin})
				default:
					w.WriteHeader(http.StatusNotFound)
					_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeNotFound, Message: r.URL.Path})
				}
			}))

			repo := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(t.TempDir(), "quicktui-mono")))
			testkit.RunGit(t, repo, "remote", "add", "origin", origin)
			testkit.WriteFile(t, filepath.Join(repo, config.OverlayFilename), `{"server":{"url":"`+activeSrv.URL+`"},"project":{"name":"quicktui","id":"`+id+`"}}`)
			_, _, err := remote.RegisterProjectIfMissing(env.client, staleSrv.URL, id, "quicktui", repo, time.Now())
			testassert.NoErr(t, err)
			t.Chdir(repo)

			choice := ServerChoice{Mode: ServerModeRemote, URL: activeSrv.URL}
			var result SetupResult
			lines := CaptureReport(func() {
				result = RunInstallSteps(SetupOptions{Source: source, Server: choice})
			})
			testassert.Len(t, result.Failures, 0, "advisory host mismatch must not fail install: %v", result.Failures)
			testassert.True(t, result.HostUnhealthy, "expected HostUnhealthy=true")
			testassert.True(t, result.Completed, "expected Completed=true")

			record, err := remote.ReadHostRecord(env.client)
			testassert.NoErr(t, err)
			testassert.Eq(t, record.Version, version.String())
			testassert.Eq(t, record.InstalledVersion, version.String())

			needed, err := setupStepsNeeded(env.client)
			testassert.NoErr(t, err)
			testassert.False(t, needed, "setupStepsNeeded must be false after install recorded version")

			var mismatchLogged bool
			for _, line := range lines {
				if strings.Contains(line.Text, config.Text("host.check_binding", repo, "quicktui", staleSrv.URL)) {
					mismatchLogged = true
				}
			}
			testassert.True(t, mismatchLogged, "expected registration mismatch warning")

			var doctorHealthy bool
			var steps SetupResult
			docLines := CaptureReport(func() {
				doctorHealthy, _, _ = doctorChecks(doctorRun{Source: SetupDoctor, Server: choice}, &steps)
			})
			testassert.False(t, doctorHealthy, "doctorChecks must stay unhealthy on host mismatch")
			var hostUnhealthyWarned bool
			for _, line := range docLines {
				if line.Level == LevelWarning && line.Text == config.Text("setup.host_unhealthy") {
					hostUnhealthyWarned = true
				}
			}
			testassert.True(t, hostUnhealthyWarned, "expected setup.host_unhealthy warning in doctorChecks")
		})
	}
}

func TestInstallStepsRecordVersionOnScanProjectFailureAndHostConflict(t *testing.T) {
	env := setupRealHostStepEnv(t)
	stubRunningVersion(t, "2.0.0-beta.32")

	hostName, err := remote.HostName(env.client)
	testassert.NoErr(t, err)
	conflictSrv := testkit.NewJSONServer(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/version":
			_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: "2.0.0-beta.32"})
		case "/api/v1/hosts":
			_ = json.NewEncoder(w).Encode(api.HostList{Hosts: []api.Host{{ClientID: "c-other-host", Name: hostName}}})
		default:
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeNotFound, Message: r.URL.Path})
		}
	}))
	badRoot := filepath.Join(t.TempDir(), "broken-project")
	testassert.NoErr(t, os.MkdirAll(badRoot, 0o755))
	testkit.WriteFile(t, filepath.Join(badRoot, config.OverlayFilename), "{invalid json")
	_, _, err = remote.RegisterProjectIfMissing(env.client, conflictSrv.URL, "p-00000000000000dd", "broken", badRoot, time.Now())
	testassert.NoErr(t, err)

	var result SetupResult
	CaptureReport(func() {
		result = RunInstallSteps(SetupOptions{Source: SetupDoctor, Server: ServerChoice{Mode: ServerModeRemote, URL: conflictSrv.URL}})
	})
	testassert.Len(t, result.Failures, 0, "failures=%v", result.Failures)
	testassert.True(t, result.HostUnhealthy, "expected HostUnhealthy=true")
	testassert.True(t, result.Completed, "expected Completed=true")

	record, err := remote.ReadHostRecord(env.client)
	testassert.NoErr(t, err)
	testassert.Eq(t, record.InstalledVersion, version.String())
}

func TestInstallStepsBlockVersionOnFatalHostStepError(t *testing.T) {
	env := setupRealHostStepEnv(t)
	stubRunningVersion(t, "2.0.0-beta.32")

	testkit.WriteFile(t, filepath.Join(env.client, remote.HostRecordName), "{corrupt host record")

	var result SetupResult
	CaptureReport(func() {
		result = RunInstallSteps(SetupOptions{Source: SetupDoctor})
	})
	testassert.NotEq(t, len(result.Failures), 0, "fatal host.json failure must populate Failures")
	testassert.True(t, result.HostUnhealthy, "expected HostUnhealthy=true")
	testassert.False(t, result.Completed, "expected Completed=false on fatal host failure")
}

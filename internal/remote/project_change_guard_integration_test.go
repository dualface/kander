package remote_test

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/statemachine/clientprojectchange"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestProbeCrossServerContinuityAgainstLiveServers(t *testing.T) {
	home := filepath.Join(t.TempDir(), "client")
	id := api.ProjectID("golf")
	const repoRemote = "https://example.invalid/app.git"

	srvA, err := server.Open(server.Options{DataDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	hsA := httptest.NewServer(srvA.Handler())
	t.Cleanup(func() { hsA.Close(); srvA.Close() })

	clA, err := client.New(hsA.URL, "c-probe-a")
	testassert.NoErr(t, err)
	infoA, err := clA.Register(t.Context(), "golf", repoRemote)
	testassert.NoErr(t, err)
	vals, err := json.Marshal(config.PolicyValuesOf(config.DefaultConfig()))
	testassert.NoErr(t, err)
	polA, err := clA.Project(infoA.ID).PutPolicy(t.Context(), client.NewKey(), api.PolicyWrite{ExpectedRevision: 0, Values: vals, Submitter: "dualface"})
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(config.StorePolicy(home, hsA.URL, infoA.ID, remote.PolicySnapshot(polA))))

	srvB, err := server.Open(server.Options{DataDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	hsB := httptest.NewServer(srvB.Handler())
	t.Cleanup(func() { hsB.Close(); srvB.Close() })

	clB, err := client.New(hsB.URL, "c-probe-b")
	testassert.NoErr(t, err)
	_, err = clB.Register(t.Context(), "golf", repoRemote)
	testassert.NoErr(t, err)

	known := remote.KnownProjectBinding{
		ServerURL:   hsA.URL,
		ProjectID:   id,
		ProjectName: "golf",
		Repository:  remote.RepositoryBinding{Origin: repoRemote},
	}

	targetLookup, ev := remote.ProbeCrossServerContinuity(t.Context(), home, known, hsB.URL, nil)
	testassert.Eq(t, targetLookup.Status, remote.ProjectLookupReadable)
	g := remote.NewProjectChangeGuard()
	testassert.NoErr(t, g.Inspect(clientprojectchange.ModeLocalSync, id, targetLookup))
	_, err = g.VerifyCrossServer(known, targetLookup.Project, ev)
	code, _ := command.Describe(err)
	testassert.Eq(t, code, remote.CodeProjectEvidenceConflict, "unrelated same-name server must be rejected: %v", err)

	hsA.Close()
	srvA.Close()
	mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/version":
			_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: "2.0.0"})
		case "/api/v1/projects/" + id:
			_ = json.NewEncoder(w).Encode(api.Project{ID: id, Name: "golf", Remote: repoRemote, CreatedAt: infoA.CreatedAt, Policy: &polA})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(mirror.Close)

	targetLookup, ev = remote.ProbeCrossServerContinuity(t.Context(), home, known, mirror.URL, nil)
	testassert.Eq(t, targetLookup.Status, remote.ProjectLookupReadable)
	testassert.Eq(t, ev.OldLookup.Status, remote.ProjectLookupOffline)
	g = remote.NewProjectChangeGuard()
	testassert.NoErr(t, g.Inspect(clientprojectchange.ModeLocalSync, id, targetLookup))
	verdict, err := g.VerifyCrossServer(known, targetLookup.Project, ev)
	testassert.NoErr(t, err)
	testassert.Eq(t, verdict.OldServerStatus, clientprojectchange.OldServerOffline)
	testassert.Eq(t, verdict.EpochEvidence, clientprojectchange.EvidenceMatched)
}

func TestLegacyRenameAndRebindCompatibility(t *testing.T) {
	f := newProjectIDFixture(t)
	repo := testkit.InitGitRepo(t, testkit.WithDir(filepath.Join(t.TempDir(), "app")), testkit.WithInitialCommit())
	const originA = "https://example.invalid/a.git"
	const originB = "https://example.invalid/b.git"
	testkit.RunGit(t, repo, "remote", "add", "origin", originA)
	t.Chdir(repo)

	info, err := f.client.Register(t.Context(), "golf", originA)
	testassert.NoErr(t, err)
	testassert.Eq(t, info.ID, api.ProjectID("golf"))

	overlay := filepath.Join(repo, config.OverlayFilename)
	testkit.WriteFile(t, overlay, `{"server":{"url":"`+f.url+`"},"project":{"name":"golf"}}`)

	code, out, errOut := runProject("rebind", "--json")
	testassert.Eq(t, code, 0, errOut)
	testassert.Contains(t, out, `"unchanged":true`)

	code, _, errOut = runProject("rebind", "--remote", originB, "--json")
	testassert.Eq(t, code, 2, errOut)
	testassert.Contains(t, errOut, "interactive_required")

	code, out, errOut = runProject("rebind", "--remote", originB, "--yes", "--json")
	testassert.Eq(t, code, 0, errOut)
	testassert.Contains(t, out, `"remote":"`+originB+`"`)
	gotOrigin, err := remote.ResolveGitRemote(t.Context(), repo)
	testassert.NoErr(t, err)
	testassert.Eq(t, gotOrigin, originA, "project rebind must keep local Git origin untouched")

	code, _, errOut = runProject("rename", "tennis", "--json")
	testassert.Eq(t, code, 2, errOut)
	testassert.Contains(t, errOut, "interactive_required")

	code, out, errOut = runProject("rename", "tennis", "--yes", "--json")
	testassert.Eq(t, code, 0, errOut)
	testassert.Contains(t, out, `"unchanged":false`)
	testassert.Eq(t, f.config(repo).Project, config.Project{Name: "tennis", ID: info.ID})

	reused, err := f.client.Register(t.Context(), "golf", "https://example.invalid/reused.git")
	testassert.NoErr(t, err)
	testassert.NotEq(t, reused.ID, info.ID)
	code, out, errOut = runProject("rename", "tennis", "--json")
	testassert.Eq(t, code, 0, errOut)
	testassert.Contains(t, out, `"unchanged":true`)
	testassert.Contains(t, out, info.ID)
}

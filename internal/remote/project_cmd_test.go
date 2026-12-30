package remote_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func runProject(args ...string) (int, string, string) {
	return commandtest.Capture(func() int {
		return commandtest.Run(remote.NewProjectCommand(server.ListProjectsOffline), args...)
	})
}

func (f *projectIDFixture) record() remote.HostRecord {
	f.t.Helper()
	record, err := remote.ReadHostRecord(f.home)
	testassert.NoErr(f.t, err)
	return record
}

func TestProjectListReadsTheServerOrTheDataDirectory(t *testing.T) {
	f := newProjectIDFixture(t)
	f.bind("golf")
	t.Chdir(t.TempDir())
	code, out, errOut := runProject("list", "--server", f.url, "--json")
	testassert.Eq(t, code, 0, errOut)
	list := testkit.UnmarshalJSON[api.ProjectList](t, []byte(out))
	testassert.False(t, len(list.Projects) != 1 || list.Projects[0].ID != api.ProjectID("golf"), out)

	data := t.TempDir()
	local := api.LocalRemote("client", strings.Repeat("a", 64))
	testkit.WriteFile(t, filepath.Join(data, "projects.json"), `{"projects":[{"id":"`+api.ProjectID("chess")+`","name":"chess","remote":"`+local+`"}]}`)
	code, out, errOut = runProject("list", "--data", data)
	testassert.Eq(t, code, 0, errOut)
	testassert.Contains(t, out, "local (client client, repository aaaaaaaaaaaa)")
	code, out, errOut = runProject("list", "--data", filepath.Join(data, "missing"), "--json")
	testassert.False(t, code != 0 || strings.TrimSpace(out) != `{"projects":[]}`, "%d %s %s", code, out, errOut)
	for _, args := range [][]string{{"list", "--data", ""}, {"list", "--data", data, "--server", f.url}, {"list", "extra"}} {
		code, _, _ = runProject(args...)
		testassert.Eq(t, code, 2, "%v", args)
	}
}

func TestProjectShowPrefersTheIDAndWorksUnbound(t *testing.T) {
	f := newProjectIDFixture(t)
	f.bind("golf")
	id := api.ProjectID("golf")
	f.rename(id, "golf", "tennis")
	code, out, errOut := runProject("show")
	testassert.Eq(t, code, 0, errOut)
	for _, part := range []string{"tennis", id, "https://example.invalid/app.git"} {
		testassert.Contains(t, out, part)
	}
	testassert.Contains(t, errOut, "kander project rename --sync")

	t.Chdir(t.TempDir())
	code, _, errOut = runProject("show")
	testassert.Eq(t, code, 1, errOut)
	code, out, errOut = runProject("show", "tennis", "--server", f.url, "--json")
	testassert.Eq(t, code, 0, errOut)
	testassert.Eq(t, testkit.UnmarshalJSON[api.Project](t, []byte(out)).ID, id)
	code, _, _ = runProject("show", "golf", "--server", f.url)
	testassert.Eq(t, code, 1)
}

func TestProjectRenameSyncsLocalFilesAndConverges(t *testing.T) {
	f := newProjectIDFixture(t)
	repo := f.bind("golf")
	id := api.ProjectID("golf")
	code, out, errOut := runProject("rename", "tennis", "--yes", "--json")
	testassert.Eq(t, code, 0, errOut)
	testassert.Contains(t, out, `"local_synced":true`)
	testassert.Contains(t, out, `"unchanged":false`)
	testassert.DeepEq(t, f.names(), []string{"tennis"})
	testassert.Eq(t, f.config(repo).Project, config.Project{Name: "tennis", ID: id})
	testassert.Eq(t, f.record().Projects[0].Project, "tennis")
	testassert.NoErr(t, testassert.ErrOf(remote.Open(t.Context(), f.config(repo), repo)))

	overlay := filepath.Join(repo, config.OverlayFilename)
	for _, stale := range []string{`"name":"golf","id":"` + id + `"`, `"name":"golf"`} {
		testkit.WriteFile(t, overlay, `{"server":{"url":"`+f.url+`"},"project":{`+stale+`}}`)
		testassert.NoErr(t, testassert.ErrOf(remote.UpdateProjectName(f.home, f.url, id, "golf")))
		f.setDenied("POST /api/v1/projects/{project}/rename")
		before := testkit.ReadFile(t, overlay)
		code, out, errOut = runProject("rename", "tennis", "--json")
		testassert.False(t, code != 2 || !strings.Contains(errOut, "interactive_required"), "%d %s %s", code, out, errOut)
		testassert.Eq(t, testkit.ReadFile(t, overlay), before)
		testassert.Eq(t, f.record().Projects[0].Project, "golf")
		code, out, errOut = runProject("rename", "tennis", "--yes", "--json")
		f.setDenied()
		testassert.Eq(t, code, 0, "%s: %s", stale, errOut)
		testassert.Contains(t, out, `"unchanged":true`)
		testassert.Eq(t, f.config(repo).Project, config.Project{Name: "tennis", ID: id}, stale)
		testassert.Eq(t, f.record().Projects[0].Project, "tennis")
		code, _, errOut = runProject("rename", "tennis", "--json")
		testassert.Eq(t, code, 0, errOut)
	}
}

func TestProjectRenameConvergesAfterALaterNameWithoutARegistration(t *testing.T) {
	f := newProjectIDFixture(t)
	id := api.ProjectID("golf")
	testassert.NoErr(t, testassert.ErrOf(f.client.Register(t.Context(), "golf", "")))
	t.Chdir(t.TempDir())
	args := func(from, to string) []string {
		return []string{"rename", to, "--project", from, "--server", f.url, "--yes", "--json"}
	}
	code, _, errOut := runProject(args("golf", "tennis")...)
	testassert.Eq(t, code, 0, errOut)
	f.setInterrupted(true)
	code, out, errOut := runProject(args("tennis", "squash")...)
	f.setInterrupted(false)
	testassert.False(t, code != 1 || out != "", "%d %s %s", code, out, errOut)
	testassert.DeepEq(t, f.names(), []string{"squash"})
	f.setDenied("POST /api/v1/projects/{project}/rename")
	code, out, errOut = runProject(args("tennis", "squash")...)
	testassert.Eq(t, code, 0, errOut)
	testassert.Contains(t, out, `"unchanged":true`)
	testassert.Contains(t, out, id)
}

func TestProjectRebindRegistersOnlyACheckoutOfTheProject(t *testing.T) {
	f := newProjectIDFixture(t)
	golf := f.bind("golf")
	chess := f.bind("chess")
	testkit.RunGit(t, chess, "remote", "set-url", "origin", "https://example.invalid/shared.git")
	before := f.record().Projects
	code, out, errOut := runProject("rebind", "--project", "golf", "--remote", "https://example.invalid/shared.git", "--yes", "--json", chess)
	testassert.Eq(t, code, 0, errOut)
	testassert.Contains(t, out, `"skipped"`)
	testassert.DeepEq(t, f.record().Projects, before)

	testkit.RunGit(t, golf, "remote", "set-url", "origin", "https://example.invalid/shared.git")
	testassert.NoErr(t, remote.UpdateHostRecord(f.home, func(r *remote.HostRecord) error {
		for i := range r.Projects {
			if r.Projects[i].Project == "golf" {
				r.Projects[i].Root = chess
			}
		}
		return nil
	}))
	stale := f.record().Projects
	code, out, errOut = runProject("rebind", "--json", golf)
	testassert.False(t, code != 2 || !strings.Contains(errOut, "interactive_required"), "%d %s %s", code, out, errOut)
	testassert.DeepEq(t, f.record().Projects, stale)
	for _, args := range [][]string{{"rebind", "--yes", "--json", golf}, {"rebind", "--json", golf}} {
		code, out, errOut = runProject(args...)
		testassert.Eq(t, code, 0, errOut)
		testassert.Contains(t, out, `"unchanged":true`)
		registration, _ := f.record().Registration(f.url, api.ProjectID("golf"))
		testassert.Eq(t, registration.Root, remote.ProjectDir(golf))
	}
}

func TestProjectRenameSyncsTheRegisteredCheckout(t *testing.T) {
	f := newProjectIDFixture(t)
	repo := f.bind("golf")
	other := f.bind("chess")
	code, _, errOut := runProject("rename", "tennis", "--project", "golf", "--yes")
	testassert.Eq(t, code, 0, errOut)
	testassert.Eq(t, f.config(repo).Project.Name, "tennis")
	testassert.Eq(t, f.config(other).Project.Name, "chess")
}

func TestProjectRenameRefusalsWriteNothing(t *testing.T) {
	f := newProjectIDFixture(t)
	repo := f.bind("golf")
	overlay := filepath.Join(repo, config.OverlayFilename)
	before := testkit.ReadFile(t, overlay)
	testassert.NoErr(t, testassert.ErrOf(f.client.Register(t.Context(), "chess", "")))
	for _, tc := range []struct {
		args []string
		code int
		want string
	}{
		{[]string{"rename", "tennis"}, 2, "--yes"},
		{[]string{"rename", "tennis", "--json"}, 2, "interactive_required"},
		{[]string{"rename", "1bad", "--yes"}, 2, "1bad"},
		{[]string{"rename"}, 2, ""},
		{[]string{"rename", "chess", "--yes", "--json"}, 1, api.CodeProjectExists},
		{[]string{"rename", "tennis", "--project", "missing", "--yes", "--json"}, 1, api.CodeNotFound},
	} {
		code, out, errOut := runProject(tc.args...)
		testassert.Eq(t, code, tc.code, "%v: %s %s", tc.args, out, errOut)
		testassert.Contains(t, errOut, tc.want)
		testassert.Eq(t, testkit.ReadFile(t, overlay), before, "%v", tc.args)
	}
	testassert.DeepEq(t, f.names(), []string{"chess", "golf"})

	f.rename(api.ProjectID("golf"), "golf", "tennis")
	code, _, errOut := runProject("rename", "squash", "--yes", "--json")
	testassert.Eq(t, code, 1, errOut)
	testassert.Contains(t, errOut, api.CodeProjectMismatch)
	testassert.Contains(t, errOut, "tennis")

	t.Chdir(t.TempDir())
	code, _, _ = runProject("rename", "squash", "--yes")
	testassert.Eq(t, code, 1)
	testassert.DeepEq(t, f.names(), []string{"chess", "tennis"})
}

func TestProjectRenameReportsALocalFailureAfterTheServerRename(t *testing.T) {
	f := newProjectIDFixture(t)
	repo := f.bind("golf")
	overlay := filepath.Join(repo, config.OverlayFilename)
	edited := `{"server":{"url":"` + f.url + `"},"project":{"name":"golf"},"language":"ja"}`
	f.setRenamed(func() { testkit.WriteFile(t, overlay, edited) })
	code, out, errOut := runProject("rename", "tennis", "--yes", "--json")
	testassert.False(t, code != 1 || out != "", "%d %s %s", code, out, errOut)
	for _, part := range []string{"project_local_sync_failed", "already renamed the project to tennis", "kander project rename --sync", "kander init --project tennis"} {
		testassert.Contains(t, errOut, part)
	}
	testassert.Eq(t, testkit.ReadFile(t, overlay), edited, "a concurrent edit was overwritten")
	testassert.Eq(t, f.record().Projects[0].Project, "tennis", "the host registration was not updated")

	f.setRenamed(nil)
	code, _, errOut = runProject("rename", "tennis", "--yes", "--json")
	testassert.Eq(t, code, 0, errOut)
	testassert.Eq(t, f.config(repo).Project, config.Project{Name: "tennis", ID: api.ProjectID("golf")})
}

func TestProjectCommandsLeaveFilesAloneWhenTheServerIsUnreachable(t *testing.T) {
	f := newProjectIDFixture(t)
	repo := f.bind("golf")
	overlay := filepath.Join(repo, config.OverlayFilename)
	testkit.WriteFile(t, overlay, `{"server":{"url":"http://127.0.0.1:1"},"project":{"name":"golf"}}`)
	before, host := testkit.ReadFile(t, overlay), testkit.ReadFile(t, filepath.Join(f.home, remote.HostRecordName))
	for _, args := range [][]string{{"rename", "tennis", "--yes"}, {"rebind", "--yes", "--remote", "https://example.invalid/new.git"}, {"list"}, {"show"}} {
		code, out, errOut := runProject(append(args, "--json")...)
		testassert.False(t, code != 1 || out != "" || !strings.Contains(errOut, `"error"`), "%v: %d %s %s", args, code, out, errOut)
		testassert.Eq(t, testkit.ReadFile(t, overlay), before)
		testassert.Eq(t, testkit.ReadFile(t, filepath.Join(f.home, remote.HostRecordName)), host)
	}
}

func TestProjectRebindAgainstARealServer(t *testing.T) {
	f := newProjectIDFixture(t)
	repo := f.bind("golf")
	testkit.RunGit(t, repo, "remote", "set-url", "origin", "https://example.invalid/moved.git")
	_, err := remote.Open(t.Context(), f.config(repo), repo)
	testassert.True(t, api.IsCode(err, api.CodeProjectMismatch), "%v", err)
	testassert.Contains(t, err.Error(), "git remote set-url origin")
	code, out, errOut := runProject("rebind", "--yes", "--json")
	testassert.Eq(t, code, 0, errOut)
	testassert.Contains(t, out, `"remote":"https://example.invalid/moved.git"`)
	testassert.NoErr(t, testassert.ErrOf(remote.Open(t.Context(), f.config(repo), repo)))
}

func TestProjectReadsCreateNoClientHome(t *testing.T) {
	f := newProjectIDFixture(t)
	testassert.NoErr(t, testassert.ErrOf(f.client.Register(t.Context(), "golf", "")))
	home := filepath.Join(t.TempDir(), "client")
	t.Setenv(remote.EnvClientHome, home)
	t.Chdir(t.TempDir())
	for _, args := range [][]string{{"list", "--server", f.url}, {"show", "golf", "--server", f.url}, {"rename", "tennis", "--server", f.url, "--project", "golf"}} {
		_, _, _ = runProject(args...)
		_, err := os.Stat(home)
		testassert.True(t, os.IsNotExist(err), "%v created the client home", args)
	}
}

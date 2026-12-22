package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/testassert"
)

func openIdentityServer(t *testing.T, dir string, logs io.Writer) *Server {
	t.Helper()
	if logs == nil {
		logs = io.Discard
	}
	s, err := Open(Options{DataDir: dir, Logger: slog.New(slog.NewTextHandler(logs, nil))})
	testassert.NoErr(t, err)

	return s
}

func registerName(t *testing.T, s *Server, name string) api.Project {
	t.Helper()
	info, _, err := s.register(api.RegisterProject{Name: name})
	testassert.NoErr(t, err)

	return info
}

func treeSnapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasSuffix(path, ".sqlite-shm") {
			return err
		}
		data, err := os.ReadFile(path)
		files[path] = string(data)
		return err
	})
	testassert.NoErr(t, err)

	return files
}

func TestProjectIdentityIsTheSameOnEveryServer(t *testing.T) {
	t.Parallel()
	var infos []api.Project
	for range 2 {
		dir := FastTempDir(t)
		s := openIdentityServer(t, dir, nil)
		info := registerName(t, s, "golf")
		s.Close()
		rel, err := filepath.Rel(dir, info.BoardPath)
		testassert.NoErr(t, err)

		if want := filepath.Join("projects", "golf-625fe74cad4600b5", board.ProjectStoreFilename); rel != want {
			t.Fatalf("board %s, want %s below the data directory", rel, want)
		}
		infos = append(infos, info)
	}
	testassert.False(t, infos[0].ID != "p-625fe74cad4600b5" || infos[1].ID != infos[0].ID, "IDs %s and %s", infos[0].ID, infos[1].ID)
}

func TestRegistrationRefusesInvalidNamesWithTheRule(t *testing.T) {
	t.Parallel()
	s := openIdentityServer(t, FastTempDir(t), nil)
	defer s.Close()
	_, _, err := s.register(api.RegisterProject{Name: "go.lf"})
	testassert.False(t, err == nil || !strings.Contains(err.Error(), api.ProjectNameRule), "err = %v", err)
}

func TestMaintenanceRefusesInvalidNamesWithTheRule(t *testing.T) {
	t.Parallel()
	_, err := Maintain(Options{DataDir: FastTempDir(t), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}, "1golf", false)
	testassert.False(t, err == nil || !strings.Contains(err.Error(), api.ProjectNameRule), "err = %v", err)
}

func TestRegistrationReusesAnEmptyLeftoverDirectory(t *testing.T) {
	t.Parallel()
	dir := FastTempDir(t)
	s := openIdentityServer(t, dir, nil)
	first := registerName(t, s, "golf")
	s.Close()
	testassert.NoErr(t, writeRegistryState(dir, registry{}, true))

	s = openIdentityServer(t, dir, nil)
	defer s.Close()
	again := registerName(t, s, "golf")
	testassert.False(t, again.ID != first.ID || again.BoardPath != first.BoardPath, "leftover reuse gave %+v, want %+v", again, first)
}

func TestRegistrationRefusesALeftoverDirectoryWithTasks(t *testing.T) {
	t.Parallel()
	dir := FastTempDir(t)
	s := openIdentityServer(t, dir, nil)
	info := registerName(t, s, "golf")
	p, err := s.project(info.ID)
	testassert.NoErr(t, err)
	testassert.NoErr(t, p.writeTx(t.Context(), func(tx *board.Tx) error {
		_, err := tx.NewTask(board.NewTaskInput{Kind: "chore", Slug: "left", Title: "Left behind", Language: "en"})
		return err
	}))

	s.Close()
	testassert.NoErr(t, os.Remove(filepath.Join(dir, "projects.json")))

	_, err = Open(Options{DataDir: dir})
	testassert.Err(t, err)
	if _, err := os.Lstat(filepath.Join(dir, "projects.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("registry written after a refusal: %v", err)
	}
}

func TestRegistrationHandlesIDCollisionAndRefusesExhaustedCollision(t *testing.T) {
	dir := FastTempDir(t)
	s := openIdentityServer(t, dir, nil)
	defer s.Close()
	golf := registerName(t, s, "golf")

	original := projectIDFor
	projectIDFor = func(string) string { return golf.ID }
	t.Cleanup(func() { projectIDFor = original })

	s.saltedIDFor = func(string) (string, string, error) { return golf.ID, api.ProjectDirName("golf"), nil }
	registryBefore, err := os.ReadFile(filepath.Join(dir, "projects.json"))
	testassert.NoErr(t, err)
	_, _, err = s.register(api.RegisterProject{Name: "tennis"})
	var apiErr *api.Error
	testassert.False(t, !errors.As(err, &apiErr) || apiErr.Code != api.CodeProjectMismatch, "err = %v", err)

	if _, err := os.Lstat(filepath.Join(dir, "projects", api.ProjectDirName("tennis"))); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("directory created for a refused name: %v", err)
	}
	after, err := os.ReadFile(filepath.Join(dir, "projects.json"))
	testassert.False(t, err != nil || !bytes.Equal(after, registryBefore), "registry changed: %v", err)

	s.saltedIDFor = nil
	tennis, created, err := s.register(api.RegisterProject{Name: "tennis"})
	testassert.NoErr(t, err)
	testassert.True(t, created, "expected tennis to be created with salted ID")
	testassert.True(t, api.ValidProjectID(tennis.ID) && tennis.ID != golf.ID, "salted ID = %q, golf = %q", tennis.ID, golf.ID)
	testassert.True(t, strings.HasPrefix(filepath.Base(filepath.Dir(tennis.BoardPath)), "tennis-"), "salted board path = %q", tennis.BoardPath)
}

func TestOpenRefusesInvalidRegistriesAndAllowsDecoupledIDs(t *testing.T) {
	t.Parallel()
	for name, entries := range map[string][]registryProject{
		"invalid ID":           {{ID: "not-a-project-id", Name: "golf"}},
		"invalid name":         {{ID: api.ProjectID("go.lf"), Name: "go.lf"}},
		"invalid dir":          {{ID: "p-945270e12a51f03a", Name: "golf", Dir: "../escape"}},
		"duplicate ID":         {{ID: "p-945270e12a51f03a", Name: "golf", Dir: "golf-a"}, {ID: "p-945270e12a51f03a", Name: "tennis", Dir: "tennis-b"}},
		"duplicate name":       {{ID: "p-945270e12a51f03a", Name: "golf", Dir: "golf-a"}, {ID: "p-145270e12a51f03b", Name: "golf", Dir: "golf-b"}},
		"duplicate dir folded": {{ID: "p-945270e12a51f03a", Name: "golf", Dir: "Golf-a"}, {ID: "p-145270e12a51f03b", Name: "tennis", Dir: "golf-a"}},
	} {
		t.Run(name, func(t *testing.T) {
			dir := FastTempDir(t)
			testassert.NoErr(t, writeJSON(dir, "projects.json", registry{Projects: entries}))

			_, err := Open(Options{DataDir: dir, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
			testassert.Err(t, err)
		})
	}

	t.Run("decoupled valid ID opens with default dir fallback", func(t *testing.T) {
		dir := FastTempDir(t)
		entry := registryProject{ID: "p-945270e12a51f03a", Name: "golf"}
		testassert.NoErr(t, writeJSON(dir, "projects.json", registry{Projects: []registryProject{entry}}))
		s, err := Open(Options{DataDir: dir, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
		testassert.NoErr(t, err)
		defer s.Close()
		got, err := s.projectByName("golf")
		testassert.NoErr(t, err)
		testassert.Eq(t, got.ID, "p-945270e12a51f03a")
		testassert.Eq(t, got.BoardPath, projectBoardPath(dir, "golf"))
	})
}

func TestRegistryNeverStoresTheBoardPath(t *testing.T) {
	t.Parallel()
	dir := FastTempDir(t)
	s := openIdentityServer(t, dir, nil)
	defer s.Close()
	if info := registerName(t, s, "golf"); info.BoardPath == "" {
		t.Fatal("registration answered without a board path")
	}
	data, err := os.ReadFile(filepath.Join(dir, "projects.json"))
	testassert.NoErr(t, err)
	testassert.NotContains(t, string(data), "board_path", "projects.json stores the board path:\n%s", data)
}

func TestProjectResponsesCarryTheBoardPath(t *testing.T) {
	t.Parallel()
	dir := FastTempDir(t)
	s := openIdentityServer(t, dir, nil)
	defer s.Close()
	h := httptest.NewServer(s.Handler())
	defer h.Close()
	c, err := client.New(h.URL, "test-client")
	testassert.NoErr(t, err)

	c.Backoff = time.Millisecond
	want := filepath.Join(dir, "projects", "golf-625fe74cad4600b5", board.ProjectStoreFilename)
	registered, err := c.Register(t.Context(), "golf", "")
	testassert.False(t, err != nil || registered.BoardPath != want, "register: %+v, %v", registered, err)

	found, err := c.ProjectByName(t.Context(), "golf")
	testassert.False(t, err != nil || found.BoardPath != want || found.ID != registered.ID, "lookup: %+v, %v", found, err)

	_, err = c.ProjectByName(t.Context(), "tennis")
	var apiErr *api.Error
	testassert.False(t, !errors.As(err, &apiErr) || apiErr.Code != api.CodeNotFound, "lookup of a missing project: %v", err)

	if _, err := os.Lstat(filepath.Join(dir, "projects", api.ProjectDirName("tennis"))); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("lookup created a project directory: %v", err)
	}
}

func TestReadyLogNamesEveryProjectBoard(t *testing.T) {
	t.Parallel()
	dir := FastTempDir(t)
	s := openIdentityServer(t, dir, nil)
	golf := registerName(t, s, "golf")
	tennis := registerName(t, s, "Tennis")
	s.Close()
	var logs bytes.Buffer
	openIdentityServer(t, dir, &logs).Close()
	for _, info := range []api.Project{golf, tennis} {
		line := "name=" + info.Name + " id=" + info.ID + " board=" + info.BoardPath
		testassert.Contains(t, logs.String(), line, "log lacks %q:\n%s", line, logs.String())
	}
}

func runProjectsCommand(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer

	code, printed, reported := commandtest.Capture(func() int { return commandtest.Run(newProjectsCommand(&stdout, &stderr), args...) })
	return code, stdout.String() + printed, stderr.String() + reported
}

func TestProjectsCommandListsWhileServingAndStopped(t *testing.T) {
	dir := FastTempDir(t)

	fixed := time.Now().UTC()
	open := func() *Server {
		s, err := Open(Options{DataDir: dir, Logger: quietIndexLogger(), Now: func() time.Time { return fixed }})
		testassert.NoErr(t, err)

		return s
	}
	s := open()
	info, _, err := s.register(api.RegisterProject{Name: "golf", Remote: "https://example.invalid/golf.git"})
	testassert.NoErr(t, err)

	s.Close()
	before := treeSnapshot(t, dir)
	s = open()
	t.Cleanup(func() { _ = s.Close() })
	check := func(state string) {
		code, out, errOut := runProjectsCommand(t, "--data", dir, "--json")
		testassert.Eq(t, code, 0, "%s: exit %d: %s", state, code, errOut)

		var list projectList
		if err := json.Unmarshal([]byte(out), &list); err != nil || len(list.Projects) != 1 {
			t.Fatalf("%s: %v\n%s", state, err, out)
		}
		got := list.Projects[0]
		testassert.False(t, got.Name != "golf" || got.ID != info.ID || got.Remote != info.Remote || !got.CreatedAt.Equal(info.CreatedAt) || got.BoardPath != info.BoardPath, "%s: listed %+v, registered %+v", state, got, info)

		code, out, errOut = runProjectsCommand(t, "--data", dir)
		testassert.Eq(t, code, 0, "%s: exit %d: %s", state, code, errOut)

		for _, field := range []string{"golf", info.ID, info.Remote, info.CreatedAt.Format(time.RFC3339), info.BoardPath} {
			testassert.Contains(t, out, field, "%s: output lacks %q:\n%s", state, field, out)
		}
	}
	check("serving")
	s.Close()
	check("stopped")
	after := treeSnapshot(t, dir)
	for path, data := range after {
		if old, ok := before[path]; !ok || old != data {
			t.Fatalf("listing changed %s", path)
		}
	}
	testassert.Eq(t, len(after), len(before), "listing changed the file set: %d before, %d after", len(before), len(after))
}

func TestProjectsCommandWithoutDataListsNothing(t *testing.T) {
	dir := filepath.Join(FastTempDir(t), "missing")
	code, out, errOut := runProjectsCommand(t, "--data", dir, "--json")
	testassert.False(t, code != 0 || strings.TrimSpace(out) != `{"projects":[]}`, "exit %d: %q %q", code, out, errOut)

	if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("listing created the data directory: %v", err)
	}
}

func TestProjectsCommandRefusesOlderRegistries(t *testing.T) {
	dir := FastTempDir(t)
	testassert.NoErr(t, writeJSON(dir, "projects.json", registry{Projects: []registryProject{{ID: "legacy-invalid-id", Name: "golf"}}}))

	code, _, errOut := runProjectsCommand(t, "--data", dir)
	testassert.False(t, code == 0 || !strings.Contains(errOut, "remove the data directory and import the boards again"), "exit %d: %s", code, errOut)
}

func TestRegistrationReusesAPartlyInitializedDirectory(t *testing.T) {
	t.Parallel()
	dir := FastTempDir(t)
	testassert.NoErr(t, writeRegistryState(dir, registry{}, true))
	root := filepath.Join(dir, "projects", api.ProjectDirName("golf"))
	testassert.NoErr(t, os.MkdirAll(root, 0o700))

	s := openIdentityServer(t, dir, nil)
	defer s.Close()
	want := filepath.Join(root, board.ProjectStoreFilename)
	if info := registerName(t, s, "golf"); info.BoardPath != want {
		t.Fatalf("board %s, want %s", info.BoardPath, want)
	}
}

func TestRegistrationRefusesARestoredBoardWithoutTouchingIt(t *testing.T) {
	t.Parallel()
	dir := FastTempDir(t)
	testassert.NoErr(t, writeRegistryState(dir, registry{}, true))
	root := filepath.Join(dir, "projects", api.ProjectDirName("golf"))
	card := filepath.Join(root, "board", "todo", "20261114-left-task", "spec.md")
	testassert.NoErr(t, os.MkdirAll(filepath.Dir(card), 0o700))
	testassert.NoErr(t, os.WriteFile(card, []byte("# Left behind\n"), 0o600))

	before := treeSnapshot(t, root)
	s, err := Open(Options{DataDir: dir})
	testassert.NoErr(t, err)
	defer s.Close()
	_, _, err = s.register(api.RegisterProject{Name: "golf"})
	testassert.Err(t, err)
	if _, err := os.Lstat(filepath.Join(root, "board", ".kander")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("refusal created control records: %v", err)
	}
	after := treeSnapshot(t, root)
	testassert.False(t, len(after) != len(before) || after[card] != before[card], "refusal changed the directory: %v -> %v", before, after)
}

const boundRemote = "https://github.com/example/golf.git"

func readRegistryText(t *testing.T, dir string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, "projects.json"))
	testassert.NoErr(t, err)

	return string(data)
}

func TestRegistrationBindsTheFirstRemoteOfAnUnboundProject(t *testing.T) {
	t.Parallel()
	dir := FastTempDir(t)
	s := openIdentityServer(t, dir, nil)
	registerName(t, s, "golf")
	info, created, err := s.register(api.RegisterProject{Name: "golf", Remote: boundRemote})
	testassert.False(t, err != nil || created || info.Remote != boundRemote, "bind: %+v created=%v err=%v", info, created, err)
	testassert.Contains(t, readRegistryText(t, dir), boundRemote, "projects.json does not store the bound remote")

	s.Close()
	reopened := openIdentityServer(t, dir, nil)
	defer reopened.Close()
	found, err := reopened.projectByName("golf")
	testassert.False(t, err != nil || found.Remote != boundRemote, "after restart: %+v, %v", found, err)
}

func TestRegistrationKeepsABoundRemote(t *testing.T) {
	t.Parallel()
	dir := FastTempDir(t)
	s := openIdentityServer(t, dir, nil)
	defer s.Close()
	testassert.NoErr(t, testassert.ErrOf3(s.register(api.RegisterProject{Name: "golf", Remote: boundRemote})))

	before := readRegistryText(t, dir)
	if info, _, err := s.register(api.RegisterProject{Name: "golf", Remote: boundRemote}); err != nil || info.Remote != boundRemote {
		t.Fatalf("same remote: %+v, %v", info, err)
	}
	_, _, err := s.register(api.RegisterProject{Name: "golf", Remote: "https://github.com/example/tennis.git"})
	var apiErr *api.Error
	testassert.False(t, !errors.As(err, &apiErr) || apiErr.Code != api.CodeProjectMismatch, "another remote: %v", err)

	if after := readRegistryText(t, dir); after != before {
		t.Fatalf("projects.json changed:\n%s\nwant\n%s", after, before)
	}
}

func TestRemoteBindingFailureKeepsTheProjectUnbound(t *testing.T) {
	t.Parallel()
	dir := FastTempDir(t)
	s := openIdentityServer(t, dir, nil)
	defer s.Close()
	registerName(t, s, "golf")
	before := readRegistryText(t, dir)
	s.registryFault = func() error { return errors.New("injected registry write failure") }
	testassert.Err(t, testassert.ErrOf3(s.register(api.RegisterProject{Name: "golf", Remote: boundRemote})), "binding succeeded although projects.json could not be written")

	found, err := s.projectByName("golf")
	testassert.False(t, err != nil || found.Remote != "", "project after a failed binding: %+v, %v", found, err)

	if after := readRegistryText(t, dir); after != before {
		t.Fatalf("projects.json changed:\n%s", after)
	}
}

func TestRemoteBindingRefusesAnUnsafeRemote(t *testing.T) {
	t.Parallel()
	dir := FastTempDir(t)
	s := openIdentityServer(t, dir, nil)
	defer s.Close()
	registerName(t, s, "golf")
	_, _, err := s.register(api.RegisterProject{Name: "golf", Remote: "https://user:secret@github.com/example/golf.git"})
	var apiErr *api.Error
	testassert.False(t, !errors.As(err, &apiErr) || apiErr.Code != api.CodeInvalidRequest, "unsafe remote: %v", err)

	if found, _ := s.projectByName("golf"); found.Remote != "" {
		t.Fatalf("unsafe remote bound: %+v", found)
	}
}

func TestClientRegistrationBindsTheRemoteOfAnUnboundProject(t *testing.T) {
	t.Parallel()
	dir := FastTempDir(t)
	s := openIdentityServer(t, dir, nil)
	defer s.Close()
	h := httptest.NewServer(s.Handler())
	defer h.Close()
	c, err := client.New(h.URL, "test-client")
	testassert.NoErr(t, err)

	c.Backoff = time.Millisecond
	testassert.NoErr(t, testassert.ErrOf(c.Register(t.Context(), "golf", "")))

	bound, err := c.Register(t.Context(), "golf", boundRemote)
	testassert.False(t, err != nil || bound.Remote != boundRemote, "register with a remote: %+v, %v", bound, err)

	found, err := c.ProjectByName(t.Context(), "golf")
	testassert.False(t, err != nil || found.Remote != boundRemote, "lookup: %+v, %v", found, err)
}

func TestProjectIsReadByItsID(t *testing.T) {
	t.Parallel()
	dir := FastTempDir(t)
	s := openIdentityServer(t, dir, nil)
	defer s.Close()
	h := httptest.NewServer(s.Handler())
	defer h.Close()
	c, err := client.New(h.URL, "test-client")
	testassert.NoErr(t, err)

	c.Backoff = time.Millisecond
	registered, err := c.Register(t.Context(), "golf", "")
	testassert.NoErr(t, err)

	found, err := c.Project(registered.ID).Info(t.Context())
	testassert.False(t, err != nil || found.ID != registered.ID || found.Name != "golf" || found.BoardPath != registered.BoardPath, "read by ID: %+v, %v", found, err)

	missing := api.ProjectID("tennis")
	_, err = c.Project(missing).Info(t.Context())
	expectCode(t, err, api.CodeNotFound)

	if _, err := os.Lstat(filepath.Join(dir, "projects", api.ProjectDirName("tennis"))); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the read created a project directory: %v", err)
	}
}

func TestListProjectsReturnsSortedOpenedProjectsAndHonorsAuthorize(t *testing.T) {
	t.Parallel()
	dir := FastTempDir(t)
	var authSeen []Request
	denyList := false
	s, err := Open(Options{
		DataDir: dir,
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Hooks: Hooks{
			Authorize: func(_ context.Context, r Request) error {
				authSeen = append(authSeen, r)
				if denyList && r.Pattern == "GET /api/v1/projects" {
					return errors.New("denied")
				}
				return nil
			},
		},
	})
	testassert.NoErr(t, err)
	defer s.Close()

	h := httptest.NewServer(s.Handler())
	defer h.Close()
	c, err := client.New(h.URL, "list-client")
	testassert.NoErr(t, err)
	c.Backoff = time.Millisecond

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/projects", nil)
	req.Header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
	req.Header.Set(api.HeaderClientID, "list-client")
	s.Handler().ServeHTTP(rec, req)
	testassert.Eq(t, rec.Code, http.StatusOK)
	testassert.Eq(t, strings.TrimSpace(rec.Body.String()), `{"projects":[]}`)
	testassert.Eq(t, len(authSeen), 1)
	testassert.Eq(t, authSeen[0].Pattern, "GET /api/v1/projects")
	testassert.Eq(t, authSeen[0].Method, http.MethodGet)

	empty, err := c.Projects(t.Context())
	testassert.NoErr(t, err)
	testassert.Eq(t, len(empty.Projects), 0)

	zebra, err := c.Register(t.Context(), "zebra", "")
	testassert.NoErr(t, err)
	alpha, err := c.Register(t.Context(), "alpha", "")
	testassert.NoErr(t, err)
	beta, err := c.Register(t.Context(), "Beta", "")
	testassert.NoErr(t, err)

	listed, err := c.Projects(t.Context())
	testassert.NoErr(t, err)
	testassert.Eq(t, len(listed.Projects), 3)
	want := []api.Project{beta, alpha, zebra}
	for i, w := range want {
		got := listed.Projects[i]
		testassert.Eq(t, got.ID, w.ID)
		testassert.Eq(t, got.Name, w.Name)
		testassert.Eq(t, got.BoardPath, w.BoardPath)
		testassert.True(t, got.Policy != nil, "project %s missing policy", got.Name)
	}

	found, err := c.ProjectByName(t.Context(), "alpha")
	testassert.NoErr(t, err)
	testassert.Eq(t, found.ID, alpha.ID)

	_, err = c.ProjectByName(t.Context(), "")
	expectCode(t, err, api.CodeNotFound)

	_, err = c.ProjectByName(t.Context(), "missing")
	expectCode(t, err, api.CodeNotFound)

	denyList = true
	_, err = c.Projects(t.Context())
	expectCode(t, err, api.CodeForbidden)
}

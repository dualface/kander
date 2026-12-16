package server

import (
	"errors"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestLocalRegistrationRules(t *testing.T) {
	t.Parallel()
	local := api.LocalRemote("client", strings.Repeat("a", 64))
	other := api.LocalRemote("other", strings.Repeat("b", 64))
	const origin = "https://example.invalid/golf.git"
	for i, tc := range []struct {
		exists                          bool
		bound                           string
		busy                            bool
		remote, local, mode, want, code string
	}{
		{false, "", false, origin, local, "local", local, ""},
		{true, "", false, origin, local, "local", local, ""},
		{true, "", true, origin, local, "local", "", api.CodeBindingBusy},
		{true, "", true, origin, local, "", origin, ""},
		{false, "", false, "", local, "", local, ""},
		{true, "", false, "", local, "", local, ""},
		{true, "", true, "", local, "", "", ""},
		{true, "", false, "", "", "", "", ""},
		{true, origin, false, origin, local, "local", "", api.CodeProjectMismatch},
		{true, origin, false, origin, local, "", origin, ""},
		{true, origin, false, "https://example.invalid/other.git", local, "", "", api.CodeProjectMismatch},
		{true, origin, false, "", local, "", origin, ""},
		{true, local, false, origin, local, "local", local, ""},
		{true, local, false, "", other, "", "", api.CodeProjectMismatch},
		{true, local, false, origin, "", "", local, ""},
	} {
		t.Run("rule-"+strconv.Itoa(i+1), func(t *testing.T) {
			s := openIdentityServer(t, FastTempDir(t), nil)
			defer s.Close()
			if tc.exists {
				req := api.RegisterProject{Name: "golf", Remote: tc.bound}
				if api.IsLocalRemote(tc.bound) {
					req.Remote, req.Local = "", tc.bound
				}
				testassert.NoErr(t, testassert.ErrOf3(s.register(req)))
			}
			if tc.busy {
				p := s.projects[api.ProjectID("golf")]
				testassert.NoErr(t, p.writeTx(t.Context(), func(tx *board.Tx) error {
					snap, err := tx.NewTask(board.NewTaskInput{Kind: "chore", Slug: "busy", Title: "Busy", Language: "en"})
					if err != nil {
						return err
					}
					so, err := storedStartOrderFromAPI(api.StartOrder{ID: "so-busy", TaskID: snap.Entry.TaskID, State: api.StartOrderPending})
					if err != nil {
						return err
					}
					return tx.PutStartOrder(so)
				}))
			}
			got, _, err := s.register(api.RegisterProject{Name: "golf", Remote: tc.remote, Local: tc.local, Mode: tc.mode})
			if tc.code != "" {
				expectCode(t, err, tc.code)

				return
			}
			testassert.False(t, err != nil || got.Remote != tc.want, "got %+v %v, want %s", got, err, tc.want)
		})
	}
}

func TestLocalBindingBusyWorkingCard(t *testing.T) {
	t.Parallel()
	f := newPolicyFixture(t, Hooks{})
	id := f.todo("binding-busy")
	_, err := f.project.Claim(t.Context(), "", id, api.ClaimRequest{BranchMode: "main-only", ClientID: "policy-client", ExecutionID: "exec-local", Owner: "codex"})
	testassert.NoErr(t, err)

	before := treeSnapshot(t, filepath.Join(f.data, "projects"))
	_, err = f.client.RegisterBinding(t.Context(), api.RegisterProject{Name: "golf", Local: api.LocalRemote("policy-client", strings.Repeat("a", 64)), Mode: "local"})
	var failure *api.Error
	testassert.False(t, !errors.As(err, &failure) || failure.Code != api.CodeBindingBusy || failure.Status != http.StatusConflict || !strings.Contains(failure.Message, id) || !strings.Contains(failure.Message, "archive or trash") || strings.Contains(failure.Message, "todo/backlog"), "busy: %v", err)

	after := treeSnapshot(t, filepath.Join(f.data, "projects"))
	testassert.Eq(t, len(before), len(after), "refused binding wrote records")

	for path, data := range before {
		testassert.Eq(t, after[path], data, "refused binding changed %s", path)
	}
}

func TestLocalBindingBlockerCategories(t *testing.T) {
	t.Parallel()
	for _, category := range []string{"card", "integration", "lease", "order", "group"} {
		t.Run(category, func(t *testing.T) {
			f := newPolicyFixture(t, Hooks{})
			p := f.policyProject()
			var want string
			var selectIDs func(BindingBlockers) []string
			switch category {
			case "card":
				want = f.todo("active")
				_, err := f.project.Claim(t.Context(), "", want, api.ClaimRequest{BranchMode: "main-only", ClientID: "policy-client", ExecutionID: "exec-active", Owner: "codex"})
				testassert.NoErr(t, err)

				selectIDs = func(b BindingBlockers) []string { return b.Cards }
			case "integration":
				want = "i-" + strings.Repeat("a", 64)
				testassert.NoErr(t, p.writeTx(t.Context(), func(tx *board.Tx) error {
					return p.putServiceJSON(tx, integrationName(want), integrationRecord{Value: api.Integration{ID: want, Status: api.ClaimActive, Phase: "pushing"}})
				}))

				selectIDs = func(b BindingBlockers) []string { return b.Integrations }
			case "lease":
				want = "20261130-local-group"
				testassert.NoErr(t, stageGroupClaimFile(p, claimRecord{TaskID: want, Generation: 1, Status: api.ClaimActive, ExpiresAt: p.server.now().Add(-time.Hour)}))

				selectIDs = func(b BindingBlockers) []string { return b.GroupLeases }
			case "order":
				want = "so-active"
				testassert.NoErr(t, p.writeTx(t.Context(), func(tx *board.Tx) error {
					so, err := storedStartOrderFromAPI(api.StartOrder{ID: want, State: api.StartOrderAccepted})
					if err != nil {
						return err
					}
					return tx.PutStartOrder(so)
				}))

				selectIDs = func(b BindingBlockers) []string { return b.StartOrders }
			case "group":
				want = "20261130-local-group"
				task, err := f.project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: "member", Title: "Member", Language: "en"})
				testassert.NoErr(t, err)

				text := strings.Replace(task.Text, "- TASK_GROUP:", "- TASK_GROUP: "+want, 1)
				testassert.NoErr(t, testassert.ErrOf(f.project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)))
				testassert.NoErr(t, p.writeTx(t.Context(), func(tx *board.Tx) error {
					_, err := tx.ClaimCoordinatorFull(board.CoordinatorClaim{GroupID: want, Owner: "codex", Token: "coordinator-test", Basis: "test", Members: []string{task.TaskID}})
					return err
				}))

				selectIDs = func(b BindingBlockers) []string { return b.Groups }
			}
			testassert.NoErr(t, p.lockBoard())

			b, err := p.bindingBlockers()
			p.unlockBoard()
			testassert.False(t, err != nil || !slices.Contains(selectIDs(b), want), "blockers %+v %v, want %s", b, err, want)
			testassert.Contains(t, b.Message(), want, "missing ID: %s", b.Message())
		})
	}
}

func TestLocalBindingTerminalAndEmptyGroups(t *testing.T) {
	t.Parallel()
	snapshot := board.Board{Entries: map[string]board.Entry{"done": {State: "done"}, "archived": {State: "archived"}, "trash": {State: "trash"}}}
	for _, members := range []map[string]board.CoordinatorMember{nil, {"done": {}}, {"done": {}, "archived": {}, "trash": {}}} {
		active, err := bindingGroupActive(snapshot, board.CoordinatorCheckpoint{GroupID: "group", Members: members})
		testassert.False(t, err != nil || active, "terminal/empty group: %v %v", active, err)
	}
	testassert.Err(t, testassert.ErrOf(bindingGroupActive(snapshot, board.CoordinatorCheckpoint{GroupID: "group", Members: map[string]board.CoordinatorMember{"missing": {}}})), "missing member treated as completed")

	b := BindingBlockers{Cards: []string{"card"}, Integrations: []string{"integration"}, GroupLeases: []string{"lease"}, StartOrders: []string{"order"}, Groups: []string{"group"}}
	testassert.False(t, strings.Contains(b.Message(), "todo/backlog") || strings.Contains(b.Message(), "repository binding has in-flight work"), "misleading blockers: %s", b.Message())

	for _, text := range []string{"card", "archive or trash", "integration", "release the integration", "lease", "coordinator release", "order", "order cancel", "group", "remaining members"} {
		testassert.Contains(t, b.Message(), text, "missing %s: %s", text, b.Message())
	}
}

func TestLocalBindingPersistenceAndListing(t *testing.T) {
	t.Parallel()
	dir := FastTempDir(t)
	s := openIdentityServer(t, dir, nil)
	local := api.LocalRemote("client", strings.Repeat("b", 64))
	testassert.NoErr(t, testassert.ErrOf3(s.register(api.RegisterProject{Name: "golf", Local: local})))

	if got, _, err := s.register(api.RegisterProject{Name: "golf", Local: local, Remote: "https://example.invalid/new.git"}); err != nil || got.Remote != local {
		t.Fatalf("origin added: %+v %v", got, err)
	}
	s.Close()
	s = openIdentityServer(t, dir, nil)
	defer s.Close()
	if got := s.projects[api.ProjectID("golf")].info.Remote; got != local {
		t.Fatalf("reopened: %s", got)
	}
	code, out, errOut := runProjectsCommand(t, "--data", dir)
	testassert.False(t, code != 0 || !strings.Contains(out, "local (client client, repository bbbbbbbbbbbb)"), "listing: %d %s %s", code, out, errOut)
}

func TestLocalBindingValidationAndRegistryFailure(t *testing.T) {
	t.Parallel()
	s := openIdentityServer(t, FastTempDir(t), nil)
	defer s.Close()
	for _, req := range []api.RegisterProject{{Name: "golf", Local: "bad"}, {Name: "golf", Mode: "other"}, {Name: "golf", Mode: "local"}} {
		expectCode(t, testassert.ErrOf3(s.register(req)), api.CodeInvalidRequest)
	}
	registerName(t, s, "golf")
	s.registryFault = func() error { return errors.New("registry unavailable") }
	testassert.Err(t, testassert.ErrOf3(s.register(api.RegisterProject{Name: "golf", Local: api.LocalRemote("client", strings.Repeat("a", 64))})), "registry failure ignored")
	testassert.Eq(t, s.projects[api.ProjectID("golf")].info.Remote, "", "failed registry write changed binding")
}

func TestLocalBindingLegacyRegistrationRequests(t *testing.T) {
	t.Parallel()
	const origin = "https://example.invalid/golf.git"
	local := api.LocalRemote("client", strings.Repeat("a", 64))
	for _, tc := range []struct{ rule, bound, remote, want, code string }{
		{"4", "", origin, origin, ""}, {"8", "", "", "", ""},
		{"10", origin, origin, origin, ""}, {"11", origin, "https://example.invalid/other.git", "", api.CodeProjectMismatch},
		{"12", origin, "", origin, ""}, {"15", local, origin, local, ""},
	} {
		t.Run(tc.rule, func(t *testing.T) {
			f := newPolicyFixture(t, Hooks{})
			if tc.bound != "" {
				req := api.RegisterProject{Name: "golf", Remote: tc.bound}
				if api.IsLocalRemote(tc.bound) {
					req.Remote = ""
					req.Local = tc.bound
				}
				testassert.NoErr(t, testassert.ErrOf3(f.srv.register(req)))
			}
			got, err := f.client.Register(t.Context(), "golf", tc.remote)
			if tc.code != "" {
				expectCode(t, err, tc.code)

				return
			}
			testassert.False(t, err != nil || got.Remote != tc.want, "legacy: %+v %v", got, err)
		})
	}
}

func TestLocalBindingIdleProjectNoBlockers(t *testing.T) {
	t.Parallel()
	f := newPolicyFixture(t, Hooks{})
	p := f.policyProject()
	testassert.NoErr(t, p.lockBoard())

	b, err := p.bindingBlockers()
	p.unlockBoard()
	testassert.False(t, err != nil || !b.Empty(), "idle project: %+v %v", b, err)
}

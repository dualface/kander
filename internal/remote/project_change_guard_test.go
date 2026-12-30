package remote

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n/langtest"
	"github.com/dualface/kander/v2/internal/statemachine/clientprojectchange"
	"github.com/dualface/kander/v2/internal/testassert"
)

func errorCode(err error) string {
	code, _ := command.Describe(err)
	return code
}

func TestLookupProjectByIDReadOnlyContracts(t *testing.T) {
	home := filepath.Join(t.TempDir(), "absent-home")
	id := api.ProjectID("golf")
	created := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/version":
			_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: "2.0.0"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/projects/"+id:
			_ = json.NewEncoder(w).Encode(api.Project{ID: id, Name: "tennis", Remote: "https://example.invalid/app.git", CreatedAt: created})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/projects/p-0000000000000001":
			_ = json.NewEncoder(w).Encode(api.Project{ID: api.ProjectID("other"), Name: "other", CreatedAt: created})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/projects/p-0000000000000002":
			_ = json.NewEncoder(w).Encode(api.Project{ID: "", Name: "golf", CreatedAt: created})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/projects/p-0000000000000003":
			_ = json.NewEncoder(w).Encode(api.Project{ID: "p-0000000000000003", Name: "1bad", CreatedAt: created})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/projects/p-0000000000000004":
			w.WriteHeader(http.StatusNotFound)
			_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeNotFound, Message: "missing"})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/projects":
			t.Errorf("read-only lookup must never call POST /api/v1/projects")
			w.WriteHeader(http.StatusForbidden)
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/projects":
			t.Errorf("read-only lookup must never fall back to GET /api/v1/projects?name=...")
			w.WriteHeader(http.StatusForbidden)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	for _, badID := range []string{"", "golf", "p-short", "p-ZZZZZZZZZZZZZZZZ"} {
		before := hits.Load()
		res := LookupProjectByIDReadOnly(t.Context(), home, srv.URL, badID)
		testassert.Eq(t, res.Status, ProjectLookupInvalidID, badID)
		testassert.Eq(t, errorCode(res.Err), CodeProjectIDRequired, badID)
		testassert.Eq(t, hits.Load(), before, "bad ID %q should not hit network", badID)
	}

	res := LookupProjectByIDReadOnly(t.Context(), home, srv.URL, id)
	testassert.Eq(t, res.Status, ProjectLookupReadable)
	testassert.NoErr(t, res.Err)
	testassert.Eq(t, res.Project.ID, id)
	testassert.Eq(t, res.Project.Name, "tennis")
	testassert.Eq(t, res.Protocol, api.ProtocolVersion)
	_, statErr := os.Stat(home)
	testassert.True(t, os.IsNotExist(statErr), "read-only lookup must not create client home: %v", statErr)

	for _, badTarget := range []string{"p-0000000000000001", "p-0000000000000002", "p-0000000000000003"} {
		res = LookupProjectByIDReadOnly(t.Context(), home, srv.URL, badTarget)
		testassert.Eq(t, res.Status, ProjectLookupInvalidResponse, badTarget)
		testassert.True(t, api.IsCode(res.Err, api.CodeProjectMismatch), "%s: %v", badTarget, res.Err)
		g := NewProjectChangeGuard()
		err := g.Inspect(clientprojectchange.ModeLocalSync, badTarget, res)
		testassert.True(t, err != nil && g.State().Phase == clientprojectchange.PhaseEmpty && !g.CanWriteLocal(), "%s: %v", badTarget, err)
	}

	res = LookupProjectByIDReadOnly(t.Context(), home, srv.URL, "p-0000000000000004")
	testassert.Eq(t, res.Status, ProjectLookupNotFound)
	testassert.True(t, api.IsCode(res.Err, api.CodeNotFound), "%v", res.Err)

	skew := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: api.MinProtocolVersion - 1, MinProtocol: 1, ServerVersion: "1.9.0"})
	}))
	t.Cleanup(skew.Close)
	res = LookupProjectByIDReadOnly(t.Context(), home, skew.URL, id)
	testassert.Eq(t, res.Status, ProjectLookupProtocolIncompatible)
	testassert.True(t, api.IsCode(res.Err, api.CodeProtocolIncompatible), "%v", res.Err)
	g := NewProjectChangeGuard()
	testassert.True(t, g.Inspect(clientprojectchange.ModeLocalSync, id, res) != nil && !g.CanWriteLocal())

	dead := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	deadURL := dead.URL
	dead.Close()
	res = LookupProjectByIDReadOnly(t.Context(), home, deadURL, id)
	testassert.Eq(t, res.Status, ProjectLookupOffline)
	testassert.True(t, client.IsUnreachable(res.Err), "%v", res.Err)
	g = NewProjectChangeGuard()
	testassert.True(t, g.Inspect(clientprojectchange.ModeLocalSync, id, res) != nil && !g.CanWriteLocal())

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	res = LookupProjectByIDReadOnly(canceled, home, srv.URL, id)
	testassert.Eq(t, res.Status, ProjectLookupCancelled)
	testassert.ErrIs(t, res.Err, context.Canceled)
}

func TestProjectChangeGuardCrossServerEvidenceMatrix(t *testing.T) {
	const (
		oldURL = "http://old.example.invalid:7878"
		newURL = "http://new.example.invalid:7878"
		remote = "https://example.invalid/app.git"
		local  = "kander-local://c-1234567890ab-host/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	)
	id := api.ProjectID("golf")
	t1 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	t1LocalTZ := t1.In(time.FixedZone("CST", 8*3600))
	t2 := t1.Add(time.Minute)

	baseKnown := KnownProjectBinding{
		ServerURL:   oldURL,
		ProjectID:   id,
		ProjectName: "golf",
		Repository:  RepositoryBinding{Origin: remote, Local: local},
	}
	baseTarget := api.Project{
		ID:        id,
		Name:      "golf",
		Remote:    remote,
		CreatedAt: t1,
		Policy:    &api.ProjectPolicy{Epoch: "ep-1", Revision: 2},
	}
	readableOld := func(p api.Project) *ProjectLookupResult {
		return &ProjectLookupResult{Status: ProjectLookupReadable, ServerURL: oldURL, Project: p, Protocol: api.ProtocolVersion}
	}
	offlineOld := &ProjectLookupResult{Status: ProjectLookupOffline, ServerURL: oldURL, Err: &client.TransportError{Err: errors.New("dial refused")}}
	cacheSet := func(epoch string) *config.PolicyCache {
		return &config.PolicyCache{Status: config.PolicyCacheSet, Snapshot: config.PolicySnapshot{Epoch: epoch, Revision: 2}}
	}

	cases := []struct {
		name     string
		known    KnownProjectBinding
		target   api.Project
		ev       CrossServerEvidenceInput
		wantOK   bool
		wantCode string
	}{
		{
			name:   "old readable matching created_at without policy",
			known:  baseKnown,
			target: api.Project{ID: id, Name: "golf", Remote: remote, CreatedAt: t1},
			ev:     CrossServerEvidenceInput{OldLookup: readableOld(api.Project{ID: id, Name: "golf", Remote: remote, CreatedAt: t1LocalTZ})},
			wantOK: true,
		},
		{
			name:   "old readable matching created_at and epoch",
			known:  baseKnown,
			target: baseTarget,
			ev:     CrossServerEvidenceInput{OldLookup: readableOld(baseTarget), OldPolicyCache: cacheSet("ep-1")},
			wantOK: true,
		},
		{
			name:   "old readable zero created_at but matching epoch",
			known:  baseKnown,
			target: api.Project{ID: id, Name: "golf", Remote: remote, Policy: &api.ProjectPolicy{Epoch: "ep-1", Revision: 1}},
			ev:     CrossServerEvidenceInput{OldLookup: readableOld(api.Project{ID: id, Name: "golf", Remote: remote, Policy: &api.ProjectPolicy{Epoch: "ep-1", Revision: 1}})},
			wantOK: true,
		},
		{
			name:     "old readable created_at matches but epoch conflicts",
			known:    baseKnown,
			target:   api.Project{ID: id, Name: "golf", Remote: remote, CreatedAt: t1, Policy: &api.ProjectPolicy{Epoch: "ep-other", Revision: 2}},
			ev:       CrossServerEvidenceInput{OldLookup: readableOld(baseTarget)},
			wantCode: CodeProjectEvidenceConflict,
		},
		{
			name:     "old readable created_at matches but target policy epoch missing",
			known:    baseKnown,
			target:   api.Project{ID: id, Name: "golf", Remote: remote, CreatedAt: t1},
			ev:       CrossServerEvidenceInput{OldLookup: readableOld(baseTarget)},
			wantCode: CodeProjectEvidenceConflict,
		},
		{
			name:     "old readable epoch matches but created_at conflicts",
			known:    baseKnown,
			target:   api.Project{ID: id, Name: "golf", Remote: remote, CreatedAt: t2, Policy: &api.ProjectPolicy{Epoch: "ep-1", Revision: 2}},
			ev:       CrossServerEvidenceInput{OldLookup: readableOld(baseTarget)},
			wantCode: CodeProjectEvidenceConflict,
		},
		{
			name:     "old readable no independent evidence",
			known:    baseKnown,
			target:   api.Project{ID: id, Name: "golf", Remote: remote},
			ev:       CrossServerEvidenceInput{OldLookup: readableOld(api.Project{ID: id, Name: "golf", Remote: remote})},
			wantCode: CodeProjectEvidenceMissing,
		},
		{
			name:     "old readable cached epoch contradicts live server",
			known:    baseKnown,
			target:   baseTarget,
			ev:       CrossServerEvidenceInput{OldLookup: readableOld(baseTarget), OldPolicyCache: cacheSet("ep-stale")},
			wantCode: CodeProjectEvidenceConflict,
		},
		{
			name:     "old readable project renamed on old server",
			known:    baseKnown,
			target:   baseTarget,
			ev:       CrossServerEvidenceInput{OldLookup: readableOld(api.Project{ID: id, Name: "tennis", Remote: remote, CreatedAt: t1, Policy: baseTarget.Policy})},
			wantCode: api.CodeProjectMismatch,
		},
		{
			name:     "old readable target name differs",
			known:    baseKnown,
			target:   api.Project{ID: id, Name: "tennis", Remote: remote, CreatedAt: t1, Policy: baseTarget.Policy},
			ev:       CrossServerEvidenceInput{OldLookup: readableOld(baseTarget)},
			wantCode: api.CodeProjectMismatch,
		},
		{
			name:     "old readable repository binding differs",
			known:    baseKnown,
			target:   api.Project{ID: id, Name: "golf", Remote: "https://example.invalid/other.git", CreatedAt: t1, Policy: baseTarget.Policy},
			ev:       CrossServerEvidenceInput{OldLookup: readableOld(baseTarget)},
			wantCode: api.CodeProjectMismatch,
		},
		{
			name:   "old offline valid cached epoch matches target",
			known:  baseKnown,
			target: baseTarget,
			ev:     CrossServerEvidenceInput{OldLookup: offlineOld, OldPolicyCache: cacheSet("ep-1")},
			wantOK: true,
		},
		{
			name:     "old offline valid cached epoch conflicts with target",
			known:    baseKnown,
			target:   api.Project{ID: id, Name: "golf", Remote: remote, CreatedAt: t1, Policy: &api.ProjectPolicy{Epoch: "ep-2", Revision: 2}},
			ev:       CrossServerEvidenceInput{OldLookup: offlineOld, OldPolicyCache: cacheSet("ep-1")},
			wantCode: CodeProjectEvidenceConflict,
		},
		{
			name:     "old offline valid cached epoch but target has no policy",
			known:    baseKnown,
			target:   api.Project{ID: id, Name: "golf", Remote: remote, CreatedAt: t1},
			ev:       CrossServerEvidenceInput{OldLookup: offlineOld, OldPolicyCache: cacheSet("ep-1")},
			wantCode: CodeProjectEvidenceConflict,
		},
		{
			name:     "old offline cache missing and no known created_at refuses",
			known:    baseKnown,
			target:   baseTarget,
			ev:       CrossServerEvidenceInput{OldLookup: offlineOld, OldPolicyCache: &config.PolicyCache{Status: config.PolicyCacheMissing}},
			wantCode: CodeProjectEvidenceMissing,
		},
		{
			name:     "old offline cache invalid with revision only refuses",
			known:    baseKnown,
			target:   baseTarget,
			ev:       CrossServerEvidenceInput{OldLookup: offlineOld, OldPolicyCache: &config.PolicyCache{Status: config.PolicyCacheInvalid, Snapshot: config.PolicySnapshot{Revision: 2}}},
			wantCode: CodeProjectEvidenceMissing,
		},
		{
			name:     "old offline cache unset refuses",
			known:    baseKnown,
			target:   baseTarget,
			ev:       CrossServerEvidenceInput{OldLookup: offlineOld, OldPolicyCache: &config.PolicyCache{Status: config.PolicyCacheUnset}},
			wantCode: CodeProjectEvidenceMissing,
		},
		{
			name:   "old offline known non-zero created_at matches target",
			known:  baseKnown,
			target: api.Project{ID: id, Name: "golf", Remote: remote, CreatedAt: t1},
			ev:     CrossServerEvidenceInput{OldLookup: offlineOld, KnownCreatedAt: t1LocalTZ, KnownCreatedAtGiven: true},
			wantOK: true,
		},
		{
			name:     "old offline known zero created_at refuses",
			known:    baseKnown,
			target:   api.Project{ID: id, Name: "golf", Remote: remote, CreatedAt: t1},
			ev:       CrossServerEvidenceInput{OldLookup: offlineOld, KnownCreatedAt: time.Time{}, KnownCreatedAtGiven: true},
			wantCode: CodeProjectEvidenceConflict,
		},
		{
			name:     "old offline known created_at conflicts even when cached epoch matches",
			known:    baseKnown,
			target:   baseTarget,
			ev:       CrossServerEvidenceInput{OldLookup: offlineOld, OldPolicyCache: cacheSet("ep-1"), KnownCreatedAt: t2, KnownCreatedAtGiven: true},
			wantCode: CodeProjectEvidenceConflict,
		},
		{
			name:   "old offline local-bound repository matches",
			known:  baseKnown,
			target: api.Project{ID: id, Name: "golf", Remote: local, CreatedAt: t1, Policy: &api.ProjectPolicy{Epoch: "ep-1", Revision: 1}},
			ev:     CrossServerEvidenceInput{OldLookup: offlineOld, OldPolicyCache: cacheSet("ep-1")},
			wantOK: true,
		},
		{
			name: "old offline normalized origin username matches",
			known: KnownProjectBinding{
				ServerURL:   oldURL,
				ProjectID:   id,
				ProjectName: "golf",
				Repository:  RepositoryBinding{Origin: "https://alice@example.invalid/app.git"},
			},
			target: baseTarget,
			ev:     CrossServerEvidenceInput{OldLookup: offlineOld, OldPolicyCache: cacheSet("ep-1")},
			wantOK: true,
		},
		{
			name:     "old server 404 is not treated as offline even with matching cache and created_at",
			known:    baseKnown,
			target:   baseTarget,
			ev:       CrossServerEvidenceInput{OldLookup: &ProjectLookupResult{Status: ProjectLookupNotFound, Err: &api.Error{Code: api.CodeNotFound, Message: "missing"}}, OldPolicyCache: cacheSet("ep-1"), KnownCreatedAt: t1, KnownCreatedAtGiven: true},
			wantCode: CodeProjectOldServerRefused,
		},
		{
			name:     "old server forbidden is not treated as offline",
			known:    baseKnown,
			target:   baseTarget,
			ev:       CrossServerEvidenceInput{OldLookup: &ProjectLookupResult{Status: ProjectLookupError, Err: &api.Error{Code: api.CodeForbidden, Message: "denied"}}, OldPolicyCache: cacheSet("ep-1"), KnownCreatedAt: t1, KnownCreatedAtGiven: true},
			wantCode: CodeProjectOldServerRefused,
		},
		{
			name:     "old server protocol incompatible is not treated as offline",
			known:    baseKnown,
			target:   baseTarget,
			ev:       CrossServerEvidenceInput{OldLookup: &ProjectLookupResult{Status: ProjectLookupProtocolIncompatible, Err: &api.Error{Code: api.CodeProtocolIncompatible, Message: "old"}}, OldPolicyCache: cacheSet("ep-1"), KnownCreatedAt: t1, KnownCreatedAtGiven: true},
			wantCode: CodeProjectOldServerRefused,
		},
		{
			name:     "old server mismatched ID is not treated as offline",
			known:    baseKnown,
			target:   baseTarget,
			ev:       CrossServerEvidenceInput{OldLookup: &ProjectLookupResult{Status: ProjectLookupInvalidResponse, Err: &api.Error{Code: api.CodeProjectMismatch, Message: "other"}}, OldPolicyCache: cacheSet("ep-1"), KnownCreatedAt: t1, KnownCreatedAtGiven: true},
			wantCode: CodeProjectOldServerRefused,
		},
		{
			name:     "old server lookup omitted fails closed",
			known:    baseKnown,
			target:   baseTarget,
			ev:       CrossServerEvidenceInput{OldPolicyCache: cacheSet("ep-1"), KnownCreatedAt: t1, KnownCreatedAtGiven: true},
			wantCode: CodeProjectOldServerRefused,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := NewProjectChangeGuard()
			targetLookup := ProjectLookupResult{Status: ProjectLookupReadable, ServerURL: newURL, Project: tc.target, Protocol: api.ProtocolVersion}
			testassert.NoErr(t, g.Inspect(clientprojectchange.ModeLocalSync, tc.known.ProjectID, targetLookup))
			_, err := g.VerifyCrossServer(tc.known, tc.target, tc.ev)
			if tc.wantOK {
				testassert.NoErr(t, err)
				testassert.Eq(t, g.State().Phase, clientprojectchange.PhaseVerified)
				return
			}
			testassert.True(t, err != nil, "expected error")
			testassert.Eq(t, errorCode(err), tc.wantCode, "err=%v", err)
			testassert.Eq(t, g.State().Phase, clientprojectchange.PhaseInspected)
			testassert.True(t, g.Authorize(t.Context(), ProjectChangePrompt{Yes: true}) != nil, "--yes must never bypass failed verification")
		})
	}

	g := NewProjectChangeGuard()
	targetLookup := ProjectLookupResult{Status: ProjectLookupReadable, ServerURL: newURL, Project: baseTarget, Protocol: api.ProtocolVersion}
	testassert.NoErr(t, g.Inspect(clientprojectchange.ModeServerThenLocal, id, targetLookup))
	_, err := g.VerifyCrossServer(baseKnown, baseTarget, CrossServerEvidenceInput{OldLookup: readableOld(baseTarget)})
	testassert.Eq(t, errorCode(err), CodeProjectChangeRefused)
}

func TestProjectChangeGuardAuthorizationAndCancellation(t *testing.T) {
	id := api.ProjectID("golf")
	const srvURL = "http://srv.example.invalid:7878"
	target := api.Project{ID: id, Name: "tennis", Remote: "https://example.invalid/app.git"}
	known := KnownProjectBinding{ServerURL: srvURL, ProjectID: id, ProjectName: "golf"}
	lookup := ProjectLookupResult{Status: ProjectLookupReadable, ServerURL: srvURL, Project: target, Protocol: api.ProtocolVersion}

	verifiedGuard := func(t *testing.T, mode clientprojectchange.Mode) *ProjectChangeGuard {
		t.Helper()
		g := NewProjectChangeGuard()
		testassert.NoErr(t, g.Inspect(mode, id, lookup))
		testassert.NoErr(t, g.VerifySameServer(known, target, srvURL, true, false))
		return g
	}

	origTerm, origIn := policyTerminal, policyPromptIn
	t.Cleanup(func() { policyTerminal, policyPromptIn = origTerm, origIn })

	policyTerminal = func() bool { return false }
	g := verifiedGuard(t, clientprojectchange.ModeLocalSync)
	err := g.Authorize(t.Context(), ProjectChangePrompt{NeedsYesText: "need --yes"})
	testassert.Eq(t, errorCode(err), "interactive_required")
	testassert.Eq(t, g.State().Phase, clientprojectchange.PhaseVerified)

	policyTerminal = func() bool { return true }
	code, _, _ := commandtest.Capture(func() int {
		return commandtest.Run(&cobra.Command{
			Use: "guard-json-test",
			RunE: func(*cobra.Command, []string) error {
				g := verifiedGuard(t, clientprojectchange.ModeLocalSync)
				err := g.Authorize(t.Context(), ProjectChangePrompt{NeedsYesText: "need --yes"})
				testassert.Eq(t, errorCode(err), "interactive_required")
				testassert.Eq(t, g.State().Phase, clientprojectchange.PhaseVerified)
				return nil
			},
		}, "--json")
	})
	testassert.Eq(t, code, 0)

	for _, answer := range []string{"n\n", "\n", "no\n", ""} {
		policyPromptIn = strings.NewReader(answer)
		g := verifiedGuard(t, clientprojectchange.ModeLocalSync)
		err := g.Authorize(t.Context(), ProjectChangePrompt{ConfirmText: "ok? "})
		testassert.True(t, err != nil && g.State().Phase == clientprojectchange.PhasePermitted, "answer %q: %v", answer, err)
		testassert.True(t, g.BeginLocalWrite(t.Context(), true, true) != nil && !g.CanWriteLocal())
	}

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	policyPromptIn = strings.NewReader("y\n")
	g = verifiedGuard(t, clientprojectchange.ModeLocalSync)
	err = g.Authorize(canceled, ProjectChangePrompt{ConfirmText: "ok? "})
	testassert.ErrIs(t, err, context.Canceled)
	testassert.Eq(t, g.State().Phase, clientprojectchange.PhasePermitted)
	testassert.True(t, g.BeginLocalWrite(t.Context(), true, true) != nil)

	g = verifiedGuard(t, clientprojectchange.ModeLocalSync)
	err = g.Authorize(canceled, ProjectChangePrompt{Yes: true})
	testassert.ErrIs(t, err, context.Canceled)
	testassert.Eq(t, g.State().Phase, clientprojectchange.PhasePermitted)

	g = verifiedGuard(t, clientprojectchange.ModeLocalSync)
	testassert.True(t, g.MarkUnchanged(true))
	testassert.True(t, g.IsSettled())
	testassert.True(t, g.BeginLocalWrite(t.Context(), true, true) != nil)
}

func TestProjectChangeGuardModeDriftAndFailureRecovery(t *testing.T) {
	id := api.ProjectID("golf")
	const srvURL = "http://srv.example.invalid:7878"
	target := api.Project{ID: id, Name: "tennis", Remote: "https://example.invalid/app.git"}
	known := KnownProjectBinding{ServerURL: srvURL, ProjectID: id, ProjectName: "golf"}
	lookup := ProjectLookupResult{Status: ProjectLookupReadable, ServerURL: srvURL, Project: target, Protocol: api.ProtocolVersion}

	confirmed := func(t *testing.T, mode clientprojectchange.Mode) *ProjectChangeGuard {
		t.Helper()
		g := NewProjectChangeGuard()
		testassert.NoErr(t, g.Inspect(mode, id, lookup))
		testassert.NoErr(t, g.VerifySameServer(known, target, srvURL, true, false))
		testassert.NoErr(t, g.Authorize(t.Context(), ProjectChangePrompt{Yes: true}))
		return g
	}

	gLocal := confirmed(t, clientprojectchange.ModeLocalSync)
	err := gLocal.BeginServerWrite(t.Context(), true, true)
	testassert.Eq(t, errorCode(err), CodeProjectChangeRefused)
	testassert.False(t, gLocal.CanWriteServer())

	gServer := confirmed(t, clientprojectchange.ModeServerThenLocal)
	err = gServer.BeginLocalWrite(t.Context(), true, true)
	testassert.Eq(t, errorCode(err), CodeProjectChangeRefused)
	testassert.NoErr(t, gServer.BeginServerWrite(t.Context(), true, true))
	testassert.True(t, gServer.CanWriteServer())
	err = gServer.CommitServerWrite(false, errors.New("server conflict"))
	testassert.True(t, err != nil)
	writes := 0
	_, err = gServer.ExecuteLocalWrites(
		t.Context(),
		func(context.Context) (bool, bool, error) { return true, true, nil },
		[]LocalSyncTarget{{Label: "overlay", Write: func() error { writes++; return nil }}},
	)
	testassert.Eq(t, errorCode(err), CodeProjectChangeRefused)
	testassert.Eq(t, writes, 0)

	gServer2 := confirmed(t, clientprojectchange.ModeServerThenLocal)
	testassert.NoErr(t, gServer2.BeginServerWrite(t.Context(), true, true))
	testassert.NoErr(t, gServer2.CommitServerWrite(true, nil))
	outcome, err := gServer2.ExecuteLocalWrites(
		t.Context(),
		func(context.Context) (bool, bool, error) { return true, true, nil },
		[]LocalSyncTarget{{Label: "overlay", Write: func() error { writes++; return nil }}},
	)
	testassert.NoErr(t, err)
	testassert.DeepEq(t, outcome.Succeeded, []string{"overlay"})
	testassert.True(t, gServer2.IsSettled())
	testassert.Eq(t, writes, 1)

	for _, drift := range []struct {
		name     string
		identity bool
		baseline bool
	}{
		{"identity drifted", false, true},
		{"baseline drifted", true, false},
	} {
		t.Run(drift.name, func(t *testing.T) {
			g := confirmed(t, clientprojectchange.ModeLocalSync)
			called := 0
			_, err := g.ExecuteLocalWrites(
				t.Context(),
				func(context.Context) (bool, bool, error) { return drift.identity, drift.baseline, nil },
				[]LocalSyncTarget{{Label: "overlay", Write: func() error { called++; return nil }}},
			)
			testassert.Eq(t, errorCode(err), CodeProjectChangeDrifted)
			testassert.Eq(t, called, 0)
			testassert.False(t, g.CanWriteLocal())
		})
	}

	gFail := confirmed(t, clientprojectchange.ModeLocalSync)
	outcome, err = gFail.ExecuteLocalWrites(
		t.Context(),
		func(context.Context) (bool, bool, error) { return true, true, nil },
		[]LocalSyncTarget{
			{Label: "overlay", Write: func() error { return nil }},
			{Label: "host.json", Write: func() error { return errors.New("disk full") }},
		},
	)
	testassert.Eq(t, errorCode(err), CodeProjectLocalSyncFailed)
	testassert.DeepEq(t, outcome.Succeeded, []string{"overlay"})
	testassert.Len(t, outcome.Failed, 1)
	testassert.True(t, gFail.NeedsFreshSnapshot())
	var partial *PartialLocalSyncError
	testassert.True(t, errors.As(err, &partial), "expected PartialLocalSyncError: %v", err)
	testassert.Contains(t, partial.Error(), "overlay")
	testassert.Contains(t, partial.Error(), "host.json")

	retryWrites := 0
	_, err = gFail.ExecuteLocalWrites(
		t.Context(),
		func(context.Context) (bool, bool, error) { return true, true, nil },
		[]LocalSyncTarget{{Label: "host.json", Write: func() error { retryWrites++; return nil }}},
	)
	testassert.Eq(t, errorCode(err), CodeProjectChangeRefused)
	testassert.Eq(t, retryWrites, 0)

	testassert.Eq(t, errorCode(gFail.ResetAfterFailure(false)), CodeProjectChangeRefused)
	testassert.True(t, gFail.NeedsFreshSnapshot())

	testassert.NoErr(t, gFail.ResetAfterFailure(true))
	testassert.Eq(t, gFail.State(), clientprojectchange.Initial(clientprojectchange.Params{}))
	testassert.Eq(t, errorCode(gFail.BeginLocalWrite(t.Context(), true, true)), CodeProjectChangeRefused)

	testassert.NoErr(t, gFail.Inspect(clientprojectchange.ModeLocalSync, id, lookup))
	testassert.NoErr(t, gFail.VerifySameServer(known, target, srvURL, true, false))
	testassert.NoErr(t, gFail.Authorize(t.Context(), ProjectChangePrompt{Yes: true}))
	outcome, err = gFail.ExecuteLocalWrites(
		t.Context(),
		func(context.Context) (bool, bool, error) { return true, true, nil },
		[]LocalSyncTarget{{Label: "host.json", Write: func() error { retryWrites++; return nil }}},
	)
	testassert.NoErr(t, err)
	testassert.DeepEq(t, outcome.Succeeded, []string{"host.json"})
	testassert.Eq(t, retryWrites, 1)
	testassert.True(t, gFail.IsSettled())
}

func TestBoundAndConfiguredProjectRejectMismatchedServerID(t *testing.T) {
	id := api.ProjectID("golf")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/projects/" + id:
			_ = json.NewEncoder(w).Encode(api.Project{ID: api.ProjectID("other"), Name: "golf"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	cl, err := client.New(srv.URL, "c-mismatch-check")
	testassert.NoErr(t, err)
	cfg := config.DefaultConfig()
	cfg.Server.URL = srv.URL
	cfg.Project = config.Project{Name: "golf", ID: id}

	_, err = configuredProject(t.Context(), cl, cfg)
	testassert.True(t, api.IsCode(err, api.CodeProjectMismatch), "configuredProject err=%v", err)

	pc := &projectClient{Client: cl, ctx: t.Context(), serverURL: srv.URL}
	_, err = pc.boundProject(cfg)
	testassert.True(t, api.IsCode(err, api.CodeProjectMismatch), "boundProject err=%v", err)
}

func TestSharedConfirmDeclinesInteractiveRenameWithoutServerWrite(t *testing.T) {
	id := api.ProjectID("golf")
	var renameCalls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/version":
			_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: "2.0.0"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/projects/"+id:
			_ = json.NewEncoder(w).Encode(api.Project{ID: id, Name: "golf"})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/rename"):
			renameCalls.Add(1)
			w.WriteHeader(http.StatusInternalServerError)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	origTerm, origIn := policyTerminal, policyPromptIn
	t.Cleanup(func() { policyTerminal, policyPromptIn = origTerm, origIn })
	policyTerminal = func() bool { return true }
	policyPromptIn = strings.NewReader("n\n")

	cl, err := client.New(srv.URL, "c-rename-decline")
	testassert.NoErr(t, err)
	_, err = cl.CheckCompatible(t.Context())
	testassert.NoErr(t, err)
	pc := &projectClient{Client: cl, ctx: t.Context(), home: t.TempDir(), serverURL: srv.URL}
	cfg := config.DefaultConfig()
	cfg.Server.URL = srv.URL
	cfg.Project = config.Project{Name: "golf", ID: id}

	protocol := renameProtocol{}
	_, err = protocol.run(pc, cfg, t.TempDir(), "tennis", false)
	testassert.True(t, err != nil)
	testassert.Eq(t, renameCalls.Load(), int32(0))
}

func TestProjectChangeGuardLocalizedErrors(t *testing.T) {
	langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
	t.Cleanup(func() { config.ApplyLanguageArgument(nil); config.BindConfigLanguage(nil) })
	config.ApplyLanguageArgument([]string{"--lang", "cn"})

	id := api.ProjectID("golf")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/version":
			_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: "2.0.0"})
		case "/api/v1/projects/" + id:
			_ = json.NewEncoder(w).Encode(api.Project{ID: api.ProjectID("other"), Name: "other"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)

	resBadID := LookupProjectByIDReadOnly(t.Context(), t.TempDir(), srv.URL, "bad-id")
	testassert.Eq(t, errorCode(resBadID.Err), CodeProjectIDRequired)
	testassert.Contains(t, resBadID.Err.Error(), "持久化项目 ID")

	resMismatch := LookupProjectByIDReadOnly(t.Context(), t.TempDir(), srv.URL, id)
	testassert.Eq(t, resMismatch.Status, ProjectLookupInvalidResponse)
	testassert.True(t, api.IsCode(resMismatch.Err, api.CodeProjectMismatch))
	testassert.Contains(t, resMismatch.Err.Error(), "无效的项目身份")
	testassert.NotContains(t, resMismatch.Err.Error(), "server returned invalid project identity")

	g := NewProjectChangeGuard()
	err := g.Inspect(clientprojectchange.ModeLocalSync, id, ProjectLookupResult{
		Status:   ProjectLookupReadable,
		Protocol: api.MinProtocolVersion - 1,
		Project:  api.Project{ID: id, Name: "golf"},
	})
	testassert.True(t, api.IsCode(err, api.CodeProtocolIncompatible))
	testassert.Contains(t, err.Error(), "协议版本")

	err = g.Inspect(clientprojectchange.ModeLocalSync, id, ProjectLookupResult{
		Status:   ProjectLookupReadable,
		Protocol: api.ProtocolVersion,
		Project:  api.Project{ID: api.ProjectID("other"), Name: "other"},
	})
	testassert.True(t, api.IsCode(err, api.CodeProjectMismatch))
	testassert.Contains(t, err.Error(), "不匹配")

	lookupOK := ProjectLookupResult{
		Status:    ProjectLookupReadable,
		ServerURL: "http://old.example.invalid:7878",
		Protocol:  api.ProtocolVersion,
		Project:   api.Project{ID: id, Name: "golf", Remote: "https://example.invalid/app.git"},
	}
	known := KnownProjectBinding{
		ServerURL:   "http://old.example.invalid:7878",
		ProjectID:   id,
		ProjectName: "golf",
		Repository:  RepositoryBinding{Origin: "https://example.invalid/app.git"},
	}

	gSame := NewProjectChangeGuard()
	testassert.NoErr(t, gSame.Inspect(clientprojectchange.ModeLocalSync, id, lookupOK))
	err = gSame.VerifySameServer(known, lookupOK.Project, "http://other.example.invalid:7878", false, false)
	testassert.True(t, api.IsCode(err, api.CodeProjectMismatch))
	testassert.Contains(t, err.Error(), "目标服务器")

	err = gSame.VerifySameServer(known, api.Project{ID: id, Name: "golf", Remote: "https://example.invalid/diff.git"}, known.ServerURL, false, true)
	testassert.True(t, api.IsCode(err, api.CodeProjectMismatch))
	testassert.Contains(t, err.Error(), "仓库绑定")

	gCross := NewProjectChangeGuard()
	testassert.NoErr(t, gCross.Inspect(clientprojectchange.ModeLocalSync, id, lookupOK))
	_, err = gCross.VerifyCrossServer(known, lookupOK.Project, CrossServerEvidenceInput{
		OldLookup: &ProjectLookupResult{Status: ProjectLookupNotFound, Err: errors.New("404")},
	})
	testassert.Eq(t, errorCode(err), CodeProjectOldServerRefused)
	testassert.Contains(t, err.Error(), "旧服务器拒绝了连续性核验")

	_, err = gCross.VerifyCrossServer(known, lookupOK.Project, CrossServerEvidenceInput{
		OldLookup: &ProjectLookupResult{Status: ProjectLookupOffline},
	})
	testassert.Eq(t, errorCode(err), CodeProjectEvidenceMissing)
	testassert.Contains(t, err.Error(), "跨服连续性校验")

	t1 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	_, err = gCross.VerifyCrossServer(known, api.Project{ID: id, Name: "golf", Remote: "https://example.invalid/app.git", CreatedAt: t1}, CrossServerEvidenceInput{
		OldLookup:           &ProjectLookupResult{Status: ProjectLookupOffline},
		KnownCreatedAt:      t1.Add(time.Minute),
		KnownCreatedAtGiven: true,
	})
	testassert.Eq(t, errorCode(err), CodeProjectEvidenceConflict)
	testassert.Contains(t, err.Error(), "跨服连续性证据")

	gWrite := NewProjectChangeGuard()
	testassert.NoErr(t, gWrite.Inspect(clientprojectchange.ModeLocalSync, id, lookupOK))
	testassert.NoErr(t, gWrite.VerifySameServer(known, lookupOK.Project, known.ServerURL, false, false))
	testassert.NoErr(t, gWrite.Authorize(t.Context(), ProjectChangePrompt{Yes: true}))
	err = gWrite.BeginServerWrite(t.Context(), true, true)
	testassert.Eq(t, errorCode(err), CodeProjectChangeRefused)
	testassert.Contains(t, err.Error(), "服务端写入")

	_, err = gWrite.ExecuteLocalWrites(t.Context(), func(context.Context) (bool, bool, error) { return true, false, nil }, nil)
	testassert.Eq(t, errorCode(err), CodeProjectChangeDrifted)
	testassert.Contains(t, err.Error(), "基线已发生变化")

	partial := &PartialLocalSyncError{Outcome: LocalSyncOutcome{
		Succeeded: []string{"overlay"},
		Failed:    []LocalSyncFailure{{Label: "host.json", Err: errors.New("disk full")}},
	}}
	testassert.Contains(t, partial.Error(), "本地同步部分失败")
	testassert.Contains(t, partial.Error(), "overlay")
	testassert.Contains(t, partial.Error(), "host.json")
}

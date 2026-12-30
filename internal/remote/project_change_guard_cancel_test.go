package remote

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/statemachine/clientprojectchange"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestProjectChangeGuardVerifySameServerMatrix(t *testing.T) {
	const (
		srvA         = "http://srv-a.example.invalid:7878"
		srvB         = "http://srv-b.example.invalid:7878"
		localOrigin  = "https://example.invalid/local-repo.git"
		explicitRepo = "https://example.invalid/explicit-repo.git"
		otherOrigin  = "https://example.invalid/other-repo.git"
		localID      = "kander-local://c-1234567890ab-host/aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		otherLocalID = "kander-local://c-1234567890ab-host/bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	)
	id := api.ProjectID("golf")
	baseKnown := KnownProjectBinding{
		ServerURL:   srvA,
		ProjectID:   id,
		ProjectName: "golf",
		Repository:  RepositoryBinding{Origin: localOrigin, Local: localID},
	}

	cases := []struct {
		name                string
		known               KnownProjectBinding
		target              api.Project
		targetServerURL     string
		allowRenamed        bool
		requireBindingMatch bool
		wantOK              bool
		wantCode            string
	}{
		{
			name:                "wrong server refused",
			known:               baseKnown,
			target:              api.Project{ID: id, Name: "golf", Remote: localOrigin},
			targetServerURL:     srvB,
			allowRenamed:        true,
			requireBindingMatch: false,
			wantCode:            api.CodeProjectMismatch,
		},
		{
			name:                "name mismatch refused when rename disallowed",
			known:               baseKnown,
			target:              api.Project{ID: id, Name: "tennis", Remote: localOrigin},
			targetServerURL:     srvA,
			allowRenamed:        false,
			requireBindingMatch: false,
			wantCode:            api.CodeProjectMismatch,
		},
		{
			name:                "name mismatch accepted when rename allowed",
			known:               baseKnown,
			target:              api.Project{ID: id, Name: "tennis", Remote: localOrigin},
			targetServerURL:     srvA,
			allowRenamed:        true,
			requireBindingMatch: false,
			wantOK:              true,
		},
		{
			name:                "repository mismatch refused when binding match required",
			known:               baseKnown,
			target:              api.Project{ID: id, Name: "golf", Remote: otherOrigin},
			targetServerURL:     srvA,
			allowRenamed:        false,
			requireBindingMatch: true,
			wantCode:            api.CodeProjectMismatch,
		},
		{
			name:                "repository mismatch accepted when binding match not required",
			known:               baseKnown,
			target:              api.Project{ID: id, Name: "golf", Remote: otherOrigin},
			targetServerURL:     srvA,
			allowRenamed:        false,
			requireBindingMatch: false,
			wantOK:              true,
		},
		{
			name: "explicit expected remote overrides conflicting local repository when target matches explicit",
			known: KnownProjectBinding{
				ServerURL:      srvA,
				ProjectID:      id,
				ProjectName:    "golf",
				Repository:     RepositoryBinding{Origin: localOrigin, Local: localID},
				ExpectedRemote: explicitRepo,
			},
			target:              api.Project{ID: id, Name: "golf", Remote: explicitRepo},
			targetServerURL:     srvA,
			allowRenamed:        false,
			requireBindingMatch: true,
			wantOK:              true,
		},
		{
			name: "explicit expected remote overrides conflicting local repository when target only matches local",
			known: KnownProjectBinding{
				ServerURL:      srvA,
				ProjectID:      id,
				ProjectName:    "golf",
				Repository:     RepositoryBinding{Origin: localOrigin, Local: localID},
				ExpectedRemote: explicitRepo,
			},
			target:              api.Project{ID: id, Name: "golf", Remote: localOrigin},
			targetServerURL:     srvA,
			allowRenamed:        false,
			requireBindingMatch: true,
			wantCode:            api.CodeProjectMismatch,
		},
		{
			name:                "local repository binding matches when required",
			known:               baseKnown,
			target:              api.Project{ID: id, Name: "golf", Remote: localID},
			targetServerURL:     srvA,
			allowRenamed:        false,
			requireBindingMatch: true,
			wantOK:              true,
		},
		{
			name:                "local repository binding mismatch refused when required",
			known:               baseKnown,
			target:              api.Project{ID: id, Name: "golf", Remote: otherLocalID},
			targetServerURL:     srvA,
			allowRenamed:        false,
			requireBindingMatch: true,
			wantCode:            api.CodeProjectMismatch,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			g := NewProjectChangeGuard()
			lookup := ProjectLookupResult{
				Status:    ProjectLookupReadable,
				ServerURL: tc.targetServerURL,
				Project:   tc.target,
				Protocol:  api.ProtocolVersion,
			}
			testassert.NoErr(t, g.Inspect(clientprojectchange.ModeLocalSync, tc.known.ProjectID, lookup))
			err := g.VerifySameServer(tc.known, tc.target, tc.targetServerURL, tc.allowRenamed, tc.requireBindingMatch)
			if tc.wantOK {
				testassert.NoErr(t, err)
				testassert.Eq(t, g.State().Phase, clientprojectchange.PhaseVerified)
				return
			}
			testassert.True(t, err != nil, "expected rejection")
			testassert.Eq(t, errorCode(err), tc.wantCode, "err=%v", err)
			testassert.Eq(t, g.State().Phase, clientprojectchange.PhaseInspected)
			testassert.True(t, g.Authorize(t.Context(), ProjectChangePrompt{Yes: true}) != nil)
		})
	}

	uninspected := NewProjectChangeGuard()
	err := uninspected.VerifySameServer(baseKnown, api.Project{ID: id, Name: "golf", Remote: localOrigin}, srvA, false, true)
	testassert.Eq(t, errorCode(err), CodeProjectChangeRefused)
}

func TestProbeCrossServerContinuityOldServerTimeoutAndCancel(t *testing.T) {
	id := api.ProjectID("golf")
	const repoRemote = "https://example.invalid/app.git"
	created := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	polValues, err := json.Marshal(config.PolicyValuesOf(config.DefaultConfig()))
	testassert.NoErr(t, err)
	pol := api.ProjectPolicy{Epoch: "ep-probe-1", Revision: 2, Values: polValues}
	targetProj := api.Project{ID: id, Name: "golf", Remote: repoRemote, CreatedAt: created, Policy: &pol}

	targetSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/version":
			_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: "2.0.0"})
		case "/api/v1/projects/" + id:
			_ = json.NewEncoder(w).Encode(targetProj)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(targetSrv.Close)

	home := filepath.Join(t.TempDir(), "client")

	t.Run("old sub-query timeout maps to offline while outer context stays active", func(t *testing.T) {
		prev := crossServerOldProbeTimeout
		crossServerOldProbeTimeout = 120 * time.Millisecond
		t.Cleanup(func() { crossServerOldProbeTimeout = prev })

		hangingOld := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
		}))
		t.Cleanup(hangingOld.Close)
		testassert.NoErr(t, testassert.ErrOf(config.StorePolicy(home, hangingOld.URL, id, PolicySnapshot(pol))))

		known := KnownProjectBinding{
			ServerURL:   hangingOld.URL,
			ProjectID:   id,
			ProjectName: "golf",
			Repository:  RepositoryBinding{Origin: repoRemote},
		}
		targetLookup, ev := ProbeCrossServerContinuity(t.Context(), home, known, targetSrv.URL, nil)
		testassert.Eq(t, targetLookup.Status, ProjectLookupReadable)
		testassert.True(t, ev.OldLookup != nil)
		testassert.Eq(t, ev.OldLookup.Status, ProjectLookupOffline)

		g := NewProjectChangeGuard()
		testassert.NoErr(t, g.Inspect(clientprojectchange.ModeLocalSync, id, targetLookup))
		verdict, err := g.VerifyCrossServer(known, targetLookup.Project, ev)
		testassert.NoErr(t, err)
		testassert.Eq(t, verdict.OldServerStatus, clientprojectchange.OldServerOffline)
		testassert.Eq(t, verdict.EpochEvidence, clientprojectchange.EvidenceMatched)
	})

	t.Run("outer cancel during hanging old server never takes offline path", func(t *testing.T) {
		prev := crossServerOldProbeTimeout
		crossServerOldProbeTimeout = 5 * time.Second
		t.Cleanup(func() { crossServerOldProbeTimeout = prev })

		oldArrived := make(chan struct{}, 1)
		hangingOld := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			select {
			case oldArrived <- struct{}{}:
			default:
			}
			<-r.Context().Done()
		}))
		t.Cleanup(hangingOld.Close)
		testassert.NoErr(t, testassert.ErrOf(config.StorePolicy(home, hangingOld.URL, id, PolicySnapshot(pol))))

		known := KnownProjectBinding{
			ServerURL:   hangingOld.URL,
			ProjectID:   id,
			ProjectName: "golf",
			Repository:  RepositoryBinding{Origin: repoRemote},
		}
		outerCtx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go func() {
			<-oldArrived
			cancel()
		}()

		targetLookup, ev := ProbeCrossServerContinuity(outerCtx, home, known, targetSrv.URL, &created)
		testassert.Eq(t, targetLookup.Status, ProjectLookupReadable)
		testassert.True(t, ev.OldLookup != nil)
		testassert.Eq(t, ev.OldLookup.Status, ProjectLookupCancelled)
		testassert.ErrIs(t, ev.OldLookup.Err, context.Canceled)

		g := NewProjectChangeGuard()
		testassert.NoErr(t, g.Inspect(clientprojectchange.ModeLocalSync, id, targetLookup))
		_, err := g.VerifyCrossServer(known, targetLookup.Project, ev)
		testassert.Eq(t, errorCode(err), CodeProjectOldServerRefused)
	})

	t.Run("outer deadline expiration during old server probe never takes offline path", func(t *testing.T) {
		prev := crossServerOldProbeTimeout
		crossServerOldProbeTimeout = 5 * time.Second
		t.Cleanup(func() { crossServerOldProbeTimeout = prev })

		hangingOld := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			<-r.Context().Done()
		}))
		t.Cleanup(hangingOld.Close)
		testassert.NoErr(t, testassert.ErrOf(config.StorePolicy(home, hangingOld.URL, id, PolicySnapshot(pol))))

		known := KnownProjectBinding{
			ServerURL:   hangingOld.URL,
			ProjectID:   id,
			ProjectName: "golf",
			Repository:  RepositoryBinding{Origin: repoRemote},
		}
		outerCtx, cancel := context.WithTimeout(t.Context(), 120*time.Millisecond)
		defer cancel()

		targetLookup, ev := ProbeCrossServerContinuity(outerCtx, home, known, targetSrv.URL, &created)
		testassert.Eq(t, targetLookup.Status, ProjectLookupReadable)
		testassert.True(t, ev.OldLookup != nil)
		testassert.NotEq(t, ev.OldLookup.Status, ProjectLookupOffline)
		testassert.ErrIs(t, ev.OldLookup.Err, context.DeadlineExceeded)

		g := NewProjectChangeGuard()
		testassert.NoErr(t, g.Inspect(clientprojectchange.ModeLocalSync, id, targetLookup))
		_, err := g.VerifyCrossServer(known, targetLookup.Project, ev)
		testassert.Eq(t, errorCode(err), CodeProjectOldServerRefused)
	})

	t.Run("explicit old server refusal never takes offline path", func(t *testing.T) {
		refusingOld := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/version" {
				_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: "2.0.0"})
				return
			}
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(api.Error{Code: api.CodeForbidden, Message: "denied"})
		}))
		t.Cleanup(refusingOld.Close)
		testassert.NoErr(t, testassert.ErrOf(config.StorePolicy(home, refusingOld.URL, id, PolicySnapshot(pol))))

		known := KnownProjectBinding{
			ServerURL:   refusingOld.URL,
			ProjectID:   id,
			ProjectName: "golf",
			Repository:  RepositoryBinding{Origin: repoRemote},
		}
		targetLookup, ev := ProbeCrossServerContinuity(t.Context(), home, known, targetSrv.URL, &created)
		testassert.Eq(t, targetLookup.Status, ProjectLookupReadable)
		testassert.True(t, ev.OldLookup != nil)
		testassert.NotEq(t, ev.OldLookup.Status, ProjectLookupOffline)

		g := NewProjectChangeGuard()
		testassert.NoErr(t, g.Inspect(clientprojectchange.ModeLocalSync, id, targetLookup))
		_, err := g.VerifyCrossServer(known, targetLookup.Project, ev)
		testassert.Eq(t, errorCode(err), CodeProjectOldServerRefused)
	})
}

type blockingTestReader struct {
	started chan struct{}
	release chan struct{}
	once    atomic.Bool
}

func (r *blockingTestReader) Read(p []byte) (int, error) {
	if r.once.CompareAndSwap(false, true) {
		close(r.started)
	}
	<-r.release
	return 0, io.EOF
}

func TestConfirmProjectActionCancelsBlockedReadAndPreservesNextInput(t *testing.T) {
	id := api.ProjectID("golf")
	const srvURL = "http://srv.example.invalid:7878"
	target := api.Project{ID: id, Name: "golf", Remote: "https://example.invalid/app.git"}
	known := KnownProjectBinding{ServerURL: srvURL, ProjectID: id, ProjectName: "golf"}
	lookup := ProjectLookupResult{Status: ProjectLookupReadable, ServerURL: srvURL, Project: target, Protocol: api.ProtocolVersion}

	verifiedGuard := func(t *testing.T) *ProjectChangeGuard {
		t.Helper()
		g := NewProjectChangeGuard()
		testassert.NoErr(t, g.Inspect(clientprojectchange.ModeLocalSync, id, lookup))
		testassert.NoErr(t, g.VerifySameServer(known, target, srvURL, false, false))
		return g
	}

	origTerm, origIn := policyTerminal, policyPromptIn
	t.Cleanup(func() { policyTerminal, policyPromptIn = origTerm, origIn })
	policyTerminal = func() bool { return true }

	t.Run("cancels custom blocking reader without newline", func(t *testing.T) {
		reader := &blockingTestReader{
			started: make(chan struct{}),
			release: make(chan struct{}),
		}
		t.Cleanup(func() { close(reader.release) })
		policyPromptIn = reader

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		g := verifiedGuard(t)
		errCh := make(chan error, 1)
		go func() {
			errCh <- g.Authorize(ctx, ProjectChangePrompt{ConfirmText: "Proceed? [y/N]: "})
		}()

		<-reader.started
		cancel()

		select {
		case err := <-errCh:
			testassert.ErrIs(t, err, context.Canceled)
		case <-time.After(2 * time.Second):
			t.Fatal("Authorize did not exit after context cancellation while reader remained blocked")
		}
		testassert.Eq(t, g.State().Phase, clientprojectchange.PhasePermitted)
	})

	t.Run("cancels os.Pipe without Enter and does not steal next prompt input", func(t *testing.T) {
		pr, pw, err := os.Pipe()
		testassert.NoErr(t, err)
		t.Cleanup(func() { _ = pr.Close(); _ = pw.Close() })
		policyPromptIn = pr

		promptStarted := make(chan struct{})
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		g1 := verifiedGuard(t)
		errCh := make(chan error, 1)
		go func() {
			errCh <- g1.Authorize(ctx, ProjectChangePrompt{
				ConfirmText: "Proceed? [y/N]: ",
				BeforePreview: func() error {
					close(promptStarted)
					return nil
				},
			})
		}()

		<-promptStarted
		time.Sleep(30 * time.Millisecond)
		cancel()

		select {
		case err := <-errCh:
			testassert.ErrIs(t, err, context.Canceled)
		case <-time.After(2 * time.Second):
			t.Fatal("Authorize blocked on os.Pipe did not exit on cancellation")
		}
		testassert.Eq(t, g1.State().Phase, clientprojectchange.PhasePermitted)

		_, err = pw.Write([]byte("y\n"))
		testassert.NoErr(t, err)
		g2 := verifiedGuard(t)
		testassert.NoErr(t, g2.Authorize(t.Context(), ProjectChangePrompt{ConfirmText: "Proceed? [y/N]: "}))
		testassert.Eq(t, g2.State().Phase, clientprojectchange.PhaseConfirmed)
	})

	t.Run("preserves y and Y confirmation and rejects other answers", func(t *testing.T) {
		for _, tc := range []struct {
			input  string
			wantOK bool
		}{
			{"y\n", true},
			{"Y\n", true},
			{" y \r\n", true},
			{"yes\n", false},
			{"n\n", false},
			{"N\n", false},
			{"\n", false},
		} {
			policyPromptIn = strings.NewReader(tc.input)
			g := verifiedGuard(t)
			err := g.Authorize(t.Context(), ProjectChangePrompt{ConfirmText: "Proceed? [y/N]: "})
			if tc.wantOK {
				testassert.NoErr(t, err)
				testassert.Eq(t, g.State().Phase, clientprojectchange.PhaseConfirmed)
			} else {
				testassert.True(t, err != nil && !errors.Is(err, context.Canceled), "input %q: %v", tc.input, err)
				testassert.Eq(t, g.State().Phase, clientprojectchange.PhasePermitted)
			}
		}
	})
}

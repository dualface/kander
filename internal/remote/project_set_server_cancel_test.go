package remote_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
)

type fileStateSnapshot struct {
	path   string
	exists bool
	data   []byte
}

func captureFileState(t *testing.T, path string) fileStateSnapshot {
	t.Helper()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return fileStateSnapshot{path: path, exists: false}
	}
	testassert.NoErr(t, err)
	return fileStateSnapshot{path: path, exists: true, data: data}
}

func assertFileStateUnchanged(t *testing.T, before fileStateSnapshot) {
	t.Helper()
	after := captureFileState(t, before.path)
	testassert.Eq(t, after.exists, before.exists, "file existence changed for %s", before.path)
	if before.exists {
		testassert.True(t, bytes.Equal(after.data, before.data), "file content changed for %s", before.path)
	}
}

type setServerLocalSnapshot struct {
	overlay     fileStateSnapshot
	host        fileStateSnapshot
	policyCache fileStateSnapshot
}

func captureSetServerLocalSnapshot(t *testing.T, repo, home, targetURL, projectID string) setServerLocalSnapshot {
	t.Helper()
	return setServerLocalSnapshot{
		overlay:     captureFileState(t, filepath.Join(repo, config.OverlayFilename)),
		host:        captureFileState(t, filepath.Join(home, remote.HostRecordName)),
		policyCache: captureFileState(t, config.PolicyCachePath(home, targetURL, projectID)),
	}
}

func assertSetServerLocalSnapshotUnchanged(t *testing.T, snap setServerLocalSnapshot) {
	t.Helper()
	assertFileStateUnchanged(t, snap.overlay)
	assertFileStateUnchanged(t, snap.host)
	assertFileStateUnchanged(t, snap.policyCache)
}

func TestProjectSetServerCancelDuringConfirmPromptWithoutEnter(t *testing.T) {
	f := newSetServerFixture(t)
	repo, info := f.bindOriginRepo("golf", "https://example.invalid/golf.git")
	vals, err := json.Marshal(config.PolicyValuesOf(config.DefaultConfig()))
	testassert.NoErr(t, err)
	_, err = f.clA.Project(info.ID).PutPolicy(t.Context(), client.NewKey(), api.PolicyWrite{ExpectedRevision: 0, Values: vals, Submitter: "dualface"})
	testassert.NoErr(t, err)

	var projectGets atomic.Int32
	hsTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.srv.Handler().ServeHTTP(w, r)
		if r.Method == http.MethodGet && r.URL.Path == "/api/v1/projects/"+info.ID {
			projectGets.Add(1)
		}
	}))
	t.Cleanup(hsTarget.Close)

	pr, pw, err := os.Pipe()
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = pr.Close(); _ = pw.Close() })
	t.Cleanup(remote.SetPolicyPromptForTest(func() bool { return true }, pr))

	promptShown := make(chan struct{})
	var promptOnce sync.Once
	var stderrMu sync.Mutex
	var stderrBuf strings.Builder
	t.Cleanup(remote.WrapStderrForTest(func(chunk []byte) {
		stderrMu.Lock()
		stderrBuf.Write(chunk)
		seen := strings.Contains(stderrBuf.String(), "[y/N]")
		stderrMu.Unlock()
		if seen {
			promptOnce.Do(func() { close(promptShown) })
		}
	}))

	sigCtx, cancelSig := context.WithCancel(t.Context())
	defer cancelSig()
	t.Cleanup(remote.SetServerSignalContextForTest(func() (context.Context, context.CancelFunc) {
		return sigCtx, cancelSig
	}))

	before := captureSetServerLocalSnapshot(t, repo, f.home, hsTarget.URL, info.ID)
	testassert.False(t, before.policyCache.exists)

	type runOut struct {
		code   int
		out    string
		errOut string
	}
	doneCh := make(chan runOut, 1)
	go func() {
		code, out, errOut := runProject("set-server", hsTarget.URL)
		doneCh <- runOut{code: code, out: out, errOut: errOut}
	}()

	select {
	case <-promptShown:
	case res := <-doneCh:
		t.Fatalf("set-server exited before prompt appeared: code=%d out=%s err=%s", res.code, res.out, res.errOut)
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for confirmation prompt")
	}
	cancelSig()

	select {
	case res := <-doneCh:
		testassert.NotEq(t, res.code, 0, "out=%s err=%s", res.out, res.errOut)
		testassert.Contains(t, res.errOut, "[y/N]")
	case <-time.After(3 * time.Second):
		t.Fatal("set-server did not exit after cancel during [y/N] wait without Enter")
	}

	assertSetServerLocalSnapshotUnchanged(t, before)
	testassert.Eq(t, projectGets.Load(), int32(1))
}

func TestProjectSetServerCancelDuringRecheckAfterLongPromptWait(t *testing.T) {
	f := newSetServerFixture(t)
	repo, info := f.bindOriginRepo("golf", "https://example.invalid/golf.git")
	vals, err := json.Marshal(config.PolicyValuesOf(config.DefaultConfig()))
	testassert.NoErr(t, err)
	_, err = f.clA.Project(info.ID).PutPolicy(t.Context(), client.NewKey(), api.PolicyWrite{ExpectedRevision: 0, Values: vals, Submitter: "dualface"})
	testassert.NoErr(t, err)

	firstGetDone := make(chan struct{})
	secondGetArrived := make(chan struct{})
	releaseSecondGet := make(chan struct{})
	secondGetFinished := make(chan struct{})
	var projectGets atomic.Int32

	hsTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/v1/projects/"+info.ID {
			n := projectGets.Add(1)
			if n == 1 {
				f.srv.Handler().ServeHTTP(w, r)
				close(firstGetDone)
				return
			}
			if n == 2 {
				close(secondGetArrived)
				<-releaseSecondGet
				f.srv.Handler().ServeHTTP(w, r)
				close(secondGetFinished)
				return
			}
		}
		f.srv.Handler().ServeHTTP(w, r)
	}))
	t.Cleanup(func() {
		select {
		case <-releaseSecondGet:
		default:
			close(releaseSecondGet)
		}
		hsTarget.Close()
	})

	pr, pw, err := os.Pipe()
	testassert.NoErr(t, err)
	t.Cleanup(func() { _ = pr.Close(); _ = pw.Close() })
	t.Cleanup(remote.SetPolicyPromptForTest(func() bool { return true }, pr))
	t.Cleanup(remote.SetServerPhaseTimeoutsForTest(time.Second, 5*time.Second))

	sigCtx, cancelSig := context.WithCancel(t.Context())
	defer cancelSig()
	t.Cleanup(remote.SetServerSignalContextForTest(func() (context.Context, context.CancelFunc) {
		return sigCtx, cancelSig
	}))

	before := captureSetServerLocalSnapshot(t, repo, f.home, hsTarget.URL, info.ID)
	testassert.False(t, before.policyCache.exists)

	type runOut struct {
		code   int
		out    string
		errOut string
	}
	doneCh := make(chan runOut, 1)
	go func() {
		code, out, errOut := runProject("set-server", hsTarget.URL)
		doneCh <- runOut{code: code, out: out, errOut: errOut}
	}()

	select {
	case <-firstGetDone:
	case res := <-doneCh:
		t.Fatalf("set-server exited before first GET: code=%d out=%s err=%s", res.code, res.out, res.errOut)
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for first target GET")
	}
	time.Sleep(1100 * time.Millisecond)
	_, err = pw.Write([]byte("y\n"))
	testassert.NoErr(t, err)

	select {
	case <-secondGetArrived:
	case res := <-doneCh:
		t.Fatalf("set-server exited before second GET arrived: code=%d out=%s err=%s", res.code, res.out, res.errOut)
	case <-time.After(5 * time.Second):
		t.Fatal("second target GET did not arrive after long prompt wait")
	}

	cancelSig()

	select {
	case res := <-doneCh:
		testassert.NotEq(t, res.code, 0, "out=%s err=%s", res.out, res.errOut)
	case <-time.After(3 * time.Second):
		t.Fatal("set-server did not exit on cancel during second target GET after long prompt wait")
	}

	close(releaseSecondGet)
	select {
	case <-secondGetFinished:
	case <-time.After(3 * time.Second):
		t.Fatal("second target GET handler did not finish after release")
	}

	assertSetServerLocalSnapshotUnchanged(t, before)
}

func TestProjectSetServerCompletesAfterLongPromptWaitAndEnforcesFiniteWriteBudget(t *testing.T) {
	t.Run("completes within fresh write budget after exceeding initial probe budget", func(t *testing.T) {
		f := newSetServerFixture(t)
		repo, info := f.bindOriginRepo("golf", "https://example.invalid/golf.git")
		vals, err := json.Marshal(config.PolicyValuesOf(config.DefaultConfig()))
		testassert.NoErr(t, err)
		_, err = f.clA.Project(info.ID).PutPolicy(t.Context(), client.NewKey(), api.PolicyWrite{ExpectedRevision: 0, Values: vals, Submitter: "dualface"})
		testassert.NoErr(t, err)

		firstGetDone := make(chan struct{})
		var projectGets atomic.Int32
		hsTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			f.srv.Handler().ServeHTTP(w, r)
			if r.Method == http.MethodGet && r.URL.Path == "/api/v1/projects/"+info.ID {
				if projectGets.Add(1) == 1 {
					close(firstGetDone)
				}
			}
		}))
		t.Cleanup(hsTarget.Close)

		pr, pw, err := os.Pipe()
		testassert.NoErr(t, err)
		t.Cleanup(func() { _ = pr.Close(); _ = pw.Close() })
		t.Cleanup(remote.SetPolicyPromptForTest(func() bool { return true }, pr))
		t.Cleanup(remote.SetServerPhaseTimeoutsForTest(time.Second, 5*time.Second))

		sigCtx, cancelSig := context.WithCancel(t.Context())
		defer cancelSig()
		t.Cleanup(remote.SetServerSignalContextForTest(func() (context.Context, context.CancelFunc) {
			return sigCtx, cancelSig
		}))

		type runOut struct {
			code   int
			out    string
			errOut string
		}
		doneCh := make(chan runOut, 1)
		go func() {
			code, out, errOut := runProject("set-server", hsTarget.URL)
			doneCh <- runOut{code: code, out: out, errOut: errOut}
		}()

		select {
		case <-firstGetDone:
		case res := <-doneCh:
			t.Fatalf("set-server exited before first GET: code=%d out=%s err=%s", res.code, res.out, res.errOut)
		case <-time.After(10 * time.Second):
			t.Fatal("timed out waiting for first target GET")
		}
		time.Sleep(1100 * time.Millisecond)
		_, err = pw.Write([]byte("y\n"))
		testassert.NoErr(t, err)

		select {
		case res := <-doneCh:
			testassert.Eq(t, res.code, 0, "out=%s err=%s", res.out, res.errOut)
		case <-time.After(5 * time.Second):
			t.Fatal("set-server did not complete after long prompt wait")
		}

		loaded, err := config.Load(false)
		testassert.NoErr(t, err)
		testassert.Eq(t, config.ServerURL(loaded), hsTarget.URL)
		testassert.Eq(t, config.ReadPolicyCache(f.home, hsTarget.URL, info.ID).Status, config.PolicyCacheSet)
		rec, err := remote.ReadHostRecord(f.home)
		testassert.NoErr(t, err)
		reg, ok := rec.Registration(hsTarget.URL, info.ID)
		testassert.True(t, ok && reg.Root == repo)
	})

	t.Run("fresh write budget remains finite when recheck hangs", func(t *testing.T) {
		f := newSetServerFixture(t)
		repo, info := f.bindOriginRepo("golf", "https://example.invalid/golf.git")
		vals, err := json.Marshal(config.PolicyValuesOf(config.DefaultConfig()))
		testassert.NoErr(t, err)
		_, err = f.clA.Project(info.ID).PutPolicy(t.Context(), client.NewKey(), api.PolicyWrite{ExpectedRevision: 0, Values: vals, Submitter: "dualface"})
		testassert.NoErr(t, err)

		firstGetDone := make(chan struct{})
		var projectGets atomic.Int32
		hsTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodGet && r.URL.Path == "/api/v1/projects/"+info.ID {
				n := projectGets.Add(1)
				if n == 1 {
					f.srv.Handler().ServeHTTP(w, r)
					close(firstGetDone)
					return
				}
				<-r.Context().Done()
				return
			}
			f.srv.Handler().ServeHTTP(w, r)
		}))
		t.Cleanup(hsTarget.Close)

		pr, pw, err := os.Pipe()
		testassert.NoErr(t, err)
		t.Cleanup(func() { _ = pr.Close(); _ = pw.Close() })
		t.Cleanup(remote.SetPolicyPromptForTest(func() bool { return true }, pr))
		t.Cleanup(remote.SetServerPhaseTimeoutsForTest(5*time.Second, 150*time.Millisecond))

		before := captureSetServerLocalSnapshot(t, repo, f.home, hsTarget.URL, info.ID)
		errCh := make(chan error, 1)
		go func() {
			_, runErr := remote.ExecuteProjectSetServerForTest(t.Context(), remote.SetServerTestOptions{NewServerURL: hsTarget.URL}, remote.SetServerTestHooks{})
			errCh <- runErr
		}()

		select {
		case <-firstGetDone:
		case runErr := <-errCh:
			t.Fatalf("set-server exited before first GET: %v", runErr)
		case <-time.After(10 * time.Second):
			t.Fatal("timed out waiting for first target GET")
		}
		_, err = pw.Write([]byte("y\n"))
		testassert.NoErr(t, err)

		select {
		case runErr := <-errCh:
			testassert.True(t, runErr != nil)
			code, _ := command.Describe(runErr)
			testassert.Eq(t, code, remote.CodeUnreachable, "err=%v", runErr)
			testassert.ErrIs(t, runErr, context.DeadlineExceeded)
		case <-time.After(3 * time.Second):
			t.Fatal("recheck did not respect finite write budget")
		}
		assertSetServerLocalSnapshotUnchanged(t, before)
	})
}

func TestProjectSetServerDeadlinePreservesErrorCodes(t *testing.T) {
	t.Run("initial probe timeout returns unreachable", func(t *testing.T) {
		f := newSetServerFixture(t)
		repo, info := f.bindOriginRepo("golf", "https://example.invalid/golf.git")

		hangingTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/v1/version" {
				_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: "2.0.0"})
				return
			}
			<-r.Context().Done()
		}))
		t.Cleanup(hangingTarget.Close)

		t.Cleanup(remote.SetServerPhaseTimeoutsForTest(250*time.Millisecond, 5*time.Second))
		before := captureSetServerLocalSnapshot(t, repo, f.home, hangingTarget.URL, info.ID)

		_, err := remote.ExecuteProjectSetServerForTest(t.Context(), remote.SetServerTestOptions{NewServerURL: hangingTarget.URL, Yes: true}, remote.SetServerTestHooks{})
		testassert.True(t, err != nil)
		code, _ := command.Describe(err)
		testassert.Eq(t, code, remote.CodeUnreachable, "err=%v", err)
		testassert.ErrIs(t, err, context.DeadlineExceeded)
		assertSetServerLocalSnapshotUnchanged(t, before)
	})

	t.Run("policy cache lock timeout returns project_local_sync_failed listing all steps", func(t *testing.T) {
		f := newSetServerFixture(t)
		repo, info := f.bindOriginRepo("golf", "https://example.invalid/golf.git")
		vals, err := json.Marshal(config.PolicyValuesOf(config.DefaultConfig()))
		testassert.NoErr(t, err)
		_, err = f.clA.Project(info.ID).PutPolicy(t.Context(), client.NewKey(), api.PolicyWrite{ExpectedRevision: 0, Values: vals, Submitter: "dualface"})
		testassert.NoErr(t, err)

		heldLock, err := config.BeginPolicyRefresh(t.Context(), f.home, f.hsB.URL, info.ID)
		testassert.NoErr(t, err)
		t.Cleanup(heldLock.End)

		t.Cleanup(remote.SetServerPhaseTimeoutsForTest(5*time.Second, 10*time.Second))
		before := captureSetServerLocalSnapshot(t, repo, f.home, f.hsB.URL, info.ID)

		_, runErr := remote.ExecuteProjectSetServerForTest(t.Context(), remote.SetServerTestOptions{NewServerURL: f.hsB.URL, Yes: true}, remote.SetServerTestHooks{})
		testassert.True(t, runErr != nil)
		code, msg := command.Describe(runErr)
		testassert.Eq(t, code, remote.CodeProjectLocalSyncFailed, "err=%v", runErr)
		testassert.Contains(t, msg, "policy_cache")
		testassert.Contains(t, msg, "host_registration")
		testassert.Contains(t, msg, "project_overlay")
		assertFileStateUnchanged(t, before.host)
		assertFileStateUnchanged(t, before.overlay)
	})
}

func TestProjectSetServerCancelBetweenWriteStepsAndRetry(t *testing.T) {
	t.Run("cancel after policy_cache stops host and overlay and retries cleanly", func(t *testing.T) {
		f := newSetServerFixture(t)
		repo, info := f.bindOriginRepo("golf", "https://example.invalid/golf.git")
		vals, err := json.Marshal(config.PolicyValuesOf(config.DefaultConfig()))
		testassert.NoErr(t, err)
		_, err = f.clA.Project(info.ID).PutPolicy(t.Context(), client.NewKey(), api.PolicyWrite{ExpectedRevision: 0, Values: vals, Submitter: "dualface"})
		testassert.NoErr(t, err)

		firstGetDone := make(chan struct{})
		var projectGets atomic.Int32
		hsTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			f.srv.Handler().ServeHTTP(w, r)
			if r.Method == http.MethodGet && r.URL.Path == "/api/v1/projects/"+info.ID {
				if projectGets.Add(1) == 1 {
					close(firstGetDone)
				}
			}
		}))
		t.Cleanup(hsTarget.Close)

		pr, pw, err := os.Pipe()
		testassert.NoErr(t, err)
		t.Cleanup(func() { _ = pr.Close(); _ = pw.Close() })
		t.Cleanup(remote.SetPolicyPromptForTest(func() bool { return true }, pr))
		t.Cleanup(remote.SetServerPhaseTimeoutsForTest(time.Second, 5*time.Second))

		before := captureSetServerLocalSnapshot(t, repo, f.home, hsTarget.URL, info.ID)
		testassert.False(t, before.policyCache.exists)

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var hostWrites, overlayWrites atomic.Int32

		errCh := make(chan error, 1)
		go func() {
			_, runErr := remote.ExecuteProjectSetServerForTest(ctx, remote.SetServerTestOptions{NewServerURL: hsTarget.URL}, remote.SetServerTestHooks{
				WritePolicyCache: func(_ context.Context, home, serverURL, projectID string, snapshot config.PolicySnapshot) error {
					_, storeErr := config.StorePolicy(home, serverURL, projectID, snapshot)
					if storeErr != nil {
						return storeErr
					}
					cancel()
					return nil
				},
				WriteHostRecord: func(home string, change func(*remote.HostRecord) error) error {
					hostWrites.Add(1)
					return remote.UpdateHostRecord(home, change)
				},
				WriteOverlay: func(path string, overlay, baseline map[string]any) (string, error) {
					overlayWrites.Add(1)
					return config.SaveOverlayIfUnchanged(path, overlay, baseline)
				},
			})
			errCh <- runErr
		}()

		select {
		case <-firstGetDone:
		case runErr := <-errCh:
			t.Fatalf("set-server exited before first GET: %v", runErr)
		case <-time.After(10 * time.Second):
			t.Fatal("timed out waiting for first target GET")
		}
		time.Sleep(1100 * time.Millisecond)
		_, err = pw.Write([]byte("y\n"))
		testassert.NoErr(t, err)

		var runErr error
		select {
		case runErr = <-errCh:
		case <-time.After(10 * time.Second):
			t.Fatal("set-server did not finish after cancel after policy_cache")
		}
		testassert.True(t, runErr != nil, "expected error after inter-step cancellation")
		code, msg := command.Describe(runErr)
		testassert.Eq(t, code, remote.CodeProjectLocalSyncFailed, "err=%v", runErr)
		testassert.Contains(t, msg, "policy_cache")
		testassert.Contains(t, msg, "host_registration")
		testassert.Contains(t, msg, "project_overlay")
		testassert.Eq(t, hostWrites.Load(), int32(0))
		testassert.Eq(t, overlayWrites.Load(), int32(0))

		testassert.Eq(t, config.ReadPolicyCache(f.home, hsTarget.URL, info.ID).Status, config.PolicyCacheSet)
		assertFileStateUnchanged(t, before.host)
		assertFileStateUnchanged(t, before.overlay)

		res, retryErr := remote.ExecuteProjectSetServerForTest(t.Context(), remote.SetServerTestOptions{NewServerURL: hsTarget.URL, Yes: true}, remote.SetServerTestHooks{})
		testassert.NoErr(t, retryErr)
		testassert.Eq(t, res.PolicySynced, false)
		testassert.Eq(t, res.HostUpdated, true)
		testassert.Eq(t, res.OverlayUpdated, true)

		loaded, err := config.Load(false)
		testassert.NoErr(t, err)
		testassert.Eq(t, config.ServerURL(loaded), hsTarget.URL)
		rec, err := remote.ReadHostRecord(f.home)
		testassert.NoErr(t, err)
		reg, ok := rec.Registration(hsTarget.URL, info.ID)
		testassert.True(t, ok && reg.Root == repo)
	})

	t.Run("cancel after host_registration stops overlay and retries cleanly", func(t *testing.T) {
		f := newSetServerFixture(t)
		repo, info := f.bindOriginRepo("golf", "https://example.invalid/golf.git")
		vals, err := json.Marshal(config.PolicyValuesOf(config.DefaultConfig()))
		testassert.NoErr(t, err)
		_, err = f.clA.Project(info.ID).PutPolicy(t.Context(), client.NewKey(), api.PolicyWrite{ExpectedRevision: 0, Values: vals, Submitter: "dualface"})
		testassert.NoErr(t, err)

		firstGetDone := make(chan struct{})
		var projectGets atomic.Int32
		hsTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			f.srv.Handler().ServeHTTP(w, r)
			if r.Method == http.MethodGet && r.URL.Path == "/api/v1/projects/"+info.ID {
				if projectGets.Add(1) == 1 {
					close(firstGetDone)
				}
			}
		}))
		t.Cleanup(hsTarget.Close)

		pr, pw, err := os.Pipe()
		testassert.NoErr(t, err)
		t.Cleanup(func() { _ = pr.Close(); _ = pw.Close() })
		t.Cleanup(remote.SetPolicyPromptForTest(func() bool { return true }, pr))
		t.Cleanup(remote.SetServerPhaseTimeoutsForTest(time.Second, 5*time.Second))

		before := captureSetServerLocalSnapshot(t, repo, f.home, hsTarget.URL, info.ID)
		testassert.False(t, before.policyCache.exists)

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		var overlayWrites atomic.Int32

		errCh := make(chan error, 1)
		go func() {
			_, runErr := remote.ExecuteProjectSetServerForTest(ctx, remote.SetServerTestOptions{NewServerURL: hsTarget.URL}, remote.SetServerTestHooks{
				WriteHostRecord: func(home string, change func(*remote.HostRecord) error) error {
					if err := remote.UpdateHostRecord(home, change); err != nil {
						return err
					}
					cancel()
					return nil
				},
				WriteOverlay: func(path string, overlay, baseline map[string]any) (string, error) {
					overlayWrites.Add(1)
					return config.SaveOverlayIfUnchanged(path, overlay, baseline)
				},
			})
			errCh <- runErr
		}()

		select {
		case <-firstGetDone:
		case runErr := <-errCh:
			t.Fatalf("set-server exited before first GET: %v", runErr)
		case <-time.After(10 * time.Second):
			t.Fatal("timed out waiting for first target GET")
		}
		time.Sleep(1100 * time.Millisecond)
		_, err = pw.Write([]byte("y\n"))
		testassert.NoErr(t, err)

		var runErr error
		select {
		case runErr = <-errCh:
		case <-time.After(10 * time.Second):
			t.Fatal("set-server did not finish after cancel after host_registration")
		}
		testassert.True(t, runErr != nil, "expected error after inter-step cancellation")
		code, msg := command.Describe(runErr)
		testassert.Eq(t, code, remote.CodeProjectLocalSyncFailed, "err=%v", runErr)
		testassert.Contains(t, msg, "policy_cache")
		testassert.Contains(t, msg, "host_registration")
		testassert.Contains(t, msg, "project_overlay")
		testassert.Eq(t, overlayWrites.Load(), int32(0))

		testassert.Eq(t, config.ReadPolicyCache(f.home, hsTarget.URL, info.ID).Status, config.PolicyCacheSet)
		rec, err := remote.ReadHostRecord(f.home)
		testassert.NoErr(t, err)
		reg, ok := rec.Registration(hsTarget.URL, info.ID)
		testassert.True(t, ok && reg.Root == repo)
		assertFileStateUnchanged(t, before.overlay)

		res, retryErr := remote.ExecuteProjectSetServerForTest(t.Context(), remote.SetServerTestOptions{NewServerURL: hsTarget.URL, Yes: true}, remote.SetServerTestHooks{})
		testassert.NoErr(t, retryErr)
		testassert.Eq(t, res.PolicySynced, false)
		testassert.Eq(t, res.HostUpdated, false)
		testassert.Eq(t, res.OverlayUpdated, true)

		loaded, err := config.Load(false)
		testassert.NoErr(t, err)
		testassert.Eq(t, config.ServerURL(loaded), hsTarget.URL)
	})
}

func TestProjectSetServerRejectsTargetIdentityChangeAfterConfirm(t *testing.T) {
	f := newSetServerFixture(t)
	repo, info := f.bindOriginRepo("golf", "https://example.invalid/golf.git")
	vals, err := json.Marshal(config.PolicyValuesOf(config.DefaultConfig()))
	testassert.NoErr(t, err)
	pol, err := f.clA.Project(info.ID).PutPolicy(t.Context(), client.NewKey(), api.PolicyWrite{ExpectedRevision: 0, Values: vals, Submitter: "dualface"})
	testassert.NoErr(t, err)

	var mutated atomic.Bool
	hsTarget := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/version":
			_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: "2.0.0"})
		case "/api/v1/projects/" + info.ID:
			proj := api.Project{
				ID:        info.ID,
				Name:      "golf",
				Remote:    "https://example.invalid/golf.git",
				CreatedAt: info.CreatedAt,
				Policy:    &pol,
			}
			if mutated.Load() {
				proj.CreatedAt = info.CreatedAt.Add(time.Hour)
			}
			_ = json.NewEncoder(w).Encode(proj)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(hsTarget.Close)

	before := captureSetServerLocalSnapshot(t, repo, f.home, hsTarget.URL, info.ID)
	testassert.False(t, before.policyCache.exists)

	_, err = remote.ExecuteProjectSetServerForTest(t.Context(), remote.SetServerTestOptions{NewServerURL: hsTarget.URL, Yes: true}, remote.SetServerTestHooks{
		AfterConfirm: func() error {
			mutated.Store(true)
			return nil
		},
	})
	code, _ := command.Describe(err)
	testassert.Eq(t, code, remote.CodeProjectChangeDrifted, "err=%v", err)
	assertSetServerLocalSnapshotUnchanged(t, before)
}

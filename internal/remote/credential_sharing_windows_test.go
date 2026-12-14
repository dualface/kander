//go:build windows

package remote

import (
	"errors"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/testassert"
	"golang.org/x/sys/windows"
)

const sharingTask = "20261119-credential-sharing-task"

// sharingFixture saves one execution record below a temporary home.
func sharingFixture(t *testing.T) (session *Session, credential Credential, record string) {
	t.Helper()
	t.Setenv(EnvExecutionID, "")
	session = &Session{Home: t.TempDir(), Info: api.Project{ID: "project"}}
	credential = Credential{ProjectID: "project", TaskID: sharingTask, ExecutionID: "exec-a", Generation: 1, Token: "secret", RenewedAt: time.Now()}
	testassert.NoErr(t, session.SaveCredential(credential))
	dir := credentialDir(session.Home, session.ServerURL, session.Info.ID, sharingTask)
	return session, credential, filepath.Join(dir, "exec-a.json")
}

// holdLikeAtomicWriter opens path the way the temporary handle of an atomic
// replacement stays open after its rename: DELETE access, no DELETE sharing.
func holdLikeAtomicWriter(t *testing.T, path string) (release func()) {
	t.Helper()
	name, err := windows.UTF16PtrFromString(path)
	testassert.NoErr(t, err)
	handle, err := windows.CreateFile(name, windows.GENERIC_WRITE|windows.DELETE, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	testassert.NoErr(t, err)
	var once sync.Once
	release = func() { once.Do(func() { windows.CloseHandle(handle) }) }
	t.Cleanup(release)
	return release
}

// releaseAfterFirstWait lets go of the holder d after the retry helper first
// waits, so a test passes only when its read really met the sharing violation.
// It returns the number of waits seen. The tests using it must not run in parallel.
func releaseAfterFirstWait(t *testing.T, d time.Duration, release func()) (waits func() int) {
	t.Helper()
	original := sharedReadSleep
	var (
		mu sync.Mutex
		n  int
	)
	sharedReadSleep = func(wait time.Duration) {
		mu.Lock()
		n++
		first := n == 1
		mu.Unlock()
		if first {
			time.AfterFunc(d, release)
		}
		original(wait)
	}
	t.Cleanup(func() { sharedReadSleep = original })
	return func() int {
		mu.Lock()
		defer mu.Unlock()
		return n
	}
}

// The first test proves the fixture reproduces the conflict. It prints the
// error text only on failure, so a passing run leaves no sharing text in the log.
func TestWindowsCredentialSharingFixtureBlocksReaders(t *testing.T) {
	session, _, record := sharingFixture(t)
	holdLikeAtomicWriter(t, record)
	_, err := fs.ReadRegularFile(session.Home, record)
	testassert.True(t, fs.IsSharingViolation(err), "a held record must give a sharing violation, got %v", err)
}

func TestWindowsCredentialSharingCredentialsWaitsForTheHolder(t *testing.T) {
	session, credential, record := sharingFixture(t)
	waits := releaseAfterFirstWait(t, 100*time.Millisecond, holdLikeAtomicWriter(t, record))
	got, err := Credentials(session.Home)
	testassert.False(t, err != nil || len(got) != 1 || got[0].ExecutionID != credential.ExecutionID, "got %d credentials, err %v", len(got), err)
	testassert.NotEq(t, waits(), 0, "the read never met the sharing violation")
}

func TestWindowsCredentialSharingCredentialsReportsBusyAfterTheBound(t *testing.T) {
	session, _, record := sharingFixture(t)
	holdLikeAtomicWriter(t, record)
	start := time.Now()
	_, err := Credentials(session.Home)
	elapsed := time.Since(start)
	testassert.False(t, !errors.Is(err, windows.ERROR_SHARING_VIOLATION) || !fs.IsBusyFile(err) || !strings.HasPrefix(err.Error(), config.Text("remote.credential_busy")), "want the busy error around the sharing violation, got a different error (%T)", err)
	testassert.False(t, elapsed >= 5*time.Second, "the bounded retry took %v", elapsed)
}

func TestWindowsCredentialSharingSessionCredentialWaitsForTheHolder(t *testing.T) {
	session, credential, record := sharingFixture(t)
	waits := releaseAfterFirstWait(t, 100*time.Millisecond, holdLikeAtomicWriter(t, record))
	got, found, err := session.Credential(sharingTask)
	testassert.False(t, err != nil || !found || got.ExecutionID != credential.ExecutionID, "got %+v found=%v err=%v", got, found, err)
	testassert.NotEq(t, waits(), 0, "the read never met the sharing violation")
}

func TestWindowsCredentialSharingSessionCredentialWaitsForThePointers(t *testing.T) {
	for _, pointer := range []string{"latest-generation", "latest"} {
		t.Run(pointer, func(t *testing.T) {
			session, credential, record := sharingFixture(t)
			if pointer == "latest" {
				testassert.
					// Only a pre-generation install has no head, so the legacy pointer is the one read.
					NoErr(t, testassert.ErrOf(fs.RemoveNonDirectoryIfExists(session.Home, filepath.Join(filepath.Dir(record), "latest-generation"))))
			}
			waits := releaseAfterFirstWait(t, 100*time.Millisecond, holdLikeAtomicWriter(t, filepath.Join(filepath.Dir(record), pointer)))
			got, found, err := session.Credential(sharingTask)
			testassert.False(t, err != nil || !found || got.ExecutionID != credential.ExecutionID, "got %+v found=%v err=%v", got, found, err)
			testassert.NotEq(t, waits(), 0, "the read never met the sharing violation")
		})
	}
}

func TestWindowsCredentialSharingReadersSurviveRealRenewals(t *testing.T) {
	session, credential, _ := sharingFixture(t)
	const rounds = 200
	var (
		wg        sync.WaitGroup
		busy      int
		busyErrno syscall.Errno
		stop      = make(chan struct{})
	)
	wg.Add(1)
	// A failing read must not leave the writer running into the temp dir cleanup.
	t.Cleanup(wg.Wait)
	go func() {
		defer wg.Done()
		defer close(stop)
		for i := 1; i <= rounds; i++ {
			next := credential
			next.RenewedAt = credential.RenewedAt.Add(time.Duration(i) * time.Second)
			err := WriteCredential(session.Home, next)
			switch {
			case err == nil:
			case fs.IsBusyFile(err):
				// A reader handle can block the rename; only the count and errno are
				// logged, because the error text may carry the sharing message.
				busy++
				errors.As(err, &busyErrno)
			default:
				t.Errorf("renewal %d: %v", i, err)
				return
			}
		}
	}()
	reads := 0
	for done := false; !done || reads < rounds; reads++ {
		select {
		case <-stop:
			done = true
		default:
		}
		got, err := Credentials(session.Home)
		testassert.False(t, err != nil || len(got) != 1, "read %d: %d credentials, err %v", reads, len(got), err)
	}
	wg.Wait()
	t.Logf("writer busy: %d times, errno %d", busy, busyErrno)
}

// The snapshot file and the digest key get the protected DACL of the current user only.
func TestInteractiveEnvFilesHaveAPrivateDACL(t *testing.T) {
	home := t.TempDir()
	interactiveTerminalForTest(t, true)
	testassert.NoErr(t, testassert.ErrOf(RecordInteractiveEnv(home, InteractiveEnvDoctor)))
	testassert.NoErr(t, testassert.ErrOf(LoadEnvDigestKey(home, true)))
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	testassert.NoErr(t, err)
	sid := user.User.Sid.String()
	for _, path := range []string{InteractiveEnvPath(home), home + `\` + EnvDigestKeyName} {
		sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
		testassert.NoErr(t, err)
		sddl := sd.String()
		testassert.False(t, !strings.HasPrefix(sddl, "D:P") || strings.Count(sddl, "(") != 1 || !strings.Contains(sddl, ";;;"+sid+")"), "%s: DACL %s", path, sddl)
	}
}

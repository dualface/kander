//go:build windows

package fs

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
	"golang.org/x/sys/windows"
)

func TestWindowsReadWriteRename(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "board")
	testassert.NoErr(t, os.Mkdir(root, 0o755))
	for _, state := range []string{"todo", "working"} {
		testassert.NoErr(t, os.Mkdir(filepath.Join(root, state), 0o755))
	}
	source := filepath.Join(root, "todo", "task.md")
	testassert.NoErr(t, os.WriteFile(source, []byte("old\n"), 0o644))
	testassert.NoErr(t, WriteTextAtomic(root, source, "new\n", true))
	target := filepath.Join(root, "working", "task.md")
	testassert.NoErr(t, Rename(root, source, target))
	data, err := ReadRegularFile(root, target)
	testassert.NoErr(t, err)
	testassert.Eq(t, string(data), "new\n", "got %q", data)
}

func TestWindowsNeutralAppendDedup(t *testing.T) {
	base := t.TempDir()
	gitDir := filepath.Join(base, "project", ".git")
	testassert.NoErr(t, os.MkdirAll(gitDir, 0o755))
	exclude := filepath.Join(gitDir, "info", "exclude")
	testassert.NoErr(t, EnsureInheritedDirectoryPath(filepath.Dir(exclude)))
	testassert.NoErr(t, AppendUniqueLine(filepath.VolumeName(exclude)+`\`, exclude, "/kanban/"))
	testassert.NoErr(t, AppendUniqueLine(filepath.VolumeName(exclude)+`\`, exclude, "/kanban/"))
	data, err := os.ReadFile(exclude)
	testassert.NoErr(t, err)
	testassert.Eq(t, string(data), "/kanban/\n", "exclude=%q", data)
}

func TestWindowsRejectsJunctionComponent(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "board")
	outside := filepath.Join(base, "outside")
	testassert.NoErr(t, os.MkdirAll(filepath.Join(root, "todo"), 0o755))
	testassert.NoErr(t, os.Mkdir(outside, 0o755))
	victim := filepath.Join(outside, "secret.txt")
	testassert.NoErr(t, os.WriteFile(victim, []byte("keep\n"), 0o644))
	parent := filepath.Join(root, "todo")
	link := filepath.Join(parent, "trap")
	cmd := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", link, outside)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Skipf("cannot create junction: %s %v", out, err)
	}
	defer func() { _ = os.Remove(link) }()
	err := WriteTextAtomic(root, filepath.Join(link, "secret.txt"), "owned\n", true)
	testassert.ErrIs(t, err, ErrUnsafe, "expected unsafe")
	data, err := os.ReadFile(victim)
	testassert.NoErr(t, err)
	testassert.Eq(t, string(data), "keep\n", "outside mutated: %q", data)
}

func TestWindowsPrivateDirectoryCollision(t *testing.T) {
	root := t.TempDir()
	private := filepath.Join(root, "private")
	testassert.NoErr(t, CreatePrivateDirectory(root, private))
	testassert.ErrIs(t, CreatePrivateDirectory(root, private), os.ErrExist, "expected exist")
}

const chdirHelperEnv = "KANDER_FS_CHDIR_HELPER"

// TestWindowsTempDirChdirHelper is the child process of the chdir test: it enters the directory named by the
// environment variable, which fails with a sharing violation when the lease holds DELETE.
func TestWindowsTempDirChdirHelper(t *testing.T) {
	dir := os.Getenv(chdirHelperEnv)
	if dir == "" {
		t.Skip("helper process only")
	}
	testassert.NoErr(t, os.Chdir(dir), "chdir")
}

func TestWindowsPrivateTempDirAllowsChdirFromAnotherProcess(t *testing.T) {
	dir, err := CreatePrivateTempDir(t.TempDir(), "chdir.")
	testassert.NoErr(t, err)
	defer dir.Close()
	cmd := exec.Command(os.Args[0], "-test.run=^TestWindowsTempDirChdirHelper$")
	cmd.Env = append(os.Environ(), chdirHelperEnv+"="+dir.Path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("child chdir failed: %v\n%s", err, out)
	}
}

func TestWindowsPrivateTempDirLeaseBlocksRenameAndDelete(t *testing.T) {
	parent := t.TempDir()
	dir, err := CreatePrivateTempDir(parent, "lease.")
	testassert.NoErr(t, err)
	defer dir.Close()
	testassert.Err(t, os.Rename(dir.Path, filepath.Join(parent, "renamed")), "rename must fail while the lease is open")
	handle, err := windows.CreateFile(
		windows.StringToUTF16Ptr(dir.Path),
		windows.DELETE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS|windows.FILE_FLAG_OPEN_REPARSE_POINT,
		0,
	)
	if err == nil {
		windows.CloseHandle(handle)
		t.Fatal("DELETE open must fail while the lease is open")
	}
	if !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		t.Fatalf("DELETE open error = %v, want sharing violation", err)
	}
	testassert.NoErr(t, testassert.ErrOf(os.Stat(dir.Path)), "directory must still exist")
}

func TestWindowsPrivateTempDirCloseRemovesDirectory(t *testing.T) {
	dir, err := CreatePrivateTempDir(t.TempDir(), "close.")
	testassert.NoErr(t, err)
	testassert.NoErr(t, WriteTextAtomic(dir.Path, filepath.Join(dir.Path, "a.txt"), "a\n", false))
	testassert.NoErr(t, CreatePrivateDirectory(dir.Path, filepath.Join(dir.Path, "sub")))
	testassert.NoErr(t, WriteTextAtomic(dir.Path, filepath.Join(dir.Path, "sub", "b.txt"), "b\n", false))
	testassert.NoErr(t, dir.Close())
	if _, err := os.Lstat(dir.Path); !os.IsNotExist(err) {
		t.Fatalf("directory must be removed, stat err = %v", err)
	}
}

func TestWindowsPrivateTempDirCloseFailsClosedOnReplacement(t *testing.T) {
	parent := t.TempDir()
	dir, err := CreatePrivateTempDir(parent, "swap.")
	testassert.NoErr(t, err)
	moved := filepath.Join(parent, "moved")
	tempDirBeforeReopen = func(path string) {
		testassert.CheckNoErr(t, os.Rename(path, moved), "rename")
		testassert.CheckNoErr(t, os.Mkdir(path, 0o755), "mkdir")
	}
	t.Cleanup(func() { tempDirBeforeReopen = nil })
	err = dir.Close()
	if err == nil || !errors.Is(err, ErrTempCleanup) {
		t.Fatalf("close error = %v, want ErrTempCleanup", err)
	}
	testassert.NoErr(t, testassert.ErrOf(os.Stat(dir.Path)), "replacement directory must not be deleted")
	testassert.NoErr(t, testassert.ErrOf(os.Stat(moved)), "original directory must remain")
}

func TestWindowsGrantLocalGroupReadRejectsBroadGroups(t *testing.T) {
	dir, err := CreatePrivateTempDir(t.TempDir(), "grant.")
	testassert.NoErr(t, err)
	defer dir.Close()
	before := daclString(t, dir.Path)
	for _, group := range []string{"Users", "Everyone", "Authenticated Users", `BUILTIN\Users`, ""} {
		testassert.Err(t, dir.GrantLocalGroupRead([]string{group}), "group %q must be rejected", group)
	}
	testassert.NoErr(t, dir.GrantLocalGroupRead([]string{"KanderNoSuchGroup7f3a9c"}), "unknown group must be skipped")
	if after := daclString(t, dir.Path); after != before {
		t.Fatalf("DACL changed:\nbefore %s\nafter  %s", before, after)
	}
}

func TestWindowsMachineDomainSIDShape(t *testing.T) {
	cases := map[string]bool{
		"S-1-5-21-1380200320-1560425796-478443099-1002": true,
		"S-1-5-32-545":   false,
		"S-1-1-0":        false,
		"S-1-5-11":       false,
		"S-1-5-21-1-2-3": false,
	}
	for text, want := range cases {
		sid, err := windows.StringToSid(text)
		testassert.NoErr(t, err)
		if got := isMachineDomainSID(sid); got != want {
			t.Fatalf("%s: got %v want %v", text, got, want)
		}
	}
}

// The grant walk adds a read entry to the directory and every entry inside it, keeps the protected DACL and the
// current user's full control, and gives the directory entry inheritance for later objects.
func TestWindowsGrantReadWalkAddsEntries(t *testing.T) {
	dir, err := CreatePrivateTempDir(t.TempDir(), "walk.")
	testassert.NoErr(t, err)
	defer dir.Close()
	file := filepath.Join(dir.Path, "prompt.txt")
	testassert.NoErr(t, WriteTextAtomic(dir.Path, file, "p\n", false))
	testassert.NoErr(t, MakeRegularFileReadOnly(dir.Path, file))
	testassert.NoErr(t, CreatePrivateDirectory(dir.Path, filepath.Join(dir.Path, "nested")))
	nestedFile := filepath.Join(dir.Path, "nested", "x.md")
	testassert.NoErr(t, WriteTextAtomic(dir.Path, nestedFile, "x\n", false))
	// A builtin SID stands in for the local group so the test does not need to create accounts; resolution is
	// covered separately.
	sid, err := windows.StringToSid("S-1-5-32-545")
	testassert.NoErr(t, err)
	impl := dir.impl.(*windowsTempDir)
	testassert.NoErr(t, grantReadWin(impl.handle, impl.path, []*windows.SID{sid}, true, 0, new(int)))
	user := currentUserSID(t)
	// Windows may serialize a SID as an SDDL alias, such as LA for RID 500.
	expected, err := windows.SecurityDescriptorFromString("D:(A;;FA;;;" + user + ")")
	testassert.NoErr(t, err)
	fullControl := ";" + strings.TrimPrefix(expected.String(), "D:(A;;")
	for _, path := range []string{dir.Path, file, filepath.Join(dir.Path, "nested"), nestedFile} {
		sddl := daclString(t, path)
		testassert.True(t, strings.HasPrefix(sddl, "D:P"), "%s: DACL must stay protected: %s", path, sddl)
		testassert.Contains(t, sddl, ";BU)", "%s: read entry missing: %s", path, sddl)
		testassert.Contains(t, sddl, fullControl, "%s: user full control missing: %s", path, sddl)
	}
	testassert.Contains(t, daclString(t, dir.Path), "(A;OICI;0x1200a9;;;BU)", "directory entry must be inheritable read-execute")
	testassert.Contains(t, daclString(t, file), "(A;;0x1200a9;;;BU)", "file entry must be non-inheritable read-execute")
}

// When this machine has the codex sandbox group, resolution accepts it end to end.
func TestWindowsGrantLocalGroupReadCodexSandboxUsers(t *testing.T) {
	if _, _, _, err := windows.LookupSID("", "CodexSandboxUsers"); err != nil {
		t.Skip("CodexSandboxUsers is not present on this machine")
	}
	dir, err := CreatePrivateTempDir(t.TempDir(), "codex.")
	testassert.NoErr(t, err)
	defer dir.Close()
	testassert.NoErr(t, dir.GrantLocalGroupRead([]string{"CodexSandboxUsers"}))
	sid, _, _, _ := windows.LookupSID("", "CodexSandboxUsers")
	testassert.Contains(t, daclString(t, dir.Path), "(A;OICI;0x1200a9;;;"+sid.String()+")", "group entry missing")
}

func daclString(t *testing.T, path string) string {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(path, windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	testassert.NoErr(t, err)
	return sd.String()
}

func currentUserSID(t *testing.T) string {
	t.Helper()
	token := windows.GetCurrentProcessToken()
	user, err := token.GetTokenUser()
	testassert.NoErr(t, err)
	return user.User.Sid.String()
}

// ListDirectoryWithLinks reports a junction as a link beside a regular file
// and a subdirectory, while ListDirectory keeps refusing the same directory. A
// junction needs no privilege, so this part never skips.
func TestListDirectoryWithLinksReportsAJunction(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "dir")
	testassert.NoErr(t, os.Mkdir(dir, 0o700))
	testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "file"), []byte("file\n"), 0o600))
	testassert.NoErr(t, os.Mkdir(filepath.Join(dir, "sub"), 0o700))
	makeJunction(t, filepath.Join(dir, "junction"), t.TempDir())
	entries, err := ListDirectoryWithLinks(root, dir)
	testassert.NoErr(t, err, "listing")
	requireListedKinds(t, entries, map[string]Kind{
		"file":     KindFile,
		"sub":      KindDirectory,
		"junction": KindLink,
	})
	if _, err := ListDirectory(root, dir); !errors.Is(err, ErrUnsafe) {
		t.Fatalf("ListDirectory error = %v, want ErrUnsafe", err)
	}

	t.Run("file symlink", func(t *testing.T) {
		target := filepath.Join(t.TempDir(), "target.txt")
		testassert.NoErr(t, os.WriteFile(target, []byte("keep\n"), 0o600))
		// Creating a file symlink needs SeCreateSymbolicLinkPrivilege or
		// developer mode, which a test environment may lack.
		if err := os.Symlink(target, filepath.Join(dir, "file-link")); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		entries, err := ListDirectoryWithLinks(root, dir)
		testassert.NoErr(t, err, "listing")
		requireListedKinds(t, entries, map[string]Kind{
			"file":      KindFile,
			"sub":       KindDirectory,
			"junction":  KindLink,
			"file-link": KindLink,
		})
	})
}

func requireListedKinds(t *testing.T, entries []DirEntry, want map[string]Kind) {
	t.Helper()
	kinds := map[string]Kind{}
	for _, entry := range entries {
		kinds[entry.Name] = entry.Kind
	}
	testassert.Eq(t, len(kinds), len(want))
	for name, kind := range want {
		testassert.Eq(t, kinds[name], kind, "%s: kind %q, want %q (all: %v)", name, kinds[name], kind, entries)
	}
}

func TestIsSharingViolationMatchesOnlyTheShareModeConflict(t *testing.T) {
	violation := &pathError{Op: "open", Path: "x", Err: windows.ERROR_SHARING_VIOLATION}
	for name, err := range map[string]error{
		"errno":                      windows.ERROR_SHARING_VIOLATION,
		"path error":                 violation,
		"os path":                    &os.PathError{Op: "open", Path: "x", Err: windows.ERROR_SHARING_VIOLATION},
		"wrapped":                    fmt.Errorf("read: %w", violation),
		"joined":                     errors.Join(errors.New("other"), violation),
		"joined after another errno": errors.Join(windows.ERROR_ACCESS_DENIED, violation),
		"nt status":                  wrapNTStatus(windows.STATUS_SHARING_VIOLATION),
	} {
		testassert.CheckTrue(t, IsSharingViolation(err), "%s: want a sharing violation", name)
	}
	for name, err := range map[string]error{
		"nil":       nil,
		"plain":     errors.New("busy"),
		"access":    &pathError{Op: "open", Path: "x", Err: windows.ERROR_ACCESS_DENIED},
		"lock":      &pathError{Op: "open", Path: "x", Err: windows.ERROR_LOCK_VIOLATION},
		"missing":   &pathError{Op: "open", Path: "x", Err: windows.ERROR_FILE_NOT_FOUND},
		"not exist": os.ErrNotExist,
		"unsafe":    failClosed("open", "x", "reparse point is not allowed"),
	} {
		testassert.CheckFalse(t, IsSharingViolation(err), "%s: must not be a sharing violation", name)
	}
}

// wrapNTStatus maps st the way openRelative does for a failed NT open.
func wrapNTStatus(st windows.NTStatus) error {
	return mapNTError("open", "x", st)
}

func unixUmask(int) int { return 0 }

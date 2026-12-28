package process

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func packagedProfile(t *testing.T) string {
	t.Helper()
	previous := detectPackaged
	detectPackaged = func() bool { return true }
	t.Cleanup(func() { detectPackaged = previous })
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	return filepath.Join(home, ".local", "share", "kander", "agent-tmp")
}

func TestPackagedAgentFiles(t *testing.T) {
	root := packagedProfile(t)
	tmp := t.TempDir()
	t.Setenv("TMP", tmp)
	t.Setenv("TEMP", tmp)
	file, err := CreateTaskFile("message", "kander-chat-", func(name string) (string, error) { return name, nil })
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(file)
	if err != nil || string(data) != "message\n\n"+file || filepath.Dir(file) != root {
		t.Fatalf("%q: %q %v", file, data, err)
	}
	dir, err := CreateChildTempDir("kander-remote-probe-")
	if err != nil || filepath.Dir(dir) != root {
		t.Fatalf("%q: %v", dir, err)
	}
	if entries, err := os.ReadDir(tmp); err != nil || len(entries) != 0 {
		t.Fatalf("system temp: %v %v", entries, err)
	}
}

func TestPackagedAgentDirRejectsJunctionAndFile(t *testing.T) {
	root := packagedProfile(t)
	if err := os.MkdirAll(filepath.Dir(root), 0700); err != nil {
		t.Fatal(err)
	}
	target := t.TempDir()
	if out, err := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", root, target).CombinedOutput(); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	check := func() {
		t.Helper()
		if file, err := CreateTaskFile("private", "", nil); err == nil || file != "" {
			t.Fatalf("unexpected task file %q: %v", file, err)
		}
		if dir, err := CreateChildTempDir("kander-"); err == nil || dir != "" {
			t.Fatalf("unexpected directory %q: %v", dir, err)
		}
	}
	check()
	if entries, err := os.ReadDir(target); err != nil || len(entries) != 0 {
		t.Fatalf("junction target: %v %v", entries, err)
	}
	if err := os.Remove(root); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(root, nil, 0600); err != nil {
		t.Fatal(err)
	}
	check()
}

func TestUnpackagedAgentFilesUseSystemTemp(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMP", tmp)
	t.Setenv("TEMP", tmp)
	file, err := CreateTaskFile("message", "", nil)
	if err != nil || filepath.Dir(file) != tmp {
		t.Fatalf("%q: %v", file, err)
	}
	dir, err := CreateChildTempDir("kander-")
	if err != nil || filepath.Dir(dir) != tmp {
		t.Fatalf("%q: %v", dir, err)
	}
}

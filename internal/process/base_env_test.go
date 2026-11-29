package process

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"testing"
)

func withBaseEnvironment(t *testing.T, env []string) {
	t.Helper()
	SetBaseEnvironment(env)
	t.Cleanup(func() { SetBaseEnvironment(nil) })
}

func TestUnsetProviderIsTheProcessEnvironment(t *testing.T) {
	SetBaseEnvironment(nil)
	t.Setenv("KANDER_BASE_ENV_TEST", "process")
	if got, want := Environ(), os.Environ(); !slices.Equal(got, want) {
		t.Fatalf("Environ differs from os.Environ")
	}
	for _, name := range []string{"KANDER_BASE_ENV_TEST", "PATH", "KANDER_BASE_ENV_UNSET"} {
		if got, want := Getenv(name), os.Getenv(name); got != want {
			t.Errorf("Getenv(%s) = %q, want %q", name, got, want)
		}
	}
	for _, name := range []string{"go", "kander-no-such-program"} {
		got, err := LookPath(name)
		want, wantErr := exec.LookPath(name)
		if got != want || (err == nil) != (wantErr == nil) {
			t.Errorf("LookPath(%s) = %q, %v; exec.LookPath = %q, %v", name, got, err, want, wantErr)
		}
	}
}

func TestProviderReplacesEnvironAndLookup(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the program is a POSIX script")
	}
	dir := t.TempDir()
	program := filepath.Join(dir, "kander-provider-probe")
	if err := os.WriteFile(program, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	env := []string{"PATH=" + dir, "ANDROID_HOME=/x"}
	withBaseEnvironment(t, env)
	if got := Environ(); !slices.Equal(got, env) {
		t.Fatalf("Environ = %v", got)
	}
	// The copy handed out is the caller's own.
	Environ()[0] = "PATH=/changed"
	if got := Getenv("PATH"); got != dir {
		t.Fatalf("PATH = %q", got)
	}
	if got := Getenv("ANDROID_HOME"); got != "/x" {
		t.Fatalf("ANDROID_HOME = %q", got)
	}
	if found, err := LookPath("kander-provider-probe"); err != nil || found != program {
		t.Fatalf("LookPath = %q, %v", found, err)
	}
	if _, err := LookPath("go"); !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("go outside the base PATH: %v", err)
	}
}

func TestProviderWindowsNamesIgnoreCase(t *testing.T) {
	envNamesFoldCase = true
	t.Cleanup(func() { envNamesFoldCase = runtime.GOOS == "windows" })
	withBaseEnvironment(t, []string{`Path=C:\bin;C:\tools`, "Other=1"})
	if got := Getenv("PATH"); got != `C:\bin;C:\tools` {
		t.Fatalf("Getenv(PATH) = %q", got)
	}
	if got := Getenv("OTHER"); got != "1" {
		t.Fatalf("Getenv(OTHER) = %q", got)
	}
}

// Every Environ call sees one of the two complete environments while they are replaced.
func TestProviderReplacementIsAtomic(t *testing.T) {
	old := []string{"A=old", "B=old", "C=old"}
	next := []string{"A=new", "B=new", "C=new", "D=new"}
	withBaseEnvironment(t, old)
	stop := make(chan struct{})
	var writer sync.WaitGroup
	writer.Go(func() {
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			if i%2 == 0 {
				SetBaseEnvironment(next)
			} else {
				SetBaseEnvironment(old)
			}
		}
	})
	var readers sync.WaitGroup
	for range 4 {
		readers.Go(func() {
			for range 2000 {
				if got := Environ(); !slices.Equal(got, old) && !slices.Equal(got, next) {
					t.Errorf("mixed environment %v", got)
					return
				}
			}
		})
	}
	readers.Wait()
	close(stop)
	writer.Wait()
}

// A LookPath that finds nothing calls the registered callback with the name before it returns;
// a found program and a removed callback call nothing, and a stale unregister keeps a newer one.
func TestLookPathMissCallsTheRegisteredCallback(t *testing.T) {
	withBaseEnvironment(t, []string{"PATH=" + t.TempDir()})
	var missed []string
	unregister := OnLookPathMiss(func(name string) { missed = append(missed, name) })
	if _, err := LookPath("kander-miss-probe"); !errors.Is(err, exec.ErrNotFound) {
		t.Fatalf("LookPath = %v", err)
	}
	if len(missed) != 1 || missed[0] != "kander-miss-probe" {
		t.Fatalf("missed %v", missed)
	}
	var newer []string
	unregisterNewer := OnLookPathMiss(func(name string) { newer = append(newer, name) })
	unregister()
	_, _ = LookPath("kander-miss-probe")
	if len(missed) != 1 || len(newer) != 1 {
		t.Fatalf("a stale unregister removed the newer callback: %v %v", missed, newer)
	}
	unregisterNewer()
	_, _ = LookPath("kander-miss-probe")
	if len(newer) != 1 {
		t.Fatalf("a removed callback was called: %v", newer)
	}
}

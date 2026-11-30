package cli_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/cli"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/servicecmd"
	"github.com/dualface/kander/v2/internal/svcinstall"
	"github.com/dualface/kander/v2/internal/version"
)

type installServiceFixture struct {
	entry, home, units string
	calls              [][]string
	available          bool
}

func newInstallServiceFixture(t *testing.T) *installServiceFixture {
	t.Helper()
	install.RestoreHostInstallPolicyForTest(t)
	install.SetBrewKanderForTest(t, install.BrewKander{}, false)
	entry, home := isolateInstallCLI(t)
	f := &installServiceFixture{entry: entry, home: home, units: t.TempDir(), available: true}
	svcinstall.UseForTest(t, svcinstall.TestPlatform{GOOS: "linux", Dir: f.units, User: "test",
		Run: func(_ context.Context, program string, args ...string) ([]byte, error) {
			f.calls = append(f.calls, append([]string{program}, args...))
			if slices.Contains(args, "show-environment") && !f.available {
				return nil, errors.New("no test service manager")
			}
			if slices.Contains(args, "show") {
				return []byte("LoadState=loaded\nActiveState=inactive\n"), nil
			}
			if program == "loginctl" {
				return []byte("Linger=yes\n"), nil
			}
			return nil, nil
		}})
	servicecmd.SetReadyTimeoutForTest(t, 100*time.Millisecond)
	return f
}

func (f *installServiceFixture) doctor(t *testing.T, opts cli.InstallOptions) string {
	t.Helper()
	root, err := cli.NewRoot(cli.Options{Install: opts})
	if err != nil {
		t.Fatal(err)
	}
	_, stdout, stderr := commandtest.Capture(func() int {
		return cli.Execute(root, []string{"embedded-kander", "doctor", "--json"})
	})
	var result struct {
		Lines []struct{ Message string } `json:"lines"`
	}
	if err := json.Unmarshal([]byte(stdout), &result); err != nil || stderr != "" {
		t.Fatalf("doctor output=%s stderr=%s error=%v", stdout, stderr, err)
	}
	var messages []string
	for _, line := range result.Lines {
		messages = append(messages, line.Message)
	}
	return strings.Join(messages, "\n")
}

func (f *installServiceFixture) writes() []string {
	var out []string
	for _, call := range f.calls {
		for _, verb := range []string{"daemon-reload", "enable", "start", "stop", "restart", "disable"} {
			if slices.Contains(call, verb) {
				out = append(out, strings.Join(call, " "))
				break
			}
		}
	}
	return out
}

func TestEmbeddedDoctorServiceControls(t *testing.T) {
	for _, tc := range []struct {
		name               string
		noServer, noWorker bool
	}{
		{"both disabled", true, true},
		{"only server disabled", true, false},
		{"only worker disabled", false, true},
		{"standard behavior", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newInstallServiceFixture(t)
			if !tc.noServer || !tc.noWorker {
				writeInstallFile(t, f.entry, []byte("copy"))
			}
			if !tc.noServer {
				listener, err := net.Listen("tcp", "127.0.0.1:0")
				if err != nil {
					t.Fatal(err)
				}
				address := "http://" + listener.Addr().String()
				if err := listener.Close(); err != nil {
					t.Fatal(err)
				}
				cfg := config.DefaultConfig()
				cfg.Language, cfg.Server.URL = "en", address
				if _, err := config.Save(cfg); err != nil {
					t.Fatal(err)
				}
			}
			f.doctor(t, cli.InstallOptions{NoServer: tc.noServer, NoWorkerService: tc.noWorker})
			writes := f.writes()
			if (!tc.noServer || !tc.noWorker) && !slices.Contains(writes, "systemctl --user daemon-reload") {
				t.Fatalf("missing service registration: %v", writes)
			}
			for _, check := range []struct {
				kind     string
				disabled bool
			}{{"server", tc.noServer}, {"worker", tc.noWorker}} {
				unit := "kander-" + check.kind + ".service"
				for _, call := range writes {
					if check.disabled && strings.Contains(call, unit) {
						t.Fatalf("disabled service operation: %s", call)
					}
				}
				for _, verb := range []string{"enable", "start"} {
					want := "systemctl --user " + verb + " " + unit
					if slices.Contains(writes, want) == check.disabled {
						t.Fatalf("disabled=%v expected command %s: %v", check.disabled, want, writes)
					}
				}
				_, err := os.Stat(filepath.Join(f.units, unit))
				if check.disabled && !os.IsNotExist(err) || !check.disabled && err != nil {
					t.Fatalf("definition %s: %v", unit, err)
				}
			}
			if tc.noServer && tc.noWorker {
				if len(writes) != 0 {
					t.Fatalf("unexpected service writes: %v", writes)
				}
				entries, err := os.ReadDir(f.units)
				if err != nil || len(entries) != 0 {
					t.Fatalf("units=%v %v", entries, err)
				}
				record, err := remote.ReadHostRecord(filepath.Join(f.home, "client"))
				if err != nil || record.InstalledVersion != version.String() {
					t.Fatalf("installation not completed: %+v %v", record, err)
				}
			}
		})
	}
}

func TestEmbeddedDoctorReportsBackgroundWorkerOnce(t *testing.T) {
	for _, available := range []bool{false, true} {
		t.Run(fmt.Sprint(available), func(t *testing.T) {
			f := newInstallServiceFixture(t)
			f.available = available
			output := f.doctor(t, cli.InstallOptions{NoServer: true, NoWorkerService: true})
			if count := strings.Count(output, config.Text("menu.background_worker_not_running")); count != 1 {
				t.Fatalf("background worker reported %d times:\n%s", count, output)
			}
		})
	}
}

func TestEmbeddedDoctorKeepsExistingDisabledServices(t *testing.T) {
	f := newInstallServiceFixture(t)
	writeInstallFile(t, f.entry, []byte("current copy"))
	oldEntry := filepath.Join(f.home, "old-kander")
	writeInstallFile(t, oldEntry, []byte("previous copy"))
	before := map[string][]byte{}
	for _, kind := range svcinstall.Kinds {
		s := svcinstall.Spec{Kind: kind, Executable: oldEntry, ClientHome: filepath.Join(f.home, "client"),
			WorkDir: f.home, LogPath: filepath.Join(f.home, string(kind)+".log"), Args: []string{string(kind)}}
		prepared, err := svcinstall.Prepare(t.Context(), s)
		if err != nil {
			t.Fatal(err)
		}
		if err := prepared.Write(t.Context()); err != nil {
			t.Fatal(err)
		}
		data, err := os.ReadFile(prepared.Location)
		if err != nil {
			t.Fatal(err)
		}
		before[prepared.Location] = data
	}
	f.calls = nil
	output := f.doctor(t, cli.InstallOptions{NoServer: true, NoWorkerService: true})
	if len(f.writes()) != 0 {
		t.Fatalf("disabled service writes: %v", f.writes())
	}
	for path, data := range before {
		after, err := os.ReadFile(path)
		if err != nil || string(after) != string(data) {
			t.Fatalf("definition changed: %s %v", path, err)
		}
	}
	for _, kind := range svcinstall.Kinds {
		message := config.Text("setup.service_unmanaged", kind)
		if strings.Count(output, message) != 1 || !strings.Contains(output, "kander service uninstall "+string(kind)) {
			t.Fatalf("missing unmanaged service %s:\n%s", kind, output)
		}
	}
	if strings.Count(output, config.Text("setup.service_unmanaged_entry", oldEntry, f.entry)) != 2 ||
		!strings.Contains(output, config.Text("setup.worker_unmanaged_start")) {
		t.Fatalf("missing executable or worker guidance:\n%s", output)
	}
}

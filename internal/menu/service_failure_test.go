package menu

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/servicecmd"
	"github.com/dualface/kander/v2/internal/svcinstall"
)

func TestDoctorReportsEachServiceFailureOnce(t *testing.T) {
	newSetupEnv(t)
	stubServices(t, &fakeServices{})
	installService = func(_ context.Context, k svcinstall.Kind, _ servicecmd.ServerOptions) (servicecmd.InstallResult, error) {
		return servicecmd.InstallResult{Location: "kander-" + string(k), Changed: k == svcinstall.KindWorker}, errors.New("failure-" + string(k))
	}
	var steps SetupResult
	lines := CaptureReport(func() {
		doctorChecks(doctorRun{Source: SetupInstall, Server: ServerChoice{Mode: ServerModeLocal, Listen: "127.0.0.1:7878"}}, &steps)
	})
	if steps.Completed || len(steps.Failures) != 2 {
		t.Fatalf("failures: %v", steps.Failures)
	}
	for _, k := range svcinstall.Kinds {
		count := 0
		for _, l := range lines {
			if l.Level == LevelError && strings.Contains(l.Text, "failure-"+string(k)) {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("%s reported %d times", k, count)
		}
	}
	if _, ok := findRecord(steps.Files, "kander-server"); ok {
		t.Fatal("reported an unwritten task")
	}
	requireRecord(t, steps.Files, "kander-worker", FileCreate)
}

func TestServiceFailureKeepsExistingDefinitionAndStopContext(t *testing.T) {
	newSetupEnv(t)
	k := svcinstall.KindWorker
	stubServices(t, &fakeServices{defined: map[svcinstall.Kind]bool{k: true}})
	var steps SetupResult
	installService = func(context.Context, svcinstall.Kind, servicecmd.ServerOptions) (servicecmd.InstallResult, error) {
		return servicecmd.InstallResult{Location: "existing"}, errors.New("not ready")
	}
	setupService(t.Context(), k, servicecmd.ServerOptions{}, "", &steps)
	requireRecord(t, steps.Files, "existing", FileKeep)
	readWorkerProcess = func() processVersion { return processVersion{Running: true, Version: "1.0.0"} }
	stopWorkerProcess = func(context.Context) error { return errors.New("stop denied") }
	out := setupService(t.Context(), k, servicecmd.ServerOptions{}, "", &steps)
	if out.Err == nil || out.Err.Error() == "stop denied" || !strings.Contains(out.Err.Error(), "stop denied") {
		t.Fatalf("lost stop context: %v", out.Err)
	}
}

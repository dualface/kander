package remote

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestWorkerStatusMismatchTextSymlinkAndFallback(t *testing.T) {
	englishText(t)

	handoverText := func(recordExe, selfExe string) string {
		return config.Text("remote.worker_version_mismatch_handover", "v2.0.0", "v2.1.0", "42", recordExe, selfExe)
	}
	restartText := func(recordExe, selfExe string) string {
		return config.Text("remote.worker_version_mismatch_restart", "v2.0.0", "v2.1.0", "42", recordExe, selfExe, config.Text("remote.worker_stop_consequence"))
	}

	t.Run("symlink matches resolved target", func(t *testing.T) {
		dir := t.TempDir()
		cellar := filepath.Join(dir, "Cellar", "kander", "2.1.0", "bin", "kander")
		other := filepath.Join(dir, "Cellar", "kander", "2.2.0", "bin", "kander")
		link := filepath.Join(dir, "bin", "kander")
		for _, p := range []string{cellar, other} {
			testassert.NoErr(t, os.MkdirAll(filepath.Dir(p), 0o755))
			testassert.NoErr(t, os.WriteFile(p, []byte("kander"), 0o755))
		}
		testassert.NoErr(t, os.MkdirAll(filepath.Dir(link), 0o755))
		if err := os.Symlink(cellar, link); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}

		status := WorkerStatus{
			Run:         WorkerRunning,
			RecordState: WorkerRecordRecorded,
			Record:      WorkerRecord{Version: "v2.0.0", PID: 42, Executable: link, Handover: true},
		}
		testassert.Eq(t, status.MismatchText("v2.1.0", cellar), handoverText(link, cellar), "link record vs resolved self")

		status.Record.Executable = cellar
		testassert.Eq(t, status.MismatchText("v2.1.0", link), handoverText(cellar, link), "resolved record vs link self")

		status.Record.Executable = link
		status.Record.Handover = false
		testassert.Eq(t, status.MismatchText("v2.1.0", cellar), restartText(link, cellar), "handover disabled")

		status.Record.Handover = true
		testassert.Eq(t, status.MismatchText("v2.1.0", other), restartText(link, other), "different physical target")
	})

	t.Run("missing files fall back to cleaned path comparison", func(t *testing.T) {
		dir := t.TempDir()
		unclean := filepath.Join(dir, "missing", "sub", "..", "kander")
		clean := filepath.Join(dir, "missing", "kander")
		other := filepath.Join(dir, "missing-other", "kander")

		status := WorkerStatus{
			Run:         WorkerRunning,
			RecordState: WorkerRecordRecorded,
			Record:      WorkerRecord{Version: "v2.0.0", PID: 42, Executable: unclean, Handover: true},
		}
		testassert.Eq(t, status.MismatchText("v2.1.0", clean), handoverText(unclean, clean), "equivalent missing paths")
		testassert.Eq(t, status.MismatchText("v2.1.0", other), restartText(unclean, other), "distinct missing paths")
	})
}

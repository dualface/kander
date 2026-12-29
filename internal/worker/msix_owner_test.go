package worker

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestRunWorkerRecordsMSIXOwnerFromEnvironment(t *testing.T) {
	cases := []struct {
		name        string
		managedEnv  string
		ownerEnv    string
		wantManaged bool
		wantOwner   string
	}{
		{
			name:        "managed writes KANDER_MSIX_OWNER to worker.json",
			managedEnv:  "1",
			ownerEnv:    "Kander.LocalTest_wrkowner",
			wantManaged: true,
			wantOwner:   "Kander.LocalTest_wrkowner",
		},
		{
			name:        "unmanaged empty env ignores inherited KANDER_MSIX_OWNER",
			managedEnv:  "",
			ownerEnv:    "Kander.LocalTest_leaked",
			wantManaged: false,
			wantOwner:   "",
		},
		{
			name:        "unmanaged zero env ignores inherited KANDER_MSIX_OWNER",
			managedEnv:  "0",
			ownerEnv:    "Kander.LocalTest_leaked",
			wantManaged: false,
			wantOwner:   "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			writeWorkerConfig(t, func(map[string]any) {})
			stubPlatformResolver(t)
			savedWatcher := platformWatcher
			platformWatcher = func() EnvironmentWatcher { return nil }
			t.Cleanup(func() { platformWatcher = savedWatcher })

			t.Setenv(process.EnvManaged, tc.managedEnv)
			t.Setenv(process.EnvMSIXOwner, tc.ownerEnv)

			home := filepath.Join(t.TempDir(), "client")
			var log syncBuffer
			ctx, stop := context.WithCancel(t.Context())
			defer stop()

			status := make(chan int, 1)
			go func() { status <- runWorker(ctx, home, &log) }()

			var rec remote.WorkerRecord
			deadline := time.Now().Add(10 * time.Second)
			for {
				r, state, err := remote.ReadWorkerRecord(home)
				if err == nil && state == remote.WorkerRecordRecorded {
					rec = r
					break
				}
				select {
				case code := <-status:
					t.Fatalf("runWorker exited before writing worker.json: code=%d log=%s", code, log.String())
				default:
				}
				if time.Now().After(deadline) {
					stop()
					t.Fatalf("timed out waiting for worker.json: log=%s", log.String())
				}
				time.Sleep(10 * time.Millisecond)
			}

			testassert.Eq(t, rec.PID, os.Getpid())
			testassert.Eq(t, rec.Managed, tc.wantManaged)
			testassert.Eq(t, rec.MSIXOwner, tc.wantOwner)

			rawBytes, err := os.ReadFile(filepath.Join(home, "worker.json"))
			testassert.NoErr(t, err)
			var raw map[string]any
			testassert.NoErr(t, json.Unmarshal(rawBytes, &raw))
			if tc.wantOwner == "" {
				_, hasKey := raw["msix_owner"]
				testassert.False(t, hasKey, "unmanaged worker.json must not persist msix_owner: %s", string(rawBytes))
			} else {
				val, ok := raw["msix_owner"].(string)
				testassert.True(t, ok, "worker.json msix_owner must be string: %s", string(rawBytes))
				testassert.Eq(t, val, tc.wantOwner)
			}

			stop()
			select {
			case code := <-status:
				testassert.Eq(t, code, 0, "runWorker exit=%d log=%s", code, log.String())
			case <-time.After(10 * time.Second):
				t.Fatal("timed out waiting for runWorker shutdown")
			}
		})
	}
}

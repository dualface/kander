package server

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestRunForegroundRecordsMSIXOwnerFromEnvironment(t *testing.T) {
	cases := []struct {
		name        string
		managedEnv  string
		ownerEnv    string
		wantManaged bool
		wantOwner   string
	}{
		{
			name:        "managed writes KANDER_MSIX_OWNER to server-listen.json",
			managedEnv:  "1",
			ownerEnv:    "Kander.LocalTest_srvowner",
			wantManaged: true,
			wantOwner:   "Kander.LocalTest_srvowner",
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
			t.Setenv(process.EnvManaged, tc.managedEnv)
			t.Setenv(process.EnvMSIXOwner, tc.ownerEnv)

			dir := FastTempDir(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			ready := make(chan string, 1)
			done := make(chan error, 1)
			go func() {
				done <- RunForeground(ctx, Options{
					DataDir: dir,
					Version: "test",
					Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
					Ready:   func(listen string) { ready <- listen },
				}, "127.0.0.1:0")
			}()

			var listen string
			select {
			case listen = <-ready:
			case err := <-done:
				t.Fatalf("RunForeground exited before ready: %v", err)
			case <-time.After(10 * time.Second):
				cancel()
				t.Fatal("timed out waiting for RunForeground ready")
			}

			rec, found, err := servicectl.ReadListenRecord(dir)
			testassert.NoErr(t, err)
			testassert.True(t, found, "server-listen.json must be written by RunForeground")
			testassert.Eq(t, rec.Listen, listen)
			testassert.Eq(t, rec.PID, os.Getpid())
			testassert.Eq(t, rec.Managed, tc.wantManaged)
			testassert.Eq(t, rec.MSIXOwner, tc.wantOwner)

			rawBytes, err := os.ReadFile(filepath.Join(dir, servicectl.ListenRecordName))
			testassert.NoErr(t, err)
			var raw map[string]any
			testassert.NoErr(t, json.Unmarshal(rawBytes, &raw))
			if tc.wantOwner == "" {
				_, hasKey := raw["msix_owner"]
				testassert.False(t, hasKey, "unmanaged server-listen.json must not persist msix_owner: %s", string(rawBytes))
			} else {
				val, ok := raw["msix_owner"].(string)
				testassert.True(t, ok, "server-listen.json msix_owner must be string: %s", string(rawBytes))
				testassert.Eq(t, val, tc.wantOwner)
			}

			cancel()
			select {
			case err := <-done:
				testassert.NoErr(t, err)
			case <-time.After(10 * time.Second):
				t.Fatal("timed out waiting for RunForeground shutdown")
			}
			testassert.False(t, fileExists(filepath.Join(dir, servicectl.ListenRecordName)), "RunForeground must remove server-listen.json on exit")
		})
	}
}

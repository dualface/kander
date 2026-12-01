package config

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"
)

func TestRemovePolicyCacheLockAndOwnership(t *testing.T) {
	home := t.TempDir()
	server := "http://retired.invalid"
	project := "p-forget"
	if _, err := StorePolicy(home, server, project, PolicySnapshot{}); err != nil {
		t.Fatal(err)
	}
	files, err := ListPolicyCacheFiles(home)
	if err != nil || len(files) != 1 || files[0].Origin != server {
		t.Fatalf("%+v %v", files, err)
	}
	lock, err := BeginPolicyRefresh(t.Context(), home, server, project)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	err = RemovePolicyCache(ctx, home, server, project)
	cancel()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("lock timeout: %v", err)
	}
	lock.End()
	path := PolicyCachePath(home, server, project)
	if _, err := os.Stat(path); err != nil {
		t.Fatal("locked cache deleted")
	}
	if err := RemovePolicyCache(t.Context(), home, server, project); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("cache remains")
	}
	if _, err := os.Stat(path + ".lock"); err != nil {
		t.Fatal("lock deleted")
	}
	// A record with a mismatched owner under this key is retained.
	if err := os.WriteFile(path, []byte(`{"schema":1,"origin":"http://other.invalid","project_id":"p-forget","revision":0}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := RemovePolicyCache(t.Context(), home, server, project); err == nil {
		t.Fatal("foreign cache removed")
	}
}

package remote

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/api"
)

func TestGCLocalEvidenceSkipsTrackingRefs(t *testing.T) {
	f := newGCFixture(t)
	// Change only the fixture binding before its first transport is selected.
	if err := os.WriteFile(filepath.Join(f.s.Home, "client-id"), []byte(f.s.Client.ClientID()+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	binding, err := ResolveRepositoryBinding(t.Context(), f.s.Home, f.repo, true)
	if err != nil {
		t.Fatal(err)
	}
	f.s.Info.Remote = binding.Local
	gcGit(t, f.repo, "remote", "remove", "origin")
	f.card(gcTask, "done")
	ref := api.DeliveryRef(f.s.Info.ID, gcTask, 1, f.base)
	physical := localPhysicalRef(ref)
	gcGit(t, f.repo, "update-ref", physical, f.base)
	tracking := evidenceTracking(f.s.Info.ID) + gcTask + "/g1/" + f.base
	gcGit(t, f.repo, "update-ref", tracking, f.base)
	f.svc.taskScopes[gcTask] = api.EvidenceCleanup{Ready: true, Tasks: []string{gcTask}}
	if plan := f.run(true); plan.EvidenceRefs.Count != 1 || plan.TrackingRefs.Count != 0 {
		t.Fatalf("plan %+v", plan)
	}
	result := f.run(false)
	if result.Incomplete() || result.EvidenceRefs.Count != 1 || result.TrackingRefs.Count != 0 {
		t.Fatalf("result %+v", result)
	}
	if refs := gcGit(t, f.repo, "for-each-ref", "--format=%(refname)", localEvidencePrefix); refs != "" {
		t.Fatal(refs)
	}
	if refs := gcGit(t, f.repo, "for-each-ref", "--format=%(refname)", tracking); refs != tracking {
		t.Fatalf("local GC changed tracking refs: %s", refs)
	}
}

func TestGCLocalTerminatedEvidence(t *testing.T) {
	f := newGCFixture(t)
	if err := os.WriteFile(filepath.Join(f.s.Home, "client-id"), []byte(f.s.Client.ClientID()+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	binding, err := ResolveRepositoryBinding(t.Context(), f.s.Home, f.repo, true)
	if err != nil {
		t.Fatal(err)
	}
	f.s.Info.Remote = binding.Local
	gcGit(t, f.repo, "remote", "remove", "origin")
	f.card(gcTask, "trash")
	f.svc.taskScopes[gcTask] = api.EvidenceCleanup{Ready: true, Terminated: []string{gcTask}}
	ref := localPhysicalRef(api.DeliveryRef(f.s.Info.ID, gcTask, 1, f.base))
	gcGit(t, f.repo, "update-ref", ref, f.base)
	if got := f.run(true); got.EvidenceRefs.Count != 1 {
		t.Fatalf("plan %+v", got)
	}
	if got := f.run(false); got.EvidenceRefs.Count != 1 || got.Incomplete() {
		t.Fatalf("result %+v", got)
	}
	if got := gcGit(t, f.repo, "for-each-ref", "--format=%(refname)", ref); got != "" {
		t.Fatal(got)
	}
}

func TestGCLocalUnsafeOriginEvidence(t *testing.T) {
	f := newGCFixture(t)
	if err := os.WriteFile(filepath.Join(f.s.Home, "client-id"), []byte(f.s.Client.ClientID()+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	binding, err := ResolveRepositoryBinding(t.Context(), f.s.Home, f.repo, true)
	if err != nil {
		t.Fatal(err)
	}
	f.s.Info.Remote = binding.Local
	gcGit(t, f.repo, "remote", "set-url", "origin", "https://kander-secret-user:kander-secret-token@example.invalid/x.git")
	f.card(gcTask, "trash")
	f.svc.taskScopes[gcTask] = api.EvidenceCleanup{Ready: true, Terminated: []string{gcTask}}
	ref := localPhysicalRef(api.DeliveryRef(f.s.Info.ID, gcTask, 1, f.base))
	gcGit(t, f.repo, "update-ref", ref, f.base)
	if got := f.run(false); got.EvidenceRefs.Count != 1 || got.Incomplete() {
		t.Fatalf("result %+v", got)
	}
	if got := gcGit(t, f.repo, "for-each-ref", "--format=%(refname)", ref); got != "" {
		t.Fatal(got)
	}
}

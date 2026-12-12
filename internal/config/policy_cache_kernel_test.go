package config

import (
	"math"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/dualface/kander/v2/internal/statemachine/projectpolicy"
)

// TestPolicyCacheKernelRefinement verifies that PolicyCache.Behind and
// PolicyRefresh.Store match the formally proved projectpolicy CacheBehind and
// CacheStore transitions across all four PolicyCacheStatus values, including
// the Missing/Invalid rev=0 contrast and uint64 boundary revisions.
func TestPolicyCacheKernelRefinement(t *testing.T) {
	t.Run("Behind matches CacheBehind across all statuses and boundaries", func(t *testing.T) {
		type tc struct {
			name   string
			cache  PolicyCache
			epoch  string
			rev    uint64
			wantOK bool
		}
		cases := []tc{
			{"missing_rev0", PolicyCache{Status: PolicyCacheMissing}, "", 0, false},
			{"missing_rev1", PolicyCache{Status: PolicyCacheMissing}, "e1", 1, true},
			{"invalid_rev0", PolicyCache{Status: PolicyCacheInvalid}, "", 0, false},
			{"invalid_rev1", PolicyCache{Status: PolicyCacheInvalid}, "e1", 1, true},
			{"unset_same_rev0", PolicyCache{Status: PolicyCacheUnset}, "", 0, false},
			{"unset_to_set", PolicyCache{Status: PolicyCacheUnset}, "e1", 1, true},
			{"set_older_same_epoch", PolicyCache{Status: PolicyCacheSet, Snapshot: PolicySnapshot{Epoch: "e1", Revision: 5}}, "e1", 4, false},
			{"set_equal_same_epoch", PolicyCache{Status: PolicyCacheSet, Snapshot: PolicySnapshot{Epoch: "e1", Revision: 5}}, "e1", 5, false},
			{"set_newer_same_epoch", PolicyCache{Status: PolicyCacheSet, Snapshot: PolicySnapshot{Epoch: "e1", Revision: 5}}, "e1", 6, true},
			{"set_diff_epoch_smaller", PolicyCache{Status: PolicyCacheSet, Snapshot: PolicySnapshot{Epoch: "e1", Revision: 5}}, "e2", 1, true},
			{"set_diff_epoch_unset", PolicyCache{Status: PolicyCacheSet, Snapshot: PolicySnapshot{Epoch: "e1", Revision: 5}}, "", 0, true},
			{"set_max_uint64_equal", PolicyCache{Status: PolicyCacheSet, Snapshot: PolicySnapshot{Epoch: "e1", Revision: math.MaxUint64}}, "e1", math.MaxUint64, false},
			{"set_max_uint64_newer", PolicyCache{Status: PolicyCacheSet, Snapshot: PolicySnapshot{Epoch: "e1", Revision: math.MaxUint64 - 1}}, "e1", math.MaxUint64, true},
		}
		for _, c := range cases {
			t.Run(c.name, func(t *testing.T) {
				got := c.cache.Behind(c.epoch, c.rev)
				_, kernelOK := projectpolicy.Step(
					projectpolicy.Initial(projectpolicy.Params{}),
					projectpolicy.CacheBehind{
						Status:          kernelCacheStatus(c.cache.Status),
						SameEpoch:       c.epoch == c.cache.Snapshot.Epoch,
						NextRevGtBase:   c.rev > c.cache.Snapshot.Revision,
						NextRevPositive: c.rev > 0,
					},
					projectpolicy.Params{},
				)
				if got != c.wantOK || got != kernelOK {
					t.Fatalf("Behind=%v kernel=%v want=%v", got, kernelOK, c.wantOK)
				}
			})
		}
	})

	t.Run("Store matches CacheStore including Missing/Invalid rev=0 writes and monotonicity", func(t *testing.T) {
		home := t.TempDir()
		const (
			serverURL = "http://127.0.0.1:18080"
			projectID = "p-cache-kernel"
		)
		validValues := []byte(`{"git":{"branch_mode":"main-only"},"review_stages":{"large":{"PMQA":"required","Security":"auto"},"small":{"PMQA":"auto","Security":"skip"}},"agent_language":"zh-CN","issue":{"result_on_done":"ask"}}`)

		checkStore := func(t *testing.T, snap PolicySnapshot, wantWrite bool) {
			t.Helper()
			before := ReadPolicyCache(home, serverURL, projectID)
			_, kernelOK := projectpolicy.Step(
				projectpolicy.Initial(projectpolicy.Params{}),
				projectpolicy.CacheStore{
					Status:        kernelCacheStatus(before.Status),
					SameEpoch:     snap.Epoch == before.Snapshot.Epoch,
					NextRevGtBase: snap.Revision > before.Snapshot.Revision,
				},
				projectpolicy.Params{},
			)
			wrote, err := StorePolicy(home, serverURL, projectID, snap)
			if err != nil {
				t.Fatalf("StorePolicy(%+v): %v", snap, err)
			}
			if wrote != wantWrite || wrote != kernelOK {
				t.Fatalf("status=%v snap=%+v: wrote=%v kernel=%v want=%v", before.Status, snap, wrote, kernelOK, wantWrite)
			}
		}

		// Missing + rev=0: CacheStore writes the unset record (unlike CacheBehind which returns false).
		checkStore(t, PolicySnapshot{Revision: 0}, true)
		if cur := ReadPolicyCache(home, serverURL, projectID); cur.Status != PolicyCacheUnset {
			t.Fatalf("after missing->unset write, status=%v", cur.Status)
		}
		// Unset + rev=0 again: skipped.
		checkStore(t, PolicySnapshot{Revision: 0}, false)

		// Corrupt cache -> Invalid + rev=0: CacheStore replaces invalid cache.
		cachePath := PolicyCachePath(home, serverURL, projectID)
		if err := os.WriteFile(cachePath, []byte("{corrupt"), 0o600); err != nil {
			t.Fatal(err)
		}
		if cur := ReadPolicyCache(home, serverURL, projectID); cur.Status != PolicyCacheInvalid {
			t.Fatalf("expected PolicyCacheInvalid, got %v", cur.Status)
		}
		checkStore(t, PolicySnapshot{Revision: 0}, true)

		// Advance to high uint64 revision and verify monotonicity.
		const highRev uint64 = (uint64(1) << 33) + 10
		checkStore(t, PolicySnapshot{Epoch: "e1", Revision: highRev, Values: validValues}, true)
		checkStore(t, PolicySnapshot{Epoch: "e1", Revision: highRev, Values: validValues}, false)
		checkStore(t, PolicySnapshot{Epoch: "e1", Revision: highRev - 1, Values: validValues}, false)
		checkStore(t, PolicySnapshot{Epoch: "e1", Revision: math.MaxUint64, Values: validValues}, true)
		checkStore(t, PolicySnapshot{Epoch: "e1", Revision: math.MaxUint64, Values: validValues}, false)

		// Different epoch (even smaller rev) replaces; rev=0 replaces set with unset.
		checkStore(t, PolicySnapshot{Epoch: "e2", Revision: 1, Values: validValues}, true)
		checkStore(t, PolicySnapshot{Revision: 0}, true)
		if cur := ReadPolicyCache(home, serverURL, projectID); cur.Status != PolicyCacheUnset {
			t.Fatalf("expected PolicyCacheUnset after clear, got %v", cur.Status)
		}
		if _, err := os.Stat(filepath.Dir(cachePath)); err != nil {
			t.Fatal(err)
		}
	})
}

func TestRememberServerPolicySerializesRevisionChecks(t *testing.T) {
	home := t.TempDir()
	const url, project = "http://127.0.0.1", "p-1"
	remember := func(epoch string, rev uint64) {
		RememberServerPolicy(home, url, project, PolicySnapshot{Epoch: epoch, Revision: rev})
	}
	var wg sync.WaitGroup
	for rev := range uint64(64) {
		wg.Go(func() { remember("first", rev+1) })
	}
	wg.Wait()
	remember("first", 1)
	if got, ok := rememberedPolicy(home, url, project); !ok || got.Revision != 64 {
		t.Fatalf("stale answer replaced the newest revision: %+v", got)
	}
	remember("next", 1)
	if got, ok := rememberedPolicy(home, url, project); !ok || got.Epoch != "next" || got.Revision != 1 {
		t.Fatalf("reimported policy was ignored: %+v", got)
	}
}

package boardtest

import (
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func TestBoardtestStoreCleanupReleasesHandles(t *testing.T) {
	t.Run("unbound_operations_do_not_retain_cache", func(t *testing.T) {
		root := t.TempDir()
		key := filepath.Clean(root)
		testassert.NoErr(t, InitStorage(root))
		_, err := NewTask(root, "chore", "unbound", "Unbound task", "en", false)
		testassert.NoErr(t, err)

		storeMu.Lock()
		_, cached := storeCache[key]
		_, bound := boundRoots[key]
		storeMu.Unlock()
		testassert.False(t, cached, "unbound root must not stay cached in storeCache")
		testassert.False(t, bound, "unbound root must not stay in boundRoots")
	})

	t.Run("bound_cleanup_caches_then_closes_before_tempdir_removal", func(t *testing.T) {
		var key string
		t.Run("inner", func(t *testing.T) {
			root := t.TempDir()
			key = filepath.Clean(root)
			BindCleanup(t, root)
			testassert.NoErr(t, InitStorage(root))
			_, err := NewTask(root, "chore", "bound", "Bound task", "en", false)
			testassert.NoErr(t, err)

			storeMu.Lock()
			cached := storeCache[key]
			refs := boundRoots[key]
			storeMu.Unlock()
			testassert.True(t, cached != nil, "bound root must reuse cached store during test")
			testassert.Eq(t, refs, 1)
		})

		storeMu.Lock()
		_, cached := storeCache[key]
		_, bound := boundRoots[key]
		storeMu.Unlock()
		testassert.False(t, cached, "bound root must be closed and removed after test cleanup")
		testassert.False(t, bound, "bound root refcount must be removed after test cleanup")
	})
}

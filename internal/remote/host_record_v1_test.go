package remote

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func TestHostRecordV1MigrationGuidedAtRoundTrip(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, HostRecordName)

	legacyJSON := `{
  "schema": 1,
  "version": "2.0.0",
  "installed_version": "2.0.0",
  "projects": [],
  "future_extra_key": {"nested": true}
}`
	testassert.NoErr(t, os.WriteFile(path, []byte(legacyJSON), 0o600), "write legacy host.json")

	rec, err := ReadHostRecord(home)
	testassert.NoErr(t, err, "read legacy host.json without v1_migration_guided_at")
	testassert.Eq(t, rec.V1MigrationGuidedAt, "", "empty by default")

	data, err := json.Marshal(rec)
	testassert.NoErr(t, err, "marshal empty")
	testassert.False(t, strings.Contains(string(data), "v1_migration_guided_at"), "empty field must be omitted")
	testassert.True(t, strings.Contains(string(data), "future_extra_key"), "unknown key preserved")

	const guidedAt = "2026-12-23T18:30:00Z"
	err = UpdateHostRecord(home, func(r *HostRecord) error {
		r.V1MigrationGuidedAt = guidedAt
		return nil
	})
	testassert.NoErr(t, err, "update host record")

	raw, err := os.ReadFile(path)
	testassert.NoErr(t, err, "read updated raw")
	testassert.True(t, strings.Contains(string(raw), `"v1_migration_guided_at"`), "serialized field present")
	testassert.True(t, strings.Contains(string(raw), `"future_extra_key"`), "unknown key preserved after update")

	reloaded, err := ReadHostRecord(home)
	testassert.NoErr(t, err, "reload host record")
	testassert.Eq(t, reloaded.V1MigrationGuidedAt, guidedAt, "guided timestamp persisted")
	testassert.Eq(t, reloaded.InstalledVersion, "2.0.0", "installed version intact")
	_, dupExtra := reloaded.extra["v1_migration_guided_at"]
	testassert.False(t, dupExtra, "known field must not duplicate into extra")
}

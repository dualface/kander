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

func TestHostRecordWhatsNewDismissedAndUpgradeUser(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, HostRecordName)

	rec := HostRecord{Schema: hostRecordSchema}
	testassert.False(t, rec.IsPre2UpgradeUser(), "fresh record is not an upgrade user")

	rec.V1Imports = []V1ImportRecord{{BoardPath: "/tmp/a/kanban", Status: V1ImportStatusDismissed}}
	testassert.False(t, rec.IsPre2UpgradeUser(), "dismissed import alone is not an upgrade user")

	rec.V1Imports = append(rec.V1Imports, V1ImportRecord{BoardPath: "/tmp/b/kanban", Status: V1ImportStatusImported})
	testassert.True(t, rec.IsPre2UpgradeUser(), "imported v1 record marks upgrade user")

	recGuided := HostRecord{Schema: hostRecordSchema, V1MigrationGuidedAt: "2026-12-25T10:00:00Z"}
	testassert.True(t, recGuided.IsPre2UpgradeUser(), "non-empty v1_migration_guided_at marks upgrade user")

	recUpgraded := HostRecord{Schema: hostRecordSchema, UpgradedFrom: "2.0.0-rc.5"}
	testassert.True(t, recUpgraded.IsPre2UpgradeUser(), "non-empty upgraded_from marks upgrade user")

	data, err := json.Marshal(HostRecord{Schema: hostRecordSchema})
	testassert.NoErr(t, err, "marshal empty")
	testassert.False(t, strings.Contains(string(data), "whats_new_dismissed"), "empty whats_new_dismissed omitted")
	testassert.False(t, strings.Contains(string(data), "upgraded_from"), "empty upgraded_from omitted")

	testassert.NoErr(t, RecordWhatsNewDismissed(home, "2.0"), "record whats_new_dismissed")
	raw, err := os.ReadFile(path)
	testassert.NoErr(t, err, "read host.json")
	testassert.True(t, strings.Contains(string(raw), `"whats_new_dismissed": "2.0"`), "serialized whats_new_dismissed present")

	reloaded, err := ReadHostRecord(home)
	testassert.NoErr(t, err, "reload host.json")
	testassert.Eq(t, reloaded.WhatsNewDismissed, "2.0", "whats_new_dismissed persisted")
	_, dupExtra := reloaded.extra["whats_new_dismissed"]
	testassert.False(t, dupExtra, "whats_new_dismissed must not duplicate into extra")
}

func TestHostRecordSetVersionAndUpgradedFrom(t *testing.T) {
	cases := []struct {
		name             string
		oldVersion       string
		existingUpgraded string
		running          string
		wantUpgraded     string
	}{
		{
			name:         "rc_to_newer_rc",
			oldVersion:   "2.0.0-rc.5",
			running:      "2.0.0-rc.6",
			wantUpgraded: "2.0.0-rc.5",
		},
		{
			name:         "beta_to_stable_2_0_0",
			oldVersion:   "2.0.0-beta.33",
			running:      "2.0.0",
			wantUpgraded: "2.0.0-beta.33",
		},
		{
			name:         "v1_to_rc",
			oldVersion:   "1.6.7",
			running:      "2.0.0-rc.6",
			wantUpgraded: "1.6.7",
		},
		{
			name:             "preserves_existing_upgraded_from",
			oldVersion:       "2.0.0-rc.5",
			existingUpgraded: "2.0.0-rc.4",
			running:          "2.0.0-rc.6",
			wantUpgraded:     "2.0.0-rc.4",
		},
		{
			name:         "fresh_install_empty_old_version",
			oldVersion:   "",
			running:      "2.0.0-rc.6",
			wantUpgraded: "",
		},
		{
			name:         "stable_2_0_0_to_patch",
			oldVersion:   "2.0.0",
			running:      "2.0.1",
			wantUpgraded: "",
		},
		{
			name:         "newer_stable_2_0_1_to_2_1_0",
			oldVersion:   "2.0.1",
			running:      "2.1.0",
			wantUpgraded: "",
		},
		{
			name:         "downgrade_rc6_to_rc5",
			oldVersion:   "2.0.0-rc.6",
			running:      "2.0.0-rc.5",
			wantUpgraded: "",
		},
		{
			name:         "same_version_rerun",
			oldVersion:   "2.0.0-rc.6",
			running:      "2.0.0-rc.6",
			wantUpgraded: "",
		},
		{
			name:         "old_plain_dev",
			oldVersion:   "dev",
			running:      "2.0.0-rc.6",
			wantUpgraded: "",
		},
		{
			name:         "old_semver_dev_build",
			oldVersion:   "2.0.0-dev+8df9c3d",
			running:      "2.0.0-rc.6",
			wantUpgraded: "",
		},
		{
			name:         "unparseable_old_version",
			oldVersion:   "custom-build",
			running:      "2.0.0-rc.6",
			wantUpgraded: "",
		},
		{
			name:         "running_plain_dev",
			oldVersion:   "2.0.0-rc.5",
			running:      "dev",
			wantUpgraded: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := HostRecord{
				Schema:       hostRecordSchema,
				Version:      tc.oldVersion,
				UpgradedFrom: tc.existingUpgraded,
			}
			rec.SetVersion(tc.running)
			testassert.Eq(t, rec.Version, tc.running, "version updated")
			testassert.Eq(t, rec.UpgradedFrom, tc.wantUpgraded, "upgraded_from")
		})
	}

	t.Run("roundtrip_and_no_extra_duplication", func(t *testing.T) {
		home := t.TempDir()
		path := filepath.Join(home, HostRecordName)

		testassert.NoErr(t, RecordHostVersion(home, "2.0.0-rc.5"), "record initial rc.5")
		raw, err := os.ReadFile(path)
		testassert.NoErr(t, err, "read initial host.json")
		testassert.False(t, strings.Contains(string(raw), "upgraded_from"), "fresh record omits upgraded_from")

		testassert.NoErr(t, RecordHostVersion(home, "2.0.0-rc.6"), "upgrade to rc.6")
		raw, err = os.ReadFile(path)
		testassert.NoErr(t, err, "read upgraded host.json")
		testassert.True(t, strings.Contains(string(raw), `"upgraded_from": "2.0.0-rc.5"`), "serialized upgraded_from present")

		reloaded, err := ReadHostRecord(home)
		testassert.NoErr(t, err, "reload host.json")
		testassert.Eq(t, reloaded.Version, "2.0.0-rc.6", "version persisted")
		testassert.Eq(t, reloaded.UpgradedFrom, "2.0.0-rc.5", "upgraded_from persisted")
		_, dupExtra := reloaded.extra["upgraded_from"]
		testassert.False(t, dupExtra, "upgraded_from must not duplicate into extra")

		testassert.NoErr(t, RecordHostVersion(home, "2.0.0"), "upgrade to 2.0.0")
		reloaded, err = ReadHostRecord(home)
		testassert.NoErr(t, err, "reload after second upgrade")
		testassert.Eq(t, reloaded.Version, "2.0.0", "version updated to 2.0.0")
		testassert.Eq(t, reloaded.UpgradedFrom, "2.0.0-rc.5", "existing upgraded_from preserved")
	})
}

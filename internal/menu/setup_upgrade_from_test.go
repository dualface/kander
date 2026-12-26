package menu

import (
	"testing"

	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/version"
)

func TestSetupEntriesRecordUpgradedFrom(t *testing.T) {
	for _, source := range []SetupSource{SetupRefresh, SetupInstall, SetupDoctor} {
		t.Run(string(source), func(t *testing.T) {
			env := newSetupEnv(t)
			oldVer := version.Version
			t.Cleanup(func() { version.Version = oldVer })

			testassert.NoErr(t, remote.UpdateHostRecord(env.client, func(r *remote.HostRecord) error {
				r.Version = "2.0.0-rc.5"
				r.InstalledVersion = "2.0.0-rc.5"
				return nil
			}))

			version.Version = "2.0.0-rc.6"
			res := RunInstallSteps(SetupOptions{
				Source: source,
				Server: ServerChoice{Mode: ServerModeNone},
			})
			testassert.Len(t, res.Failures, 0, "failures: %v", res.Failures)
			testassert.True(t, res.Completed)

			rec, err := remote.ReadHostRecord(env.client)
			testassert.NoErr(t, err)
			testassert.Eq(t, rec.Version, "2.0.0-rc.6")
			testassert.Eq(t, rec.UpgradedFrom, "2.0.0-rc.5")
			if source == SetupRefresh {
				testassert.Eq(t, rec.InstalledVersion, "2.0.0-rc.5")
			} else {
				testassert.Eq(t, rec.InstalledVersion, "2.0.0-rc.6")
			}

			version.Version = "2.0.0"
			res = RunInstallSteps(SetupOptions{
				Source: source,
				Server: ServerChoice{Mode: ServerModeNone},
			})
			testassert.Len(t, res.Failures, 0, "second upgrade failures: %v", res.Failures)

			rec, err = remote.ReadHostRecord(env.client)
			testassert.NoErr(t, err)
			testassert.Eq(t, rec.Version, "2.0.0")
			testassert.Eq(t, rec.UpgradedFrom, "2.0.0-rc.5", "existing upgraded_from must remain unchanged")
		})
	}
}

func TestVersionRefreshRecordsUpgradedFrom(t *testing.T) {
	env := newRefreshEnv(t)
	testassert.NoErr(t, remote.UpdateHostRecord(env.client, func(r *remote.HostRecord) error {
		r.Version = "2.0.0-rc.5"
		r.InstalledVersion = "2.0.0-rc.5"
		return nil
	}))
	version.Version = "2.0.0-rc.6"

	got := RefreshForVersion()
	testassert.Eq(t, got.Status, VersionRefreshDone)

	rec, err := remote.ReadHostRecord(env.client)
	testassert.NoErr(t, err)
	testassert.Eq(t, rec.Version, "2.0.0-rc.6")
	testassert.Eq(t, rec.UpgradedFrom, "2.0.0-rc.5")
}

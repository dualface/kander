package cli

import (
	"testing"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/menu"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestStartupMaintenanceSuspendsOverlayMigrationForReadOnlyCommands(t *testing.T) {
	resetLang(t)
	root := NewRoot()
	var observed []bool
	old := refreshForVersion
	refreshForVersion = func() menu.VersionRefresh {
		observed = append(observed, config.ProjectOverlayMigrationSuspended())
		return menu.VersionRefresh{Status: menu.VersionRefreshCurrent}
	}
	t.Cleanup(func() { refreshForVersion = old })

	cfgCmd, _, err := root.Find([]string{"config"})
	testassert.NoErr(t, err)
	startupMaintenance(cfgCmd)
	testassert.False(t, config.ProjectOverlayMigrationSuspended(), "suspension must be restored after startupMaintenance")

	initCmd, _, err := root.Find([]string{"init"})
	testassert.NoErr(t, err)
	startupMaintenance(initCmd)
	testassert.False(t, config.ProjectOverlayMigrationSuspended())

	testassert.DeepEq(t, observed, []bool{true, false})
}

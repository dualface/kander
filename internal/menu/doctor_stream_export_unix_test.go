//go:build unix

package menu

import (
	"context"
	"slices"
	"testing"

	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestStreamDoctorReadOnlyWritesNothing(t *testing.T) {
	env := newSetupEnv(t)
	t.Setenv("PATH", t.TempDir())
	stubKanderInventory(t, []install.PathKanderBinary{})
	before := snapshotTree(t, env.home)
	var lines []ReportLine
	outcome := StreamDoctorReadOnly(context.Background(), func(line ReportLine) { lines = append(lines, line) })
	testassert.True(t, slices.Equal(before, snapshotTree(t, env.home)), "the doctor wrote into the home")
	assertNotExists(t, env.client, "the doctor created the client home")
	testassert.True(t, len(lines) > 0, "no lines")
	testassert.False(t, outcome.Canceled)
	for _, line := range lines {
		testassert.True(t, line.Section != "", "a line has no section: %+v", line)
	}
}

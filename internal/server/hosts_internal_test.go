package server

import (
	"fmt"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
)

// A client that keeps changing its worker ID keeps only the newest
// maxRecentWorkers worker IDs in its record.
func TestRecordHeartbeatCapsRecentWorkers(t *testing.T) {
	at := time.Date(2026, 11, 4, 12, 0, 0, 0, time.UTC)
	s, h := openTest(t, t.TempDir(), func() time.Time { return at })
	defer func() { h.Close(); s.Close() }()

	const clientID = "c-000000000001-hostb"
	total := maxRecentWorkers + 3
	for i := range total {
		hb := api.HostHeartbeat{ClientID: clientID, Name: "hostb", WorkerID: fmt.Sprintf("w-%02d", i), Version: "test"}
		if _, err := s.recordHeartbeat(hb); err != nil {
			t.Fatal(err)
		}
		at = at.Add(time.Second)
	}

	record, ok := s.hostByClient(clientID)
	if !ok {
		t.Fatal("host not recorded")
	}
	var want []string
	for i := total - maxRecentWorkers; i < total; i++ {
		want = append(want, fmt.Sprintf("w-%02d", i))
	}
	if got := slices.Sorted(maps.Keys(record.RecentWorkers)); !slices.Equal(got, want) {
		t.Fatalf("recent workers = %v, want %v", got, want)
	}
}

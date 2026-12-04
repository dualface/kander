package remote

import (
	"context"
	"errors"
	"sync/atomic"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/servicectl"
)

// IsolateGitConfig lets the tests of package remote_test share the Git
// configuration isolation of package remote.
var IsolateGitConfig = isolateGitConfig

// PublicationID is the ID the coordinator's client gives the joint publication of an operation
// over tasks, before any publication exists.
func PublicationID(ctx context.Context, s *Session, operation string, payload any, tasks []string) (string, error) {
	raw, err := s.publicationPayload(operation, payload)
	if err != nil {
		return "", err
	}
	var members []api.PublicationMember
	if members, _, err = s.liveReviewMembers(ctx, tasks); err != nil {
		return "", err
	}
	if raw, err = s.freezePublicationMaterial(operation, raw, members); err != nil {
		return "", err
	}
	return publicationID(operation, raw, members)
}

// CountSelfStartsForTest replaces the local server and worker starters with counters until
// the test ends, so a test of package remote_test can tell that a command started neither.
func CountSelfStartsForTest(t interface{ Cleanup(func()) }) (servers, workers *atomic.Int32) {
	servers, workers = &atomic.Int32{}, &atomic.Int32{}
	oldServer, oldWorker := startLocalServer, startCredentialWorker
	startLocalServer = func(context.Context, servicectl.StartOptions) (api.ServerInfo, error) {
		servers.Add(1)
		return api.ServerInfo{}, errors.New("counted server start")
	}
	startCredentialWorker = func(string, string) (*WorkerProcess, error) {
		workers.Add(1)
		return nil, errors.New("counted worker start")
	}
	serverStarterInjected.Store(true)
	workerStarterInjected.Store(true)
	t.Cleanup(func() {
		startLocalServer, startCredentialWorker = oldServer, oldWorker
		serverStarterInjected.Store(false)
		workerStarterInjected.Store(false)
	})
	return servers, workers
}

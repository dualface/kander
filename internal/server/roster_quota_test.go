package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/statemachine/rosterassembly"
)

func postPublicationRosterHTTP(t *testing.T, s *Server, projectID, pubID, clientID string, part api.PublicationRosterPart) (int, api.Error) {
	t.Helper()
	body, err := json.Marshal(part)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/projects/"+projectID+"/publications/"+pubID+"/roster-parts", bytes.NewReader(body))
	req.Header.Set(api.HeaderProtocol, "8")
	req.Header.Set(api.HeaderClientID, clientID)
	req.Header.Set(api.HeaderIdempotencyKey, client.NewKey())
	rw := httptest.NewRecorder()
	s.Handler().ServeHTTP(rw, req)
	var apiErr api.Error
	if rw.Code >= 400 {
		if err := json.Unmarshal(rw.Body.Bytes(), &apiErr); err != nil {
			t.Fatalf("decode error body (HTTP %d): %v (%s)", rw.Code, err, rw.Body.String())
		}
	}
	return rw.Code, apiErr
}

func postIntegrationRosterHTTP(t *testing.T, s *Server, projectID, targetID, digest, clientID string, lease api.GroupGrant, part api.IntegrationRosterPart) (int, api.Error) {
	t.Helper()
	body, err := json.Marshal(part)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/api/v1/projects/"+projectID+"/integrations/"+targetID+"/rosters/"+digest+"/parts", bytes.NewReader(body))
	req.Header.Set(api.HeaderProtocol, "8")
	req.Header.Set(api.HeaderClientID, clientID)
	req.Header.Set(api.HeaderClaimGen, fmt.Sprint(lease.Claim.Generation))
	req.Header.Set(api.HeaderClaimToken, lease.Token)
	req.Header.Set(api.HeaderIdempotencyKey, client.NewKey())
	rw := httptest.NewRecorder()
	s.Handler().ServeHTTP(rw, req)
	var apiErr api.Error
	if rw.Code >= 400 {
		if err := json.Unmarshal(rw.Body.Bytes(), &apiErr); err != nil {
			t.Fatalf("decode error body (HTTP %d): %v (%s)", rw.Code, err, rw.Body.String())
		}
	}
	return rw.Code, apiErr
}

func claimQuotaTask(t *testing.T, proj *client.Project, slug, group string) api.ClaimGrant {
	t.Helper()
	task := gcTodoTask(t, proj, slug, group)
	grant, err := proj.Claim(t.Context(), "", task.TaskID, api.ClaimRequest{
		ClientID:         "gc-host",
		Owner:            "codex",
		ExecutionID:      "exec-" + slug,
		ExpectedRevision: task.Revision,
		BranchMode:       "main-only",
	})
	if err != nil {
		t.Fatal(err)
	}
	return grant
}

func claimQuotaGroup(t *testing.T, proj *client.Project, group string, taskIDs []string) api.GroupGrant {
	t.Helper()
	grant, err := proj.ClaimGroup(t.Context(), "", group, api.GroupClaim{
		ExecutionID: "coord-" + group,
		BranchMode:  "main-only",
		Request: board.CoordinatorClaim{
			GroupID: group,
			Owner:   "codex",
			Token:   "quota-coord-session",
			Basis:   "quota test fixture",
			Members: taskIDs,
		},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	return grant
}

func rosterDigestHex(ch byte) string {
	return strings.Repeat(string(ch), 64)
}

func rosterCommitHex(ch byte) string {
	return strings.Repeat(string(ch), 40)
}

func TestRosterQuotaPartCountRejectedBeforeProjectLock(t *testing.T) {
	f := newGCFixture(t)
	a := f.project("demo")
	p := gcProject(t, f, "demo")
	const group = "20261214-quota-lock-group"
	grant := claimQuotaTask(t, a, "quota-lock", group)
	lease := claimQuotaGroup(t, a, group, []string{grant.Task.TaskID})

	prevParts := maxRosterParts
	maxRosterParts = 2
	t.Cleanup(func() { maxRosterParts = prevParts })

	pubPart := api.PublicationRosterPart{
		PublicationRosterBinding: api.PublicationRosterBinding{Digest: rosterDigestHex('a'), Count: 3},
		Index:                    0,
		Members:                  []api.PublicationMember{{TaskID: grant.Task.TaskID, Revision: grant.Task.Revision, Generation: grant.Claim.Generation}},
	}
	targetID := api.IntegrationID("refs/heads/v2")
	intPart := api.IntegrationRosterPart{
		GroupID:          group,
		ActorExecutionID: lease.Claim.ExecutionID,
		ExecutionID:      "int-exec-1",
		Count:            3,
		Index:            0,
		Members:          []api.IntegrationMember{{TaskID: grant.Task.TaskID, DeliveryCommit: rosterCommitHex('1'), Revision: grant.Task.Revision, Generation: grant.Claim.Generation}},
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	status, apiErr := postPublicationRosterHTTP(t, f.s, a.ID(), "pub-over-count", "gc-host", pubPart)
	if status != http.StatusRequestEntityTooLarge || apiErr.Code != api.CodeQuotaExceeded {
		t.Fatalf("publication oversized Count: HTTP %d (%s), want 413 %s", status, apiErr.Code, api.CodeQuotaExceeded)
	}
	status, apiErr = postIntegrationRosterHTTP(t, f.s, a.ID(), targetID, rosterDigestHex('b'), "gc-host", lease, intPart)
	if status != http.StatusRequestEntityTooLarge || apiErr.Code != api.CodeQuotaExceeded {
		t.Fatalf("integration oversized Count: HTTP %d (%s), want 413 %s", status, apiErr.Code, api.CodeQuotaExceeded)
	}

	zeroInt := intPart
	zeroInt.Count = 0
	status, apiErr = postIntegrationRosterHTTP(t, f.s, a.ID(), targetID, rosterDigestHex('b'), "gc-host", lease, zeroInt)
	if status != http.StatusBadRequest || apiErr.Code != api.CodeInvalidRequest {
		t.Fatalf("integration zero Count: HTTP %d (%s), want 400 %s", status, apiErr.Code, api.CodeInvalidRequest)
	}
}

func TestRosterQuotaProjectDirsAndIdempotentReplay(t *testing.T) {
	f := newGCFixture(t)
	a := f.project("demo")
	p := gcProject(t, f, "demo")
	const group = "20261214-quota-dirs-group"
	g1 := claimQuotaTask(t, a, "quota-d1", group)
	g2 := claimQuotaTask(t, a, "quota-d2", group)
	if g1.Task.TaskID > g2.Task.TaskID {
		g1, g2 = g2, g1
	}
	lease := claimQuotaGroup(t, a, group, []string{g1.Task.TaskID, g2.Task.TaskID})

	prevDirs := maxRosterProjectDirs
	maxRosterProjectDirs = 2
	t.Cleanup(func() { maxRosterProjectDirs = prevDirs })

	pubPart1 := api.PublicationRosterPart{
		PublicationRosterBinding: api.PublicationRosterBinding{Digest: rosterDigestHex('1'), Count: 1},
		Index:                    0,
		Members:                  []api.PublicationMember{{TaskID: g1.Task.TaskID, Revision: g1.Task.Revision, Generation: g1.Claim.Generation}},
	}
	status, apiErr := postPublicationRosterHTTP(t, f.s, a.ID(), "pub-1", "gc-host", pubPart1)
	if status != http.StatusOK {
		t.Fatalf("pub-1 part 0: HTTP %d %+v", status, apiErr)
	}

	targetID := api.IntegrationID("refs/heads/v2")
	intPart0 := api.IntegrationRosterPart{
		GroupID:          group,
		ActorExecutionID: lease.Claim.ExecutionID,
		ExecutionID:      "int-dirs-1",
		Count:            2,
		Index:            0,
		Members:          []api.IntegrationMember{{TaskID: g1.Task.TaskID, DeliveryCommit: rosterCommitHex('a'), Revision: g1.Task.Revision, Generation: g1.Claim.Generation}},
	}
	intPart1 := intPart0
	intPart1.Index = 1
	intPart1.Members = []api.IntegrationMember{{TaskID: g2.Task.TaskID, DeliveryCommit: rosterCommitHex('b'), Revision: g2.Task.Revision, Generation: g2.Claim.Generation}}
	status, apiErr = postIntegrationRosterHTTP(t, f.s, a.ID(), targetID, rosterDigestHex('2'), "gc-host", lease, intPart0)
	if status != http.StatusOK {
		t.Fatalf("integration part 0: HTTP %d %+v", status, apiErr)
	}

	pubPart2 := pubPart1
	pubPart2.Digest = rosterDigestHex('3')
	status, apiErr = postPublicationRosterHTTP(t, f.s, a.ID(), "pub-2", "gc-host", pubPart2)
	if status != http.StatusRequestEntityTooLarge || apiErr.Code != api.CodeQuotaExceeded {
		t.Fatalf("3rd publication dir: HTTP %d (%s), want 413 %s", status, apiErr.Code, api.CodeQuotaExceeded)
	}
	status, apiErr = postIntegrationRosterHTTP(t, f.s, a.ID(), targetID, rosterDigestHex('4'), "gc-host", lease, intPart0)
	if status != http.StatusRequestEntityTooLarge || apiErr.Code != api.CodeQuotaExceeded {
		t.Fatalf("3rd integration dir: HTTP %d (%s), want 413 %s", status, apiErr.Code, api.CodeQuotaExceeded)
	}

	status, apiErr = postIntegrationRosterHTTP(t, f.s, a.ID(), targetID, rosterDigestHex('2'), "gc-host", lease, intPart1)
	if status != http.StatusOK {
		t.Fatalf("existing integration dir part 1: HTTP %d %+v", status, apiErr)
	}

	maxRosterProjectDirs = 1
	status, apiErr = postPublicationRosterHTTP(t, f.s, a.ID(), "pub-1", "gc-host", pubPart1)
	if status != http.StatusOK {
		t.Fatalf("publication idempotent replay over quota: HTTP %d %+v", status, apiErr)
	}
	status, apiErr = postIntegrationRosterHTTP(t, f.s, a.ID(), targetID, rosterDigestHex('2'), "gc-host", lease, intPart0)
	if status != http.StatusOK {
		t.Fatalf("integration idempotent replay over quota: HTTP %d %+v", status, apiErr)
	}

	var dirs int64
	if err := p.readTx(t.Context(), func(rd *board.ReadTx) error {
		u, e := rd.RosterQuotaUsage(rosterKindPublication, "")
		dirs = u.ProjectDirs
		return e
	}); err != nil || dirs != 2 {
		t.Fatalf("expected 2 intact staged roster dirs, got %d err=%v", dirs, err)
	}
}

func TestRosterQuotaProjectBytesAndFailClosedEntries(t *testing.T) {
	f := newGCFixture(t)
	a := f.project("demo")
	p := gcProject(t, f, "demo")
	const group = "20261214-quota-bytes-group"
	g1 := claimQuotaTask(t, a, "quota-b1", group)
	g2 := claimQuotaTask(t, a, "quota-b2", group)
	if g1.Task.TaskID > g2.Task.TaskID {
		g1, g2 = g2, g1
	}
	lease := claimQuotaGroup(t, a, group, []string{g1.Task.TaskID, g2.Task.TaskID})

	prevBytes := maxRosterProjectBytes
	t.Cleanup(func() { maxRosterProjectBytes = prevBytes })

	pubPart := api.PublicationRosterPart{
		PublicationRosterBinding: api.PublicationRosterBinding{Digest: rosterDigestHex('c'), Count: 1},
		Index:                    0,
		Members:                  []api.PublicationMember{{TaskID: g1.Task.TaskID, Revision: g1.Task.Revision, Generation: g1.Claim.Generation}},
	}
	pubRaw, err := marshalRosterJSON(pubPart)
	if err != nil {
		t.Fatal(err)
	}
	pubBytes := int64(len(pubRaw))

	maxRosterProjectBytes = pubBytes - 1
	status, apiErr := postPublicationRosterHTTP(t, f.s, a.ID(), "pub-bytes-1", "gc-host", pubPart)
	if status != http.StatusRequestEntityTooLarge || apiErr.Code != api.CodeQuotaExceeded {
		t.Fatalf("pub over byte cap: HTTP %d (%s), want 413 %s", status, apiErr.Code, api.CodeQuotaExceeded)
	}

	maxRosterProjectBytes = pubBytes
	status, apiErr = postPublicationRosterHTTP(t, f.s, a.ID(), "pub-bytes-1", "gc-host", pubPart)
	if status != http.StatusOK {
		t.Fatalf("pub exact byte fit: HTTP %d %+v", status, apiErr)
	}

	maxRosterProjectBytes = 1
	status, apiErr = postPublicationRosterHTTP(t, f.s, a.ID(), "pub-bytes-1", "gc-host", pubPart)
	if status != http.StatusOK {
		t.Fatalf("pub replay over byte cap: HTTP %d %+v", status, apiErr)
	}

	targetID := api.IntegrationID("refs/heads/v2")
	intPart0 := api.IntegrationRosterPart{
		GroupID:          group,
		ActorExecutionID: lease.Claim.ExecutionID,
		ExecutionID:      "int-bytes-1",
		Count:            2,
		Index:            0,
		Members:          []api.IntegrationMember{{TaskID: g1.Task.TaskID, DeliveryCommit: rosterCommitHex('d'), Revision: g1.Task.Revision, Generation: g1.Claim.Generation}},
	}
	intPart1 := intPart0
	intPart1.Index = 1
	intPart1.Members = []api.IntegrationMember{{TaskID: g2.Task.TaskID, DeliveryCommit: rosterCommitHex('e'), Revision: g2.Task.Revision, Generation: g2.Claim.Generation}}

	maxRosterProjectBytes = 64 << 20
	status, apiErr = postIntegrationRosterHTTP(t, f.s, a.ID(), targetID, rosterDigestHex('f'), "gc-host", lease, intPart0)
	if status != http.StatusOK {
		t.Fatalf("integration part 0: HTTP %d %+v", status, apiErr)
	}
	var usageAfterPart0 int64
	if err := p.readTx(t.Context(), func(rd *board.ReadTx) error {
		u, e := rd.RosterQuotaUsage(rosterKindIntegration, "")
		usageAfterPart0 = u.ProjectBytes
		return e
	}); err != nil {
		t.Fatal(err)
	}
	part1Raw, err := marshalRosterJSON(intPart1)
	if err != nil {
		t.Fatal(err)
	}
	part1Bytes := int64(len(part1Raw))
	maxRosterProjectBytes = usageAfterPart0 + part1Bytes - 10
	status, apiErr = postIntegrationRosterHTTP(t, f.s, a.ID(), targetID, rosterDigestHex('f'), "gc-host", lease, intPart1)
	if status != http.StatusRequestEntityTooLarge || apiErr.Code != api.CodeQuotaExceeded {
		t.Fatalf("integration part 1 over byte cap: HTTP %d (%s), want 413 %s", status, apiErr.Code, api.CodeQuotaExceeded)
	}
	status, apiErr = postIntegrationRosterHTTP(t, f.s, a.ID(), targetID, rosterDigestHex('f'), "gc-host", lease, intPart0)
	if status != http.StatusOK {
		t.Fatalf("integration part 0 replay over byte cap: HTTP %d %+v", status, apiErr)
	}
}

func TestRosterQuotaKernelNegativeControl(t *testing.T) {
	f := newGCFixture(t)
	a := f.project("demo")
	grant := claimQuotaTask(t, a, "quota-neg", "")

	pubPart := api.PublicationRosterPart{
		PublicationRosterBinding: api.PublicationRosterBinding{Digest: rosterDigestHex('7'), Count: 1},
		Index:                    0,
		Members:                  []api.PublicationMember{{TaskID: grant.Task.TaskID, Revision: grant.Task.Revision, Generation: grant.Claim.Generation}},
	}

	prevStep := rosterStepFunc
	var sawQuota int
	rosterStepFunc = func(s rosterassembly.State, e rosterassembly.Event, p rosterassembly.Params) (rosterassembly.State, bool) {
		if _, ok := e.(rosterassembly.Quota); ok {
			sawQuota++
			return s, false
		}
		return prevStep(s, e, p)
	}
	t.Cleanup(func() { rosterStepFunc = prevStep })

	status, apiErr := postPublicationRosterHTTP(t, f.s, a.ID(), "pub-neg-refuse", "gc-host", pubPart)
	if status != http.StatusRequestEntityTooLarge || apiErr.Code != api.CodeQuotaExceeded || sawQuota == 0 {
		t.Fatalf("refused Quota kernel must reject with 413 quota_exceeded: HTTP %d (%s) sawQuota=%d", status, apiErr.Code, sawQuota)
	}

	prevDirs := maxRosterProjectDirs
	maxRosterProjectDirs = 0
	t.Cleanup(func() { maxRosterProjectDirs = prevDirs })
	rosterStepFunc = func(s rosterassembly.State, e rosterassembly.Event, p rosterassembly.Params) (rosterassembly.State, bool) {
		if q, ok := e.(rosterassembly.Quota); ok {
			q.DirsInBound = true
			return prevStep(s, q, p)
		}
		return prevStep(s, e, p)
	}
	status, apiErr = postPublicationRosterHTTP(t, f.s, a.ID(), "pub-neg-dirs", "gc-host", pubPart)
	if status != http.StatusOK {
		t.Fatalf("negative control: mutating Quota.DirsInBound did not admit write: HTTP %d %+v", status, apiErr)
	}
	maxRosterProjectDirs = prevDirs

	prevParts := maxRosterParts
	maxRosterParts = 1
	t.Cleanup(func() { maxRosterParts = prevParts })
	overParts := pubPart
	overParts.Digest = rosterDigestHex('8')
	overParts.Count = 2
	overParts.Index = 1
	rosterStepFunc = func(s rosterassembly.State, e rosterassembly.Event, p rosterassembly.Params) (rosterassembly.State, bool) {
		if q, ok := e.(rosterassembly.Quota); ok {
			q.PartsInBound = true
			return prevStep(s, q, p)
		}
		return prevStep(s, e, p)
	}
	status, apiErr = postPublicationRosterHTTP(t, f.s, a.ID(), "pub-neg-parts", "gc-host", overParts)
	if status != http.StatusOK {
		t.Fatalf("negative control: mutating Quota.PartsInBound did not admit write: HTTP %d %+v", status, apiErr)
	}
	maxRosterParts = prevParts

	prevBytes := maxRosterProjectBytes
	maxRosterProjectBytes = 1
	t.Cleanup(func() { maxRosterProjectBytes = prevBytes })
	overBytes := pubPart
	overBytes.Digest = rosterDigestHex('9')
	rosterStepFunc = func(s rosterassembly.State, e rosterassembly.Event, p rosterassembly.Params) (rosterassembly.State, bool) {
		if q, ok := e.(rosterassembly.Quota); ok {
			q.BytesInBound = true
			return prevStep(s, q, p)
		}
		return prevStep(s, e, p)
	}
	status, apiErr = postPublicationRosterHTTP(t, f.s, a.ID(), "pub-neg-bytes", "gc-host", overBytes)
	if status != http.StatusOK {
		t.Fatalf("negative control: mutating Quota.BytesInBound did not admit write: HTTP %d %+v", status, apiErr)
	}
}

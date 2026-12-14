package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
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

	// Hold p.mu across both oversized Count requests. If either route tried to
	// acquire p.lockBoard() before checkRosterPartCount, this test would deadlock.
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

	// Count == 0 must remain CodeInvalidRequest (HTTP 400), never CodeQuotaExceeded.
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

	// Project now has 2 leaf dirs (1 publication + 1 integration == maxRosterProjectDirs).
	// A 3rd distinct leaf dir of either kind must be rejected with HTTP 413 quota_exceeded.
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

	// Appending part 1 to the EXISTING integration leaf dir does not add a leaf dir and must succeed.
	status, apiErr = postIntegrationRosterHTTP(t, f.s, a.ID(), targetID, rosterDigestHex('2'), "gc-host", lease, intPart1)
	if status != http.StatusOK {
		t.Fatalf("existing integration dir part 1: HTTP %d %+v", status, apiErr)
	}

	// Even when the project is strictly over maxRosterProjectDirs, idempotent
	// replays of already-staged parts must continue returning HTTP 200.
	maxRosterProjectDirs = 1
	status, apiErr = postPublicationRosterHTTP(t, f.s, a.ID(), "pub-1", "gc-host", pubPart1)
	if status != http.StatusOK {
		t.Fatalf("publication idempotent replay over quota: HTTP %d %+v", status, apiErr)
	}
	status, apiErr = postIntegrationRosterHTTP(t, f.s, a.ID(), targetID, rosterDigestHex('2'), "gc-host", lease, intPart0)
	if status != http.StatusOK {
		t.Fatalf("integration idempotent replay over quota: HTTP %d %+v", status, apiErr)
	}

	// Verify existing staged files stayed intact and no 3rd directory was created.
	usage, err := rosterStagingUsage(p.root, "")
	if err != nil || usage.dirs != 2 {
		t.Fatalf("expected 2 intact staged roster dirs, got %+v err=%v", usage, err)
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
	pubBytes, err := stagedJSONSize(pubPart)
	if err != nil {
		t.Fatal(err)
	}
	// Tight byte cap just below one publication part must reject before write.
	maxRosterProjectBytes = pubBytes - 1
	status, apiErr := postPublicationRosterHTTP(t, f.s, a.ID(), "pub-bytes-1", "gc-host", pubPart)
	if status != http.StatusRequestEntityTooLarge || apiErr.Code != api.CodeQuotaExceeded {
		t.Fatalf("pub over byte cap: HTTP %d (%s), want 413 %s", status, apiErr.Code, api.CodeQuotaExceeded)
	}
	// Exact byte fit must succeed.
	maxRosterProjectBytes = pubBytes
	status, apiErr = postPublicationRosterHTTP(t, f.s, a.ID(), "pub-bytes-1", "gc-host", pubPart)
	if status != http.StatusOK {
		t.Fatalf("pub exact byte fit: HTTP %d %+v", status, apiErr)
	}
	// Idempotent replay succeeds even if cap is subsequently lower than current usage.
	maxRosterProjectBytes = 1
	status, apiErr = postPublicationRosterHTTP(t, f.s, a.ID(), "pub-bytes-1", "gc-host", pubPart)
	if status != http.StatusOK {
		t.Fatalf("pub replay over byte cap: HTTP %d %+v", status, apiErr)
	}

	// Integration part 0 + part 1 accounts for head.json replacement delta.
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
	usageAfterPart0, err := rosterStagingUsage(p.root, "")
	if err != nil {
		t.Fatal(err)
	}
	part1Bytes, err := stagedJSONSize(intPart1)
	if err != nil {
		t.Fatal(err)
	}
	// Allow part 0 usage + part 1 - 10 bytes: must reject part 1 with 413.
	maxRosterProjectBytes = usageAfterPart0.bytes + part1Bytes - 10
	status, apiErr = postIntegrationRosterHTTP(t, f.s, a.ID(), targetID, rosterDigestHex('f'), "gc-host", lease, intPart1)
	if status != http.StatusRequestEntityTooLarge || apiErr.Code != api.CodeQuotaExceeded {
		t.Fatalf("integration part 1 over byte cap: HTTP %d (%s), want 413 %s", status, apiErr.Code, api.CodeQuotaExceeded)
	}
	// Replay of part 0 still succeeds at tight cap.
	status, apiErr = postIntegrationRosterHTTP(t, f.s, a.ID(), targetID, rosterDigestHex('f'), "gc-host", lease, intPart0)
	if status != http.StatusOK {
		t.Fatalf("integration part 0 replay over byte cap: HTTP %d %+v", status, apiErr)
	}

	// Matching atomic-write temp remnants count against byte quota without
	// causing 5xx fail-closed rejections on subsequent uploads.
	maxRosterProjectBytes = 64 << 20
	pubDir, err := publicationRosterDir("pub-bytes-1", "gc-host", pubPart.PublicationRosterBinding)
	if err != nil {
		t.Fatal(err)
	}
	partRemnant := filepath.Join(p.root, servicePath(pubDir, "parts", ".0.json.4242.1700000000000000000.tmp"))
	remnantData := bytes.Repeat([]byte("r"), 1024)
	if err := os.WriteFile(partRemnant, remnantData, 0o600); err != nil {
		t.Fatal(err)
	}
	intDir, err := rosterDirectory(targetID, rosterDigestHex('f'), group, holder{clientID: "gc-host", generation: lease.Claim.Generation})
	if err != nil {
		t.Fatal(err)
	}
	headRemnant := filepath.Join(p.root, servicePath(intDir, ".head.json.4242.1700000000000000000.tmp"))
	if err := os.WriteFile(headRemnant, remnantData, 0o600); err != nil {
		t.Fatal(err)
	}
	usageWithRemnants, err := rosterStagingUsage(p.root, "")
	if err != nil {
		t.Fatalf("matching atomic remnants must not fail quota scan: %v", err)
	}
	if usageWithRemnants.bytes != usageAfterPart0.bytes+int64(len(remnantData)*2) {
		t.Fatalf("atomic remnants must count toward byte usage: got %d, want %d", usageWithRemnants.bytes, usageAfterPart0.bytes+int64(len(remnantData)*2))
	}
	// A new publication upload succeeds when quota accommodates remnant bytes,
	// and returns 413 quota_exceeded when remnant bytes push it over cap.
	pubPart3 := pubPart
	pubPart3.Digest = rosterDigestHex('8')
	maxRosterProjectBytes = usageWithRemnants.bytes + pubBytes - 1
	status, apiErr = postPublicationRosterHTTP(t, f.s, a.ID(), "pub-remnant-cap", "gc-host", pubPart3)
	if status != http.StatusRequestEntityTooLarge || apiErr.Code != api.CodeQuotaExceeded {
		t.Fatalf("remnant bytes pushing over cap: HTTP %d (%s), want 413 %s", status, apiErr.Code, api.CodeQuotaExceeded)
	}
	maxRosterProjectBytes = usageWithRemnants.bytes + pubBytes
	status, apiErr = postPublicationRosterHTTP(t, f.s, a.ID(), "pub-remnant-ok", "gc-host", pubPart3)
	if status != http.StatusOK {
		t.Fatalf("upload with matching atomic remnants within quota: HTTP %d %+v", status, apiErr)
	}
	_ = os.Remove(partRemnant)
	_ = os.Remove(headRemnant)

	// Unexpected stray file (and non-matching .tmp name) in staging root fails closed.
	maxRosterProjectBytes = 64 << 20
	stray := filepath.Join(p.root, servicePath(publicationRostersRoot), "stray.txt")
	if err := os.WriteFile(stray, []byte("junk"), 0o600); err != nil {
		t.Fatal(err)
	}
	pubPart2 := pubPart
	pubPart2.Digest = rosterDigestHex('9')
	status, _ = postPublicationRosterHTTP(t, f.s, a.ID(), "pub-stray", "gc-host", pubPart2)
	if status < 500 {
		t.Fatalf("stray file in staging root must fail closed with 5xx, got HTTP %d", status)
	}
	_ = os.Remove(stray)

	badRemnant := filepath.Join(p.root, servicePath(pubDir, "parts", ".evil.txt.4242.1700000000000000000.tmp"))
	if err := os.WriteFile(badRemnant, []byte("bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	status, _ = postPublicationRosterHTTP(t, f.s, a.ID(), "pub-bad-remnant", "gc-host", pubPart2)
	if status < 500 {
		t.Fatalf("non-matching remnant name must fail closed with 5xx, got HTTP %d", status)
	}
	_ = os.Remove(badRemnant)

	if runtime.GOOS != "windows" {
		link := filepath.Join(p.root, servicePath(publicationRostersRoot), "link-escape")
		if err := os.Symlink(t.TempDir(), link); err != nil {
			t.Fatal(err)
		}
		status, _ = postPublicationRosterHTTP(t, f.s, a.ID(), "pub-symlink", "gc-host", pubPart2)
		if status < 500 {
			t.Fatalf("symlink in staging root must fail closed with 5xx, got HTTP %d", status)
		}
		_ = os.Remove(link)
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

	// 1. Refusing rosterassembly.Quota in the kernel must reject an otherwise valid upload with HTTP 413.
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

	// 2. Independently flipping DirsInBound admits an over-dir-limit upload.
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

	// 3. Independently flipping PartsInBound admits an oversized Count upload.
	prevParts := maxRosterParts
	maxRosterParts = 1
	t.Cleanup(func() { maxRosterParts = prevParts })
	overParts := pubPart
	overParts.Digest = rosterDigestHex('8')
	overParts.Count = 2
	overParts.Index = 1 // last page allows < 256 members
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

	// 4. Independently flipping BytesInBound admits an over-byte-limit upload.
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

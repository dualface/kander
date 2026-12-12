package launch

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/board/boardtest"
	"github.com/dualface/kander/v2/internal/remote"
)

type requestKindFixture struct {
	session  *remote.Session
	task     string
	reviewed boardtest.Reviewed
	evidence string
}

// newRequestKindFixture gives a claimed card with reviewed fix evidence, and
// switches the client home to another client: the one that notifies is not the
// holder.
func newRequestKindFixture(t *testing.T, slug string) requestKindFixture {
	t.Helper()
	_, session, card, _, _ := remoteLifecycleFixture(t, slug)
	grant, err := session.Project.Claim(t.Context(), "", card.TaskID, api.ClaimRequest{BranchMode: "main-develop", PolicyRevision: session.PolicyRevision(), ClientID: session.Client.ClientID(), ExecutionID: "kind-holder", Owner: "claude", Start: &api.StartInput{Session: "claude kinds", Window: "tmux:$1:@1:%1"}})
	if err != nil {
		t.Fatal(err)
	}
	credential := remote.Credential{ServerURL: session.ServerURL, ProjectID: session.Info.ID, TaskID: card.TaskID, ClientID: session.Client.ClientID(), ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token}
	if err := session.SaveCredential(credential); err != nil {
		t.Fatal(err)
	}
	if _, err := session.Project.Execution(t.Context(), "", card.TaskID, api.ExecutionUpdate{Action: api.ExecutionConfirm}, *credential.Claim()); err != nil {
		t.Fatal(err)
	}
	reviewed := boardtest.ReviewedFinding(t, session.Info.BoardPath, card.TaskID)
	binding := board.DispatchFixBinding{BatchID: reviewed.BatchID, Findings: []board.DispatchFindingReference{{FindingRef: board.FindingRef{RunID: reviewed.RunID, FindingID: reviewed.FindingID}}}}
	data, err := json.Marshal(board.DispatchEvidence{Fix: &binding})
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "fix-evidence.json")
	if err := os.WriteFile(file, data, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(remote.EnvClientHome, filepath.Join(t.TempDir(), "coordinator"))
	return requestKindFixture{session: session, task: card.TaskID, reviewed: reviewed, evidence: file}
}

// countingTransport counts what reaches the server: every call, and the
// creations of requests among them.
type countingTransport struct {
	next          http.RoundTripper
	all, creating *atomic.Int32
}

func (c countingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	c.all.Add(1)
	if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/requests") {
		c.creating.Add(1)
	}
	return c.next.RoundTrip(r)
}

func countServerCalls(t *testing.T) (all, creating *atomic.Int32) {
	t.Helper()
	all, creating = &atomic.Int32{}, &atomic.Int32{}
	saved := http.DefaultTransport
	http.DefaultTransport = countingTransport{next: saved, all: all, creating: creating}
	t.Cleanup(func() { http.DefaultTransport = saved })
	return all, creating
}

func (f requestKindFixture) requests(t *testing.T) []api.CollabRequest {
	t.Helper()
	requests, err := f.session.Project.Requests(t.Context(), f.task)
	if err != nil {
		t.Fatal(err)
	}
	return requests
}

// The request kind follows the dispatch of a notify: none is a note, and a
// dispatch gives its own kind, also when only the dispatch options imply it.
func TestRemoteNotifyRequestKindFollowsTheDispatch(t *testing.T) {
	f := newRequestKindFixture(t, "notify-request-kind")
	sha := strings.Repeat("a", 40)
	for _, tc := range []struct {
		name         string
		message      string
		options      DispatchOptions
		kind         string
		dispatchKind string
	}{
		{"plain", "The group branch advanced", DispatchOptions{}, api.RequestNote, ""},
		{"fix", "Fix the finding", DispatchOptions{ID: "kind-fix", Kind: "fix", Base: f.reviewed.Commit, EvidenceFile: f.evidence}, api.RequestFix, "fix"},
		{"default kind", "Fix by default", DispatchOptions{ID: "kind-default", Base: f.reviewed.Commit, EvidenceFile: f.evidence}, api.RequestFix, "fix"},
		{"sync", "Sync the branch", DispatchOptions{ID: "kind-sync", Kind: "sync", Base: sha}, api.RequestSync, "sync"},
	} {
		request, err := NotifyRemote(f.task, tc.message, "", "", true, 120, tc.options)
		if err != nil || request.Kind != tc.kind {
			t.Errorf("%s: %+v %v", tc.name, request, err)
			continue
		}
		if tc.dispatchKind == "" && request.Dispatch != nil || tc.dispatchKind != "" && (request.Dispatch == nil || request.Dispatch.Kind != tc.dispatchKind) {
			t.Errorf("%s: dispatch %+v", tc.name, request.Dispatch)
		}
	}
}

// A non-holder dispatch prepare proposes the dispatch under the request kind of
// the same name.
func TestRemoteDispatchProposalKindEqualsTheDispatchKind(t *testing.T) {
	f := newRequestKindFixture(t, "proposal-request-kind")
	var fix board.DispatchEvidence
	data, err := os.ReadFile(f.evidence)
	if err != nil || json.Unmarshal(data, &fix) != nil {
		t.Fatalf("evidence: %v", err)
	}
	for _, tc := range []struct {
		kind, base string
		evidence   board.DispatchEvidence
	}{
		{"fix", f.reviewed.Commit, fix},
		{"sync", strings.Repeat("a", 40), board.DispatchEvidence{}},
	} {
		input := board.DispatchInput{ID: "proposal-" + tc.kind, TaskID: f.task, Kind: tc.kind, Base: tc.base, Message: "Propose " + tc.kind, Evidence: tc.evidence}
		raw, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), "intent.json")
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		code, out := captureStdout(t, func() int { return RunDispatchRemote([]string{"prepare", path}) })
		var request api.CollabRequest
		if code != 0 || json.Unmarshal(out, &request) != nil || request.Kind != tc.kind || request.Dispatch == nil || request.Dispatch.Kind != tc.kind {
			t.Errorf("%s: exit %d %s", tc.kind, code, out)
		}
	}
}

// A message the server would refuse is refused before any request exists, so a
// refusal of the older server can only mean the kind.
func TestRemoteNotifyChecksTheMessageBeforeSending(t *testing.T) {
	f := newRequestKindFixture(t, "notify-message-check")
	_, creating := countServerCalls(t)
	for name, message := range map[string]string{"blank": " \t\n ", "long": strings.Repeat("a", api.MaxRequestMessage+1)} {
		if _, err := NotifyRemote(f.task, message, "", "", true, 120, DispatchOptions{}); err == nil {
			t.Errorf("%s message was sent", name)
		}
	}
	for _, kind := range []string{"sync", "wrap-up"} {
		options := DispatchOptions{ID: "blank-" + kind, Kind: kind, Base: strings.Repeat("a", 40)}
		if _, err := NotifyRemote(f.task, "   ", "", "", true, 120, options); err == nil {
			t.Errorf("blank %s proposal was sent", kind)
		}
	}
	if requests := f.requests(t); len(requests) != 0 || creating.Load() != 0 {
		t.Fatalf("refused messages reached the server: %d creations, requests %+v", creating.Load(), requests)
	}
	// A dispatch kind that is not fix, sync or wrap-up never becomes a request kind.
	if _, err := NotifyRemote(f.task, "Stop", "", "", true, 120, DispatchOptions{ID: "kind-stop", Kind: "stop", Base: strings.Repeat("a", 40)}); !api.IsCode(err, api.CodeInvalidRequest) || creating.Load() != 0 {
		t.Fatalf("a stop dispatch: %v (%d creations)", err, creating.Load())
	}
	if _, err := NotifyRemote(f.task, strings.Repeat("a", api.MaxRequestMessage), "", "", true, 120, DispatchOptions{}); err != nil {
		t.Fatalf("a message at the bound: %v", err)
	}
}

// A blank or oversized intent message is refused by a non-holder prepare
// before the request is created.
func TestRemoteDispatchProposalChecksTheMessageBeforeSending(t *testing.T) {
	f := newRequestKindFixture(t, "proposal-message-check")
	_, creating := countServerCalls(t)
	for name, message := range map[string]string{"blank": "  ", "long": strings.Repeat("a", api.MaxRequestMessage+1)} {
		raw, err := json.Marshal(board.DispatchInput{ID: "proposal-" + name, TaskID: f.task, Kind: "sync", Base: strings.Repeat("a", 40), Message: message})
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), "intent.json")
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		if code, _ := captureStdout(t, func() int { return RunDispatchRemote([]string{"prepare", path}) }); code == 0 {
			t.Errorf("%s message was proposed", name)
		}
	}
	raw, err := json.Marshal(board.DispatchInput{ID: "proposal-stop", TaskID: f.task, Kind: "stop", Base: strings.Repeat("a", 40), Message: "Stop"})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "intent.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _ := captureStdout(t, func() int { return RunDispatchRemote([]string{"prepare", path}) }); code == 0 {
		t.Error("a stop dispatch was proposed")
	}
	if requests := f.requests(t); len(requests) != 0 || creating.Load() != 0 {
		t.Fatalf("refused proposals reached the server: %d creations, requests %+v", creating.Load(), requests)
	}
}

// kander request takes the note kind and never takes wrap-up, which has no
// meaning without the dispatch evidence of notify.
func TestRequestCommandCreatesNotesAndRefusesWrapUp(t *testing.T) {
	f := newRequestKindFixture(t, "request-command-kinds")
	all, _ := countServerCalls(t)
	if code := runRequest([]string{f.task, "note", "the", "group", "advanced"}); code != 0 {
		t.Fatalf("request note: exit %d", code)
	}
	requests := f.requests(t)
	if len(requests) != 1 || requests[0].Kind != api.RequestNote || requests[0].Message != "the group advanced" || requests[0].Dispatch != nil {
		t.Fatalf("note request: %+v", requests)
	}
	// None of the refused forms contacts the server.
	before := all.Load()
	if code := runRequest([]string{f.task, "wrap-up", "finish"}); code != 2 {
		t.Fatalf("request wrap-up: exit %d, want 2", code)
	}
	for _, message := range [][]string{{" ", "\t"}, {strings.Repeat("a", api.MaxRequestMessage+1)}} {
		if code := runRequest(append([]string{f.task, "note"}, message...)); code != 1 {
			t.Fatalf("request note %q: exit %d, want a local failure", message, code)
		}
	}
	if all.Load() != before {
		t.Fatalf("a refused request form contacted the server %d times", all.Load()-before)
	}
	if requests := f.requests(t); len(requests) != 1 {
		t.Fatalf("a refused request was sent: %+v", requests)
	}
}

// request list and request show print the kinds as stored, wrap-up included.
func TestRequestCommandPrintsNoteAndWrapUpKinds(t *testing.T) {
	f := newRequestKindFixture(t, "request-command-output")
	if code := runRequest([]string{f.task, "note", "status", "only"}); code != 0 {
		t.Fatalf("request note: exit %d", code)
	}
	// The server does not check wrap-up evidence when a proposal is created, so a minimal
	// wrap-up binding gives a stored wrap-up request.
	card, err := f.session.Project.Show(t.Context(), f.task)
	if err != nil {
		t.Fatal(err)
	}
	input := board.DispatchInput{ID: "output-wrap-up", TaskID: f.task, Kind: "wrap-up", Base: strings.Repeat("a", 40), Message: "Deliver it", Evidence: board.DispatchEvidence{WrapUp: &board.DispatchWrapUpBinding{}}}
	if _, err := f.session.Project.CreateRequest(t.Context(), "output-wrap-up", f.task, api.NewCollabRequest{Kind: api.RequestWrapUp, Message: input.Message, Dispatch: &input, CardRevision: card.Revision, TargetGeneration: card.Claim.Generation}); err != nil {
		t.Fatal(err)
	}
	stored := f.requests(t)
	wantKinds := map[string]string{}
	for _, r := range stored {
		wantKinds[r.ID] = r.Kind
	}
	if len(stored) != 2 || len(wantKinds) != 2 {
		t.Fatalf("stored requests: %+v", stored)
	}
	code, list := captureStdout(t, func() int { return runRequest([]string{"list", f.task}) })
	listed := map[string]string{}
	for _, line := range strings.Split(string(list), "\n") {
		if fields := strings.Fields(line); len(fields) > 1 {
			listed[fields[0]] = fields[1]
		}
	}
	if code != 0 || !maps.Equal(listed, wantKinds) {
		t.Fatalf("request list: exit %d, kinds %v, want %v\n%s", code, listed, wantKinds, list)
	}
	seen := map[string]bool{}
	for _, r := range stored {
		code, out := captureStdout(t, func() int { return runRequest([]string{"show", f.task, r.ID, "--json"}) })
		var shown api.CollabRequest
		if code != 0 || json.Unmarshal(out, &shown) != nil || shown.Kind != r.Kind {
			t.Fatalf("request show of %s: exit %d %s", r.Kind, code, out)
		}
		seen[shown.Kind] = true
	}
	if !seen[api.RequestNote] || !seen[api.RequestWrapUp] {
		t.Fatalf("kinds shown: %v", seen)
	}
}

// A resume of a task whose executor is not stopped turns into a notify; the
// request kind follows the dispatch options of the resume.
func TestRemoteResumeThatBecomesANotifyKeepsTheRequestKind(t *testing.T) {
	f := newRequestKindFixture(t, "resume-request-kind")
	for _, tc := range []struct {
		name string
		args []string
		kind string
	}{
		{"plain", []string{"--message", "Continue with the group branch"}, api.RequestNote},
		{"sync", []string{"--message", "Sync the branch", "--dispatch-id", "resume-sync", "--kind", "sync", "--base", strings.Repeat("a", 40)}, api.RequestSync},
	} {
		code, out := captureStdout(t, func() int { return RunResumeRemote(append(tc.args, f.task)) })
		var request api.CollabRequest
		if code != 0 || json.Unmarshal(out, &request) != nil || request.Kind != tc.kind {
			t.Errorf("%s: exit %d %s", tc.name, code, out)
		}
	}
}

// Lose the first committed response and block both HTTP retries and inspection
// until the command returns. The next command must recover the same proposal.
type lostProposalTransport struct {
	next         http.RoundTripper
	disconnected bool
	posts        int
}

func (l *lostProposalTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if l.disconnected {
		if r.Body != nil {
			_ = r.Body.Close()
		}
		return nil, io.ErrUnexpectedEOF
	}
	resp, err := l.next.RoundTrip(r)
	if err == nil && r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/requests") {
		l.posts++
		if l.posts == 1 {
			l.disconnected = true
			_ = resp.Body.Close()
			return nil, io.ErrUnexpectedEOF
		}
	}
	return resp, err
}

func TestRemoteDispatchProposalRecoversLostResponse(t *testing.T) {
	for _, id := range []string{"explicit-id", ""} {
		t.Run("id="+id, func(t *testing.T) {
			f := newRequestKindFixture(t, "proposal-retry")
			input := board.DispatchInput{ID: id, TaskID: f.task, Kind: "sync", Base: strings.Repeat("a", 40), Message: "Sync branch"}
			raw, err := json.Marshal(input)
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(t.TempDir(), "intent.json")
			if err := os.WriteFile(path, raw, 0o600); err != nil {
				t.Fatal(err)
			}
			lost := &lostProposalTransport{next: http.DefaultTransport}
			http.DefaultTransport = lost
			t.Cleanup(func() { http.DefaultTransport = lost.next })
			prepare := func() int { return RunDispatchRemote([]string{"prepare", path}) }
			if code, _ := captureStdout(t, prepare); code == 0 || !lost.disconnected {
				t.Fatal("expected lost proposal response")
			}
			lost.disconnected = false
			code, out := captureStdout(t, prepare)
			var recovered api.CollabRequest
			if code != 0 || json.Unmarshal(out, &recovered) != nil || recovered.Dispatch == nil {
				t.Fatalf("retry: exit=%d output=%s", code, out)
			}
			key := fmt.Sprintf("dispatch-proposal-%x", sha256.Sum256([]byte(f.task+"\x00"+recovered.Dispatch.ID)))
			requests := f.requests(t)
			if lost.posts != 1 || len(requests) != 1 || requests[0].ID != recovered.ID || recovered.ID != api.CollaborationRequestID(key) {
				t.Fatalf("posts=%d requests=%+v recovered=%+v", lost.posts, requests, recovered)
			}
		})
	}
}

func TestRemoteDispatchProposalCorrectedEvidenceReusesDispatchID(t *testing.T) {
	f := newRequestKindFixture(t, "proposal-correction")
	var evidence board.DispatchEvidence
	data, err := os.ReadFile(f.evidence)
	if err != nil || json.Unmarshal(data, &evidence) != nil {
		t.Fatalf("evidence: %v", err)
	}
	input := board.DispatchInput{ID: "fix-first", TaskID: f.task, Kind: "fix", Base: f.reviewed.Commit, Message: "Fix the finding", Evidence: evidence}
	path := filepath.Join(t.TempDir(), "intent.json")
	prepare := func(previous string) int {
		input.Evidence.Fix.Findings[0].PreviousRunID = previous
		raw, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		code, _ := captureStdout(t, func() int { return RunDispatchRemote([]string{"prepare", path}) })
		return code
	}
	if prepare("earlier") == 0 || len(f.requests(t)) != 0 {
		t.Fatal("invalid evidence created a proposal")
	}
	if prepare("") != 0 {
		t.Fatal("corrected proposal refused")
	}
	requests := f.requests(t)
	if len(requests) != 1 || requests[0].Dispatch == nil || requests[0].Dispatch.ID != input.ID {
		t.Fatalf("unexpected proposals: %+v", requests)
	}
}

func TestRemoteDispatchProposalRecoversAfterOutputFailure(t *testing.T) {
	f := newRequestKindFixture(t, "proposal-output")
	raw, err := json.Marshal(board.DispatchInput{TaskID: f.task, Kind: "sync", Base: strings.Repeat("a", 40), Message: "Sync branch"})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "intent.json")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	prepare := func() int { return RunDispatchRemote([]string{"prepare", path}) }
	// Use a read-only output file: the proposal commits but printing it fails.
	out, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	func() {
		original := os.Stdout
		os.Stdout = out
		defer func() { os.Stdout = original }()
		if prepare() == 0 {
			t.Fatal("missing output error")
		}
	}()
	first := f.requests(t)
	if len(first) != 1 {
		t.Fatalf("created %d requests", len(first))
	}
	code, data := captureStdout(t, prepare)
	var recovered api.CollabRequest
	if code != 0 || json.Unmarshal(data, &recovered) != nil || recovered.ID != first[0].ID || len(f.requests(t)) != 1 {
		t.Fatalf("retry: code=%d request=%s", code, data)
	}
}

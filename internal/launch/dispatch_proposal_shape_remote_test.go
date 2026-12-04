package launch

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
)

const shapeInvalid = "board.dispatch_evidence_invalid"

var (
	shapeFixOnly    = board.DispatchEvidence{Fix: &board.DispatchFixBinding{BatchID: "x"}}
	shapeWrapUpOnly = board.DispatchEvidence{WrapUp: &board.DispatchWrapUpBinding{}}
	shapeBoth       = board.DispatchEvidence{Fix: &board.DispatchFixBinding{BatchID: "x"}, WrapUp: &board.DispatchWrapUpBinding{}}
)

// writeShapeJSON writes v as a JSON file and returns its path.
func writeShapeJSON(t *testing.T, name string, v any) string {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// jsonError returns the error object a --json command wrote to stderr.
func jsonError(t *testing.T, stderr string) command.Notice {
	t.Helper()
	scanner := bufio.NewScanner(strings.NewReader(stderr))
	for scanner.Scan() {
		var line struct {
			Error *command.Notice `json:"error"`
		}
		if json.Unmarshal(scanner.Bytes(), &line) == nil && line.Error != nil {
			return *line.Error
		}
	}
	t.Fatalf("no JSON error on stderr:\n%s", stderr)
	return command.Notice{}
}

// assertNotCreated checks that no request creation reached the server and the card has no
// request.
func assertNotCreated(t *testing.T, f requestKindFixture, creating *atomic.Int32) {
	t.Helper()
	if requests := f.requests(t); creating.Load() != 0 || len(requests) != 0 {
		t.Fatalf("a refused proposal was sent: %d creations, requests %+v", creating.Load(), requests)
	}
}

func TestShapeRefusalKeysAreInTheCatalog(t *testing.T) {
	t.Setenv(config.EnvLang, "en")
	t.Setenv(config.EnvLangCLI, "1")
	for _, key := range []string{
		"remote.notify_round_default_fix", "remote.notify_round_shape_fix", "remote.notify_round_shape_wrap-up", "remote.notify_round_shape_sync",
		"remote.dispatch_proposal_shape_fix", "remote.dispatch_proposal_shape_wrap-up", "remote.dispatch_proposal_shape_sync",
	} {
		if config.Text(key) == key {
			t.Errorf("%s is missing from the catalog", key)
		}
	}
}

// A new dispatch round whose evidence does not match its effective kind is refused before
// anything is sent.
func TestRemoteNotifyRefusesAMismatchedShapeBeforeSending(t *testing.T) {
	f := newRequestKindFixture(t, "notify-shape")
	sha := strings.Repeat("a", 40)
	_, creating := countServerCalls(t)
	for _, tc := range []struct {
		name, kind string
		evidence   *board.DispatchEvidence
		key        string
	}{
		{"a base only", "", nil, "remote.notify_round_default_fix"},
		{"b fix with wrap-up", "fix", &shapeWrapUpOnly, "remote.notify_round_shape_fix"},
		{"c fix with both", "fix", &shapeBoth, "remote.notify_round_shape_fix"},
		{"d wrap-up without evidence", "wrap-up", nil, "remote.notify_round_shape_wrap-up"},
		{"e wrap-up with fix", "wrap-up", &shapeFixOnly, "remote.notify_round_shape_wrap-up"},
		{"f sync with fix", "sync", &shapeFixOnly, "remote.notify_round_shape_sync"},
		{"g sync with wrap-up", "sync", &shapeWrapUpOnly, "remote.notify_round_shape_sync"},
	} {
		options := DispatchOptions{Kind: tc.kind, Base: sha}
		if tc.evidence != nil {
			options.EvidenceFile = writeShapeJSON(t, "evidence.json", tc.evidence)
		}
		_, err := NotifyRemote(f.task, "Round "+tc.name, "", "", true, 120, options)
		if err == nil {
			t.Errorf("%s: the round was sent", tc.name)
			continue
		}
		if code, message := command.Describe(err); code != shapeInvalid || message != config.Text(tc.key) {
			t.Errorf("%s: %q %q", tc.name, code, message)
		}
	}
	assertNotCreated(t, f, creating)
}

// The refusal sends nothing, so the dispatch ID it named still takes a new proposal.
func TestRemoteNotifyShapeRefusalDoesNotUseTheDispatchID(t *testing.T) {
	f := newRequestKindFixture(t, "notify-shape-id")
	sha := strings.Repeat("a", 40)
	if _, err := NotifyRemote(f.task, "Wrap up", "", "", true, 120, DispatchOptions{ID: "shape-d", Kind: "wrap-up", Base: sha}); err == nil {
		t.Fatal("a wrap-up round without evidence was sent")
	}
	if _, err := NotifyRemote(f.task, "Sync instead", "", "", true, 120, DispatchOptions{ID: "shape-d", Kind: "sync", Base: sha}); err != nil {
		t.Fatal(err)
	}
	if requests := requestsWithDispatch(t, f.session, f.task, "shape-d"); len(requests) != 1 || requests[0].Kind != api.RequestSync {
		t.Fatalf("requests of the dispatch ID: %+v", requests)
	}
}

// A same-ID retry returns the stored proposal without the check, also when it omits --kind; a
// retry with other material is still refused as a changed proposal.
func TestRemoteNotifyReplayIsNotShapeChecked(t *testing.T) {
	f := newRequestKindFixture(t, "notify-shape-replay")
	_, creating := countServerCalls(t)
	first, err := NotifyRemote(f.task, "Sync the branch", "", "", true, 120, DispatchOptions{ID: "shape-r", Kind: "sync", Base: strings.Repeat("a", 40)})
	if err != nil {
		t.Fatal(err)
	}
	created := creating.Load()
	again, err := NotifyRemote(f.task, "Sync the branch", "", "", true, 120, DispatchOptions{ID: "shape-r"})
	if err != nil || again.ID != first.ID || creating.Load() != created {
		t.Fatalf("replay: %+v %v (%d creations, was %d)", again, err, creating.Load(), created)
	}
	if requests := requestsWithDispatch(t, f.session, f.task, "shape-r"); len(requests) != 1 {
		t.Fatalf("requests of the dispatch ID: %+v", requests)
	}
	_, err = NotifyRemote(f.task, "Sync the branch", "", "", true, 120, DispatchOptions{ID: "shape-r", Kind: "sync", EvidenceFile: writeShapeJSON(t, "fix.json", shapeFixOnly)})
	if err == nil {
		t.Fatal("changed material was accepted")
	}
	if code, message := command.Describe(err); code != api.CodeIdempotencyMismatch || !strings.Contains(message, config.Text("remote.dispatch_proposal_changed")) {
		t.Fatalf("changed material: %q %q", code, message)
	}
}

// A wrap-up round with a wrap-up binding passes the shape check; the fixture has no
// integration, so a later check may still refuse it.
func TestRemoteNotifyMatchingWrapUpPassesTheShapeCheck(t *testing.T) {
	f := newRequestKindFixture(t, "notify-shape-wrap-up")
	options := DispatchOptions{ID: "shape-w", Kind: "wrap-up", Base: strings.Repeat("a", 40), EvidenceFile: writeShapeJSON(t, "wrap-up.json", shapeWrapUpOnly)}
	if _, err := NotifyRemote(f.task, "Wrap up", "", "", true, 120, options); err != nil && strings.Contains(err.Error(), config.Text("remote.notify_round_shape_wrap-up")) {
		t.Fatalf("a matching wrap-up was refused by the shape check: %v", err)
	}
}

// A resume that only queues takes the same check, through notify.
func TestRemoteQueuedResumeRefusesAMismatchedShape(t *testing.T) {
	f := newRequestKindFixture(t, "resume-shape")
	_, creating := countServerCalls(t)
	code, stdout, stderr := commandtest.Capture(func() int {
		return RunResumeRemote([]string{"--json", "--dispatch-id", "shape-resume", "--kind", "wrap-up", "--base", strings.Repeat("a", 40), "--message", "Wrap up", f.task})
	})
	if code != 1 || stdout != "" {
		t.Fatalf("exit %d\n%s\n%s", code, stdout, stderr)
	}
	if e := jsonError(t, stderr); e.Code != shapeInvalid || !strings.Contains(e.Message, config.Text("remote.notify_round_shape_wrap-up")) {
		t.Fatalf("error %+v", e)
	}
	assertNotCreated(t, f, creating)
}

func shapeIntent(t *testing.T, f requestKindFixture, id, kind string, evidence board.DispatchEvidence) string {
	t.Helper()
	return writeShapeJSON(t, "intent.json", board.DispatchInput{ID: id, TaskID: f.task, Kind: kind, Base: strings.Repeat("a", 40), Message: "Propose " + kind, Evidence: evidence})
}

// A non-holder prepare refuses a new proposal whose evidence does not match its kind before the
// request is created.
func TestRemoteDispatchProposalRefusesAMismatchedShape(t *testing.T) {
	f := newRequestKindFixture(t, "proposal-shape")
	_, creating := countServerCalls(t)
	for _, tc := range []struct {
		name, kind string
		evidence   board.DispatchEvidence
	}{
		{"p1 wrap-up without evidence", "wrap-up", board.DispatchEvidence{}},
		{"p2 wrap-up with fix", "wrap-up", shapeFixOnly},
		{"p3 sync with fix", "sync", shapeFixOnly},
		{"p4 fix without evidence", "fix", board.DispatchEvidence{}},
	} {
		path := shapeIntent(t, f, "", tc.kind, tc.evidence)
		code, stdout, stderr := commandtest.Capture(func() int { return RunDispatchRemote([]string{"prepare", "--json", path}) })
		if code != 1 || stdout != "" {
			t.Errorf("%s: exit %d\n%s\n%s", tc.name, code, stdout, stderr)
			continue
		}
		if e := jsonError(t, stderr); e.Code != shapeInvalid || !strings.Contains(e.Message, config.Text("remote.dispatch_proposal_shape_"+tc.kind)) {
			t.Errorf("%s: error %+v", tc.name, e)
		}
	}
	// A wrap-up binding on a sync intent may be refused first by the integration check.
	path := shapeIntent(t, f, "", "sync", shapeWrapUpOnly)
	if code, stdout, stderr := commandtest.Capture(func() int { return RunDispatchRemote([]string{"prepare", "--json", path}) }); code == 0 {
		t.Errorf("p5 sync with wrap-up was proposed\n%s\n%s", stdout, stderr)
	}
	assertNotCreated(t, f, creating)
}

// The refused intent created nothing, so its dispatch ID still takes a new proposal.
func TestRemoteDispatchProposalShapeRefusalDoesNotUseTheDispatchID(t *testing.T) {
	f := newRequestKindFixture(t, "proposal-shape-id")
	if code, _, _ := commandtest.Capture(func() int {
		return RunDispatchRemote([]string{"prepare", shapeIntent(t, f, "shape-p", "wrap-up", board.DispatchEvidence{})})
	}); code != 1 {
		t.Fatalf("a wrap-up intent without evidence: exit %d", code)
	}
	if code, stdout, stderr := commandtest.Capture(func() int {
		return RunDispatchRemote([]string{"prepare", shapeIntent(t, f, "shape-p", "sync", board.DispatchEvidence{})})
	}); code != 0 {
		t.Fatalf("sync intent: exit %d\n%s\n%s", code, stdout, stderr)
	}
	if requests := requestsWithDispatch(t, f.session, f.task, "shape-p"); len(requests) != 1 || requests[0].Kind != api.RequestSync {
		t.Fatalf("requests of the dispatch ID: %+v", requests)
	}
}

// A byte-identical retry returns the stored proposal unchecked, also one an older client created
// with a shape this client refuses.
func TestRemoteDispatchProposalReplayIsNotShapeChecked(t *testing.T) {
	f := newRequestKindFixture(t, "proposal-shape-replay")
	card, err := f.session.Project.Show(t.Context(), f.task)
	if err != nil {
		t.Fatal(err)
	}
	input := board.DispatchInput{ID: "shape-q", TaskID: f.task, Kind: "wrap-up", Base: strings.Repeat("a", 40), Message: "Wrap up"}
	stored, err := f.session.Project.CreateRequest(t.Context(), "shape-replay", f.task, api.NewCollabRequest{Kind: api.RequestWrapUp, Message: input.Message, Dispatch: &input, CardRevision: card.Revision, TargetGeneration: card.Claim.Generation})
	if err != nil {
		t.Fatal(err)
	}
	_, creating := countServerCalls(t)
	path := writeShapeJSON(t, "intent.json", input)
	code, stdout, stderr := commandtest.Capture(func() int { return RunDispatchRemote([]string{"prepare", path}) })
	var request api.CollabRequest
	if code != 0 || json.Unmarshal([]byte(stdout), &request) != nil || request.ID != stored.ID || creating.Load() != 0 {
		t.Fatalf("replay: exit %d, %d creations\n%s\n%s", code, creating.Load(), stdout, stderr)
	}
}

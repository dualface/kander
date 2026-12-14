//go:build unix

package review

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

var publicationIDPattern = regexp.MustCompile(`review-[0-9a-f]{64}`)

// prepared has the coordinator prepare a joint publication through the client
// entry the evidence commands use, and returns the publication the server stored.
func (r *coordinatedRun) prepared(operation string, payload any) api.Publication {
	r.t.Helper()
	_, err := r.coordinate.ReviewAuthority(r.t.Context(), operation, payload, r.ids[:1])
	return r.stored(err)
}

// stored reads the publication that the wait for the holder names.
func (r *coordinatedRun) stored(err error) api.Publication {
	r.t.Helper()
	testassert.True(r.t, api.IsCode(err, api.CodeEvidenceIncomplete), "want a wait for the holder: %v", err)
	id := publicationIDPattern.FindString(err.Error())
	testassert.NotEq(r.t, id, "", "wait omits the publication: %v", err)
	publication, err := r.holder.Project.Publication(r.t.Context(), id)
	testassert.NoErr(r.t, err)
	return publication
}

// view reads the publication as a process with no credential does, and decodes
// what the command prints into generic JSON, as a reader of its stdout would.
func (r *coordinatedRun) view(id string) map[string]any {
	r.t.Helper()
	view, err := readPublicationView(r.t.Context(), r.stranger, id)
	testassert.NoErr(r.t, err)
	return decoded(r.t, view)
}

func decoded(t *testing.T, value any) map[string]any {
	t.Helper()
	data := testkit.MarshalJSON(t, value)
	object := testkit.UnmarshalJSON[map[string]any](t, data)
	return object
}

// at follows object keys and array indexes (as decimal text) from value.
func at(t *testing.T, value any, path ...string) any {
	t.Helper()
	for _, step := range path {
		switch v := value.(type) {
		case map[string]any:
			next, found := v[step]
			testassert.True(t, found, "no %q in %v", step, v)
			value = next
		case []any:
			index, err := strconv.Atoi(step)
			testassert.False(t, err != nil || index < 0 || index >= len(v), "no index %q in %v", step, v)
			value = v[index]
		default:
			t.Fatalf("cannot step into %v at %q", value, step)
		}
	}
	return value
}

// Each operation prints the operation, the digest and the members the server stored, and
// the points of its material.
func TestPublicationViewPrintsTheStoredMaterial(t *testing.T) {
	r := newCoordinatedRun(t, 1)
	unlock, err := r.store.Lock("coordinated-run")
	testassert.NoErr(t, err)
	defer unlock()
	requirements := map[string]string{"PMQA": "required", "Security": "N/A: repository policy"}
	_, _, err = r.store.Prepare(r.input(), requirements, nil, map[string][]byte{"task-context.md": []byte("frozen task")}, "test")
	prepare := r.stored(err)
	plan := board.ReviewPlan{Schema: 1, PlanID: "view-plan", Author: "coordinator", Basis: "view fixture", CWD: "/host-a/clone", ReportLanguage: "en", TaskIDs: r.ids, Batches: []board.ReviewPlanBatch{{BatchID: "view-batch", TaskIDs: r.ids, Base: coordinatedBase, TargetCommit: coordinatedHead, Requirements: requirements}}}
	closing := map[string]any{
		"request":  board.ReviewCloseRequest{BatchID: "coordinated-batch", ExpectedRevision: 3, ViewHash: strings.Repeat("a", 64), Author: "coordinator", Roles: map[string]board.ReviewRoleConclusion{}},
		"evidence": board.ReviewGitEvidence{CWD: "/host-a/clone", Head: coordinatedHead, VerifiedAt: "2026-11-20T00:00:00Z", Edges: []board.ReviewGitEdge{{Ancestor: coordinatedBase, Descendant: coordinatedHead}}},
	}
	assignment := board.ReviewAssignment{RunID: "coordinated-run", BatchID: "coordinated-batch", Author: "coordinator", Basis: "view fixture", Items: map[string][]string{r.ids[0]: {"finding-1"}}}
	cases := []struct {
		publication api.Publication
		points      map[string]any
	}{
		{r.prepared("review-plan", plan), map[string]any{"plan_id": "view-plan", "batches/0/batch_id": "view-batch", "batches/0/task_ids/0": r.ids[0]}},
		{r.prepared("review-close:coordinated-batch", closing), map[string]any{"request/batch_id": "coordinated-batch", "evidence/head": coordinatedHead, "evidence/edges/0/ancestor": coordinatedBase}},
		{r.prepared("review-assign", assignment), map[string]any{"run_id": "coordinated-run", "items/" + r.ids[0] + "/0": "finding-1"}},
		{r.prepared("review-publish:coordinated-run", "coordinated-run"), map[string]any{"": "coordinated-run"}},
		{prepare, map[string]any{"input/run_id": "coordinated-run", "input/batch_id": "coordinated-batch", "requirements/PMQA": "required"}},
		{r.prepared("review-aggregate:coordinated-batch", "coordinated-batch"), map[string]any{"": "coordinated-batch"}},
	}
	for _, c := range cases {
		t.Run(c.publication.Operation, func(t *testing.T) {
			got := r.view(c.publication.ID)
			testassert.False(t, got["publication_id"] != c.publication.ID || got["operation"] != c.publication.Operation || got["digest"] != c.publication.Digest || got["status"] != "prepared", "view=%v, stored=%+v", got, c.publication)
			testassert.Eq(t, got["sanitized"], false, "clean material marked sanitized")
			if created, err := time.Parse(time.RFC3339Nano, got["created_at"].(string)); err != nil || !created.Equal(c.publication.CreatedAt) {
				t.Fatalf("created_at %v, stored %v", got["created_at"], c.publication.CreatedAt)
			}
			member := c.publication.Members[0]
			want := map[string]any{"task_id": member.TaskID, "revision": float64(member.Revision), "generation": float64(member.Generation), "confirmed": false, "stale": false}
			members := got["members"].([]any)
			testassert.False(t, len(members) != 1 || !equalObjects(members[0].(map[string]any), want), "members=%v, want %v", members, want)
			for path, value := range c.points {
				var steps []string
				if path != "" {
					steps = strings.Split(path, "/")
				}
				if found := at(t, got["payload"], steps...); found != value {
					t.Fatalf("payload %q = %v, want %v (payload %v)", path, found, value, got["payload"])
				}
			}
		})
	}
}

func equalObjects(a, b map[string]any) bool {
	left, _ := json.Marshal(a)
	right, _ := json.Marshal(b)
	return string(left) == string(right)
}

// The files of a review-prepare material are printed as a name, a length and a digest
// each: no content, and two names that are equal once cleaned keep two entries.
func TestPublicationViewSummarizesOriginalsWithoutContent(t *testing.T) {
	r := newCoordinatedRun(t, 1)
	content := "SECRET-FILE-CONTENT\n"
	originals := map[string][]byte{"task-context.md": []byte(content), "x<U+0001>.md": []byte("literal"), "x\x01.md": []byte("control")}
	request := api.ReviewPrepare{Input: r.input(), Requirements: map[string]string{"PMQA": "required"}, Originals: originals, Version: "test", WriterHash: strings.Repeat("b", 64)}
	_, err := r.coordinate.PrepareReviewAuthority(t.Context(), request, r.ids[:1], "")
	publication := r.stored(err)
	view, err := readPublicationView(t.Context(), r.stranger, publication.ID)
	testassert.NoErr(t, err)
	printed := testkit.MarshalJSON(t, view)
	for _, leaked := range []string{"SECRET-FILE-CONTENT", "literal", "control", "U0VDUkVU"} {
		testassert.NotContains(t, string(printed), leaked, "the output holds file content")
	}
	files, ok := at(t, decoded(t, view), "payload", "originals").([]any)
	testassert.False(t, !ok || len(files) != 3, "originals=%v, want three entries", files)
	sum := sha256.Sum256([]byte(content))
	first := files[0].(map[string]any)
	testassert.False(t, len(first) != 3 || first["name"] != "task-context.md" || first["bytes"] != float64(len(content)) || first["sha256"] != hex.EncodeToString(sum[:]), "first entry=%v", first)
	for _, file := range files[1:] {
		testassert.Eq(t, file.(map[string]any)["name"], "x<U+0001>.md", "name")
	}
	testassert.Eq(t, view.Sanitized, true, "a cleaned file name left sanitized false")
}

// The material is written by the orchestrator. Whatever it holds, the strings a reader
// decodes from the output carry none of the characters that steer a terminal or a reader.
func TestPublicationViewCleansUntrustedText(t *testing.T) {
	hostile := "esc\x1b|bell\x07|nul\x00|del\x7f|c1\u0085|csi\x1b[31mred\x1b[0m|osc\x1b]0;title\x07|osc-st\x1b]8;;http://x\x1b\\|rlo‮|rli⁧|lrm‎|rlm‏|alm؜|ok\tline\nend"
	r := newCoordinatedRun(t, 1)
	payload := map[string]any{"note": hostile, "list": []string{hostile}, hostile: "value", "nested": map[string]any{hostile: hostile}, "count": json.Number("12345678901234567890")}
	publication := r.prepared("review-assign", payload)
	view, err := readPublicationView(t.Context(), r.stranger, publication.ID)
	testassert.NoErr(t, err)
	got := decoded(t, view)
	testassert.Eq(t, got["sanitized"], true, "sanitized")
	texts := stringsOf(got)
	testassert.NotEq(t, len(texts), 0, "the view has no strings")
	for _, s := range texts {
		for _, r := range s {
			testassert.False(t, unsafeRune(r), "the decoded string %q holds %U", s, r)
		}
	}
	note := at(t, got["payload"], "note").(string)
	for _, marker := range []string{"<U+001B>", "<U+0007>", "<U+0000>", "<U+007F>", "<U+0085>", "<U+202E>", "<U+2067>", "<U+200E>", "<U+200F>", "<U+061C>", "ok\tline\nend"} {
		testassert.Contains(t, note, marker, "note")
	}
	// A whole escape sequence is one marker, not a marker and the rest of the sequence.
	for _, rest := range []string{"[31m", "]0;title", "http://x"} {
		testassert.NotContains(t, note, rest, "note")
	}
	// A number keeps every digit it was stored with.
	printed, err := json.Marshal(view)
	testassert.False(t, err != nil || !strings.Contains(string(printed), `"count":12345678901234567890`), "count was rewritten: %s %v", printed, err)
	if clean := r.view(r.prepared("review-assign", map[string]any{"note": "plain"}).ID); clean["sanitized"] != false {
		t.Fatalf("clean material: sanitized=%v", clean["sanitized"])
	}
}

// stringsOf collects every string value and object key of a decoded JSON value.
func stringsOf(value any) []string {
	switch v := value.(type) {
	case string:
		return []string{v}
	case []any:
		var out []string
		for _, item := range v {
			out = append(out, stringsOf(item)...)
		}
		return out
	case map[string]any:
		var out []string
		for key, item := range v {
			out = append(out, key)
			out = append(out, stringsOf(item)...)
		}
		return out
	}
	return nil
}

// A string above 4096 characters prints its start with its length and digest; one of exactly
// 4096 characters prints whole.
func TestPublicationViewTruncatesLongText(t *testing.T) {
	r := newCoordinatedRun(t, 1)
	exact := strings.Repeat("界", 4096)
	long := strings.Repeat("界", 4097)
	got := r.view(r.prepared("review-assign", map[string]any{"exact": exact, "long": long}).ID)
	testassert.Eq[any](t, at(t, got["payload"], "exact"), exact, "a value of 4096 characters was cut")
	cut := at(t, got["payload"], "long").(map[string]any)
	sum := sha256.Sum256([]byte(long))
	testassert.False(t, len(cut) != 4 || cut["text"] != exact || cut["truncated"] != true || cut["length"] != float64(4097) || cut["sha256"] != hex.EncodeToString(sum[:]), "long value printed as %v", cut)
}

// confirmed reads only the confirmation records of the publication; stale reads the card of
// each member now.
func TestPublicationViewConfirmedAndStale(t *testing.T) {
	member := func(got map[string]any) map[string]any { return at(t, got, "members", "0").(map[string]any) }
	prepare := func(t *testing.T) (*coordinatedRun, api.Publication) {
		r := newCoordinatedRun(t, 1)
		return r, r.prepared("review-assign", board.ReviewAssignment{RunID: "coordinated-run", BatchID: "coordinated-batch", Author: "coordinator", Basis: "stale fixture", Items: map[string][]string{}})
	}
	confirm := func(t *testing.T, r *coordinatedRun, publication api.Publication) {
		t.Helper()
		testassert.NoErr(t, testassert.ErrOf(r.holder.ConfirmReviewPublication(t.Context(), publication.ID, r.ids[0])))
	}
	t.Run("before and after the confirmation", func(t *testing.T) {
		r, publication := prepare(t)
		got := member(r.view(publication.ID))
		testassert.False(t, got["confirmed"] != false || got["stale"] != false, "unconfirmed member=%v", got)
		confirm(t, r, publication)
		if got := member(r.view(publication.ID)); got["confirmed"] != true || got["stale"] != false {
			t.Fatalf("confirmed member=%v", got)
		}
	})
	t.Run("the card changed after the confirmation", func(t *testing.T) {
		r, publication := prepare(t)
		confirm(t, r, publication)
		card, err := r.holder.Project.Show(t.Context(), r.ids[0])
		testassert.NoErr(t, err)
		own, _, err := r.holder.Credential(r.ids[0])
		testassert.NoErr(t, err)
		testassert.NoErr(t, testassert.ErrOf(r.holder.Project.PutDocument(t.Context(), "", r.ids[0], api.Document{Path: "spec.md", Text: card.Text + "\nNote.\n", ExpectedRevision: card.Revision}, own.Claim())))
		// The confirmation record is unchanged; the card is not the version it names.
		got := member(r.view(publication.ID))
		testassert.False(t, got["confirmed"] != true || got["stale"] != true, "member of a changed card=%v", got)
	})
	t.Run("another execution took the card over", func(t *testing.T) {
		now := time.Now()
		coordinatedClock = func() time.Time { return now }
		t.Cleanup(func() { coordinatedClock = nil })
		r, publication := prepare(t)
		confirm(t, r, publication)
		// The lease of the first execution runs out and a second execution takes the card.
		now = now.Add(24 * time.Hour)
		own, _, err := r.holder.Credential(r.ids[0])
		testassert.NoErr(t, err)
		next, err := r.coordinate.Project.Takeover(t.Context(), "stale-takeover", r.ids[0], api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-b", ExecutionID: "second-execution", Owner: "codex", Decision: "stale fixture", ExpectedGeneration: own.Generation})
		testassert.False(t, err != nil || next.Claim.Generation == own.Generation, "takeover: %+v %v", next, err)
		got := member(r.view(publication.ID))
		testassert.False(t, got["stale"] != true, "member of a card another execution holds=%v", got)
	})
	t.Run("the card has no live claim", func(t *testing.T) {
		r, publication := prepare(t)
		own, _, err := r.holder.Credential(r.ids[0])
		testassert.NoErr(t, err)
		testassert.NoErr(t, testassert.ErrOf(r.holder.Project.Move(t.Context(), "", r.ids[0], api.Move{State: "trash", Result: "trashed", Reason: "left the batch", Decision: "stale fixture"}, own.Claim())))
		got := member(r.view(publication.ID))
		testassert.False(t, got["stale"] != true, "member of a card with no claim=%v", got)
	})
}

func TestMemberConfirmedNeedsARecordThatMatchesThePublicationAndTheMember(t *testing.T) {
	member := api.PublicationMember{TaskID: "task", Revision: 4, Generation: 2}
	approval := api.PublicationApproval{TaskID: "task", Digest: "digest", Revision: 4, Generation: 2}
	publication := func(a *api.PublicationApproval) api.Publication {
		p := api.Publication{Digest: "digest", Approvals: map[string]api.PublicationApproval{}}
		if a != nil {
			p.Approvals["task"] = *a
		}
		return p
	}
	other := func(change func(*api.PublicationApproval)) *api.PublicationApproval {
		a := approval
		change(&a)
		return &a
	}
	for name, c := range map[string]struct {
		publication api.Publication
		want        bool
	}{
		"no record":          {publication(nil), false},
		"matching record":    {publication(&approval), true},
		"another digest":     {publication(other(func(a *api.PublicationApproval) { a.Digest = "changed" })), false},
		"another revision":   {publication(other(func(a *api.PublicationApproval) { a.Revision = 5 })), false},
		"another generation": {publication(other(func(a *api.PublicationApproval) { a.Generation = 3 })), false},
	} {
		got := remote.MemberConfirmed(c.publication, member)
		testassert.CheckFalse(t, got != c.want, "%s: confirmed=%v, want %v", name, got, c.want)
	}
}

// The confirm result names the operation and the members that still wait.
func TestConfirmResultListsTheMembersThatStillWait(t *testing.T) {
	r := newCoordinatedRunKeeping(t, 2, 2, true)
	_, err := r.coordinate.ReviewAuthority(t.Context(), "review-assign", board.ReviewAssignment{RunID: "coordinated-run", BatchID: "coordinated-batch", Author: "coordinator", Basis: "two members", Items: map[string][]string{}}, r.ids)
	publication := r.stored(err)
	first, err := confirmPublication(t.Context(), r.holder, publication.ID, r.ids[0])
	testassert.NoErr(t, err)
	if first.Operation != "review-assign" || first.Status != "confirmed" || first.Digest != publication.Digest || first.TaskID != r.ids[0] || !slices.Equal(first.Pending, r.ids[1:]) {
		t.Fatalf("first=%+v, want %s pending", first, r.ids[1])
	}
	second, err := confirmPublication(t.Context(), r.holder, publication.ID, r.ids[1])
	testassert.NoErr(t, err)
	testassert.False(t, second.Pending == nil || len(second.Pending) != 0, "second=%+v, want an empty pending array", second)
	printed, err := json.Marshal(second)
	testassert.False(t, err != nil || !strings.Contains(string(printed), `"pending":[]`), "printed=%s %v", printed, err)
}

// A file the client left empty is a nil byte slice, which JSON writes as null: it prints as an
// entry of zero bytes, and the other files stay readable.
func TestPublicationViewReadsAnEmptyOriginal(t *testing.T) {
	r := newCoordinatedRun(t, 1)
	request := api.ReviewPrepare{Input: r.input(), Requirements: map[string]string{"PMQA": "required"}, Originals: map[string][]byte{"review-context.md": nil, "task-context.md": []byte("frozen")}, Version: "test", WriterHash: strings.Repeat("b", 64)}
	_, err := r.coordinate.PrepareReviewAuthority(t.Context(), request, r.ids[:1], "")
	publication := r.stored(err)
	testassert.Contains(t, string(publication.Payload), `"review-context.md":null`, "the stored material does not hold the null")
	files := at(t, r.view(publication.ID), "payload", "originals").([]any)
	empty := sha256.Sum256(nil)
	first := files[0].(map[string]any)
	testassert.False(t, len(files) != 2 || first["name"] != "review-context.md" || first["bytes"] != float64(0) || first["sha256"] != hex.EncodeToString(empty[:]), "originals=%v", files)
}

const hangs = time.Duration(-1)

func ms(v float64) time.Duration { return time.Duration(v * float64(time.Millisecond)) }

type simRead struct {
	start, budget time.Duration
	completed     bool
}

// recheckSim is a controlled clock with process snapshots that take simulated time. A snapshot samples the
// process table when its read starts. It serves one member, which is alive until exitAt, and it is canceled
// when its budget ends first. Nothing here depends on the real clock.
type recheckSim struct {
	at        time.Duration
	snapshot  func(start time.Duration, call int) time.Duration
	exitAt    time.Duration
	overshoot time.Duration
	failAt    map[int]error
	readDelay time.Duration // scheduling delay before a read creates its context
	reads     []simRead
}

func constSnapshot(d time.Duration) func(time.Duration, int) time.Duration {
	return func(time.Duration, int) time.Duration { return d }
}

func newSim(snapshot time.Duration, exitAt time.Duration) *recheckSim {
	return &recheckSim{snapshot: constSnapshot(snapshot), exitAt: exitAt}
}

var simBase = time.Date(2026, 11, 22, 0, 0, 0, 0, time.UTC)

func (s *recheckSim) clock() recheckClock {
	return recheckClock{
		now: func() time.Time { return simBase.Add(s.at) },
		sleep: func(d time.Duration) {
			s.at += d + s.overshoot
		},
		table: s.table,
	}
}

func (s *recheckSim) table(limit time.Duration, hard time.Time) (map[int]procInfo, error) {
	call := len(s.reads)
	s.at += s.readDelay
	start := s.at
	if !hard.IsZero() {
		limit = min(limit, hard.Sub(simBase.Add(start)))
	}
	if err := s.failAt[call]; err != nil {
		s.reads = append(s.reads, simRead{start: start, budget: limit})
		return nil, err
	}
	took := s.snapshot(start, call)
	if limit <= 0 || took == hangs || took >= limit {
		s.reads = append(s.reads, simRead{start: start, budget: limit})
		s.at += max(limit, 0)
		return nil, context.DeadlineExceeded
	}
	s.reads = append(s.reads, simRead{start: start, budget: limit, completed: true})
	s.at += took
	if start >= s.exitAt {
		return map[int]procInfo{}, nil
	}
	return map[int]procInfo{100: member("a")}, nil
}

func (s *recheckSim) completed() int {
	n := 0
	for _, r := range s.reads {
		if r.completed {
			n++
		}
	}
	return n
}

func (s *recheckSim) positiveReads() []simRead {
	var reads []simRead
	for _, r := range s.reads {
		if r.budget > 0 {
			reads = append(reads, r)
		}
	}
	return reads
}

// baselineRecheck is the schedule of v1.1.0 to v1.5.2, kept as the comparison for the extended schedule. It
// returns true when the result would be rejected.
func baselineRecheck(c recheckClock) bool {
	deadline := c.now().Add(reviewerRecheckLimit)
	for {
		table, err := c.table(min(recheckSnapshotLimit, deadline.Sub(c.now())), time.Time{})
		if err != nil {
			return true
		}
		if len(table) == 0 {
			return false
		}
		if deadline.Sub(c.now()) < recheckPollInterval+recheckSnapshotLimit {
			return true
		}
		c.sleep(recheckPollInterval)
	}
}

// runRecheck runs the recheck of the observer against the simulation.
func runRecheck(s *recheckSim) (collection processCollection, empty bool) {
	return newGroupObserver(fakeGroup(), s.clock()).collect(true)
}

func baselineRejects(s *recheckSim) bool { return baselineRecheck(s.clock()) }

func TestRecheckUsesTheFullWindow(t *testing.T) {
	for _, tc := range []struct {
		name         string
		sim          func() *recheckSim
		baselineFail bool
		completed    int
	}{
		{"fast snapshot, exit at 700", func() *recheckSim { return newSim(ms(5), ms(700)) }, true, 0},
		{"snapshot 201, exit at 400", func() *recheckSim { return newSim(ms(201), ms(400)) }, true, 0},
		{"slow first snapshot 465, then fast", func() *recheckSim {
			s := newSim(ms(5), ms(100))
			s.snapshot = func(_ time.Duration, call int) time.Duration {
				if call == 0 {
					return ms(465)
				}
				return ms(5)
			}
			return s
		}, true, 2},
		{"snapshot 480 each", func() *recheckSim { return newSim(ms(480), ms(100)) }, true, 2},
		{"snapshot 400, exit at 430", func() *recheckSim { return newSim(ms(400), ms(430)) }, false, 0},
		{"first snapshot 449.5 with 1 ms overshoot", func() *recheckSim {
			s := newSim(ms(5), ms(100))
			s.overshoot = ms(1)
			s.snapshot = func(_ time.Duration, call int) time.Duration {
				if call == 0 {
					return ms(449.5)
				}
				return ms(460)
			}
			return s
		}, false, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			testassert.Eq(t, baselineRejects(tc.sim()), tc.baselineFail, "baseline rejects")
			s := tc.sim()
			collection, empty := runRecheck(s)
			testassert.False(t, collection.lingering || !empty || collection.evidence.Observation.Failed, "%+v reads=%+v", collection, s.reads)
			if tc.completed != 0 && s.completed() != tc.completed {
				t.Fatalf("completed observations = %d, want %d: %+v", s.completed(), tc.completed, s.reads)
			}
		})
	}
}

func TestRecheckKeepsAnAliveMemberRejected(t *testing.T) {
	s := newSim(ms(5), time.Hour)
	collection, empty := runRecheck(s)
	got := outcomes(collection.evidence)
	testassert.False(t, !collection.lingering || empty || collection.evidence.Observation.Failed || got["100/a"] != memberLeftover, "%+v %v", collection, got)
	testassert.False(t, s.at > reviewerRecheckLimit || s.at < reviewerRecheckLimit-recheckSnapshotLimit, "recheck ended at %v", s.at)
}

func TestRecheckWithSlowSnapshotsReadsTwice(t *testing.T) {
	s := newSim(ms(400), time.Hour)
	collection, _ := runRecheck(s)
	testassert.False(t, !collection.lingering || len(s.reads) != 2 || s.at != ms(850), "reads=%+v end=%v", s.reads, s.at)
}

func TestTruncatedObservationJudgesTheLastCompletedOne(t *testing.T) {
	for _, tc := range []struct {
		name  string
		sim   func() *recheckSim
		reads int
	}{
		{"single completed observation", func() *recheckSim {
			s := newSim(ms(5), time.Hour)
			s.overshoot = ms(40)
			s.snapshot = func(_ time.Duration, call int) time.Duration {
				if call == 0 {
					return ms(440)
				}
				return hangs
			}
			return s
		}, 2},
		{"several completed observations", func() *recheckSim {
			s := newSim(ms(5), time.Hour)
			s.snapshot = func(start time.Duration, _ int) time.Duration {
				if start > ms(600) {
					return hangs
				}
				return ms(5)
			}
			return s
		}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := tc.sim()
			collection, empty := runRecheck(s)
			got := outcomes(collection.evidence)
			testassert.False(t, !collection.lingering || empty || collection.evidence.Observation.Failed || got["100/a"] != memberLeftover, "%+v %v", collection, got)
			last := s.reads[len(s.reads)-1]
			testassert.False(t, last.completed || last.budget >= recheckSnapshotLimit || last.start+last.budget != reviewerRecheckLimit, "the last read must be canceled at the limit: %+v", s.reads)
			testassert.False(t, tc.reads != 0 && (len(s.reads) != tc.reads || s.completed() != 1), "%+v", s.reads)
		})
	}
}

func TestOvershootPastTheLimitReadsNothingMore(t *testing.T) {
	s := newSim(ms(440), time.Hour)
	s.overshoot = ms(600)
	collection, _ := runRecheck(s)
	got := outcomes(collection.evidence)
	testassert.False(t, len(s.reads) != 1 || !collection.lingering || collection.evidence.Observation.Failed || got["100/a"] != memberLeftover, "%+v %+v", s.reads, collection)
}

func TestFailedObservationIsNotATruncation(t *testing.T) {
	t.Run("hung read with a full budget", func(t *testing.T) {
		s := newSim(ms(5), time.Hour)
		s.snapshot = func(_ time.Duration, call int) time.Duration {
			if call == 0 {
				return ms(5)
			}
			return hangs
		}
		collection, _ := runRecheck(s)
		testassert.False(t, !collection.lingering || !collection.evidence.Observation.Failed || s.reads[1].budget != recheckSnapshotLimit, "%+v %+v", collection, s.reads)
	})
	t.Run("another error after two completed observations", func(t *testing.T) {
		s := newSim(ms(205), time.Hour)
		s.failAt = map[int]error{2: errors.New("snapshot refused")}
		collection, _ := runRecheck(s)
		testassert.False(t, s.completed() != 2 || s.reads[2].budget >= recheckSnapshotLimit, "%+v", s.reads)
		testassert.False(t, !collection.lingering || !collection.evidence.Observation.Failed, "%+v", collection)
	})
}

// TestExtendedScheduleKeepsTheBaselinePrefix runs the baseline and the recheck over the same grid. A result
// the baseline passed stays passed, and every read the baseline made with a positive budget starts at the same
// time with the same budget.
func TestExtendedScheduleKeepsTheBaselinePrefix(t *testing.T) {
	var snapshots, exits []time.Duration
	for v := 1; v <= 500; v += 5 {
		snapshots = append(snapshots, ms(float64(v)))
	}
	snapshots = append(snapshots, ms(500))
	for v := 1; v <= 1100; v += 5 {
		exits = append(exits, ms(float64(v)))
	}
	exits = append(exits, ms(1100))
	for _, overshoot := range []time.Duration{0, ms(1), ms(10), ms(25)} {
		for _, snapshot := range snapshots {
			for _, exit := range exits {
				base := &recheckSim{snapshot: constSnapshot(snapshot), exitAt: exit, overshoot: overshoot}
				baselineRejected := baselineRejects(base)
				s := &recheckSim{snapshot: constSnapshot(snapshot), exitAt: exit, overshoot: overshoot}
				o := newGroupObserver(fakeGroup(), s.clock())
				live, err := o.recheck()
				rejected := err != nil || o.hasUnattributed(live)
				testassert.False(t, !baselineRejected && rejected, "snapshot %v exit %v overshoot %v: baseline passed, recheck rejected", snapshot, exit, overshoot)
				want, got := base.positiveReads(), s.positiveReads()
				testassert.False(t, len(got) < len(want), "snapshot %v exit %v overshoot %v: reads %+v, baseline %+v", snapshot, exit, overshoot, got, want)
				for i := range want {
					testassert.Eq(t, got[i], want[i], "snapshot %v exit %v overshoot %v: read %d is %+v, baseline %+v", snapshot, exit, overshoot, i, got[i], want[i])
				}
				end := s.at
				testassert.False(t, end > reviewerRecheckLimit+overshoot, "snapshot %v exit %v overshoot %v: ended at %v", snapshot, exit, overshoot, end)
			}
		}
	}
}

// TestDelayBeforeAReadDoesNotMoveTheEndOfTheRecheck delays every read by 1 ms before it creates its context.
// The planned last read starts at 897 ms with 5 ms snapshots behind it, but this one takes 103.5 ms. A read
// samples the process table when it starts, so this one sees the member gone at 897 ms. Its completion is
// what falls late: counted from the delayed start, its budget would end at 1001 ms and it would finish at
// 1000.5 ms, after the 1 second limit. The absolute end of the recheck cancels it, and the last completed
// observation still decides. The simulated read applies the end itself, so the production read is checked
// apart in TestReadEndsAtTheEndOfTheRecheck.
func TestDelayBeforeAReadDoesNotMoveTheEndOfTheRecheck(t *testing.T) {
	s := newSim(ms(5), ms(890))
	s.readDelay = ms(1)
	s.snapshot = func(start time.Duration, _ int) time.Duration {
		if start >= ms(890) {
			return ms(103.5)
		}
		return ms(5)
	}
	collection, empty := runRecheck(s)
	got := outcomes(collection.evidence)
	last := s.reads[len(s.reads)-1]
	testassert.False(t, !collection.lingering || empty || collection.evidence.Observation.Failed || got["100/a"] != memberLeftover, "%+v %v reads=%+v", collection, got, s.reads)
	testassert.False(t, last.completed || last.start < ms(890) || last.start+last.budget != reviewerRecheckLimit, "the last read must start late and be canceled at the limit: %+v", s.reads)
}

// TestCutOffByTheEndOfTheRecheckIsNotAFailure plans a full 500 ms budget for the second read, which starts
// at 499.5 ms. The 1 ms delay before it creates its context leaves 499.5 ms to the end of the recheck, so the
// read is canceled there with a planned budget of 500 ms. It is still a cut-off, not an observation failure.
func TestCutOffByTheEndOfTheRecheckIsNotAFailure(t *testing.T) {
	s := newSim(ms(5), time.Hour)
	s.readDelay = ms(1)
	s.snapshot = func(_ time.Duration, call int) time.Duration {
		if call == 0 {
			return ms(448.5)
		}
		return hangs
	}
	collection, empty := runRecheck(s)
	got := outcomes(collection.evidence)
	testassert.False(t, len(s.reads) != 2 || s.reads[1].budget >= recheckSnapshotLimit, "the second read must be clamped by the end of the recheck: %+v", s.reads)
	testassert.False(t, !collection.lingering || empty || collection.evidence.Observation.Failed || got["100/a"] != memberLeftover || s.at != reviewerRecheckLimit, "%+v %v end=%v reads=%+v", collection, got, s.at, s.reads)
}

// TestReadEndsAtTheEndOfTheRecheck runs the production read with a stand-in table reader that records the
// deadline of its context. The end of the recheck wins when it comes before the budget, and the budget wins
// otherwise.
func TestReadEndsAtTheEndOfTheRecheck(t *testing.T) {
	deadlines := make(chan time.Time, 3)
	injectRead(t, func(ctx context.Context) (map[int]procInfo, error) {
		deadline, _ := ctx.Deadline()
		deadlines <- deadline
		return map[int]procInfo{}, nil
	})
	hard := time.Now().Add(250 * time.Millisecond)
	testassert.NoErr(t, testassert.ErrOf(boundedProcessTable(recheckSnapshotLimit, hard)))
	if got := <-deadlines; !got.Equal(hard) {
		t.Fatalf("the read deadline is %v, want %v", got, hard)
	}
	for _, hard := range []time.Time{time.Now().Add(time.Hour), {}} {
		before := time.Now()
		testassert.NoErr(t, testassert.ErrOf(boundedProcessTable(recheckSnapshotLimit, hard)))
		got := <-deadlines
		testassert.False(t, got.Before(before.Add(recheckSnapshotLimit)) || got.After(time.Now().Add(recheckSnapshotLimit)), "the read deadline for limit %v is %v, want a deadline within the snapshot budget", hard, got)
	}
}

func TestSnapshotReadErrorAfterTheDeadlineIsTheDeadline(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), time.Nanosecond)
	defer cancel()
	<-ctx.Done()
	deadline, _ := ctx.Deadline()
	before := deadline.Add(-time.Millisecond)
	_, err := settleTableRead(ctx, before, nil, errors.New("signal: killed"))
	testassert.ErrIs(t, err, context.DeadlineExceeded)
	failure := errors.New("snapshot refused")
	testassert.ErrIs(t, testassert.ErrOf(settleTableRead(t.Context(), before, nil, failure)), failure)
	table := map[int]procInfo{1: member("a")}
	if got, err := settleTableRead(ctx, before, table, nil); err != nil || len(got) != 1 {
		t.Fatalf("a read that finished inside its budget stays completed when it is received late: %v %v", got, err)
	}
	if got, err := settleTableRead(ctx, deadline.Add(time.Millisecond), map[int]procInfo{}, nil); !errors.Is(err, context.DeadlineExceeded) || got != nil {
		t.Fatalf("a read that finished after the deadline is the deadline: %v %v", got, err)
	}
}

package issue

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/board/boardtest"
	rk "github.com/dualface/kander/v2/internal/statemachine/issueresult"
	dk "github.com/dualface/kander/v2/internal/statemachine/issueresultdecision"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func savedStore(t *testing.T, root string, repo Repository) ResultStore {
	t.Helper()
	key, err := repo.IssueSourceKey(42)
	testassert.NoErr(t, err)
	var data []byte
	var found bool
	testassert.NoErr(t, boardtest.Read(root, func(r *board.ReadTx) error {
		var e error
		data, found, e = r.ReadGroupDocument(board.V1IssueResultsGroup, resultHash(key)+"/state.json")
		return e
	}))
	testassert.True(t, found, "stored state missing")
	return testkit.UnmarshalJSON[ResultStore](t, data)
}

type observedProvider struct {
	*resultFake
	onWrite func()
}

func (p observedProvider) PostResult(ctx context.Context, repo Repository, n int, body string) (ResultComment, error) {
	p.onWrite()
	return p.resultFake.PostResult(ctx, repo, n, body)
}
func (p observedProvider) CloseResult(ctx context.Context, repo Repository, n int) error {
	p.onWrite()
	return p.resultFake.CloseResult(ctx, repo, n)
}

var (
	testIDs     = newIdentities()
	testWorkSet ResultWork
)

func projectOf(store ResultStore, version string) rk.State {
	return projectRecord(store, version, testIDs, testWorkSet)
}

func readStore(t *testing.T, root string, repo Repository, id string) ResultStore {
	t.Helper()
	store, err := ReadResultStore(context.Background(), root, repo, 42, id)
	testassert.NoErr(t, err)
	work, err := ReadResultWork(root, repo, 42, id)
	testassert.NoErr(t, err)
	testWorkSet = work
	return store
}

func intentOf(after ResultStore, version string) rk.Event {
	r := after.Records[version]
	return rk.Intent{Nfull: r.FullyResolved, Nmet: allMet(r.Outcomes), BodyOk: true, Nbod: testIDs.body(r.Body, r.ActorID),
		Nchk: testIDs.checks(r.Checks), Nsound: soundRecord(r, after.TaskID)}
}
func equivalentOf(after ResultStore, version string) rk.Event {
	r := after.Records[version]
	return rk.Equivalent{Nfull: r.FullyResolved, Nmet: allMet(r.Outcomes), Found: true, Nbod: testIDs.body(r.Body, r.ActorID),
		Ncid: testIDs.comment(r.CommentID), Nchk: testIDs.checks(r.Checks), Nsound: soundRecord(r, after.TaskID)}
}
func publishOf(after ResultStore, version string) rk.Event {
	return rk.Publish{Ok: true, Ncid: testIDs.comment(after.Records[version].CommentID)}
}
func reconcileOf(after ResultStore, version string) rk.Event {
	return rk.Reconcile{Found: true, Ncid: testIDs.comment(after.Records[version].CommentID)}
}
func rejectOf(after ResultStore, version string) rk.Event {
	return rk.Reject{Nfh: testIDs.failures(after.Records[version].Failures)}
}
func failOf(after ResultStore, version string) rk.Event {
	return rk.FailClose{Nfh: testIDs.failures(after.Records[version].Failures)}
}

func kernelSteps(t *testing.T, state rk.State, events ...rk.Event) rk.State {
	t.Helper()
	for _, event := range events {
		next, ok := resultStep(state, event)
		testassert.True(t, ok, "kernel refused %#v at %+v", event, state)
		state = next
	}
	return state
}

func othersOf(events []rk.Event) []rk.Event {
	var out []rk.Event
	for _, event := range events {
		switch event.(type) {
		case rk.Intent:
			out = append(out, rk.OtherIntent{})
		case rk.Reject, rk.Publish, rk.Reconcile:
			out = append(out, rk.OtherSettle{})
		}
	}
	return out
}

func assertRefines(t *testing.T, before, after ResultStore, focus string, events ...rk.Event) {
	t.Helper()
	versions := map[string]bool{focus: true}
	for v := range before.Records {
		versions[v] = true
	}
	for v := range after.Records {
		versions[v] = true
	}
	read := rk.Read{RemoteOk: true, Same: before.IssueID == 42, Nw: testIDs.work(testWorkSet)}
	for version := range versions {
		want := kernelSteps(t, projectOf(before, version), read)
		if version == focus {
			want = kernelSteps(t, want, events...)
		} else {
			want = kernelSteps(t, want, othersOf(events)...)
		}
		got := projectOf(after, version)
		testassert.False(t, got != want, "record %.8s: projection after the write %+v, kernel step of the projection before %+v", version, got, want)
	}
}

func projectedFacts(before, after rk.State) recordFacts {
	return recordFacts{
		identSame:  before.Bod == after.Bod && (before.Cid == 0 || before.Cid == after.Cid),
		prefix:     after.Nf == before.Nf && after.Fh == before.Fh || after.Nf == before.Nf+1 && after.Fp == before.Fh,
		checksSame: before.Chk == after.Chk,
		workSame:   after.Wk == after.Cw,
	}
}

func assertFactsAgree(t *testing.T, before, after ResultStore, version string, work ResultWork) {
	t.Helper()
	old, current := before.Records[version], after.Records[version]
	if old == nil || current == nil {
		return
	}
	got := projectedFacts(projectRecord(before, version, testIDs, work), projectRecord(after, version, testIDs, work))
	want := compareRecords(old, current, work)

	if old.Status == "rejected" && current.Status != "rejected" {
		got.identSame, got.checksSame = want.identSame, want.checksSame
	}
	testassert.Eq(t, got, want, "record %.8s: facts of the projections %+v, comparisons of the records %+v", version, got, want)
}

func assertRelations(t *testing.T, root string, repo Repository, id string, before, after ResultStore) {
	t.Helper()
	work, err := ReadResultWork(root, repo, 42, id)
	testassert.NoErr(t, err)
	testassert.NoErr(t, ValidateResultStoreUpdate(before, after), "update relation")
	testassert.NoErr(t, ValidateResultStoreWork(before, after, work), "work relation")
	for version := range after.Records {
		assertFactsAgree(t, before, after, version, work)
	}
}

func onlyVersion(t *testing.T, store ResultStore) string {
	t.Helper()
	testassert.Eq(t, len(store.Records), 1, "want one record, have")
	for version := range store.Records {
		return version
	}
	return ""
}

func applyObserved(t *testing.T, root string, repo Repository, id string, fake *resultFake, proposal ResultProposal) (ResultRecord, ResultStore, error) {
	t.Helper()
	var intent ResultStore
	provider := observedProvider{fake, func() { intent = savedStore(t, root, repo) }}
	record, err := ApplyResult(context.Background(), provider, root, repo, 42, id, proposal)
	return record, intent, err
}

func TestResultPublicationRefinesTheKernels(t *testing.T) {
	ctx := context.Background()
	root, repo, id, fake := resultFixture(t)
	assertSave := func(before, after ResultStore, focus string, events ...rk.Event) {
		t.Helper()
		assertRefines(t, before, after, focus, events...)
		assertRelations(t, root, repo, id, before, after)
	}

	before := readStore(t, root, repo, id)
	i := inspectFixture(t, root, repo, id, fake)
	after := readStore(t, root, repo, id)
	assertSave(before, after, "")
	testassert.Eq(t, after.IssueID, 42, "issue identity not written")

	fake.postErr = &ResultWriteRejection{Err: errors.New("provider refused")}
	before = after
	if _, intent, err := applyObserved(t, root, repo, id, fake, fixtureProposal(i)); err == nil {
		t.Fatal("rejection not reported")
	} else {
		after = readStore(t, root, repo, id)
		version := onlyVersion(t, after)
		assertSave(before, intent, version, intentOf(intent, version))
		assertSave(intent, after, version, rejectOf(after, version))
		got := projectOf(after, version)
		testassert.False(t, got.St != rk.RstatRejected || got.Nf != 1 || got.Unc != 0, "rejected record: %+v", got)
	}
	version := onlyVersion(t, after)

	fake.postErr = nil
	before = after
	i = inspectFixture(t, root, repo, id, fake)
	_, intent, err := applyObserved(t, root, repo, id, fake, fixtureProposal(i))
	testassert.NoErr(t, err)
	after = readStore(t, root, repo, id)
	assertSave(before, intent, version, intentOf(intent, version))
	assertSave(intent, after, version, publishOf(after, version))
	if got := projectOf(after, version); got.St != rk.RstatPublished || got.Nf != 1 || !got.Cpos {
		t.Fatalf("replaced record: %+v", got)
	}

	before = after
	i = inspectFixture(t, root, repo, id, fake)
	testassert.NoErr(t, testassert.ErrOf(ApplyResult(ctx, fake, root, repo, 42, id, fixtureProposal(i))))
	after = readStore(t, root, repo, id)
	assertSave(before, after, version, rk.Reassess{})
	testassert.Eq(t, fake.posts, 2, "a reassessment posted a comment")

	data, err := boardtest.ReadDocument(root, id, "spec.md")
	testassert.NoErr(t, err)
	testassert.NoErr(t, boardtest.PutDocumentRaw(root, id, "spec.md", []byte(strings.Replace(data, strings.Repeat("a", 40), strings.Repeat("b", 40), 1))))
	before = readStore(t, root, repo, id)
	i = inspectFixture(t, root, repo, id, fake)
	_, intent, err = applyObserved(t, root, repo, id, fake, fixtureProposal(i))
	testassert.NoErr(t, err)
	after = readStore(t, root, repo, id)
	var second string
	for v := range after.Records {
		if v != version {
			second = v
		}
	}
	testassert.NotEq(t, second, "", "the new delivery did not produce a new version")
	assertSave(before, intent, second, intentOf(intent, second))
	assertSave(intent, after, second, publishOf(after, second))
}

func TestResultUncertainAndEquivalentRefineTheKernels(t *testing.T) {
	ctx := context.Background()

	t.Run("reconcile", func(t *testing.T) {
		root, repo, id, fake := resultFixture(t)
		i := inspectFixture(t, root, repo, id, fake)

		fake.postErr = errors.New("response lost")
		before := readStore(t, root, repo, id)
		_, intent, _ := applyObserved(t, root, repo, id, fake, fixtureProposal(i))
		uncertain := readStore(t, root, repo, id)
		version := onlyVersion(t, uncertain)
		assertRefines(t, before, uncertain, version, intentOf(uncertain, version))
		assertRelations(t, root, repo, id, before, uncertain)
		testassert.False(t, projectOf(uncertain, version).St != rk.RstatUncertain || len(intent.Records) != 1, "record not uncertain")

		i = inspectFixture(t, root, repo, id, fake)
		fake.postErr = nil
		testassert.ErrContains(t, testassert.ErrOf(ApplyResult(ctx, fake, root, repo, 42, id, fixtureProposal(i))), "publication uncertain", "write while a record is uncertain")
		got := readStore(t, root, repo, id)
		testassert.False(t, projectOf(got, version) != projectOf(uncertain, version), "a refused apply changed the record")

		fake.remote.Comments = append(fake.remote.Comments, ResultComment{ID: 777, AuthorID: 7, Body: uncertain.Records[version].Body})
		before = readStore(t, root, repo, id)
		inspectFixture(t, root, repo, id, fake)
		after := readStore(t, root, repo, id)
		assertRefines(t, before, after, version, reconcileOf(after, version))
		assertRelations(t, root, repo, id, before, after)
		testassert.Eq(t, after.Records[version].CommentID, 777, "comment ID not recorded")
	})

	t.Run("equivalent", func(t *testing.T) {
		root, repo, id, fake := resultFixture(t)
		fake.remote.Comments = []ResultComment{{ID: 99, AuthorID: 80, Body: "Human verification: fixed, tests pass."}}
		i := inspectFixture(t, root, repo, id, fake)
		before := readStore(t, root, repo, id)
		p := fixtureProposal(i)
		p.EquivalentCommentID, p.Body = 99, ""
		testassert.NoErr(t, testassert.ErrOf(ApplyResult(ctx, fake, root, repo, 42, id, p)))
		after := readStore(t, root, repo, id)
		assertRefines(t, before, after, onlyVersion(t, after), equivalentOf(after, onlyVersion(t, after)))
		assertRelations(t, root, repo, id, before, after)
	})
}

func decisionsOf(t *testing.T, root string, repo Repository, id string) []string {
	t.Helper()
	store := readStore(t, root, repo, id)
	var out []string
	for _, d := range store.Records[onlyVersion(t, store)].Decisions {
		out = append(out, d.Status)
	}
	return out
}

func decisionFixture(t *testing.T) (root string, repo Repository, id string, fake *resultFake, version string, decide func(decision string, reconsider bool) (ResultStore, ResultStore, error)) {
	t.Helper()
	root, repo, id, fake = resultFixture(t)
	i := inspectFixture(t, root, repo, id, fake)
	record, err := ApplyResult(context.Background(), fake, root, repo, 42, id, fixtureProposal(i))
	testassert.NoErr(t, err)
	version = record.Version

	decide = func(decision string, reconsider bool) (ResultStore, ResultStore, error) {
		i := inspectFixture(t, root, repo, id, fake)
		before := readStore(t, root, repo, id)
		var mid ResultStore
		provider := observedProvider{fake, func() { mid = savedStore(t, root, repo) }}
		_, err := DecideResult(context.Background(), provider, root, repo, 42, id, ResultDecision{Token: i.Token, Version: version,
			Decision: decision, UserReference: "User: decision " + decision, Reconsider: reconsider})
		return before, mid, err
	}
	return
}

func TestResultDecisionsRefineTheKernels(t *testing.T) {
	root, repo, id, fake, version, decide := decisionFixture(t)
	appended := rk.Decide{DigestOk: true, Scan: rk.ScanOpen, FieldsOk: true}
	assertSave := func(before, after ResultStore, events ...rk.Event) {
		t.Helper()
		assertRefines(t, before, after, version, events...)
		assertRelations(t, root, repo, id, before, after)
	}

	fake.closeErr = &ResultWriteRejection{Err: errors.New("close refused")}
	before, mid, err := decide("yes", false)
	testassert.Err(t, err, "close rejection not reported")
	after := readStore(t, root, repo, id)
	assertSave(before, mid, appended)
	assertSave(mid, after, failOf(after, version))
	got := decisionsOf(t, root, repo, id)
	testassert.False(t, len(got) != 1 || got[0] != "rejected", "decisions: %v", got)

	before = after
	testassert.ErrContains(t, testassert.ErrOf3(decide("no", false)), "old close consent cannot be reused", "refusal after a rejected consent")
	testassert.False(t, projectOf(readStore(t, root, repo, id), version) != projectOf(before, version), "a refused decision changed the record")
	before, _, err = decide("no", true)
	testassert.NoErr(t, err)
	after = readStore(t, root, repo, id)
	assertSave(before, after, appended)
	if got := decisionsOf(t, root, repo, id); len(got) != 2 || got[1] != "declined" {
		t.Fatalf("decisions: %v", got)
	}
	testassert.ErrContains(t, testassert.ErrOf3(decide("no", false)), "old close consent cannot be reused", "the first blocker must decide")

	fake.closeErr = nil
	before, mid, err = decide("yes", true)
	testassert.NoErr(t, err)
	after = readStore(t, root, repo, id)
	assertSave(before, mid, appended)
	assertSave(mid, after)
	if got := decisionsOf(t, root, repo, id); len(got) != 3 || got[2] != "closed" {
		t.Fatalf("decisions: %v", got)
	}

	before, _, err = decide("no", false)
	testassert.NoErr(t, err)
	after = readStore(t, root, repo, id)
	assertRefines(t, before, after, version, rk.Keep{DigestOk: true, Closed: true})
}

func TestResultRefusalFirstThenConsent(t *testing.T) {
	root, repo, id, fake, version, decide := decisionFixture(t)
	before, _, err := decide("no", false)
	testassert.NoErr(t, err)
	after := readStore(t, root, repo, id)
	assertRefines(t, before, after, version, rk.Decide{DigestOk: true, Scan: rk.ScanOpen, FieldsOk: true})
	assertRelations(t, root, repo, id, before, after)

	before, _, err = decide("no", false)
	testassert.NoErr(t, err)
	after = readStore(t, root, repo, id)
	assertRefines(t, before, after, version, rk.Keep{DigestOk: true, Scan: rk.ScanReturned})
	testassert.Eq(t, len(decisionsOf(t, root, repo, id)), 1, "a repeated refusal wrote a decision")

	before, _, err = decide("yes", false)
	testassert.False(t, err == nil || !strings.Contains(err.Error(), "refusal recorded") || fake.closes != 0, "consent without reconsideration: %v", err)
	got := readStore(t, root, repo, id)
	testassert.False(t, projectOf(got, version) != projectOf(before, version) || len(decisionsOf(t, root, repo, id)) != 1, "a refused decision changed the record")
}

func TestResultInspectReconcilesUncertainDecisions(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*resultFake)
		want   string
	}{
		{"remote closed", func(f *resultFake) { f.remote.State, f.remote.StateVersion = "closed", "42:closed" }, "observed-closed"},
		{"state version changed", func(f *resultFake) { f.remote.StateVersion = "42:reopened" }, "superseded"},
		{"nothing changed", func(f *resultFake) {}, "uncertain"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, repo, id, fake, _, decide := decisionFixture(t)

			fake.closeErr = errors.New("timeout")
			testassert.Err(t, testassert.ErrOf3(decide("yes", false)), "lost close reported success")
			tc.mutate(fake)
			inspectFixture(t, root, repo, id, fake)
			got := decisionsOf(t, root, repo, id)
			testassert.False(t, len(got) != 1 || got[0] != tc.want, "decisions: %v, want %s", got, tc.want)

			next, ok := decisionStep(dk.State{Ds: dk.DstatUncertain}, dk.Reconcile{Closed: fake.remote.State == "closed", Same: fake.remote.StateVersion == "42:initial"})
			if tc.want == "uncertain" {
				testassert.False(t, ok, "kernel reconciled an open remote with the same state version")
			} else if !ok || decisionStatusOf(next.Ds) != tc.want {
				t.Fatalf("kernel: %+v %v", next, ok)
			}
		})
	}
}

func TestResultEntrancesRefuseThroughTheKernels(t *testing.T) {
	ctx := context.Background()
	root, repo, id, fake := resultFixture(t)
	i := inspectFixture(t, root, repo, id, fake)
	published, err := ApplyResult(ctx, fake, root, repo, 42, id, fixtureProposal(i))
	testassert.NoErr(t, err)
	before := readStore(t, root, repo, id)
	state := projectOf(before, published.Version)
	refused := func(name string, err error, want string, event rk.Event, on rk.State) {
		t.Helper()
		testassert.ErrContains(t, err, want, "%s: error %v, want %q", name, err, want)
		got := readStore(t, root, repo, id)
		testassert.True(t, reflect.DeepEqual(got, before), "%s: the store changed", name)
		next, ok := resultStep(on, event)
		testassert.False(t, ok || next != on, "%s: the kernel accepted %#v", name, event)
	}
	apply := func(mutate func(*ResultProposal)) error {
		i := inspectFixture(t, root, repo, id, fake)
		p := fixtureProposal(i)
		mutate(&p)
		_, err := ApplyResult(ctx, fake, root, repo, 42, id, p)
		return err
	}
	decide := func(token string, d ResultDecision) error {
		d.Token = token
		_, err := DecideResult(ctx, fake, root, repo, 42, id, d)
		return err
	}
	fresh := rk.State{Iid: true}

	err = apply(func(p *ResultProposal) { p.Outcomes[3], p.FullyResolved, p.ResolutionEvidence = "unmet", false, "" })
	refused("duplicate evidence", err, "completion evidence unchanged", rk.Intent{Dup: true, BodyOk: true, Nbod: 1, Nchk: 1, Nsound: true}, fresh)

	fake2root, fake2repo, fake2id, fake2 := resultFixture(t)
	i2 := inspectFixture(t, fake2root, fake2repo, fake2id, fake2)
	bad := fixtureProposal(i2)
	bad.Body = "see /home/user/secret"
	_, err = ApplyResult(ctx, fake2, fake2root, fake2repo, 42, fake2id, bad)
	testassert.False(t, err == nil || fake2.posts != 0 || len(readStore(t, fake2root, fake2repo, fake2id).Records) != 0, "private text: %v", err)
	testassert.False(t, testassert.OkOf(resultStep(rk.State{Iid: true}, rk.Intent{BodyOk: false, Nbod: 1, Nchk: 1, Nsound: true})), "the kernel accepted an invalid body")

	err = apply(func(p *ResultProposal) {
		p.EquivalentCommentID, p.Outcomes[3], p.FullyResolved, p.ResolutionEvidence = 12345, "unmet", false, ""
	})
	refused("absent equivalent comment", err, "equivalent comment absent", rk.Equivalent{Found: false, Nbod: 1, Ncid: 1, Nchk: 1, Nsound: true}, fresh)

	i = inspectFixture(t, root, repo, id, fake)
	err = decide(i.Token, ResultDecision{Version: "unknown", Decision: "no", UserReference: "User: no."})
	refused("unknown record", err, "no current fully resolved assessment", rk.Keep{DigestOk: false, Closed: true}, rk.State{Iid: true})

	for _, d := range []ResultDecision{{Decision: "maybe", UserReference: "User: maybe."}, {Decision: "yes", UserReference: "  "}} {
		d.Version = published.Version
		err = decide(i.Token, d)
		refused("decision fields", err, "explicit user decision and reference required", rk.Decide{DigestOk: true, FieldsOk: false}, state)
	}
	testassert.
		Err(t, decide("stale", ResultDecision{Version: published.Version, Decision: "no", UserReference: "User: no."}), "stale token accepted")

	fake.closeErr = errors.New("timeout")
	testassert.Err(t, decide(i.Token, ResultDecision{Version: published.Version, Decision: "yes", UserReference: "User: close."}), "lost close reported success")
	fake.closeErr = nil
	before = readStore(t, root, repo, id)
	state = projectOf(before, published.Version)
	err = decide(i.Token, ResultDecision{Version: published.Version, Decision: "no", UserReference: "User: no.", Reconsider: true})
	refused("uncertain consent", err, "close outcome uncertain", rk.Decide{DigestOk: true, Scan: rk.ScanUncertain, FieldsOk: true}, state)
}

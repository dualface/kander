package issue

import (
	"encoding/json"
	"math"
	"reflect"
	"slices"

	assessment "github.com/dualface/kander/v2/internal/statemachine/issueassessment"
	rk "github.com/dualface/kander/v2/internal/statemachine/issueresult"
	dk "github.com/dualface/kander/v2/internal/statemachine/issueresultdecision"
)

func assessmentAccepts(event assessment.Event) bool {
	_, ok := assessment.Step(assessment.State{}, event, assessment.Params{})
	return ok
}

func matchesPublication(comment ResultComment, record *ResultRecord) bool {
	return assessmentAccepts(assessment.Comment{
		PositiveId: comment.ID > 0, SameAuthor: comment.AuthorID == record.ActorID, SameBody: comment.Body == record.Body,
	})
}

func knownOutcome(value string) bool {
	return assessmentAccepts(assessment.KnownOutcome{Met: value == "met", Unmet: value == "unmet", Unknown: value == "unknown"})
}

func publishedEvidence(record *ResultRecord, version string) bool {
	return record != nil && assessmentAccepts(assessment.PublishedEvidence{
		Published: record.Status == "published", Equivalent: record.Status == "equivalent", SameEvidence: record.EvidenceVersion == version,
	})
}

var (
	resultKernelParams   = rk.Params{MaxN: math.MaxUint32, MaxId: math.MaxUint32}
	decisionKernelParams = dk.Params{MaxId: math.MaxUint32}
)

type identities struct{ ids map[string]uint64 }

func newIdentities() *identities { return &identities{ids: map[string]uint64{}} }

func (t *identities) id(kind string, parts ...any) uint64 {
	data, _ := json.Marshal(append([]any{kind}, parts...))
	key := string(data)
	if id, ok := t.ids[key]; ok {
		return id
	}
	id := uint64(len(t.ids) + 1)
	t.ids[key] = id
	return id
}

func (t *identities) body(body string, actor int64) uint64 { return t.id("body", body, actor) }

func (t *identities) comment(id int64) uint64 {
	if id <= 0 {
		return 0
	}
	return t.id("comment", id)
}

func (t *identities) checks(checks []ResultCheck) uint64 { return t.id("checks", checks) }

func (t *identities) recordWork(record *ResultRecord) uint64 {
	return t.id("work", record.CardDigest, record.EvidenceVersion, record.TaskIDs, record.Commits)
}

func (t *identities) work(work ResultWork) uint64 {
	return t.id("work", work.Digest, work.EvidenceVersion, work.taskIDs(), work.Commits)
}

func (t *identities) failures(failures []ResultFailure) uint64 {
	if len(failures) == 0 {
		return 0
	}
	return t.id("failures", failures)
}

func (t *identities) decision(d ResultCloseRecord) uint64 {
	return t.id("decision", d.StateVersion, d.Decision, d.UserReference)
}

func soundRecord(record *ResultRecord, taskID string) bool {
	return assessmentAccepts(assessment.Sound{
		PositiveActor: record.ActorID > 0, KnownOutcomes: outcomesKnown(record.Outcomes),
		Version: resultVersion(record.taskKey(taskID), record.Commits, record.Outcomes, record.FullyResolved) == record.Version,
	})
}

func resultCount(n int) uint64 { return min(uint64(n), math.MaxUint32) }

func resultStep(state rk.State, event rk.Event) (rk.State, bool) {
	return rk.Step(state, event, resultKernelParams)
}

func decisionStep(state dk.State, event dk.Event) (dk.State, bool) {
	return dk.Step(state, event, decisionKernelParams)
}

func rstatOf(status string) rk.Rstat {
	switch status {
	case "uncertain":
		return rk.RstatUncertain
	case "published":
		return rk.RstatPublished
	case "equivalent":
		return rk.RstatEquivalent
	case "rejected":
		return rk.RstatRejected
	}
	return rk.RstatOther
}

func statusOf(status rk.Rstat) string {
	switch status {
	case rk.RstatUncertain:
		return "uncertain"
	case rk.RstatPublished:
		return "published"
	case rk.RstatEquivalent:
		return "equivalent"
	case rk.RstatRejected:
		return "rejected"
	}
	return ""
}

func dstatOf(status string) dk.Dstat {
	switch status {
	case "declined":
		return dk.DstatDeclined
	case "uncertain":
		return dk.DstatUncertain
	case "closed":
		return dk.DstatClosed
	case "observed-closed":
		return dk.DstatObserved
	case "superseded":
		return dk.DstatSuperseded
	case "rejected":
		return dk.DstatRejected
	}
	return dk.DstatOther
}

func decisionStatusOf(status dk.Dstat) string {
	switch status {
	case dk.DstatDeclined:
		return "declined"
	case dk.DstatUncertain:
		return "uncertain"
	case dk.DstatClosed:
		return "closed"
	case dk.DstatObserved:
		return "observed-closed"
	case dk.DstatSuperseded:
		return "superseded"
	case dk.DstatRejected:
		return "rejected"
	}
	return ""
}

func allMet(outcomes []string) bool {
	for _, outcome := range outcomes {
		if outcome != "met" {
			return false
		}
	}
	return true
}

func outcomesKnown(outcomes []string) bool {
	for _, outcome := range outcomes {
		if !knownOutcome(outcome) {
			return false
		}
	}
	return true
}

func projectRecord(store ResultStore, version string, ids *identities, work ResultWork) rk.State {
	state := rk.State{Iid: store.IssueID > 0, Cw: ids.work(work)}
	for _, record := range store.Records {
		if record != nil && record.Status == "uncertain" {
			state.Unc++
		}
	}
	if record := store.Records[version]; record != nil {
		state.St = rstatOf(record.Status)
		state.Full, state.Met = record.FullyResolved, allMet(record.Outcomes)
		state.Cpos = record.CommentID > 0
		state.Nf, state.Nd = resultCount(len(record.Failures)), resultCount(len(record.Decisions))
		state.Bod, state.Cid, state.Chk, state.Wk = ids.body(record.Body, record.ActorID), ids.comment(record.CommentID),
			ids.checks(record.Checks), ids.recordWork(record)
		state.Fh = ids.failures(record.Failures)
		if n := len(record.Failures); n > 0 {
			state.Fp = ids.failures(record.Failures[:n-1])
		}
		state.Sound = soundRecord(record, store.TaskID)
	}
	return state
}

func errResultInconsistent() error { return resultError("inconsistent result record") }

func validRecord(record *ResultRecord) error {
	valid := func(vst rk.Rstat, actorPos, commentPos, outOk, full, met bool) bool {
		_, ok := resultStep(rk.Initial(resultKernelParams), rk.Valid{Vst: vst, ActorPos: actorPos,
			CommentPos: commentPos, OutOk: outOk, Nfull: full, Nmet: met})
		return ok
	}
	vst := rstatOf(record.Status)
	identity := rk.RstatRejected
	if vst == rk.RstatPublished || vst == rk.RstatEquivalent {
		identity = vst
	}
	if !valid(identity, record.ActorID > 0, record.CommentID > 0, true, false, true) {
		return resultError("result records need confirmed numeric remote identities")
	}
	if !valid(rk.RstatRejected, true, true, outcomesKnown(record.Outcomes), record.FullyResolved, allMet(record.Outcomes)) {
		return resultError("invalid stored criterion outcome")
	}
	if !valid(vst, true, true, true, false, true) {
		return resultError("invalid result status")
	}
	return nil
}

func validDecision(decision ResultCloseRecord) error {
	if !assessmentAccepts(assessment.StoredDecision{StateVersion: decision.StateVersion != "", Yes: decision.Decision == "yes", No: decision.Decision == "no", Reference: decision.UserReference != ""}) {
		return resultError("invalid close decision")
	}
	valid := func(yes bool, status dk.Dstat) bool {
		_, ok := decisionStep(dk.Initial(decisionKernelParams), dk.Valid{Yes: yes, Vstat: status})
		return ok
	}
	status := dstatOf(decision.Status)
	if !valid(decision.Status != "declined", status) {
		return resultError("invalid close decision status")
	}
	if !valid(decision.Decision == "yes", status) {
		if decision.Decision == "yes" {
			return resultError("a close consent cannot become a refusal")
		}
		return resultError("close refusal cannot authorize a mutation")
	}
	return nil
}

type recordFacts struct{ identSame, prefix, checksSame, workSame bool }

func compareRecords(old, current *ResultRecord, work ResultWork) recordFacts {
	return recordFacts{
		identSame: current.Body == old.Body && current.ActorID == old.ActorID &&
			(old.CommentID <= 0 || current.CommentID == old.CommentID),
		prefix: len(current.Failures) >= len(old.Failures) &&
			slices.Equal(current.Failures[:len(old.Failures)], old.Failures),
		checksSame: reflect.DeepEqual(current.Checks, old.Checks),
		workSame: current.CardDigest == work.Digest && current.EvidenceVersion == work.EvidenceVersion &&
			slices.Equal(current.TaskIDs, work.taskIDs()) && slices.Equal(current.Commits, work.Commits),
	}
}

func validRecordUpdate(previous ResultStore, version string, old, current *ResultRecord) error {
	state := projectRecord(previous, version, newIdentities(), ResultWork{})
	update := func(present bool, status rk.Rstat, identSame bool, failures uint64, prefix bool, decisions uint64) bool {
		_, ok := resultStep(state, rk.Update{Present: present, NewSt: status, IdentSame: identSame, NfNew: failures,
			PrefixF: prefix, NdNew: decisions})
		return ok
	}
	if current == nil {
		return resultError("result history cannot be removed")
	}
	newSt := rstatOf(current.Status)
	facts := compareRecords(old, current, ResultWork{})
	identSame, prefix := facts.identSame, facts.prefix
	failures, decisions := resultCount(len(current.Failures)), resultCount(len(current.Decisions))
	if update(true, newSt, identSame, failures, prefix, decisions) {
		return nil
	}
	switch {
	case !update(true, newSt, true, state.Nf, true, state.Nd):
		return resultError("published result status cannot regress")
	case !update(true, state.St, identSame, state.Nf, true, state.Nd):
		return resultError("published result identity changed")
	case !update(true, state.St, true, failures, prefix, state.Nd):
		return resultError("result failures cannot be removed")
	case !update(true, state.St, true, state.Nf, true, decisions):
		return resultError("close history cannot be removed")
	}
	return errResultInconsistent()
}

func validDecisionUpdate(old, updated ResultCloseRecord) error {
	identSame := updated.StateVersion == old.StateVersion && updated.Decision == old.Decision &&
		updated.UserReference == old.UserReference
	state := dk.State{Ds: dstatOf(old.Status)}
	if _, ok := decisionStep(state, dk.Settle{NewDs: dstatOf(updated.Status), IdSame: identSame}); ok {
		return nil
	}
	if !identSame {
		return resultError("close decision identity changed")
	}
	return resultError("settled close decision cannot regress")
}

func validRecordWork(previous ResultStore, version string, current *ResultRecord, work ResultWork) error {
	old := previous.Records[version]
	state := projectRecord(previous, version, newIdentities(), work)
	newSt := rstatOf(current.Status)
	check := func(state rk.State, identical, checksSame, workSame, versionOk bool) bool {
		_, ok := resultStep(state, rk.Work{NewSt: newSt, Identical: identical, ChecksSame: checksSame,
			WorkSame: workSame, VersionOk: versionOk})
		return ok
	}
	if old != nil && old.Status == "rejected" && reflect.DeepEqual(old, current) {
		if check(state, true, false, false, false) {
			return nil
		}
		return errResultInconsistent()
	}
	if old != nil && old.Status != "rejected" {
		if check(state, false, compareRecords(old, current, work).checksSame, false, false) {
			return nil
		}
		return resultError("published verification evidence changed")
	}
	noUncertain := state
	noUncertain.Unc = 0
	if !check(noUncertain, false, false, true, true) {
		return resultError("publication needs its preceding uncertain intent")
	}
	if !check(state, false, false, true, true) {
		return resultError("another publication outcome is still uncertain")
	}
	workSame := compareRecords(&ResultRecord{}, current, work).workSame
	if !check(state, false, false, workSame, true) {
		return resultError("result assessment differs from the current work set")
	}
	calculated, err := proposalVersion(work, ResultProposal{Outcomes: current.Outcomes, Checks: current.Checks,
		FullyResolved: current.FullyResolved, ResolutionEvidence: current.ResolutionEvidence})
	if err != nil {
		return err
	}
	if !check(state, false, false, workSame, calculated == version) {
		return resultError("result version differs from the current assessment")
	}
	return nil
}

func scanDecisions(record *ResultRecord, stateVersion string, decision ResultDecision) rk.Scan {
	state := dk.Initial(decisionKernelParams)
	for _, d := range record.Decisions {
		if d.StateVersion != stateVersion {
			continue
		}
		state, _ = decisionStep(state, dk.Visit{Dec: dstatOf(d.Status), Reconsider: decision.Reconsider,
			NewNo: decision.Decision == "no"})
	}
	return rk.Scan(state.Acc)
}

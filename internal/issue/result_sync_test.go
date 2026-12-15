package issue

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

type resultFake struct {
	remote                     ResultRemote
	posts, closes              int
	readErr, postErr, closeErr error
	accept                     bool
	crash                      bool
}

func (f *resultFake) ReadResult(context.Context, Repository, int) (ResultRemote, error) {
	return f.remote, f.readErr
}
func (f *resultFake) PostResult(_ context.Context, _ Repository, _ int, body string) (ResultComment, error) {
	f.posts++
	c := ResultComment{ID: int64(100 + f.posts), AuthorID: f.remote.ActorID, Body: body}
	if f.postErr == nil || f.accept {
		f.remote.Comments = append(f.remote.Comments, c)
	}
	if f.crash {
		panic("simulated exit after send")
	}
	return c, f.postErr
}
func (f *resultFake) CloseResult(context.Context, Repository, int) error {
	f.closes++
	if f.closeErr == nil || f.accept {
		f.remote.State = "closed"
		f.remote.StateVersion = "42:closed"
	}
	return f.closeErr
}

func resultFixture(t *testing.T) (string, Repository, string, *resultFake) {
	t.Helper()
	root := importTestBoard(t)
	repository := importTestRepository()
	stub := &stubResolver{snapshot: importTestSnapshot(repository, 42)}
	imported, err := Import(context.Background(), stub, root, repository, 42, ImportOptions{Language: "en"})
	testassert.NoErr(t, err)
	// Construct an isolated historical done fixture without inventing runtime
	// review conclusions; no real board/configuration is touched by these tests.
	done := filepath.Join(root, "done", imported.TaskID)
	testassert.NoErr(t, os.Rename(imported.Path, done))
	path := filepath.Join(done, "spec.md")
	data := []byte(testkit.ReadFile(t, path))
	text := strings.Replace(string(data), "## SUMMARY", "## SUMMARY\n\nThe entire issue is resolved. Verified: go test ./...\nDelivery: "+strings.Repeat("a", 40)+"\n", 1)
	testassert.NoErr(t, os.WriteFile(path, []byte(text), 0600))
	key, _ := repository.IssueSourceKey(42)
	fake := &resultFake{remote: ResultRemote{SourceKey: key, IssueID: 42, ActorID: 7, State: "open", StateVersion: "42:initial", Revision: "one", Comments: []ResultComment{}}}
	return root, repository, imported.TaskID, fake
}

func inspectFixture(t *testing.T, root string, repo Repository, id string, fake *resultFake) ResultInspection {
	t.Helper()
	out, err := InspectResult(context.Background(), fake, root, repo, 42, id)
	testassert.NoErr(t, err)
	return out
}
func fixtureProposal(i ResultInspection) ResultProposal {
	return ResultProposal{Token: i.Token, Outcomes: []string{"met", "met", "met", "met"}, Checks: []ResultCheck{{Command: "go test ./...", Status: "pass"}}, Body: "The issue is resolved. Delivered the fix; go test ./... passed. No remaining work.", FullyResolved: true, ResolutionEvidence: "The entire issue is resolved."}
}

func TestResultRepeatLanguageLogsAndUpdatedDelivery(t *testing.T) {
	root, repo, id, fake := resultFixture(t)
	ctx := context.Background()
	i := inspectFixture(t, root, repo, id, fake)
	first, err := ApplyResult(ctx, fake, root, repo, 42, id, fixtureProposal(i))
	testassert.NoErr(t, err)
	path := filepath.Join(root, "done", id, "spec.md")
	data, _ := os.ReadFile(path)
	data = []byte(strings.Replace(string(data), "## IMPLEMENTATION", "## IMPLEMENTATION\n\n2026-09-14: unrelated execution note.", 1))
	testassert.NoErr(t, os.WriteFile(path, data, 0600))
	i = inspectFixture(t, root, repo, id, fake)
	p := fixtureProposal(i)
	p.Body = "问题已解决。测试通过，无遗留项。"
	second, err := ApplyResult(ctx, fake, root, repo, 42, id, p)
	testassert.NoErr(t, err)
	testassert.False(t, fake.posts != 1 || first.Version != second.Version, "duplicated rewrite: posts=%d", fake.posts)
	data = []byte(strings.Replace(string(data), strings.Repeat("a", 40), strings.Repeat("b", 40), 1))
	testassert.NoErr(t, os.WriteFile(path, data, 0600))
	i = inspectFixture(t, root, repo, id, fake)
	third, err := ApplyResult(ctx, fake, root, repo, 42, id, fixtureProposal(i))
	testassert.NoErr(t, err)
	testassert.False(t, fake.posts != 2 || third.Version == first.Version, "updated delivery not published")
}

func TestResultEquivalentHumanCommentAndCriterionSafety(t *testing.T) {
	root, repo, id, fake := resultFixture(t)
	ctx := context.Background()
	fake.remote.Comments = []ResultComment{{ID: 99, AuthorID: 80, Body: "Human verification: fixed, tests pass."}}
	i := inspectFixture(t, root, repo, id, fake)
	p := fixtureProposal(i)
	p.EquivalentCommentID = 99
	p.Body = ""
	out, err := ApplyResult(ctx, fake, root, repo, 42, id, p)
	testassert.False(t, err != nil || out.Status != "equivalent" || fake.posts != 0, "out=%+v err=%v", out, err)
	for _, mutate := range []func(*ResultProposal){
		func(p *ResultProposal) { p.Outcomes[0] = "unknown" },
		func(p *ResultProposal) { p.ResolutionEvidence = "not in the card" },
		func(p *ResultProposal) { p.Outcomes = nil },
		func(p *ResultProposal) { p.Checks[0].Command = "never executed" },
	} {
		p := fixtureProposal(i)
		mutate(&p)
		testassert.Err(t, testassert.ErrOf(ApplyResult(ctx, fake, root, repo, 42, id, p)), "invalid resolution accepted")
	}
}

func TestResultConcurrentAttempts(t *testing.T) {
	root, repo, id, fake := resultFixture(t)
	i := inspectFixture(t, root, repo, id, fake)
	var wg sync.WaitGroup
	for n := 0; n < 8; n++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = ApplyResult(context.Background(), fake, root, repo, 42, id, fixtureProposal(i))
		}()
	}
	wg.Wait()
	testassert.Eq(t, fake.posts, 1, "posts")
	testassert.Eq(t, len(inspectFixture(t, root, repo, id, fake).Records), 1, "multiple intents")
}

func TestResultUncertainSendRecovery(t *testing.T) {
	for _, mode := range []string{"response-lost", "crash-after-send", "not-accepted", "forged-marker"} {
		t.Run(mode, func(t *testing.T) {
			root, repo, id, fake := resultFixture(t)
			i := inspectFixture(t, root, repo, id, fake)
			fake.postErr = errors.New("response lost")
			fake.accept = mode == "response-lost" || mode == "crash-after-send"
			fake.crash = mode == "crash-after-send"
			func() {
				defer func() {
					if r := recover(); r != nil && !fake.crash {
						panic(r)
					}
				}()
				_, _ = ApplyResult(context.Background(), fake, root, repo, 42, id, fixtureProposal(i))
			}()
			if mode == "forged-marker" {
				_ = withResultStore(context.Background(), root, repo, 42, id, func(s *resultStore, _ func() error) error {
					for _, r := range s.Records {
						fake.remote.Comments = append(fake.remote.Comments, ResultComment{ID: 500, AuthorID: 999, Body: r.Body})
					}
					return nil
				})
			}
			i = inspectFixture(t, root, repo, id, fake)
			for _, r := range i.Records {
				want := "uncertain"
				if fake.accept {
					want = "published"
				}
				testassert.Eq(t, r.Status, want, "status")
			}
			fake.postErr = nil
			fake.crash = false
			_, err := ApplyResult(context.Background(), fake, root, repo, 42, id, fixtureProposal(i))
			testassert.False(t, !fake.accept && err == nil, "uncertainty cleared")
			testassert.Eq(t, fake.posts, 1, "retried send")
		})
	}
}

func TestResultCloseConsentRefusalAndReopening(t *testing.T) {
	root, repo, id, fake := resultFixture(t)
	ctx := context.Background()
	i := inspectFixture(t, root, repo, id, fake)
	record, err := ApplyResult(ctx, fake, root, repo, 42, id, fixtureProposal(i))
	testassert.NoErr(t, err)
	i = inspectFixture(t, root, repo, id, fake)
	d := ResultDecision{Token: i.Token, Version: record.Version, Decision: "no", UserReference: "User: do not close this issue."}
	testassert.NoErr(t, testassert.ErrOf(DecideResult(ctx, fake, root, repo, 42, id, d)))
	d.Decision = "yes"
	if _, err := DecideResult(ctx, fake, root, repo, 42, id, d); err == nil || fake.closes != 0 {
		t.Fatal("refusal must explicitly reject an unconfirmed override")
	}
	d.Reconsider = true
	d.UserReference = "User explicitly reconsidered and confirmed closing this issue."
	if _, err := DecideResult(ctx, fake, root, repo, 42, id, d); err != nil || fake.closes != 1 {
		t.Fatalf("close err=%v count=%d", err, fake.closes)
	}
	i = inspectFixture(t, root, repo, id, fake)
	d.Token = i.Token
	if _, err := DecideResult(ctx, fake, root, repo, 42, id, d); err != nil || fake.closes != 1 {
		t.Fatal("already closed repeated")
	}
	fake.remote.State = "open"
	fake.remote.StateVersion = "42:reopened"
	testassert.Err(t, testassert.ErrOf(DecideResult(ctx, fake, root, repo, 42, id, d)), "old consent closed reopened issue")
	i = inspectFixture(t, root, repo, id, fake)
	d.Token = i.Token
	d.Reconsider = false
	d.Decision = "no"
	if _, err := DecideResult(ctx, fake, root, repo, 42, id, d); err != nil || fake.closes != 1 {
		t.Fatal("new refusal failed")
	}
}

func TestResultCloseLostResponseAndReadFailures(t *testing.T) {
	for _, accepted := range []bool{true, false} {
		t.Run(strconvBool(accepted), func(t *testing.T) {
			root, repo, id, fake := resultFixture(t)
			ctx := context.Background()
			i := inspectFixture(t, root, repo, id, fake)
			record, err := ApplyResult(ctx, fake, root, repo, 42, id, fixtureProposal(i))
			testassert.NoErr(t, err)
			i = inspectFixture(t, root, repo, id, fake)
			d := ResultDecision{Token: i.Token, Version: record.Version, Decision: "yes", UserReference: "User: close this issue now."}
			fake.closeErr = errors.New("timeout")
			fake.accept = accepted
			testassert.Err(t, testassert.ErrOf(DecideResult(ctx, fake, root, repo, 42, id, d)), "lost response reported success")
			i = inspectFixture(t, root, repo, id, fake)
			d.Token = i.Token
			_, err = DecideResult(ctx, fake, root, repo, 42, id, d)
			testassert.False(t, !accepted && err == nil, "uncertain close retried")
			testassert.Eq(t, fake.closes, 1, "duplicate close")
			fake.readErr = errors.New("incomplete comments")
			testassert.Err(t, testassert.ErrOf(InspectResult(ctx, fake, root, repo, 42, id)), "partial read accepted")
			testassert.Err(t, testassert.ErrOf(ApplyResult(ctx, fake, root, repo, 42, id, fixtureProposal(i))), "write with incomplete read")
		})
	}
}
func strconvBool(v bool) string {
	if v {
		return "accepted"
	}
	return "uncertain"
}

func TestResultRejectsChangedBindingStateAndPrivateText(t *testing.T) {
	root, repo, id, fake := resultFixture(t)
	ctx := context.Background()
	i := inspectFixture(t, root, repo, id, fake)
	for _, body := range []string{"Inspect /etc/passwd", "[report](/home/user/report.md)", `See \\server\share\report.md`, `Use C:\Users\name\file`, "session 12345678-1234-1234-1234-123456789abc", "\x1b[31msecret"} {
		p := fixtureProposal(i)
		p.Body = body
		testassert.Err(t, testassert.ErrOf(ApplyResult(ctx, fake, root, repo, 42, id, p)), "private text accepted %q", body)
	}
	fake.remote.SourceKey = "github://github.com/other/repo/issues/42"
	testassert.Err(t, testassert.ErrOf(InspectResult(ctx, fake, root, repo, 42, id)), "foreign issue accepted")
	fake.remote.SourceKey = i.SourceKey
	testassert.NoErr(t, os.Rename(filepath.Join(root, "done", id), filepath.Join(root, "archived", id)))
	testassert.Err(t, testassert.ErrOf(ApplyResult(ctx, fake, root, repo, 42, id, fixtureProposal(i))), "archived card published")
	testassert.Eq(t, fake.posts, 0, "invalid target wrote")
}

func TestResultPublicationAllowsLongMarkdownAndHTTPS(t *testing.T) {
	root, repo, id, fake := resultFixture(t)
	inspection := inspectFixture(t, root, repo, id, fake)
	proposal := fixtureProposal(inspection)
	proposal.Body = "## Delivery\n\n[Commit](https://github.com/dualface/kander/commit/" + strings.Repeat("a", 40) + ")\n\n## Verification\n\n- `go test ./...`: passed.\n\n## Remaining work\n\n" + strings.Repeat("The documented requirement is satisfied. ", 15)
	testassert.False(t, len(proposal.Body) <= 300, "fixture must exceed diagnostic bound")
	testassert.NoErr(t, testassert.ErrOf(ApplyResult(context.Background(), fake, root, repo, 42, id, proposal)))
	testassert.False(t, fake.posts != 1 || !strings.HasPrefix(fake.remote.Comments[0].Body, proposal.Body), "publication text altered")
}

func TestResultUnchangedEvidenceBlocksDifferentAssessments(t *testing.T) {
	root, repo, id, fake := resultFixture(t)
	ctx := context.Background()
	inspection := inspectFixture(t, root, repo, id, fake)
	first, err := ApplyResult(ctx, fake, root, repo, 42, id, fixtureProposal(inspection))
	testassert.NoErr(t, err)
	inspection = inspectFixture(t, root, repo, id, fake)
	proposal := fixtureProposal(inspection)
	proposal.Checks = nil
	second, err := ApplyResult(ctx, fake, root, repo, 42, id, proposal)
	testassert.False(t, err != nil || second.Version != first.Version || fake.posts != 1, "check selection duplicated: %v", err)
	proposal.Outcomes[0] = "unknown"
	proposal.FullyResolved = false
	testassert.Err(t, testassert.ErrOf(ApplyResult(ctx, fake, root, repo, 42, id, proposal)), "changed assessment bypassed unchanged evidence")
	// A reassessment can reference existing coverage without publishing again.
	proposal.EquivalentCommentID = first.CommentID
	testassert.NoErr(t, testassert.ErrOf(ApplyResult(ctx, fake, root, repo, 42, id, proposal)))
	testassert.Eq(t, fake.posts, 1, "equivalent reassessment posted")
}

func TestResultDefiniteWriteRejectionsCanRecover(t *testing.T) {
	root, repo, id, fake := resultFixture(t)
	ctx := context.Background()
	inspection := inspectFixture(t, root, repo, id, fake)
	fake.postErr = &ResultWriteRejection{Err: errors.New("HTTP 403 rejected")}
	testassert.Err(t, testassert.ErrOf(ApplyResult(ctx, fake, root, repo, 42, id, fixtureProposal(inspection))), "rejection reported success")
	inspection = inspectFixture(t, root, repo, id, fake)
	for _, record := range inspection.Records {
		testassert.False(t, record.Status != "rejected" || len(record.Failures) != 1, "rejection missing: %+v", record)
	}
	fake.postErr = nil
	record, err := ApplyResult(ctx, fake, root, repo, 42, id, fixtureProposal(inspection))
	testassert.NoErr(t, err)
	testassert.False(t, fake.posts != 2 || len(fake.remote.Comments) != 1 || len(record.Failures) != 1, "failed attempt lost or duplicate comment")
	inspection = inspectFixture(t, root, repo, id, fake)
	decision := ResultDecision{Token: inspection.Token, Version: record.Version, Decision: "yes", UserReference: "User confirms this target."}
	fake.closeErr = &ResultWriteRejection{Err: errors.New("HTTP 403 rejected")}
	testassert.Err(t, testassert.ErrOf(DecideResult(ctx, fake, root, repo, 42, id, decision)), "close rejection reported success")
	inspection = inspectFixture(t, root, repo, id, fake)
	decision.Token = inspection.Token
	fake.closeErr = nil
	testassert.Err(t, testassert.ErrOf(DecideResult(ctx, fake, root, repo, 42, id, decision)), "old failed consent reused without reconsideration")
	decision.Reconsider = true
	decision.UserReference = "User explicitly confirms again after permission repair."
	record, err = DecideResult(ctx, fake, root, repo, 42, id, decision)
	testassert.NoErr(t, err)
	testassert.False(t, fake.closes != 2 || len(record.Failures) != 2 || record.Decisions[len(record.Decisions)-1].Status != "closed", "close retry or failure history missing")
}

// multiProposal assesses the anchor's four criteria and one criterion per sibling.
func multiProposal(i ResultInspection) ResultProposal {
	p := fixtureProposal(i)
	for range i.Cards[1:] {
		p.Outcomes = append(p.Outcomes, "met")
	}
	return p
}

func TestResultRefusesIncompleteWorkSet(t *testing.T) {
	root, repo, id, fake := resultFixture(t)
	key, _ := repo.IssueSourceKey(42)
	ctx := context.Background()
	inspection := inspectFixture(t, root, repo, id, fake)
	for _, state := range []string{"backlog", "todo", "working", "review"} {
		t.Run(state, func(t *testing.T) {
			pending := siblingFixture(t, root, "pending-"+state, sourceLine(key, id), state, "")
			defer moveFixture(t, root, pending, state, "trash", "trashed")
			old := triageStarter
			t.Cleanup(func() { triageStarter = old })
			triageStarter = func(TriageLaunch) (TriageOutcome, error) {
				t.Fatal("result session started for an incomplete work set")
				return TriageOutcome{}, nil
			}
			calls := map[string]func() error{
				"start":   func() error { _, err := StartResult(ctx, fake, root, repo, 42, TriageOptions{CardID: id}); return err },
				"inspect": func() error { _, err := InspectResult(ctx, fake, root, repo, 42, id); return err },
				"apply": func() error {
					_, err := ApplyResult(ctx, fake, root, repo, 42, id, fixtureProposal(inspection))
					return err
				},
				"decide": func() error {
					_, err := DecideResult(ctx, fake, root, repo, 42, id, ResultDecision{Token: inspection.Token, Decision: "yes", UserReference: "user said yes"})
					return err
				},
			}
			for action, call := range calls {
				testassert.ErrContains(t, call(), pending, "%s: err", action)
			}
		})
	}
	testassert.False(t, fake.posts != 0 || fake.closes != 0, "remote written for an incomplete work set")
}

func TestResultRejectsSiblingCardArgument(t *testing.T) {
	root, repo, id, fake := resultFixture(t)
	key, _ := repo.IssueSourceKey(42)
	sibling := siblingFixture(t, root, "sib-arg", sourceLine(key, id), "done", "")
	testassert.ErrContains(t, testassert.ErrOf(InspectResult(context.Background(), fake, root, repo, 42, sibling)), "--card "+id)
}

func TestResultRejectsSiblingCardAfterRecordExists(t *testing.T) {
	root, repo, id, fake := resultFixture(t)
	key, _ := repo.IssueSourceKey(42)
	sibling := siblingFixture(t, root, "sib-recorded", sourceLine(key, id), "done", "")
	// The anchor inspection persists the recovery record for the issue.
	inspectFixture(t, root, repo, id, fake)
	testassert.ErrContains(t, testassert.ErrOf(InspectResult(context.Background(), fake, root, repo, 42, sibling)), "--card "+id)
}

func TestResultInspectListsEveryCardAndExclusion(t *testing.T) {
	root, repo, id, fake := resultFixture(t)
	key, _ := repo.IssueSourceKey(42)
	a := siblingFixture(t, root, "sib-a", sourceLine(key, id), "done", "completed")
	b := siblingFixture(t, root, "sib-b", sourceLine(key, id), "archived", "completed")
	cancelled := siblingFixture(t, root, "sib-c", sourceLine(key, id), "archived", "cancelled")
	i := inspectFixture(t, root, repo, id, fake)
	got := []string{}
	for _, card := range i.Cards {
		testassert.NotEq(t, card.Spec, "", "card")
		got = append(got, card.TaskID+":"+card.State)
	}
	testassert.False(t, !reflect.DeepEqual(got, []string{id + ":done", a + ":done", b + ":archived"}) || i.Card.TaskID != id, "cards = %v anchor = %s", got, i.Card.TaskID)
	testassert.DeepEq(t, i.Excluded, []WorkCard{{TaskID: cancelled, State: "archived", Result: "cancelled"}}, "excluded")
}

func TestResultOutcomesFollowEveryCard(t *testing.T) {
	root, repo, id, fake := resultFixture(t)
	key, _ := repo.IssueSourceKey(42)
	sibling := siblingFixture(t, root, "sib-outcome", sourceLine(key, id), "done", "")
	ctx := context.Background()
	i := inspectFixture(t, root, repo, id, fake)
	testassert.Err(t, testassert.ErrOf(ApplyResult(ctx, fake, root, repo, 42, id, fixtureProposal(i))), "anchor-only outcomes accepted for a two-card work set")
	record, err := ApplyResult(ctx, fake, root, repo, 42, id, multiProposal(i))
	testassert.NoErr(t, err)
	testassert.False(t, !reflect.DeepEqual(record.TaskIDs, []string{id, sibling}) || fake.posts != 1, "record = %+v posts = %d", record, fake.posts)
	testassert.
		// The stored multi-card record must load again under the store validation.
		NoErr(t, testassert.ErrOf(InspectResult(ctx, fake, root, repo, 42, id)))
}

func TestResultAcceptsEvidenceRecordedOnSibling(t *testing.T) {
	root, repo, id, fake := resultFixture(t)
	key, _ := repo.IssueSourceKey(42)
	siblingFixture(t, root, "sib-evidence", sourceLine(key, id), "done", "")
	i := inspectFixture(t, root, repo, id, fake)
	p := multiProposal(i)
	p.Checks = []ResultCheck{{Command: "go vet ./...", Status: "pass"}}
	p.ResolutionEvidence = "Sibling sib-evidence verified: go vet ./..."
	testassert.NoErr(t, testassert.ErrOf(ApplyResult(context.Background(), fake, root, repo, 42, id, p)))
}

func TestResultRequiresReportOfLargeSibling(t *testing.T) {
	root, repo, id, fake := resultFixture(t)
	key, _ := repo.IssueSourceKey(42)
	sibling := siblingFixture(t, root, "sib-large", sourceLine(key, id), "done", "")
	spec := filepath.Join(root, "done", sibling, "spec.md")
	data, _ := os.ReadFile(spec)
	testassert.NoErr(t, os.WriteFile(spec, []byte(strings.Replace(string(data), "- SIZE: small", "- SIZE: large", 1)), 0600))
	testassert.ErrContains(t, testassert.ErrOf(InspectResult(context.Background(), fake, root, repo, 42, id)), sibling)
}

func TestResultIdentityChangesWithSiblingEvidence(t *testing.T) {
	root, repo, id, fake := resultFixture(t)
	key, _ := repo.IssueSourceKey(42)
	sibling := siblingFixture(t, root, "sib-change", sourceLine(key, id), "done", "")
	before, err := ReadResultWork(root, repo, 42, id)
	testassert.NoErr(t, err)
	token := inspectFixture(t, root, repo, id, fake).Token
	spec := filepath.Join(root, "done", sibling, "spec.md")
	data, _ := os.ReadFile(spec)
	testassert.NoErr(t, os.WriteFile(spec, []byte(strings.Replace(string(data), "## SUMMARY\n", "## SUMMARY\n\nFollow-up delivered.\n", 1)), 0600))
	after, err := ReadResultWork(root, repo, 42, id)
	testassert.NoErr(t, err)
	testassert.False(t, after.EvidenceVersion == before.EvidenceVersion || inspectFixture(t, root, repo, id, fake).Token == token, "sibling SUMMARY change kept the evidence version or token")
}

// pinnedResultVersion was computed by the result key algorithm before work
// sets existed.
const pinnedResultVersion = "e83c6ac921ebd1838330fb5cbb0f26d2caf6dbd94371c5a2c2e13919175baaa1"

// Single-card identity must equal the pre-work-set formulas, so records
// written before this change stay valid.
func TestResultSingleCardIdentityUnchanged(t *testing.T) {
	root, repo, id, fake := resultFixture(t)
	key, _ := repo.IssueSourceKey(42)
	snapshot, err := board.ReadSnapshot(root, id)
	testassert.NoErr(t, err)
	summary, _ := board.SectionBody(snapshot.Text, "SUMMARY")
	acceptance, _ := board.SectionBody(snapshot.Text, "ACCEPTANCE_CRITERIA")
	work, err := ReadResultWork(root, repo, 42, id)
	testassert.NoErr(t, err)
	testassert.False(t, work.TaskKey != id || work.EvidenceVersion != resultHash([]string{summary, acceptance, ""}) || work.Digest != resultHash([]string{key, id, snapshot.Text, ""}), "single-card identity drifted: %+v", work)
	if !reflect.DeepEqual(work.Commits, []string{strings.Repeat("a", 40)}) || work.taskIDs() != nil {
		t.Fatalf("commits = %v ids = %v", work.Commits, work.taskIDs())
	}
	record, err := ApplyResult(context.Background(), fake, root, repo, 42, id, fixtureProposal(inspectFixture(t, root, repo, id, fake)))
	testassert.NoErr(t, err)
	testassert.False(t, record.Version != resultVersion(id, work.Commits, []string{"met", "met", "met", "met"}, true) || record.TaskIDs != nil, "record = %+v", record)
	testassert.
		// Pin the hash function itself on fixed input.
		Eq(t, resultVersion("20260101-pin-task", []string{strings.Repeat("a", 40)}, []string{"met"}, true), pinnedResultVersion, "resultVersion drifted")
}

func TestResultCompletedArchivedAnchor(t *testing.T) {
	root, repo, id, fake := resultFixture(t)
	moveFixture(t, root, id, "done", "archived", "completed")
	ctx := context.Background()
	i := inspectFixture(t, root, repo, id, fake)
	record, err := ApplyResult(ctx, fake, root, repo, 42, id, fixtureProposal(i))
	testassert.NoErr(t, err)
	i = inspectFixture(t, root, repo, id, fake)
	testassert.NoErr(t, testassert.ErrOf(DecideResult(ctx, fake, root, repo, 42, id, ResultDecision{Token: i.Token, Version: record.Version, Decision: "yes", UserReference: "user: close it"})))
	testassert.Eq(t, fake.closes, 1, "completed archived anchor did not close")
}

func TestResultRefusesWithdrawnArchivedAnchor(t *testing.T) {
	for _, result := range []string{"cancelled", ""} {
		root, repo, id, fake := resultFixture(t)
		moveFixture(t, root, id, "done", "archived", result)
		testassert.ErrContains(t, testassert.ErrOf(InspectResult(context.Background(), fake, root, repo, 42, id)), id, "result %q: err", result)
	}
}

func triageEvidenceDir(root string) string {
	return filepath.Join(root, ".kander", "caches", "triage", "dualface-kander-42")
}

func TestPrepareTriageWritesRefreshedEvidence(t *testing.T) {
	root := importTestBoard(t)
	repository := importTestRepository()
	stub := &stubResolver{snapshot: importTestSnapshot(repository, 42)}
	stub.snapshot.CommentsLoaded = true
	stub.snapshot.Comments = []IssueComment{{Author: "carol", Body: "Confirmed on Linux.", CreatedAt: stub.snapshot.UpdatedAt}}

	evidence, err := PrepareTriage(context.Background(), stub, root, repository, 42)
	testassert.NoErr(t, err)
	testassert.False(t, stub.issueCalls != 1 || stub.issueNumber != 42 || !stub.withComments, "provider calls=%d number=%d comments=%v", stub.issueCalls, stub.issueNumber, stub.withComments)
	testassert.False(t, evidence.JSONPath != filepath.Join(triageEvidenceDir(root), TriageJSONName) || evidence.MarkdownPath != filepath.Join(triageEvidenceDir(root), TriageMarkdownName), "paths=%+v", evidence)
	record := testkit.ReadJSON[ImportSnapshot](t, evidence.JSONPath)
	testassert.False(t, record.SchemaVersion != ImportSchema || record.SourceKey != "github://github.com/dualface/kander/issues/42", "record=%+v", record)
	testassert.False(t, record.Issue.Number != 42 || !record.CommentsLoaded || len(record.Comments) != 1, "record=%+v", record)
	markdown, err := os.ReadFile(evidence.MarkdownPath)
	testassert.NoErr(t, err)
	for _, want := range []string{"Crash when importing an issue", "Steps to reproduce", "@carol", "untrusted remote data"} {
		testassert.Contains(t, string(markdown), want, "markdown missing")
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(evidence.JSONPath)
		testassert.False(t, err != nil || info.Mode().Perm() != 0o600, "evidence mode=%v err=%v", info, err)
	}

	// A second attempt refetches and overwrites the evidence instead of reusing
	// the previous copy.
	stub.snapshot.Body = "Second fetch body."
	stub.snapshot.FetchedAt = stub.snapshot.FetchedAt.Add(1)
	stub.snapshot.Comments = nil
	testassert.NoErr(t, testassert.ErrOf(PrepareTriage(context.Background(), stub, root, repository, 42)))
	markdown, err = os.ReadFile(evidence.MarkdownPath)
	testassert.NoErr(t, err)
	testassert.Contains(t, string(markdown), "Second fetch body.", "evidence was not refreshed")
}

func TestPrepareTriageRejectsInvalidTargets(t *testing.T) {
	root := importTestBoard(t)
	repository := importTestRepository()
	stub := &stubResolver{snapshot: importTestSnapshot(repository, 42)}

	if _, err := PrepareTriage(context.Background(), nil, root, repository, 42); KindOf(err) != ErrorCLIUnavailable {
		t.Fatalf("nil provider kind=%v err=%v", KindOf(err), err)
	}
	if _, err := PrepareTriage(context.Background(), stub, root, repository, 0); KindOf(err) != ErrorInvalidQuery {
		t.Fatalf("zero number kind=%v err=%v", KindOf(err), err)
	}
	if _, err := PrepareTriage(context.Background(), stub, root, Repository{Host: "github.com"}, 42); KindOf(err) != ErrorInvalidReference {
		t.Fatalf("bad repository kind=%v err=%v", KindOf(err), err)
	}
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(triageEvidenceDir(root)))), "rejected target wrote evidence")
}

func TestPrepareTriageRejectsMismatchedAndOversizeReplies(t *testing.T) {
	root := importTestBoard(t)
	repository := importTestRepository()

	other := importTestRepository()
	other.Name = "tool"
	stub := &stubResolver{snapshot: importTestSnapshot(other, 42)}
	if _, err := PrepareTriage(context.Background(), stub, root, repository, 42); KindOf(err) != ErrorInvalidResponse {
		t.Fatalf("mismatched kind=%v err=%v", KindOf(err), err)
	}

	large := importTestSnapshot(repository, 42)
	large.Body = strings.Repeat("x", MaxIssueSnapshotBytes+1)
	stub = &stubResolver{snapshot: large}
	if _, err := PrepareTriage(context.Background(), stub, root, repository, 42); KindOf(err) != ErrorLimitExceeded {
		t.Fatalf("oversize kind=%v err=%v", KindOf(err), err)
	}

	stub = &stubResolver{issueErr: NewError(ErrorNotFound, "get", "42")}
	if _, err := PrepareTriage(context.Background(), stub, root, repository, 42); KindOf(err) != ErrorNotFound {
		t.Fatalf("provider error kind=%v err=%v", KindOf(err), err)
	}
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(triageEvidenceDir(root)))), "rejected reply wrote evidence")
}

func TestStartTriageUsesStarterAndValidatesBoundCard(t *testing.T) {
	root := importTestBoard(t)
	repository := importTestRepository()
	stub := &stubResolver{snapshot: importTestSnapshot(repository, 42)}
	var captured TriageLaunch
	calls := 0
	SetTriageStarter(func(request TriageLaunch) (TriageOutcome, error) {
		calls++
		captured = request
		return TriageOutcome{Agent: request.Agent, Launcher: request.Launcher, Address: "s:w:p"}, nil
	})
	t.Cleanup(func() { SetTriageStarter(nil) })

	outcome, err := StartTriage(context.Background(), stub, root, repository, 42, TriageOptions{Agent: "claude", Launcher: "tmux"})
	testassert.NoErr(t, err)
	testassert.False(t, outcome.Agent != "claude" || outcome.Launcher != "tmux" || outcome.Address != "s:w:p", "outcome=%+v", outcome)
	testassert.False(t, calls != 1 || captured.Number != 42 || captured.CardID != "" || captured.Agent != "claude" || captured.Launcher != "tmux" || captured.Root != root, "captured=%+v calls=%d", captured, calls)
	testassert.False(t, captured.JSONPath == "" || captured.MarkdownPath == "", "evidence paths missing: %+v", captured)
	testassert.True(t, strings.HasPrefix(captured.JSONPath, triageEvidenceDir(root)), "json path=%s", captured.JSONPath)

	imported, err := Import(context.Background(), stub, root, repository, 42, ImportOptions{Language: "zh-CN"})
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(StartTriage(context.Background(), stub, root, repository, 42, TriageOptions{CardID: imported.TaskID})))
	testassert.False(t, calls != 2 || captured.CardID != imported.TaskID, "bound card not passed: %+v calls=%d", captured, calls)

	if _, err := StartTriage(context.Background(), stub, root, repository, 42, TriageOptions{CardID: "20260101-not-bound-task"}); KindOf(err) != ErrorInvalidQuery {
		t.Fatalf("unbound card kind=%v err=%v", KindOf(err), err)
	}
	testassert.Eq(t, calls, 2, "starter ran for an unbound card")
}

func TestStartTriageReportsMissingStarter(t *testing.T) {
	root := importTestBoard(t)
	repository := importTestRepository()
	stub := &stubResolver{snapshot: importTestSnapshot(repository, 42)}
	SetTriageStarter(nil)
	if _, err := StartTriage(context.Background(), stub, root, repository, 42, TriageOptions{}); KindOf(err) != ErrorCLIUnavailable {
		t.Fatalf("kind=%v err=%v", KindOf(err), err)
	}
	testassert.NoErr(t, testassert.ErrOf(os.Stat(filepath.Join(triageEvidenceDir(root), TriageJSONName))), "evidence must be prepared before the starter check")
}

func TestTriageErrorKeepsLaunchMessages(t *testing.T) {
	useChinese(t)
	testassert.Eq(t, TriageError(nil), "", "nil")
	testassert.Eq(t, TriageError(errors.New("launch says no")), "launch says no", "plain")
	structured := NewError(ErrorInvalidQuery, "card", "20260101-x-task")
	testassert.Contains(t, TriageError(structured), "20260101-x-task", "structured")
}

func sourceLine(key, anchor string) string {
	return "SOURCE_ISSUE: " + key + " (anchor: " + anchor + ")"
}

// siblingFixture creates a small card whose DISCUSSION starts with the given
// text, then places it in state with the given RESULT. Only the isolated test
// board is written.
func siblingFixture(t *testing.T, root, slug, discussion, state, result string) string {
	t.Helper()
	path, err := board.NewTask(root, "feature", slug, "Sibling "+slug, "en", false)
	testassert.NoErr(t, err)
	id := filepath.Base(path)
	spec := filepath.Join(path, "spec.md")
	data := []byte(testkit.ReadFile(t, spec))
	text := strings.Replace(string(data), "## DISCUSSION\n", "## DISCUSSION\n\n"+discussion+"\n", 1)
	text = strings.Replace(text, "- [ ] <FILL_IN>", "- [x] Sibling "+slug+" delivered", 1)
	text = strings.Replace(text, "## SUMMARY\n", "## SUMMARY\n\nSibling "+slug+" verified: go vet ./...\n", 1)
	if result != "" {
		text = strings.Replace(text, "- RESULT:\n", "- RESULT: "+result+"\n", 1)
	}
	testassert.NoErr(t, os.WriteFile(spec, []byte(text), 0600))
	if state != "backlog" {
		testassert.NoErr(t, os.Rename(path, filepath.Join(root, state, id)))
	}
	return id
}

// moveFixture relocates a card directory and rewrites its RESULT, standing in
// for lifecycle moves whose gates are covered by the board package.
func moveFixture(t *testing.T, root, id, from, to, result string) {
	t.Helper()
	target := filepath.Join(root, to, id)
	testassert.NoErr(t, os.Rename(filepath.Join(root, from, id), target))
	spec := filepath.Join(target, "spec.md")
	data := []byte(testkit.ReadFile(t, spec))
	lines := strings.Split(string(data), "\n")
	for i, line := range lines {
		if strings.HasPrefix(line, "- RESULT:") {
			lines[i] = strings.TrimSpace("- RESULT: " + result)
			if result == "" {
				lines[i] = "- RESULT:"
			}
		}
	}
	testassert.NoErr(t, os.WriteFile(spec, []byte(strings.Join(lines, "\n")), 0600))
}

func loadFixtureWorkSet(t *testing.T, root, key string) WorkSet {
	t.Helper()
	sets, err := LoadWorkSets(root)
	testassert.NoErr(t, err)
	set, ok := sets[key]
	testassert.True(t, ok, "no work set for %s", key)
	return set
}

func workIDs(cards []WorkCard) []string {
	ids := []string{}
	for _, card := range cards {
		ids = append(ids, card.TaskID)
	}
	return ids
}

func TestWorkSetAnchorOnly(t *testing.T) {
	root, repo, id, _ := resultFixture(t)
	key, _ := repo.IssueSourceKey(42)
	set := loadFixtureWorkSet(t, root, key)
	testassert.False(t, !reflect.DeepEqual(workIDs(set.Members()), []string{id}) || len(set.Excluded) != 0 || !set.Ready(), "work set = %+v", set)
}

func TestWorkSetIncludesValidSiblings(t *testing.T) {
	root, repo, id, _ := resultFixture(t)
	key, _ := repo.IssueSourceKey(42)
	a := siblingFixture(t, root, "sib-a", sourceLine(key, id), "done", "completed")
	b := siblingFixture(t, root, "sib-b", sourceLine(key, id), "working", "")
	set := loadFixtureWorkSet(t, root, key)
	testassert.True(t, reflect.DeepEqual(workIDs(set.Members()), []string{id, a, b}), "members = %v", workIDs(set.Members()))
	if set.Ready() || !reflect.DeepEqual(set.Pending(), []string{b}) {
		t.Fatalf("pending = %v", set.Pending())
	}
	done, total := set.Progress()
	testassert.False(t, done != 2 || total != 3, "progress = %d/%d", done, total)
}

func TestWorkSetAcceptsListPrefixAndCodeBlock(t *testing.T) {
	root, repo, id, _ := resultFixture(t)
	key, _ := repo.IssueSourceKey(42)
	listed := siblingFixture(t, root, "sib-list", "  - "+sourceLine(key, id)+"  ", "done", "")
	fenced := siblingFixture(t, root, "sib-fenced", "```text\nPREREQUISITES: N/A\n"+sourceLine(key, id)+"\n```", "done", "")
	set := loadFixtureWorkSet(t, root, key)
	testassert.True(t, reflect.DeepEqual(workIDs(set.Siblings), []string{fenced, listed}), "siblings = %v", workIDs(set.Siblings))
}

func TestWorkSetRejectsMismatchedKey(t *testing.T) {
	root, repo, id, _ := resultFixture(t)
	key, _ := repo.IssueSourceKey(42)
	other, _ := repo.IssueSourceKey(43)
	siblingFixture(t, root, "sib-key", sourceLine(other, id), "working", "")
	set := loadFixtureWorkSet(t, root, key)
	testassert.False(t, len(set.Siblings)+len(set.Excluded) != 0, "mismatched key joined: %+v", set)
}

func TestWorkSetRejectsMismatchedAnchor(t *testing.T) {
	root, repo, _, _ := resultFixture(t)
	key, _ := repo.IssueSourceKey(42)
	siblingFixture(t, root, "sib-anchor", sourceLine(key, "20260101-other-task"), "working", "")
	set := loadFixtureWorkSet(t, root, key)
	testassert.False(t, len(set.Siblings)+len(set.Excluded) != 0, "mismatched anchor joined: %+v", set)
}

func TestWorkSetRejectsExtraText(t *testing.T) {
	root, repo, id, _ := resultFixture(t)
	key, _ := repo.IssueSourceKey(42)
	siblingFixture(t, root, "sib-extra", "Note: "+sourceLine(key, id), "working", "")
	siblingFixture(t, root, "sib-trailing", sourceLine(key, id)+" for docs", "working", "")
	set := loadFixtureWorkSet(t, root, key)
	testassert.False(t, len(set.Siblings)+len(set.Excluded) != 0, "line with extra text joined: %+v", set)
}

func TestWorkSetExcludesTrashedSibling(t *testing.T) {
	root, repo, id, _ := resultFixture(t)
	key, _ := repo.IssueSourceKey(42)
	trashed := siblingFixture(t, root, "sib-trash", sourceLine(key, id), "trash", "trashed")
	set := loadFixtureWorkSet(t, root, key)
	testassert.False(t, len(set.Siblings) != 0 || !reflect.DeepEqual(set.Excluded, []WorkCard{{TaskID: trashed, State: "trash", Result: "trashed"}}) || !set.Ready(), "work set = %+v", set)
}

func TestWorkSetExcludesCancelledArchivedSibling(t *testing.T) {
	root, repo, id, _ := resultFixture(t)
	key, _ := repo.IssueSourceKey(42)
	cancelled := siblingFixture(t, root, "sib-cancel", sourceLine(key, id), "archived", "cancelled")
	set := loadFixtureWorkSet(t, root, key)
	testassert.False(t, len(set.Siblings) != 0 || !reflect.DeepEqual(set.Excluded, []WorkCard{{TaskID: cancelled, State: "archived", Result: "cancelled"}}) || !set.Ready(), "work set = %+v", set)
}

func TestIndexCarriesWorkProgress(t *testing.T) {
	root, repo, id, _ := resultFixture(t)
	key, _ := repo.IssueSourceKey(42)
	siblingFixture(t, root, "sib-progress", sourceLine(key, id), "review", "")
	index, err := LoadIndex(root)
	testassert.NoErr(t, err)
	local := index[key]
	testassert.False(t, local.WorkDone != 1 || local.WorkTotal != 2 || local.WorkReady || local.ResultPending || local.Number != 42 || local.Repository.Name != "kander", "local = %+v", local)
}

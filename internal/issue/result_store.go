package issue

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/internal/board"
	assessment "github.com/dualface/kander/v2/internal/statemachine/issueassessment"
	rk "github.com/dualface/kander/v2/internal/statemachine/issueresult"
)

type ResultStore struct {
	Schema    int                      `json:"schema_version"`
	SourceKey string                   `json:"source_key"`
	TaskID    string                   `json:"task_id"`
	IssueID   int64                    `json:"issue_id"`
	Records   map[string]*ResultRecord `json:"records"`
}

type resultStore = ResultStore

func resultHash(value any) string {
	data, _ := json.Marshal(value)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func resultError(detail string) error { return NewError(ErrorInvalidQuery, "result", detail) }

func (r *ResultRecord) taskKey(anchor string) string {
	if len(r.TaskIDs) == 0 {
		return anchor
	}
	return strings.Join(r.TaskIDs, ",")
}

func recordTaskKeyValid(record *ResultRecord, anchor string) bool {
	return assessmentAccepts(assessment.TaskKey{Legacy: len(record.TaskIDs) == 0, Multiple: len(record.TaskIDs) > 1, FirstAnchor: len(record.TaskIDs) > 0 && record.TaskIDs[0] == anchor})
}

var withResultStoreFn = withResultStore

func withResultStore(ctx context.Context, _ string, repository Repository, number int, cardID string, fn func(*resultStore, func() error) error) error {
	backend, ok := remoteResultOf(ctx)
	if !ok {
		return resultError("service session required")
	}
	return withRemoteResultStore(ctx, backend, repository, number, cardID, fn)
}

var resultSHA = regexp.MustCompile(`\b[0-9a-f]{40}\b`)

func siblingCardError(set WorkSet, cardID string) error {
	if cardID == "" || set.Anchor.TaskID == "" || set.Anchor.TaskID == cardID || !set.Contains(cardID) {
		return nil
	}
	return resultError("card " + cardID + " is not the anchor card; use --card " + set.Anchor.TaskID)
}

func (w *ResultWork) combine() {
	if len(w.Cards) == 1 {
		card := w.Cards[0]
		w.TaskKey, w.Commits, w.EvidenceVersion, w.Digest = card.TaskID, card.Commits, card.EvidenceVersion, card.Digest
		return
	}
	ids := make([]string, 0, len(w.Cards))
	var commits, evidence, digests []string
	for _, card := range w.Cards {
		ids = append(ids, card.TaskID)
		commits = append(commits, card.Commits...)
		evidence = append(evidence, card.TaskID, card.EvidenceVersion)
		digests = append(digests, card.TaskID, card.Digest)
	}
	w.TaskKey = strings.Join(ids, ",")
	w.Commits = uniqueSorted(commits)
	w.EvidenceVersion = resultHash(evidence)
	w.Digest = resultHash(digests)
}

func uniqueSorted(values []string) []string {
	if len(values) == 0 {
		return []string{}
	}
	sorted := slices.Clone(values)
	slices.Sort(sorted)
	return slices.Compact(sorted)
}

func (member WorkCard) report(read func(string) ([]byte, bool, error)) ([]byte, bool, error) {
	report, ok, err := read("report.md")
	if err != nil || member.completion == nil {
		return report, ok, err
	}
	c := member.completion
	for _, card := range c.Results.Cards {
		if card.TaskID == member.TaskID {
			evidence, err := json.Marshal(card)
			if err != nil {
				return nil, false, err
			}
			return append(report, []byte("\nCumulative delivery "+c.Review.Tail+" at "+c.Confirmation.Head+"\n"+string(evidence))...), true, nil
		}
	}
	return nil, false, resultError("missing cumulative assessment")
}

func (member WorkCard) resultEvidence(snapshot board.Snapshot, key string, repository Repository, number int, taskID string, anchor bool, read func(string) ([]byte, bool, error)) (ResultCard, error) {
	if member.TaskID != taskID || !member.Complete() {
		return ResultCard{}, resultError("card " + taskID + " is no longer complete")
	}
	if anchor {
		source, found, err := read(SourceFileName)
		if err != nil {
			return ResultCard{}, err
		}
		if !found {
			return ResultCard{}, resultError("missing source binding")
		}
		binding, err := UnmarshalImportSnapshot(source)
		if err != nil {
			return ResultCard{}, err
		}
		if err := validateImportIdentity(binding, repository, number); err != nil {
			return ResultCard{}, err
		}
	}
	report, hasReport, err := member.report(read)
	if err != nil {
		return ResultCard{}, err
	}
	if !assessmentAccepts(assessment.Report{Large: board.UsesReport(snapshot.Entry.Kind, snapshot.Text), Found: hasReport, Nonblank: strings.TrimSpace(string(report)) != ""}) {
		return ResultCard{}, resultError("card " + taskID + " requires a non-empty report.md")
	}
	summary, _ := board.SectionBody(snapshot.Text, "SUMMARY")
	acceptance, _ := board.SectionBody(snapshot.Text, "ACCEPTANCE_CRITERIA")
	return ResultCard{TaskID: taskID, State: snapshot.Entry.State, Spec: snapshot.Text, Report: string(report),
		Commits:         uniqueSorted(resultSHA.FindAllString(summary+"\n"+string(report), -1)),
		EvidenceVersion: resultHash([]string{summary, acceptance, string(report)}),
		Digest:          resultHash([]string{key, taskID, snapshot.Text, string(report)})}, nil
}

func resultToken(digest string, remote ResultRemote) string {
	return resultHash([]string{digest, resultHash(remote)})
}

func readResult(ctx context.Context, provider ResultProvider, root string, repository Repository, number int, cardID string, store *resultStore) (ResultWork, ResultRemote, error) {
	work, err := readResultWorkFn(ctx, root, repository, number, cardID)
	if err != nil {
		return work, ResultRemote{}, err
	}
	if provider == nil {
		return work, ResultRemote{}, resultError("result provider unavailable")
	}
	remote, err := provider.ReadResult(ctx, repository, number)
	if err != nil {
		return work, remote, err
	}
	remoteOk := assessmentAccepts(assessment.Remote{
		SameSource: remote.SourceKey == store.SourceKey, IssueId: remote.IssueID > 0, ActorId: remote.ActorID > 0,
		Revision: remote.Revision != "", StateVersion: remote.StateVersion != "", IsOpen: remote.State == "open", IsClosed: remote.State == "closed",
	})
	if _, ok := resultStep(rk.State{Iid: store.IssueID > 0}, rk.Read{RemoteOk: remoteOk, Same: store.IssueID == remote.IssueID, Nw: newIdentities().work(work)}); !ok {
		return work, remote, resultError("remote identity or state mismatch")
	}
	store.IssueID = remote.IssueID
	current, err := readResultWorkFn(ctx, root, repository, number, cardID)
	if err != nil {
		return work, remote, err
	}
	if !assessmentAccepts(assessment.CurrentObservation{Matches: current.Digest == work.Digest}) {
		return work, remote, resultError("card changed during inspection")
	}
	return work, remote, nil
}

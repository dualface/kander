package issue

import (
	"context"
	assessment "github.com/dualface/kander/v2/internal/statemachine/issueassessment"

	rk "github.com/dualface/kander/v2/internal/statemachine/issueresult"
)

func ValidateResultStore(store ResultStore, sourceKey, cardID string) error {
	if !assessmentAccepts(assessment.Store{Schema: store.Schema == 1, Source: store.SourceKey == sourceKey, Anchor: store.TaskID == cardID, Records: store.Records != nil, ValidId: store.IssueID >= 0}) {
		return resultError("inconsistent result recovery record")
	}
	if _, ok := resultStep(rk.Initial(resultKernelParams), rk.IssueNeeded{HasRecords: len(store.Records) > 0, IdPos: store.IssueID > 0}); !ok {
		return resultError("result records need the confirmed numeric issue identity")
	}
	for version, record := range store.Records {
		if record == nil || !assessmentAccepts(assessment.Record{
			SameVersion: record.Version == version, TaskKey: recordTaskKeyValid(record, cardID),
			CalculatedVersion: resultVersion(record.taskKey(cardID), record.Commits, record.Outcomes, record.FullyResolved) == version,
		}) {
			return resultError("invalid result record")
		}
		if err := validRecord(record); err != nil {
			return err
		}
		for _, decision := range record.Decisions {
			if err := validDecision(decision); err != nil {
				return err
			}
		}
	}
	return nil
}

func ValidateResultStoreUpdate(previous, next ResultStore) error {
	if err := ValidateResultStore(next, previous.SourceKey, previous.TaskID); err != nil {
		return err
	}
	if _, ok := resultStep(rk.State{Iid: previous.IssueID > 0}, rk.IdKeep{Same: next.IssueID == previous.IssueID}); !ok {
		return resultError("result issue identity changed")
	}
	for version, old := range previous.Records {
		current := next.Records[version]
		if err := validRecordUpdate(previous, version, old, current); err != nil {
			return err
		}
		for i, decision := range old.Decisions {
			if err := validDecisionUpdate(decision, current.Decisions[i]); err != nil {
				return err
			}
		}
	}
	return nil
}

func ReadResultStore(ctx context.Context, root string, repository Repository, number int, cardID string) (out ResultStore, err error) {
	err = withResultStoreFn(ctx, root, repository, number, cardID, func(store *resultStore, _ func() error) error { out = *store; return nil })
	return out, err
}

func (s ResultStore) HasPublishedEvidence(version string) bool {
	for _, record := range s.Records {
		if publishedEvidence(record, version) {
			return true
		}
	}
	return false
}

func ValidateResultStoreWork(previous, next ResultStore, work ResultWork) error {
	for version, current := range next.Records {
		if err := validRecordWork(previous, version, current, work); err != nil {
			return err
		}
	}
	return nil
}

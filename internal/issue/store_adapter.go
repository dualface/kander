package issue

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	assessment "github.com/dualface/kander/v2/internal/statemachine/issueassessment"
	"github.com/dualface/kander/v2/internal/statemachine/issueimport"
)

func LoadIndexStore(ctx context.Context, store *board.Store) (Index, error) {
	var out Index
	err := store.Read(ctx, func(r *board.ReadTx) error {
		var e error
		out, e = loadIndexReadTx(r)
		return e
	})
	return out, err
}

func loadIndexReadTx(r *board.ReadTx) (Index, error) {
	view, err := r.BoardView()
	if err != nil {
		return nil, err
	}
	index := indexFromReadTx(r, view)
	sets, err := workSetsFrom(r, view, index)
	if err != nil {
		return nil, err
	}
	for key, set := range sets {
		local := index[key]
		local.WorkDone, local.WorkTotal = set.Progress()
		local.WorkReady = set.Ready()
		local.WorkExcluded = len(set.Excluded)
		if local.WorkReady {
			local.ResultPending = resultPendingReadTx(r, set)
		}
		index[key] = local
	}
	return index, nil
}

func indexFromReadTx(r *board.ReadTx, view board.Board) Index {
	index := Index{}
	for _, id := range sortedTaskIDs(view) {
		entry := view.Entries[id]
		data, ok, err := r.ReadDocument(id, SourceFileName)
		if err != nil || !ok {
			continue
		}
		record, err := UnmarshalImportSnapshot(data)
		if err != nil {
			continue
		}
		updatedAt, err := parseSnapshotTime(record.Issue.UpdatedAt)
		if err != nil {
			continue
		}
		fetchedAt, _ := parseSnapshotTime(record.FetchedAt)
		if _, exists := index[record.SourceKey]; exists {
			continue
		}
		index[record.SourceKey] = LocalCard{
			TaskID:         entry.TaskID,
			State:          entry.State,
			Path:           entry.Path,
			IssueUpdatedAt: updatedAt,
			FetchedAt:      fetchedAt,
			CommentsLoaded: record.CommentsLoaded,
			Repository:     record.Repository,
			Number:         record.Issue.Number,
		}
	}
	return index
}

func resultPendingReadTx(r *board.ReadTx, set WorkSet) bool {
	key := set.SourceKey
	evidence := make([]ResultCard, 0, len(set.Siblings)+1)
	for _, member := range set.Members() {
		snapshot, err := r.Snapshot(member.TaskID)
		if err != nil {
			return true
		}
		report, _, err := member.report(func(name string) ([]byte, bool, error) { return r.ReadDocument(member.TaskID, name) })
		if err != nil {
			return true
		}
		summary, _ := board.SectionBody(snapshot.Text, "SUMMARY")
		acceptance, _ := board.SectionBody(snapshot.Text, "ACCEPTANCE_CRITERIA")
		evidence = append(evidence, ResultCard{
			TaskID:          member.TaskID,
			EvidenceVersion: resultHash([]string{summary, acceptance, string(report)}),
		})
	}
	work := ResultWork{Cards: evidence}
	work.combine()
	data, found, err := r.ReadGroupDocument(board.V1IssueResultsGroup, resultHash(key)+"/state.json")
	if err != nil || !found {
		return true
	}
	var store resultStore
	if err := json.Unmarshal(data, &store); err != nil {
		return true
	}
	return !store.HasPublishedEvidence(work.EvidenceVersion)
}

func PublishImportStore(ctx context.Context, store *board.Store, record ImportSnapshot, options ImportOptions, after ...func(*board.Tx, ImportResult) error) (result ImportResult, err error) {
	snapshot, err := SnapshotFromImport(record)
	if err != nil {
		return result, err
	}
	normalized, err := BuildImportSnapshot(snapshot)
	if err != nil {
		return result, err
	}
	if _, ok := issueimport.Step(issueimport.Initial(issueImportParams), issueimport.ValidateIdentity{
		RepoValid:      true,
		NumberPositive: snapshot.Number > 0,
		KeyMatches:     normalized.SourceKey == record.SourceKey,
		UrlMatches:     normalized.SourceURL == record.SourceURL,
		ReplyMatches:   true,
	}, issueImportParams); !ok {
		return result, NewError(ErrorImportConflict, "import", "source identity mismatch")
	}
	record = normalized
	repository, number := snapshot.Repository, snapshot.Number
	sourceKey, sourceURL := record.SourceKey, record.SourceURL
	language, err := config.ValidateAgentLanguage(options.Language)
	if err != nil {
		return result, err
	}
	requestedType := strings.TrimSpace(options.Type)
	if requestedType != "" && !slices.Contains(board.TaskTypes(), requestedType) {
		return result, NewError(ErrorInvalidQuery, "type", Sanitize(requestedType))
	}
	taskType := requestedType
	if taskType == "" {
		taskType = KindFromLabels(record.Issue.Labels)
	}
	encoded, err := MarshalImportSnapshot(record)
	if err != nil {
		return result, err
	}
	assess := options.Assessment
	if assess == nil && (options.Difficulty != "" || options.Risk != "" || options.Scale != "") {
		assess = &board.Assessment{Difficulty: options.Difficulty, Risk: options.Risk, Scale: options.Scale, Present: true}
	}
	err = store.Write(ctx, func(tx *board.Tx) error {
		request := board.ImportRequest{
			SourceKey:  sourceKey,
			Slug:       taskSlug(repository, number),
			Title:      importTitle(record),
			Kind:       taskType,
			Language:   language,
			Submitter:  options.Submitter,
			Large:      options.Large,
			Assessment: assess,
			Contract:   BuildImportContract(record, requestedType, options.Large, assess),
			Files: []board.ImportFile{
				{Name: SourceFileName, Data: encoded},
				{Name: SourceMarkdownName, Data: []byte(RenderImportMarkdown(record))},
			},
			Existing: func(view board.Board) (board.Entry, bool, error) {
				return findImportedCardReadTx(&tx.ReadTx, view, sourceKey)
			},
		}
		imported, e := tx.ImportTask(request)
		if e != nil {
			return e
		}
		result = ImportResult{
			TaskID:         imported.TaskID,
			State:          imported.State,
			Path:           imported.Path,
			Existing:       imported.Existing,
			SourceKey:      sourceKey,
			SourceURL:      sourceURL,
			CommentsLoaded: record.CommentsLoaded,
		}
		for _, hook := range after {
			if hook != nil {
				if e := hook(tx, result); e != nil {
					return e
				}
			}
		}
		return nil
	})
	if err != nil {
		return ImportResult{}, err
	}
	return result, nil
}

func findImportedCardReadTx(r *board.ReadTx, view board.Board, sourceKey string) (board.Entry, bool, error) {
	st := issueimport.Initial(issueImportParams)
	for _, id := range sortedTaskIDs(view) {
		entry := view.Entries[id]
		data, ok, err := r.ReadDocument(id, SourceFileName)
		if err != nil {
			st, _ = issueimport.Step(st, issueimport.InspectCard{Kind: issueimport.CardKindCorruptOrReadError}, issueImportParams)
			return board.Entry{}, false, err
		}
		if !ok {
			st, _ = issueimport.Step(st, issueimport.InspectCard{Kind: issueimport.CardKindAbsent}, issueImportParams)
			continue
		}
		var header struct {
			SchemaVersion int    `json:"schema_version"`
			SourceKey     string `json:"source_key"`
		}
		if err := json.Unmarshal(data, &header); err != nil || strings.TrimSpace(header.SourceKey) == "" {
			st, _ = issueimport.Step(st, issueimport.InspectCard{Kind: issueimport.CardKindCorruptOrReadError}, issueImportParams)
			return board.Entry{}, false, NewError(ErrorImportConflict, "import", Sanitize(entry.TaskID))
		}
		kind := issueimport.CardKindValidOtherKey
		if header.SourceKey == sourceKey {
			if header.SchemaVersion == ImportSchema {
				kind = issueimport.CardKindValidSameKeyKnownSchema
			} else {
				kind = issueimport.CardKindValidSameKeyUnknownSchema
			}
		}
		st, _ = issueimport.Step(st, issueimport.InspectCard{Kind: kind}, issueImportParams)
		if issueimport.IsScanDone(st, issueImportParams) {
			if st.ScanState == issueimport.ScanStateMatchedExisting {
				return entry, true, nil
			}
			return board.Entry{}, false, NewError(ErrorImportConflict, "import", Sanitize(entry.TaskID))
		}
	}
	return board.Entry{}, false, nil
}

func ReadResultWorkStore(ctx context.Context, store *board.Store, repository Repository, number int, cardID string) (ResultWork, error) {
	var out ResultWork
	err := store.Read(ctx, func(r *board.ReadTx) error {
		var e error
		out, e = readResultWorkReadTx(r, repository, number, cardID)
		return e
	})
	return out, err
}

func ReadResultWorkInTx(tx *board.Tx, repository Repository, number int, cardID string) (ResultWork, error) {
	return readResultWorkReadTx(&tx.ReadTx, repository, number, cardID)
}

func readResultWorkReadTx(r *board.ReadTx, repository Repository, number int, cardID string) (ResultWork, error) {
	key, err := repository.IssueSourceKey(number)
	if err != nil {
		return ResultWork{}, err
	}
	view, err := r.BoardView()
	if err != nil {
		return ResultWork{}, err
	}
	sets, err := workSetsFrom(r, view, indexFromReadTx(r, view))
	if err != nil {
		return ResultWork{}, err
	}
	set, ok := sets[key]
	if !assessmentAccepts(assessment.WorkAdmission{Found: ok && cardID != "", AnchorMatch: true, Ready: true}) {
		return ResultWork{}, NewError(ErrorInvalidQuery, "card", Sanitize(cardID))
	}
	if !assessmentAccepts(assessment.WorkAdmission{Found: true, AnchorMatch: set.Anchor.TaskID == cardID, Ready: true}) {
		if err := siblingCardError(set, cardID); err != nil {
			return ResultWork{}, err
		}
		return ResultWork{}, NewError(ErrorInvalidQuery, "card", Sanitize(cardID))
	}
	if pending := set.Pending(); !assessmentAccepts(assessment.WorkAdmission{Found: true, AnchorMatch: true, Ready: len(pending) == 0}) {
		return ResultWork{}, resultError("work set incomplete; pending cards: " + strings.Join(pending, ", "))
	}
	work := ResultWork{Excluded: set.Excluded}
	if work.Excluded == nil {
		work.Excluded = []WorkCard{}
	}
	for i, member := range set.Members() {
		snapshot, err := r.Snapshot(member.TaskID)
		if err != nil {
			return ResultWork{}, err
		}
		card, err := member.resultEvidence(snapshot, key, repository, number, member.TaskID, i == 0, func(name string) ([]byte, bool, error) {
			return r.ReadDocument(member.TaskID, name)
		})
		if err != nil {
			return ResultWork{}, err
		}
		work.Cards = append(work.Cards, card)
	}
	work.combine()
	return work, nil
}

func ReadResultStoreFromStore(ctx context.Context, store *board.Store, repository Repository, number int, cardID string) (ResultStore, error) {
	key, err := repository.IssueSourceKey(number)
	if err != nil {
		return ResultStore{}, err
	}
	if cardID == "" {
		return ResultStore{}, resultError("a bound done card is required")
	}
	var out ResultStore
	err = store.Read(ctx, func(r *board.ReadTx) error {
		st := ResultStore{Schema: 1, SourceKey: key, TaskID: cardID, Records: map[string]*ResultRecord{}}
		data, found, e := r.ReadGroupDocument(board.V1IssueResultsGroup, resultHash(key)+"/state.json")
		if e != nil {
			return e
		}
		if found {
			if e := json.Unmarshal(data, &st); e != nil {
				return e
			}
			if st.TaskID != cardID {
				view, e := r.BoardView()
				if e != nil {
					return e
				}
				sets, e := workSetsFrom(r, view, indexFromReadTx(r, view))
				if e != nil {
					return e
				}
				if e := siblingCardError(sets[key], cardID); e != nil {
					return e
				}
			}
			if e := ValidateResultStore(st, key, cardID); e != nil {
				return e
			}
		}
		out = st
		return nil
	})
	return out, err
}

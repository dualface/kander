package issue

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"

	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/board/boardtest"
	"github.com/dualface/kander/v2/internal/statemachine/issueimport"
)

var (
	testResultLockMu sync.Mutex
	testResultLocks  = map[string]*sync.Mutex{}
)

func init() {
	readResultWorkFn = func(ctx context.Context, root string, repository Repository, number int, cardID string) (ResultWork, error) {
		if _, ok := remoteResultOf(ctx); ok {
			return readResultWork(ctx, root, repository, number, cardID)
		}
		store, err := boardtest.StoreForRoot(root)
		if err != nil {
			return ResultWork{}, err
		}
		defer store.Close()
		return ReadResultWorkStore(ctx, store, repository, number, cardID)
	}
	withResultStoreFn = func(ctx context.Context, root string, repository Repository, number int, cardID string, fn func(*resultStore, func() error) error) error {
		if _, ok := remoteResultOf(ctx); ok {
			return withResultStore(ctx, root, repository, number, cardID, fn)
		}
		key, err := repository.IssueSourceKey(number)
		if err != nil {
			return err
		}
		if cardID == "" {
			return resultError("a bound done card is required")
		}
		store, err := boardtest.StoreForRoot(root)
		if err != nil {
			return err
		}
		defer store.Close()
		lockKey := filepath.Clean(root) + "::" + key
		testResultLockMu.Lock()
		mu := testResultLocks[lockKey]
		if mu == nil {
			mu = &sync.Mutex{}
			testResultLocks[lockKey] = mu
		}
		testResultLockMu.Unlock()
		mu.Lock()
		defer mu.Unlock()
		st, err := ReadResultStoreFromStore(ctx, store, repository, number, cardID)
		if err != nil {
			return err
		}
		save := func() error {
			data, err := marshalPrettyJSON(st, "result")
			if err != nil {
				return err
			}
			return store.Write(ctx, func(tx *board.Tx) error {
				return tx.PutGroupDocument(board.V1IssueResultsGroup, resultHash(key)+"/state.json", data)
			})
		}
		return fn(&st, save)
	}
}

func LoadIndex(root string) (Index, error) {
	store, err := boardtest.StoreForRoot(root)
	if err != nil {
		return nil, err
	}
	defer store.Close()
	return LoadIndexStore(context.Background(), store)
}

func LoadWorkSets(root string) (map[string]WorkSet, error) {
	store, err := boardtest.StoreForRoot(root)
	if err != nil {
		return nil, err
	}
	defer store.Close()
	var out map[string]WorkSet
	err = store.Read(context.Background(), func(r *board.ReadTx) error {
		view, e := r.BoardView()
		if e != nil {
			return e
		}
		out, e = workSetsFrom(r, view, indexFromReadTx(r, view))
		return e
	})
	return out, err
}

func PublishImport(root string, record ImportSnapshot, options ImportOptions) (ImportResult, error) {
	store, err := boardtest.StoreForRoot(root)
	if err != nil {
		return ImportResult{}, err
	}
	defer store.Close()
	res, err := PublishImportStore(context.Background(), store, record, options)
	if err != nil {
		return res, err
	}
	if res.Path != "" && !filepath.IsAbs(res.Path) {
		res.Path = filepath.Join(root, res.Path)
	}
	return res, nil
}

func Import(ctx context.Context, provider IssueProvider, root string, repository Repository, number int, options ImportOptions) (ImportResult, error) {
	if err := repository.Validate(); err != nil {
		return ImportResult{}, err
	}
	if number <= 0 {
		return ImportResult{}, NewError(ErrorInvalidQuery, "number", "must be positive")
	}
	key, err := repository.IssueSourceKey(number)
	if err != nil {
		return ImportResult{}, err
	}
	index, err := LoadIndex(root)
	if err != nil {
		return ImportResult{}, err
	}
	if local, ok := fastPathIndexMatch(index, key); ok {
		path := local.Path
		if path != "" && !filepath.IsAbs(path) {
			path = filepath.Join(root, path)
		}
		sourceURL, _ := repository.IssueURL(number)
		return ImportResult{TaskID: local.TaskID, State: local.State, Path: path, SourceKey: key, SourceURL: sourceURL, CommentsLoaded: local.CommentsLoaded, Existing: true}, nil
	}
	snap, err := provider.GetIssue(ctx, repository, number, options.Comments)
	if err != nil {
		return ImportResult{}, err
	}
	record, err := BuildImportSnapshot(snap)
	if err != nil {
		return ImportResult{}, err
	}
	if err := validateImportIdentity(record, repository, number); err != nil {
		return ImportResult{}, err
	}
	return PublishImport(root, record, options)
}

func ReadResultWork(root string, repository Repository, number int, cardID string) (ResultWork, error) {
	store, err := boardtest.StoreForRoot(root)
	if err != nil {
		return ResultWork{}, err
	}
	defer store.Close()
	return ReadResultWorkStore(context.Background(), store, repository, number, cardID)
}

func scanImportedCardRoot(root, sourceKey string) (board.Entry, issueimport.State, error) {
	store, err := boardtest.StoreForRoot(root)
	if err != nil {
		return board.Entry{}, issueimport.State{}, err
	}
	defer store.Close()
	var entry board.Entry
	var st issueimport.State
	err = store.Read(context.Background(), func(r *board.ReadTx) error {
		view, e := r.BoardView()
		if e != nil {
			return e
		}
		st = issueimport.Initial(issueImportParams)
		for _, id := range sortedTaskIDs(view) {
			ent := view.Entries[id]
			data, ok, err := r.ReadDocument(id, SourceFileName)
			if err != nil {
				st, _ = issueimport.Step(st, issueimport.InspectCard{Kind: issueimport.CardKindCorruptOrReadError}, issueImportParams)
				return err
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
				return NewError(ErrorImportConflict, "import", Sanitize(ent.TaskID))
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
					entry = ent
					return nil
				}
				return NewError(ErrorImportConflict, "import", Sanitize(ent.TaskID))
			}
		}
		return nil
	})
	return entry, st, err
}

package review

import (
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/board/boardtest"
)

func init() {
	defaultReviewStore = func(root string) reviewStore { return localReviewStore{root: root} }
}

type localReviewStore struct{ root string }

func (s localReviewStore) Root() string { return s.root }
func (s localReviewStore) Lock(id string) (func() error, error) {
	return boardtest.LockReviewRun(s.root, id)
}
func (s localReviewStore) Lookup(id string) (board.ReviewRun, bool, error) {
	return boardtest.LookupReviewRun(s.root, id)
}
func (s localReviewStore) Run(id string) (board.ReviewRun, error) {
	return boardtest.ReadReviewRun(s.root, id)
}
func (s localReviewStore) Batch(id string) (board.ReviewBatch, error) {
	return boardtest.ReadReviewBatch(s.root, id)
}
func (s localReviewStore) Snapshot(id string) (board.Snapshot, error) {
	return boardtest.ReadSnapshot(s.root, id)
}
func (s localReviewStore) Prepare(input board.ReviewInput, requirements map[string]string, advance *board.ReviewAdvance, files map[string][]byte, version string) (board.ReviewRun, bool, error) {
	return boardtest.PrepareReviewRun(s.root, input, requirements, advance, files, version)
}
func (s localReviewStore) Staging(id string) (string, error) {
	return boardtest.ReviewStaging(s.root, id)
}
func (s localReviewStore) Update(run board.ReviewRun) error {
	return boardtest.UpdateReviewRun(s.root, run)
}
func (s localReviewStore) Artifact(id, name string, data []byte) error {
	return boardtest.StoreReviewArtifact(s.root, id, name, data)
}
func (s localReviewStore) Finalize(run board.ReviewRun, report []byte) (board.ReviewRun, error) {
	return boardtest.FinalizeReviewRun(s.root, run, report)
}
func (s localReviewStore) Publish(id string) (board.ReviewRun, map[string]error, error) {
	return boardtest.PublishReviewRun(s.root, id)
}
func (s localReviewStore) Original(id, name string) ([]byte, error) {
	return boardtest.ReadReviewOriginal(s.root, id, name)
}
func (s localReviewStore) Input(id, name string) ([]byte, error) {
	return boardtest.ReadReviewInput(s.root, id, name)
}
func (s localReviewStore) Incremental(id string) ([]byte, error) {
	return boardtest.ReviewIncrementalContext(s.root, id)
}
func (s localReviewStore) Remaining(ids []string) ([]string, error) {
	return boardtest.ReviewRemainingMembers(s.root, ids)
}
func (s localReviewStore) Complete(id string) error {
	return boardtest.ReviewPublicationComplete(s.root, id)
}
func (s localReviewStore) NeedsInterpretation(id string) (bool, error) {
	return boardtest.ReviewNeedsInterpretation(s.root, id)
}
func (s localReviewStore) Compacted(id string) (bool, error) {
	return boardtest.ReviewRunCompacted(s.root, id)
}

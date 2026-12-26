package board

func (tx *Tx) FinalizeUploadedReview(run ReviewRun, report []byte, files map[string][]byte) (ReviewRun, error) {
	return tx.finalizeReviewRun(run, report, func(btx *Transaction) error {
		for name, data := range files {
			if name != "output.raw" && name != "stdout.log" && name != "error.log" && name != ReviewProcessEvidence {
				return reviewError("runtime upload name")
			}
			if err := btx.putGroupBytes(reviewControlGroup, "runs/"+run.RunID+"/staging/"+name, data); err != nil {
				return err
			}
		}
		return nil
	})
}

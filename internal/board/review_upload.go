package board

func FinalizeUploadedReview(root string, run ReviewRun, report []byte, files map[string][]byte, extensions ...TransactionExtension) (ReviewRun, error) {
	return finalizeUploadedReviewWithRunner(fileTxRunner(root), run, report, files, extensions...)
}

func finalizeUploadedReviewWithRunner(runFn txRunner, run ReviewRun, report []byte, files map[string][]byte, extensions ...TransactionExtension) (ReviewRun, error) {
	upload := TransactionExtension{Before: func(tx *Transaction) error {
		for name, data := range files {
			if name != "output.raw" && name != "stdout.log" && name != "error.log" && name != ReviewProcessEvidence {
				return reviewError("runtime upload name")
			}
			if err := tx.putGroupBytes(reviewControlGroup, "runs/"+run.RunID+"/staging/"+name, data); err != nil {
				return err
			}
		}
		return nil
	}}
	return finalizeReviewRunWithRunner(runFn, run, report, append(extensions, upload)...)
}

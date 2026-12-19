package process

type WriterReceipt struct {
	CommitProof string `json:"commit_proof,omitempty"`
	Task        string `json:"task"`
	Execution   string `json:"execution"`
	Generation  uint64 `json:"generation"`
	Worktree    string `json:"worktree"`
	Attempt     string `json:"attempt"`
	Tip         string `json:"tip"`
}

type WriterSink struct {
	Home, Path, Secret, Successor string
	Receipt                       WriterReceipt
}

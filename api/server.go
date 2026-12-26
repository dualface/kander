package api

import "time"

const HeaderAdminToken = "Kander-Admin-Token"
const AdminTokenFile = "admin-token.json"
const DefaultListen = "127.0.0.1:7878"
const DefaultTTL = 90 * time.Second
const DefaultRenewInterval = 15 * time.Second

type ImportRequest struct {
	Project       string `json:"project"`
	Remote        string `json:"remote,omitempty"`
	From          string `json:"from"`
	SkipConflicts bool   `json:"skip_conflicts,omitzero"`
}

type ImportResult struct {
	Project              Project                     `json:"project"`
	Source               string                      `json:"source"`
	Files                int                         `json:"files"`
	Tasks                int                         `json:"tasks"`
	Snapshot             string                      `json:"snapshot"`
	Existing             bool                        `json:"existing,omitzero"`
	DefaultedSize        []string                    `json:"defaulted_size,omitempty"`
	Warnings             []ImportWarning             `json:"warnings,omitempty"`
	UnfinishedTaskGroups []ImportUnfinishedTaskGroup `json:"unfinished_task_groups,omitempty"`
	AddedTasks           int                         `json:"added_tasks,omitzero"`
	ExistingTasks        []string                    `json:"existing_tasks,omitempty"`
	SkippedConflicts     []ImportConflict            `json:"skipped_conflicts,omitempty"`
}

type ImportUnfinishedTaskGroup struct {
	GroupID           string   `json:"group_id"`
	UnfinishedMembers []string `json:"unfinished_members"`
	ReferencingTasks  []string `json:"referencing_tasks"`
}

type ImportConflict struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

type ImportWarning struct {
	TaskIDs []string `json:"task_ids"`
	Message string   `json:"message"`
}

const (
	ImportPhaseUpload  = "upload"
	ImportPhaseLock    = "lock"
	ImportPhaseScan    = "scan"
	ImportPhaseCopy    = "copy"
	ImportPhaseVerify  = "verify"
	ImportPhaseCheck   = "check"
	ImportPhasePublish = "publish"
)

type ImportProgress struct {
	Phase      string `json:"phase"`
	Done       int    `json:"done,omitzero"`
	Total      int    `json:"total,omitzero"`
	Bytes      int64  `json:"bytes,omitzero"`
	TotalBytes int64  `json:"total_bytes,omitzero"`
}

const ImportStreamType = "application/x-ndjson"

type ImportStreamLine struct {
	Progress *ImportProgress `json:"progress,omitempty"`
	Result   *ImportResult   `json:"result,omitempty"`
	Status   int             `json:"status,omitempty"`
	Error    *Error          `json:"error,omitempty"`
}

type ServerInfo struct {
	URL       string    `json:"url"`
	Version   string    `json:"version"`
	PID       int       `json:"pid"`
	DataDir   string    `json:"data_dir"`
	LogPath   string    `json:"log_path"`
	Listen    string    `json:"listen"`
	TTL       Duration  `json:"ttl"`
	Renew     Duration  `json:"renew"`
	StartedAt time.Time `json:"started_at"`
	Projects  int       `json:"projects"`
}

type ServerGCRequest struct {
	Project   string `json:"project,omitempty"`
	DryRun    bool   `json:"dry_run,omitzero"`
	OlderThan string `json:"older_than"`
	LogKeep   int64  `json:"log_keep"`
}

type ServerGCReport struct {
	DryRun   bool              `json:"dry_run"`
	Projects []ServerGCProject `json:"projects"`
	Events   *ServerGCEvents   `json:"events,omitempty"`
	Log      *ServerGCLog      `json:"log,omitempty"`
	Errors   []string          `json:"errors,omitempty"`
}

type ServerGCProject struct {
	ID         string             `json:"id,omitempty"`
	Name       string             `json:"name"`
	Compaction ServerGCCompaction `json:"compaction"`
	Receipts   ServerGCReceipts   `json:"receipts"`
	Rosters    ServerGCRosters    `json:"rosters"`
	Warnings   []string           `json:"warnings,omitempty"`
	Errors     []string           `json:"errors,omitempty"`
}

func (p ServerGCProject) HasWork() bool {
	return p.Compaction.Runs > 0 || p.Receipts.Files > 0 || p.Receipts.Settled > 0 || p.Rosters.Rosters > 0 || p.Rosters.Files > 0
}

type ServerGCCompaction struct {
	Runs  int            `json:"runs"`
	Files int            `json:"files"`
	Bytes int64          `json:"bytes"`
	Kept  []ServerGCKept `json:"kept,omitempty"`
}

type ServerGCReceipts struct {
	Files   int            `json:"files"`
	Bytes   int64          `json:"bytes"`
	Settled int            `json:"settled,omitempty"`
	Kept    []ServerGCKept `json:"kept,omitempty"`
}

type ServerGCRosters struct {
	Rosters int            `json:"rosters"`
	Files   int            `json:"files"`
	Bytes   int64          `json:"bytes"`
	Kept    []ServerGCKept `json:"kept,omitempty"`
}

type ServerGCKept struct {
	ID     string `json:"id"`
	Reason string `json:"reason"`
}

type ServerGCEvents struct {
	Pruned        int64          `json:"pruned"`
	PrunedThrough uint64         `json:"pruned_through_seq,omitzero"`
	Kept          []ServerGCKept `json:"kept,omitempty"`
}

type ServerGCLog struct {
	Path      string `json:"path"`
	Size      int64  `json:"size"`
	Bytes     int64  `json:"bytes"`
	Recovered int64  `json:"recovered,omitempty"`
	Kept      string `json:"kept,omitempty"`
}

func (r ServerGCReport) Incomplete() bool {
	if len(r.Errors) > 0 || (r.Log != nil && r.Log.Kept != "") || (r.Events != nil && len(r.Events.Kept) > 0) {
		return true
	}
	for _, p := range r.Projects {
		if len(p.Errors) > 0 || len(p.Compaction.Kept) > 0 || len(p.Receipts.Kept) > 0 || len(p.Rosters.Kept) > 0 {
			return true
		}
	}
	return false
}

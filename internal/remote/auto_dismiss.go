package remote

import (
	"os"
	"path/filepath"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/process"
)

func shouldAutoDismiss(task api.Task, clientID string) bool {
	claim := task.Claim
	execution := os.Getenv(EnvExecutionID)
	return task.State == "done" && (task.MoveReceipt == nil || !task.MoveReceipt.Replayed) &&
		task.SharedWorktreeID == "" && claim != nil && claim.Status == api.ClaimReleased &&
		claim.ClientID == clientID && execution != "" && claim.ExecutionID == execution &&
		os.Getenv(process.EnvAutoDismiss) == execution && os.Getenv(EnvCoordinatorExecutionID) == "" &&
		board.MetadataFrom(task.Text, board.FieldWindow) != ""
}

func startAutoDismiss(home string, task api.Task) error {
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	log, err := fs.OpenAppendFile(home, filepath.Join(home, "worker.log"))
	if err != nil {
		return err
	}
	defer log.Close()
	cmd := process.Command(executable, "dismiss", task.TaskID)
	cmd.Dir = ProjectDir(cwd)
	cmd.Env = process.DaemonEnvironment(EnvClientHome+"="+home, EnvExecutionID+"="+task.Claim.ExecutionID, process.EnvAutoDismiss+"=wait/"+task.Claim.ExecutionID)
	cmd.Stdout, cmd.Stderr = log.File, log.File
	process.Detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}

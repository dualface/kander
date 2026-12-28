package servicectl

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"path/filepath"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
)

const ListenRecordName = "server-listen.json"

type ListenRecord struct {
	Listen    string `json:"listen"`
	PID       int    `json:"pid"`
	Managed   bool   `json:"managed,omitempty"`
	MSIXOwner string `json:"msix_owner,omitempty"`
}

func ReadListenRecord(dataDir string) (ListenRecord, bool, error) {
	data, found, err := fs.ReadRegularFileIfExists(filepath.Dir(dataDir), filepath.Join(dataDir, ListenRecordName))
	if err != nil || !found {
		return ListenRecord{}, false, err
	}
	var record ListenRecord
	if json.Unmarshal(data, &record) != nil || record.Listen == "" {
		return ListenRecord{}, false, nil
	}
	return record, true, nil
}

func RecordedURL(dataDir string) (string, error) {
	record, found, err := ReadListenRecord(dataDir)
	if err != nil || !found {
		return "", err
	}
	target, err := ProbeURL(record.Listen)
	if err != nil || !Local(target) {
		return "", nil
	}
	return target, nil
}

var ErrNoServer = errors.New("no server answers")

func ServerFor(ctx context.Context, target, dataDir string) (api.ServerInfo, error) {
	if !Local(target) {
		return api.ServerInfo{}, errors.New(config.Text("gc.local_only", target))
	}
	info, err := Info(ctx, target)
	if client.IsUnreachable(err) && !TimedOut(err) {
		return api.ServerInfo{}, ErrNoServer
	}
	if err != nil {
		return api.ServerInfo{}, err
	}
	if !sameDirectory(info.DataDir, dataDir) {
		return api.ServerInfo{}, errors.New(config.Text("gc.data_mismatch", target, info.DataDir, dataDir))
	}
	return info, nil
}

func TimedOut(err error) bool {
	var timeout net.Error
	return errors.Is(err, context.DeadlineExceeded) || errors.As(err, &timeout) && timeout.Timeout()
}

func GC(ctx context.Context, info api.ServerInfo, req api.ServerGCRequest) (api.ServerGCReport, error) {
	token, err := adminToken(info.DataDir)
	if err != nil {
		return api.ServerGCReport{}, err
	}
	p, err := peer(info.URL)
	if err != nil {
		return api.ServerGCReport{}, err
	}
	report, err := p.ServerGC(ctx, token, req)
	if errors.Is(err, client.ErrGCUnsupported) {
		return report, errors.New(config.Text("gc.unsupported", info.URL))
	}
	return report, err
}

func CheckAdminToken(dataDir string) error {
	_, err := adminToken(dataDir)
	return err
}

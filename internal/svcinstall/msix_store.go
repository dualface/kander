package svcinstall

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/dualface/kander/v2/internal/fs"
)

const (
	msixServicesDirName = "msix-services"
	msixStoreFileName   = "services.json"
	msixStoreLockName   = "services.lock"
	msixStartupLogName  = "startup.log"
)

func msixControlFileName(kind Kind) string {
	return "control-" + string(kind) + ".json"
}

func msixSupervisorLockName(kind Kind) string {
	return "supervisor-" + string(kind) + ".lock"
}

func msixInstallLockName(kind Kind) string {
	return "install-" + string(kind) + ".lock"
}

func msixSupervisorStateFileName(kind Kind) string {
	return "supervisor-" + string(kind) + ".json"
}

func hasControlRune(s string) bool {
	return strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f })
}

func ValidateMSIXPackageFamilyName(pfn string) error {
	if len(pfn) < 3 || len(pfn) > 128 || pfn == "." || pfn == ".." {
		return &MSIXConfigError{Reason: fmt.Sprintf("invalid package family name %q", pfn)}
	}
	for i := range len(pfn) {
		c := pfn[i]
		valid := (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-'
		if !valid {
			return &MSIXConfigError{Reason: fmt.Sprintf("invalid package family name %q", pfn)}
		}
	}
	if strings.Contains(pfn, "..") {
		return &MSIXConfigError{Reason: fmt.Sprintf("invalid package family name %q", pfn)}
	}
	return nil
}

func isValidMSIXDirPath(p string) bool {
	if p == "" || hasControlRune(p) || !isAbs(p) {
		return false
	}
	if strings.HasSuffix(p, "/") || strings.HasSuffix(p, `\`) {
		return false
	}
	return true
}

func isValidMSIXFilePath(p string) bool {
	if !isValidMSIXDirPath(p) {
		return false
	}
	idx := strings.LastIndexAny(p, `/\`)
	if idx < 0 || idx+1 >= len(p) {
		return false
	}
	base := p[idx+1:]
	if base == "" || base == "." || base == ".." {
		return false
	}
	if len(base) == 2 && base[1] == ':' {
		return false
	}
	return true
}

func validateMSIXListen(listen string) error {
	if listen == "" || hasControlRune(listen) || strings.ContainsAny(listen, " \t") {
		return fmt.Errorf("invalid listen address %q", listen)
	}
	host, portText, err := net.SplitHostPort(listen)
	if err != nil {
		return fmt.Errorf("invalid listen address %q: %w", listen, err)
	}
	if host == "" {
		return fmt.Errorf("listen address %q must include a host", listen)
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return fmt.Errorf("invalid listen port in %q", listen)
	}
	return nil
}

func ValidateMSIXServerConfig(cfg MSIXServerConfig) error {
	if !isValidMSIXDirPath(cfg.DataDir) {
		return &MSIXConfigError{Reason: fmt.Sprintf("invalid server data_dir %q", cfg.DataDir)}
	}
	if err := validateMSIXListen(cfg.Listen); err != nil {
		return &MSIXConfigError{Reason: err.Error()}
	}
	ttl, err := time.ParseDuration(cfg.TTL)
	if err != nil || ttl <= 0 {
		return &MSIXConfigError{Reason: fmt.Sprintf("invalid server ttl %q", cfg.TTL)}
	}
	renew, err := time.ParseDuration(cfg.Renew)
	if err != nil || renew <= 0 || renew >= ttl {
		return &MSIXConfigError{Reason: fmt.Sprintf("invalid server renew %q for ttl %q", cfg.Renew, cfg.TTL)}
	}
	if cfg.ClientHome != "" && !isValidMSIXDirPath(cfg.ClientHome) {
		return &MSIXConfigError{Reason: fmt.Sprintf("invalid server client_home %q", cfg.ClientHome)}
	}
	if !isValidMSIXFilePath(cfg.LogPath) {
		return &MSIXConfigError{Reason: fmt.Sprintf("invalid server log_path %q", cfg.LogPath)}
	}
	return nil
}

func ValidateMSIXWorkerConfig(cfg MSIXWorkerConfig) error {
	if cfg.ClientHome != "" && !isValidMSIXDirPath(cfg.ClientHome) {
		return &MSIXConfigError{Reason: fmt.Sprintf("invalid worker client_home %q", cfg.ClientHome)}
	}
	if !isValidMSIXFilePath(cfg.LogPath) {
		return &MSIXConfigError{Reason: fmt.Sprintf("invalid worker log_path %q", cfg.LogPath)}
	}
	return nil
}

func ValidateMSIXServiceStore(store MSIXServiceStore, expectedPFN, expectedTaskID string) error {
	if store.Schema != MSIXStoreSchema {
		return &MSIXConfigError{Reason: fmt.Sprintf("unsupported schema version %d (expected %d)", store.Schema, MSIXStoreSchema)}
	}
	if err := ValidateMSIXPackageFamilyName(store.PackageFamilyName); err != nil {
		return err
	}
	if expectedPFN != "" && store.PackageFamilyName != expectedPFN {
		return &MSIXConfigError{Reason: fmt.Sprintf("package_family_name %q does not match current package %q", store.PackageFamilyName, expectedPFN)}
	}
	if expectedTaskID == "" {
		expectedTaskID = MSIXStartupTaskID
	}
	if store.TaskID != expectedTaskID {
		return &MSIXConfigError{Reason: fmt.Sprintf("task_id %q does not match expected %q", store.TaskID, expectedTaskID)}
	}
	if store.Roles.Server != nil {
		if err := ValidateMSIXServerConfig(*store.Roles.Server); err != nil {
			return err
		}
	}
	if store.Roles.Worker != nil {
		if err := ValidateMSIXWorkerConfig(*store.Roles.Worker); err != nil {
			return err
		}
	}
	return nil
}

func BuildMSIXRoleSpec(kind Kind, roles MSIXRoles, executable, defaultClientHome string) (Spec, bool, error) {
	if _, ok := ParseKind(string(kind)); !ok {
		return Spec{}, false, &MSIXConfigError{Reason: fmt.Sprintf("unknown service role %q", kind)}
	}
	if !isValidMSIXFilePath(executable) {
		return Spec{}, false, &MSIXConfigError{Reason: fmt.Sprintf("invalid current package executable %q", executable)}
	}
	switch kind {
	case KindServer:
		if roles.Server == nil {
			return Spec{}, false, nil
		}
		if err := ValidateMSIXServerConfig(*roles.Server); err != nil {
			return Spec{}, false, err
		}
		s := roles.Server
		return Spec{
			Kind:       KindServer,
			Executable: executable,
			Args:       []string{"server", "start", "--foreground", "--data", s.DataDir, "--listen", s.Listen, "--ttl", s.TTL, "--renew", s.Renew},
			ClientHome: s.ClientHome,
			WorkDir:    s.DataDir,
			LogPath:    s.LogPath,
		}, true, nil
	case KindWorker:
		if roles.Worker == nil {
			return Spec{}, false, nil
		}
		if err := ValidateMSIXWorkerConfig(*roles.Worker); err != nil {
			return Spec{}, false, err
		}
		w := roles.Worker
		workDir := cmp.Or(w.ClientHome, defaultClientHome)
		if !isValidMSIXDirPath(workDir) {
			return Spec{}, false, &MSIXConfigError{Reason: fmt.Sprintf("invalid worker client_home %q", workDir)}
		}
		return Spec{
			Kind:       KindWorker,
			Executable: executable,
			Args:       []string{"worker"},
			ClientHome: w.ClientHome,
			WorkDir:    workDir,
			LogPath:    w.LogPath,
		}, true, nil
	default:
		return Spec{}, false, &MSIXConfigError{Reason: fmt.Sprintf("unknown service role %q", kind)}
	}
}

func decodeStrictJSON[T any](path string, data []byte) (T, error) {
	var zero T
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return zero, &MSIXConfigError{Path: path, Reason: "empty configuration file"}
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	var out T
	if err := dec.Decode(&out); err != nil {
		return zero, &MSIXConfigError{Path: path, Reason: "malformed or disallowed configuration field", Err: err}
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return zero, &MSIXConfigError{Path: path, Reason: "unexpected trailing content"}
	}
	return out, nil
}

func ensureMSIXStateDir(rootDir, pfn string) (string, error) {
	if err := ValidateMSIXPackageFamilyName(pfn); err != nil {
		return "", err
	}
	parent := filepath.Dir(rootDir)
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return "", err
	}
	if err := fs.EnsurePrivateDirectory(parent, rootDir, true); err != nil {
		return "", err
	}
	dir := filepath.Join(rootDir, pfn)
	if err := fs.EnsurePrivateDirectory(rootDir, dir, true); err != nil {
		return "", err
	}
	return dir, nil
}

func readMSIXStoreFile(dir, expectedPFN, expectedTaskID string) (MSIXServiceStore, bool, error) {
	path := filepath.Join(dir, msixStoreFileName)
	data, found, err := fs.ReadRegularFileIfExists(dir, path)
	if err != nil {
		return MSIXServiceStore{}, false, &MSIXConfigError{Path: path, Reason: "cannot read configuration", Err: err}
	}
	if !found {
		return MSIXServiceStore{}, false, nil
	}
	store, err := decodeStrictJSON[MSIXServiceStore](path, data)
	if err != nil {
		return MSIXServiceStore{}, true, err
	}
	if err := ValidateMSIXServiceStore(store, expectedPFN, expectedTaskID); err != nil {
		var cfgErr *MSIXConfigError
		if errors.As(err, &cfgErr) && cfgErr.Path == "" {
			cfgErr.Path = path
		}
		return MSIXServiceStore{}, true, err
	}
	return store, true, nil
}

func writeMSIXJSON(writeFn func(root, path, text string, replace bool) error, dir, name string, value any) error {
	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	raw = append(raw, '\n')
	if writeFn == nil {
		writeFn = fs.WriteTextAtomicPrivate
	}
	return writeFn(dir, filepath.Join(dir, name), string(raw), true)
}

func readMSIXControlFile(dir, expectedPFN string, kind Kind) (MSIXRoleControl, bool, error) {
	path := filepath.Join(dir, msixControlFileName(kind))
	data, found, err := fs.ReadRegularFileIfExists(dir, path)
	if err != nil {
		return MSIXRoleControl{}, false, err
	}
	if !found {
		return MSIXRoleControl{}, false, nil
	}
	ctrl, err := decodeStrictJSON[MSIXRoleControl](path, data)
	if err != nil {
		return MSIXRoleControl{}, true, err
	}
	if ctrl.Schema != MSIXControlSchema || ctrl.PackageFamilyName != expectedPFN || ctrl.Kind != kind {
		return MSIXRoleControl{}, true, &MSIXConfigError{Path: path, Reason: "control record metadata mismatch"}
	}
	return ctrl, true, nil
}

func readMSIXSupervisorStateFile(dir, expectedPFN string, kind Kind) (MSIXSupervisorState, bool, error) {
	path := filepath.Join(dir, msixSupervisorStateFileName(kind))
	data, found, err := fs.ReadRegularFileIfExists(dir, path)
	if err != nil {
		return MSIXSupervisorState{}, false, err
	}
	if !found {
		return MSIXSupervisorState{}, false, nil
	}
	state, err := decodeStrictJSON[MSIXSupervisorState](path, data)
	if err != nil {
		return MSIXSupervisorState{}, true, err
	}
	if state.Schema != MSIXSupervisorStateSchema || state.PackageFamilyName != expectedPFN || state.Kind != kind {
		return MSIXSupervisorState{}, true, &MSIXConfigError{Path: path, Reason: "supervisor state metadata mismatch"}
	}
	return state, true, nil
}

func sameServerConfig(a, b *MSIXServerConfig) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func sameWorkerConfig(a, b *MSIXWorkerConfig) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func probeMSIXLockHeld(dir, lockName string) (bool, error) {
	if _, err := os.Stat(dir); os.IsNotExist(err) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	file, err := fs.OpenExistingLockFile(dir, filepath.Join(dir, lockName))
	if err != nil || file == nil {
		return false, err
	}
	defer file.Close()
	lock, locked, err := fs.TryLockExclusive(file)
	if err != nil {
		return false, err
	}
	if !locked {
		return true, nil
	}
	return false, lock.Unlock()
}

func appendMSIXStartupLog(dir string, now time.Time, event string, fields map[string]any) {
	entry := map[string]any{
		"time":  now.UTC().Format(time.RFC3339Nano),
		"event": event,
	}
	for k, v := range fields {
		entry[k] = v
	}
	line, err := json.Marshal(entry)
	if err != nil {
		return
	}
	line = append(line, '\n')
	logFile, err := fs.OpenAppendFile(dir, filepath.Join(dir, msixStartupLogName))
	if err != nil {
		return
	}
	defer logFile.Close()
	_, _ = logFile.Write(line)
}

package web

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/dualface/kander/v2/internal/agentcmd"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
)

const (
	agentSourceEmbedded        = "embedded"
	agentSourceGlobal          = "global"
	agentSourceGlobalOverrides = "global-overrides-embedded"
	agentInvalidNameMessage    = "agent name must match ^[a-z][a-z0-9_-]{0,63}$ and must not be a reserved device name"
)

var agentWriteMu sync.Mutex

type agentsBackend interface {
	ListAgents() (agentListResponse, error)
	GetAgent(name string, builtin bool) (agentDetailResponse, error)
	PutAgent(name string, raw []byte) (agentPutResponse, error)
	DeleteAgent(name string) (agentDeleteResponse, error)
	CheckAgent(name string, probeDiscovery bool) (agentcmd.CheckResult, error)
}

type agentSummary struct {
	Name           string `json:"name"`
	DisplayName    string `json:"display_name"`
	Source         string `json:"source"`
	Builtin        bool   `json:"builtin"`
	Overridden     bool   `json:"overridden"`
	Path           string `json:"path"`
	Executable     string `json:"executable"`
	SessionMode    string `json:"session_mode"`
	SupportsReview bool   `json:"supports_review"`
	SupportsEffort bool   `json:"supports_effort"`
	HasRules       bool   `json:"has_rules"`
}

type agentInvalidFile struct {
	Name  string `json:"name"`
	Path  string `json:"path"`
	Error string `json:"error"`
}

type agentListResponse struct {
	UserDir string             `json:"user_dir"`
	Agents  []agentSummary     `json:"agents"`
	Invalid []agentInvalidFile `json:"invalid"`
}

type agentDetailResponse struct {
	Name       string          `json:"name"`
	Source     string          `json:"source"`
	Builtin    bool            `json:"builtin"`
	Overridden bool            `json:"overridden"`
	Path       string          `json:"path"`
	Raw        string          `json:"raw"`
	Definition json.RawMessage `json:"definition"`
}

type agentPutResponse struct {
	Created bool `json:"created"`
	agentDetailResponse
}

type agentDeleteResponse struct {
	Name            string `json:"name"`
	Deleted         bool   `json:"deleted"`
	RestoredBuiltin bool   `json:"restored_builtin"`
}

type agentValidationError struct {
	issues []config.AgentDefinitionIssue
}

func (e *agentValidationError) Error() string { return "agent definition is invalid" }

func init() { registerRoutes(registerAgents) }

func registerAgents(s *server, mux *http.ServeMux) {
	mux.HandleFunc("GET /api/agents", s.guarded(s.handleAgentsList))
	mux.HandleFunc("GET /api/agents/{name}", s.guarded(s.handleAgentGet))
	mux.HandleFunc("PUT /api/agents/{name}", s.guarded(s.handleAgentPut))
	mux.HandleFunc("DELETE /api/agents/{name}", s.guarded(s.handleAgentDelete))
	mux.HandleFunc("POST /api/agents/{name}/check", s.guarded(s.handleAgentCheck))
}

func (s *server) agentsBackend() (agentsBackend, error) {
	backend, ok := s.backend.(agentsBackend)
	if !ok {
		return nil, newStatusError(http.StatusNotImplemented, "not_available", "agent management is not available")
	}
	return backend, nil
}

func writeAgentError(w http.ResponseWriter, err error) {
	var validation *agentValidationError
	if errors.As(err, &validation) {
		issues := validation.issues
		if issues == nil {
			issues = []config.AgentDefinitionIssue{}
		}
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"error": map[string]any{
				"code":    "invalid_definition",
				"message": validation.Error(),
				"errors":  issues,
			},
		})
		return
	}
	if errors.Is(err, fs.ErrUnsafe) {
		writeJSONError(w, http.StatusConflict, "unsafe_path", "refusing to read or write through a symbolic link or non-regular file")
		return
	}
	writeError(w, err)
}

func agentPathName(r *http.Request) (string, error) {
	name := r.PathValue("name")
	if !config.SafeAgentFileName(name) {
		return "", newStatusError(http.StatusBadRequest, "invalid_name", agentInvalidNameMessage)
	}
	return name, nil
}

func parseBoolQuery(r *http.Request, key string) (bool, error) {
	raw := strings.TrimSpace(r.URL.Query().Get(key))
	if raw == "" {
		return false, nil
	}
	value, err := strconv.ParseBool(raw)
	if err != nil {
		return false, newStatusError(http.StatusBadRequest, "invalid_request", key+" must be a boolean")
	}
	return value, nil
}

func (s *server) handleAgentsList(w http.ResponseWriter, _ *http.Request) {
	backend, err := s.agentsBackend()
	if err != nil {
		writeAgentError(w, err)
		return
	}
	out, err := backend.ListAgents()
	if err != nil {
		writeAgentError(w, err)
		return
	}
	if out.Agents == nil {
		out.Agents = []agentSummary{}
	}
	if out.Invalid == nil {
		out.Invalid = []agentInvalidFile{}
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) handleAgentGet(w http.ResponseWriter, r *http.Request) {
	name, err := agentPathName(r)
	if err != nil {
		writeAgentError(w, err)
		return
	}
	builtin, err := parseBoolQuery(r, "builtin")
	if err != nil {
		writeAgentError(w, err)
		return
	}
	backend, err := s.agentsBackend()
	if err != nil {
		writeAgentError(w, err)
		return
	}
	out, err := backend.GetAgent(name, builtin)
	if err != nil {
		writeAgentError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) handleAgentPut(w http.ResponseWriter, r *http.Request) {
	name, err := agentPathName(r)
	if err != nil {
		writeAgentError(w, err)
		return
	}
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeJSONError(w, http.StatusRequestEntityTooLarge, "request_too_large", "definition is larger than 1 MiB")
			return
		}
		writeAgentError(w, newStatusError(http.StatusBadRequest, "invalid_request", err.Error()))
		return
	}
	backend, err := s.agentsBackend()
	if err != nil {
		writeAgentError(w, err)
		return
	}
	out, err := backend.PutAgent(name, raw)
	if err != nil {
		writeAgentError(w, err)
		return
	}
	status := http.StatusOK
	if out.Created {
		status = http.StatusCreated
	}
	writeJSON(w, status, out)
}

func (s *server) handleAgentDelete(w http.ResponseWriter, r *http.Request) {
	name, err := agentPathName(r)
	if err != nil {
		writeAgentError(w, err)
		return
	}
	backend, err := s.agentsBackend()
	if err != nil {
		writeAgentError(w, err)
		return
	}
	out, err := backend.DeleteAgent(name)
	if err != nil {
		writeAgentError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *server) handleAgentCheck(w http.ResponseWriter, r *http.Request) {
	name, err := agentPathName(r)
	if err != nil {
		writeAgentError(w, err)
		return
	}
	probeDiscovery, err := parseBoolQuery(r, "probe_discovery")
	if err != nil {
		writeAgentError(w, err)
		return
	}
	backend, err := s.agentsBackend()
	if err != nil {
		writeAgentError(w, err)
		return
	}
	result, err := backend.CheckAgent(name, probeDiscovery)
	if err != nil {
		writeAgentError(w, err)
		return
	}
	if result.Steps == nil {
		result.Steps = []agentcmd.CheckStep{}
	}
	writeJSON(w, http.StatusOK, result)
}

type agentStore struct {
	userDir func() (root, dir string, err error)
	check   func(name string, probeDiscovery bool) (agentcmd.CheckResult, error)
}

func newAgentStore() *agentStore {
	return &agentStore{
		userDir: config.UserAgentDefinitionDir,
		check:   agentcmd.Check,
	}
}

func (a *agentStore) resolveUserDir() (string, string, error) {
	if a.userDir != nil {
		return a.userDir()
	}
	return config.UserAgentDefinitionDir()
}

func (a *agentStore) ListAgents() (agentListResponse, error) {
	_, dir, _ := a.resolveUserDir()
	names := config.AgentNames()
	agents := make([]agentSummary, 0, len(names))
	for _, name := range names {
		def, source, defPath, ok := config.LookupAgentEntry(name)
		if !ok {
			continue
		}
		builtin := config.IsBuiltinAgent(name)
		overridden := builtin && source == config.AgentSourceGlobal
		effectiveSource := agentSourceFor(source, builtin)
		agents = append(agents, agentSummary{
			Name:           def.Name,
			DisplayName:    cmp.Or(def.DisplayName, def.Name),
			Source:         effectiveSource,
			Builtin:        builtin,
			Overridden:     overridden,
			Path:           defPath,
			Executable:     def.Path,
			SessionMode:    def.Session.Mode,
			SupportsReview: def.Args.Review != nil && def.Review != nil,
			SupportsEffort: config.AgentSupportsEffort(name),
			HasRules:       def.Rules != nil && def.Rules.Project != "",
		})
	}
	reports := config.AgentDefinitionReports()
	invalid := make([]agentInvalidFile, 0)
	for _, rep := range reports {
		if rep.Err == nil {
			continue
		}
		invalid = append(invalid, agentInvalidFile{
			Name:  rep.Name,
			Path:  rep.Path,
			Error: rep.Err.Error(),
		})
	}
	return agentListResponse{
		UserDir: dir,
		Agents:  agents,
		Invalid: invalid,
	}, nil
}

func (a *agentStore) GetAgent(name string, builtin bool) (agentDetailResponse, error) {
	if builtin {
		data, ok := config.EmbeddedAgentJSON(name)
		if !ok {
			return agentDetailResponse{}, newStatusError(http.StatusNotFound, "not_found", "built-in agent not found")
		}
		_, defPath, _ := config.LookupBuiltinAgent(name)
		_, activeSource, _, activeOK := config.LookupAgentEntry(name)
		return agentDetailResponse{
			Name:       name,
			Source:     agentSourceEmbedded,
			Builtin:    true,
			Overridden: activeOK && activeSource == config.AgentSourceGlobal,
			Path:       defPath,
			Raw:        string(data),
			Definition: json.RawMessage(bytes.Clone(data)),
		}, nil
	}
	_, source, defPath, ok := config.LookupAgentEntry(name)
	if !ok {
		return agentDetailResponse{}, newStatusError(http.StatusNotFound, "not_found", "agent not found")
	}
	isBuiltin := config.IsBuiltinAgent(name)
	if source == config.AgentSourceEmbedded {
		data, ok := config.EmbeddedAgentJSON(name)
		if !ok {
			return agentDetailResponse{}, newStatusError(http.StatusNotFound, "not_found", "agent not found")
		}
		return agentDetailResponse{
			Name:       name,
			Source:     agentSourceEmbedded,
			Builtin:    true,
			Overridden: false,
			Path:       defPath,
			Raw:        string(data),
			Definition: json.RawMessage(bytes.Clone(data)),
		}, nil
	}
	root, _, err := a.resolveUserDir()
	if err != nil {
		return agentDetailResponse{}, err
	}
	data, err := fs.ReadRegularFile(root, defPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return agentDetailResponse{}, newStatusError(http.StatusNotFound, "not_found", "agent not found")
		}
		return agentDetailResponse{}, err
	}
	return agentDetailResponse{
		Name:       name,
		Source:     agentSourceFor(source, isBuiltin),
		Builtin:    isBuiltin,
		Overridden: isBuiltin,
		Path:       defPath,
		Raw:        string(data),
		Definition: json.RawMessage(bytes.Clone(data)),
	}, nil
}

func (a *agentStore) PutAgent(name string, raw []byte) (agentPutResponse, error) {
	root, dir, err := a.resolveUserDir()
	if err != nil {
		return agentPutResponse{}, err
	}
	defDir := filepath.Clean(dir)
	if abs, absErr := filepath.Abs(dir); absErr == nil {
		defDir = filepath.Clean(abs)
	}
	if _, issues := config.ValidateAgentDefinitionFile(name, defDir, raw); len(issues) > 0 {
		return agentPutResponse{}, &agentValidationError{issues: issues}
	}
	var formatted bytes.Buffer
	if err := json.Indent(&formatted, bytes.TrimSpace(raw), "", "  "); err != nil {
		return agentPutResponse{}, &agentValidationError{issues: []config.AgentDefinitionIssue{{Message: "definition is not valid JSON for Schema v2", Detail: err.Error()}}}
	}
	formatted.WriteByte('\n')

	agentWriteMu.Lock()
	defer agentWriteMu.Unlock()

	existed, err := ensureAgentWritable(root, dir, name)
	if err != nil {
		return agentPutResponse{}, err
	}
	if _, statErr := os.Lstat(dir); os.IsNotExist(statErr) {
		if err := fs.EnsureInheritedDirectoryPath(dir); err != nil {
			return agentPutResponse{}, err
		}
	}
	target := filepath.Join(dir, name+".json")
	if err := fs.WriteTextAtomic(root, target, formatted.String(), true); err != nil {
		return agentPutResponse{}, err
	}
	config.ReloadAgentDefinitions()
	detail, err := a.GetAgent(name, false)
	if err != nil {
		return agentPutResponse{}, err
	}
	return agentPutResponse{Created: !existed, agentDetailResponse: detail}, nil
}

func (a *agentStore) DeleteAgent(name string) (agentDeleteResponse, error) {
	root, dir, err := a.resolveUserDir()
	if err != nil {
		return agentDeleteResponse{}, err
	}
	agentWriteMu.Lock()
	defer agentWriteMu.Unlock()

	existed, err := ensureAgentWritable(root, dir, name)
	if err != nil {
		return agentDeleteResponse{}, err
	}
	if !existed {
		if config.IsBuiltinAgent(name) {
			return agentDeleteResponse{}, newStatusError(http.StatusForbidden, "builtin_readonly", "built-in agent definitions cannot be deleted")
		}
		return agentDeleteResponse{}, newStatusError(http.StatusNotFound, "not_found", "agent not found")
	}
	target := filepath.Join(dir, name+".json")
	removed, err := fs.RemoveRegularFileIfExists(root, target)
	if err != nil {
		return agentDeleteResponse{}, err
	}
	if !removed {
		if config.IsBuiltinAgent(name) {
			return agentDeleteResponse{}, newStatusError(http.StatusForbidden, "builtin_readonly", "built-in agent definitions cannot be deleted")
		}
		return agentDeleteResponse{}, newStatusError(http.StatusNotFound, "not_found", "agent not found")
	}
	config.ReloadAgentDefinitions()
	return agentDeleteResponse{
		Name:            name,
		Deleted:         true,
		RestoredBuiltin: config.IsBuiltinAgent(name),
	}, nil
}

func (a *agentStore) CheckAgent(name string, probeDiscovery bool) (agentcmd.CheckResult, error) {
	checkFn := a.check
	if checkFn == nil {
		checkFn = agentcmd.Check
	}
	result, err := checkFn(name, probeDiscovery)
	if err != nil {
		var refusal *agentcmd.CheckRefusal
		if errors.As(err, &refusal) {
			switch refusal.Code {
			case agentcmd.CheckRefusalUnknownAgent:
				return agentcmd.CheckResult{}, newStatusError(http.StatusNotFound, "not_found", "agent not found")
			case agentcmd.CheckRefusalOverrideInvalid:
				return agentcmd.CheckResult{}, newStatusError(http.StatusConflict, "override_invalid", "user override definition is invalid")
			}
		}
		return agentcmd.CheckResult{}, err
	}
	return result, nil
}

func agentSourceFor(source string, builtin bool) string {
	if source == config.AgentSourceGlobal {
		if builtin {
			return agentSourceGlobalOverrides
		}
		return agentSourceGlobal
	}
	return agentSourceEmbedded
}

func ensureAgentWritable(root, dir, name string) (bool, error) {
	if info, err := os.Lstat(root); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return false, newStatusError(http.StatusConflict, "unsafe_path", "the agent data directory is a symbolic link; refusing to touch it")
	}
	if info, err := os.Lstat(dir); err == nil {
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return false, newStatusError(http.StatusConflict, "unsafe_path", "the agents directory is a symbolic link or not a directory; refusing to touch it")
		}
	} else if !os.IsNotExist(err) {
		return false, err
	}
	target := filepath.Join(dir, name+".json")
	info, err := os.Lstat(target)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return false, newStatusError(http.StatusConflict, "unsafe_path", "the agent definition file is a symbolic link or not a regular file; refusing to touch it")
	}
	return true, nil
}

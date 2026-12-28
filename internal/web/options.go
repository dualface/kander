package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"sync"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/menu"
)

type optionsBackend interface {
	OpenOptionsSession() (*menu.Session, error)
	OptionsPolicy(ctx context.Context) (config.PolicySnapshot, error)
	WriteOptionsPolicy(ctx context.Context, expected uint64, values json.RawMessage) (config.PolicySnapshot, error)
}

var optionsWriteMu sync.Mutex

func init() { registerRoutes(registerOptions) }

func registerOptions(s *server, mux *http.ServeMux) {
	mux.HandleFunc("GET /api/options", s.guarded(s.handleOptionsGet))
	mux.HandleFunc("PUT /api/options", s.guarded(s.handleOptionsPut))
	mux.HandleFunc("POST /api/options/reset-project", s.guarded(s.handleOptionsReset))
}

func (s *server) optionsBackend() (optionsBackend, error) {
	backend, ok := s.backend.(optionsBackend)
	if !ok {
		return nil, newStatusError(http.StatusNotImplemented, "not_available", "options are not available")
	}
	return backend, nil
}

func (s *server) optionsScope(ctx context.Context, scope, project string) error {
	switch scope {
	case optionScopeGlobal:
		return nil
	case optionScopeProject:
		if project == "" {
			return newStatusError(http.StatusBadRequest, "invalid_request", "project is required for scope project")
		}
		return s.requireActiveProject(ctx, project)
	}
	return newStatusError(http.StatusBadRequest, "invalid_request", "scope must be global or project")
}

type optionsOpened struct {
	session  *menu.Session
	snapshot config.PolicySnapshot
	builder  optionBuilder
}

func (s *server) openOptions(ctx context.Context, backend optionsBackend, scope string) (*optionsOpened, error) {
	session, err := backend.OpenOptionsSession()
	if err != nil {
		return nil, err
	}
	var snapshot config.PolicySnapshot
	if scope == optionScopeProject {
		snapshot, err = backend.OptionsPolicy(ctx)
		if err != nil {
			return nil, err
		}
		session.AttachPolicy(snapshot)
		if err := session.SetTarget(config.TargetOverlay); err != nil {
			return nil, err
		}
	}
	return &optionsOpened{session: session, snapshot: snapshot, builder: newOptionBuilder(session, scope)}, nil
}

func (o *optionsOpened) catalog(scope, project string) optionsCatalog {
	return o.builder.catalog(scope, project, o.snapshot)
}

func (s *server) handleOptionsGet(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	scope, project := query.Get("scope"), query.Get("project")
	backend, err := s.optionsBackend()
	if err == nil {
		err = s.optionsScope(r.Context(), scope, project)
	}
	if err != nil {
		writeError(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), readTimeout)
	defer cancel()
	opened, err := s.openOptions(ctx, backend, scope)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, opened.catalog(scope, s.backend.Project().Name))
}

type optionsPutRequest struct {
	Scope                  string         `json:"scope"`
	Project                string         `json:"project"`
	ExpectedPolicyRevision *uint64        `json:"expected_policy_revision"`
	Changes                []optionChange `json:"changes"`
}

type optionsWriteResponse struct {
	optionsCatalog
	SavedFiles    []string `json:"saved_files"`
	PolicyWritten bool     `json:"policy_written"`
}

type optionsPartialSaveError struct {
	status         int
	code           string
	message        string
	policyWritten  bool
	policyRevision uint64
	policyValues   map[string]any
}

func (e *optionsPartialSaveError) Error() string { return e.message }

func writeOptionsError(w http.ResponseWriter, err error) {
	var partial *optionsPartialSaveError
	if errors.As(err, &partial) {
		writeJSON(w, partial.status, map[string]any{
			"error": map[string]any{
				"code":            partial.code,
				"message":         partial.message,
				"policy_written":  partial.policyWritten,
				"policy_revision": partial.policyRevision,
				"policy_values":   partial.policyValues,
			},
		})
		return
	}
	writeError(w, err)
}

func (s *server) handleOptionsPut(w http.ResponseWriter, r *http.Request) {
	var request optionsPutRequest
	backend, err := s.optionsBackend()
	if err == nil {
		err = decodeBody(r, &request)
	}
	if err == nil {
		err = validateOptionChanges(request.Changes)
	}
	if err == nil {
		err = s.optionsScope(r.Context(), request.Scope, request.Project)
	}
	if err != nil {
		writeError(w, err)
		return
	}
	optionsWriteMu.Lock()
	defer optionsWriteMu.Unlock()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), writeTimeout)
	defer cancel()
	response, err := s.applyOptions(ctx, backend, request)
	if err != nil {
		writeOptionsError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, response)
}

func validateOptionChanges(changes []optionChange) error {
	if len(changes) == 0 {
		return newStatusError(http.StatusBadRequest, "invalid_request", "changes must not be empty")
	}
	if len(changes) > optionMaxChanges {
		return newStatusError(http.StatusBadRequest, "invalid_request", "too many changes")
	}
	seen := make(map[string]struct{}, len(changes))
	for _, change := range changes {
		if change.ID == "" {
			return newStatusError(http.StatusBadRequest, "invalid_request", "change id is required")
		}
		if _, dup := seen[change.ID]; dup {
			return newStatusError(http.StatusBadRequest, "invalid_request", "duplicate change id "+change.ID)
		}
		seen[change.ID] = struct{}{}
	}
	return nil
}

func policyConflict() error {
	return newStatusError(http.StatusConflict, "policy_revision_conflict", "the project policy changed on the server; reload the options and apply the changes again")
}

func (s *server) applyOptions(ctx context.Context, backend optionsBackend, request optionsPutRequest) (optionsWriteResponse, error) {
	opened, err := s.openOptions(ctx, backend, request.Scope)
	if err != nil {
		return optionsWriteResponse{}, err
	}
	session := opened.session
	for _, change := range request.Changes {
		field, ok := opened.builder.resolve(change.ID)
		if !ok {
			return optionsWriteResponse{}, newStatusError(http.StatusBadRequest, "unknown_option", "unknown option "+change.ID)
		}
		value, err := field.parse(change.Value)
		if err != nil {
			return optionsWriteResponse{}, err
		}
		if field.PolicyBacked {
			if request.ExpectedPolicyRevision == nil {
				return optionsWriteResponse{}, newStatusError(http.StatusBadRequest, "invalid_request", "expected_policy_revision is required when changing policy-backed options")
			}
			if *request.ExpectedPolicyRevision != session.PolicyRevision() {
				return optionsWriteResponse{}, policyConflict()
			}
		}
		if err := field.write(value); err != nil {
			return optionsWriteResponse{}, optionInvalidValue(change.ID, err.Error())
		}
	}
	var (
		policyExpected uint64
		policyValues   json.RawMessage
		policyDirty    = session.PolicyDirty()
	)
	if policyDirty {
		policyExpected, policyValues, err = session.PolicyWrite()
		if err != nil {
			return optionsWriteResponse{}, newStatusError(http.StatusBadRequest, "invalid_value", "the policy values cannot be written: "+err.Error())
		}
	}
	response := optionsWriteResponse{SavedFiles: []string{}}
	if policyDirty {
		written, err := backend.WriteOptionsPolicy(ctx, policyExpected, policyValues)
		if api.IsCode(err, api.CodePolicyRevisionConflict) {
			return optionsWriteResponse{}, policyConflict()
		}
		if err != nil {
			return optionsWriteResponse{}, err
		}
		session.AcceptPolicyWrite(written)
		opened.snapshot = written
		response.PolicyWritten = true
	}
	if err := saveOptionFiles(session, &response); err != nil {
		if response.PolicyWritten {
			status, code, message := classify(err)
			refreshed := opened.catalog(request.Scope, s.backend.Project().Name)
			appliedPolicy := map[string]any{}
			for _, section := range refreshed.Sections {
				for _, field := range section.Fields {
					if field.PolicyBacked {
						appliedPolicy[field.ID] = field.Value
					}
				}
			}
			return optionsWriteResponse{}, &optionsPartialSaveError{
				status:         status,
				code:           code,
				message:        "server project policy was saved, but saving local option files failed: " + message,
				policyWritten:  true,
				policyRevision: refreshed.PolicyRevision,
				policyValues:   appliedPolicy,
			}
		}
		return optionsWriteResponse{}, err
	}
	response.optionsCatalog = opened.catalog(request.Scope, s.backend.Project().Name)
	return response, nil
}

func saveOptionFiles(session *menu.Session, response *optionsWriteResponse) error {
	if !session.ScopeDirty && !session.OverlayDirty {
		return nil
	}
	if session.ScopeDirty {
		response.SavedFiles = append(response.SavedFiles, optionScopeGlobal)
	}
	if session.OverlayDirty {
		response.SavedFiles = append(response.SavedFiles, optionScopeProject)
	}
	_, err := session.SaveAllDirty()
	return mapOptionSaveError(err)
}

func mapOptionSaveError(err error) error {
	switch {
	case err == nil:
		return nil
	case err.Error() == config.Text("config.configuration_changed_while_editing"):
		return newStatusError(http.StatusConflict, "config_changed", err.Error())
	case config.IsError(err):
		return newStatusError(http.StatusBadRequest, "invalid_value", err.Error())
	}
	return err
}

type optionsResetRequest struct {
	Project string `json:"project"`
	Section string `json:"section"`
}

func (s *server) handleOptionsReset(w http.ResponseWriter, r *http.Request) {
	var request optionsResetRequest
	backend, err := s.optionsBackend()
	if err == nil {
		err = decodeBody(r, &request)
	}
	if err == nil && request.Section != "" && !slices.Contains(optionsSectionOrder, request.Section) {
		err = newStatusError(http.StatusBadRequest, "invalid_request", "unknown section "+request.Section)
	}
	if err == nil {
		err = s.optionsScope(r.Context(), optionScopeProject, request.Project)
	}
	if err != nil {
		writeError(w, err)
		return
	}
	optionsWriteMu.Lock()
	defer optionsWriteMu.Unlock()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), writeTimeout)
	defer cancel()
	response, err := s.resetOptions(ctx, backend, request)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *server) resetOptions(ctx context.Context, backend optionsBackend, request optionsResetRequest) (optionsWriteResponse, error) {
	opened, err := s.openOptions(ctx, backend, optionScopeProject)
	if err != nil {
		return optionsWriteResponse{}, err
	}
	session := opened.session
	sections := optionsSectionOrder
	if request.Section != "" {
		sections = []string{request.Section}
	}
	response := optionsWriteResponse{SavedFiles: []string{}}
	if session.OverlayLocation.Exists {
		for _, section := range sections {
			if err := session.RestoreSection(section); err != nil {
				return optionsWriteResponse{}, mapOptionSaveError(err)
			}
		}
		if session.OverlayDirty {
			response.SavedFiles = append(response.SavedFiles, optionScopeProject)
			if _, err := session.SaveAllDirty(); err != nil {
				return optionsWriteResponse{}, mapOptionSaveError(err)
			}
		}
	}
	response.optionsCatalog = opened.catalog(optionScopeProject, s.backend.Project().Name)
	return response, nil
}

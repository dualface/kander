package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
)

type errorBody struct {
	Error errorDetail `json:"error"`
}

type errorDetail struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type statusError struct {
	status  int
	code    string
	message string
}

func (e *statusError) Error() string { return e.message }

func newStatusError(status int, code, message string) error {
	return &statusError{status: status, code: code, message: message}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	data, err := json.Marshal(value)
	if err != nil {
		writeJSONError(w, http.StatusInternalServerError, "internal", err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(append(data, '\n'))
}

func writeJSONError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, errorBody{Error: errorDetail{Code: code, Message: message}})
}

func writeError(w http.ResponseWriter, err error) {
	status, code, message := classify(err)
	writeJSONError(w, status, code, message)
}

func classify(err error) (int, string, string) {
	var local *statusError
	if errors.As(err, &local) {
		return local.status, local.code, local.message
	}
	var remote *api.Error
	if errors.As(err, &remote) {
		status := remote.Status
		switch remote.Code {
		case api.CodeNotFound:
			status = http.StatusNotFound
		case api.CodeRevisionConflict, api.CodeConfirmationRequired, api.CodeHeldByOther, api.CodeLeaseActive, api.CodeBoardRejected:
			status = http.StatusConflict
		case api.CodeInvalidRequest:
			status = http.StatusBadRequest
		case api.CodeForbidden:
			status = http.StatusForbidden
		}
		if status < 400 {
			status = http.StatusBadGateway
		}
		return status, remote.Code, remote.Message
	}
	if errors.Is(err, context.Canceled) {
		return http.StatusRequestTimeout, "canceled", err.Error()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return http.StatusGatewayTimeout, "timeout", err.Error()
	}
	if client.IsUnreachable(err) {
		return http.StatusBadGateway, "unreachable", err.Error()
	}
	code, message := command.Describe(err)
	if code == "" {
		code = "internal"
	}
	if message == "" {
		message = err.Error()
	}
	return http.StatusInternalServerError, code, message
}

func decodeBody(r *http.Request, into any) error {
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(into); err != nil {
		return newStatusError(http.StatusBadRequest, "invalid_request", err.Error())
	}
	return nil
}

package web

import (
	"net/http"

	"github.com/dualface/kander/v2/internal/menu"
)

type StartOption struct {
	Value string `json:"value"`
	Label string `json:"label"`
}

type StartOptionsResponse struct {
	Agents    []StartOption `json:"agents"`
	Launchers []StartOption `json:"launchers"`
}

func (s *server) handleStartOptions(w http.ResponseWriter, _ *http.Request) {
	backend, err := s.optionsBackend()
	if err != nil {
		writeError(w, err)
		return
	}
	session, err := backend.OpenOptionsSession()
	if err != nil {
		writeError(w, err)
		return
	}
	agents := []StartOption{}
	for _, item := range session.ExecutionChoicesFor("") {
		if item.Value == "" {
			continue
		}
		agents = append(agents, StartOption{Value: item.Value, Label: item.Label})
	}
	launchers := []StartOption{}
	for _, item := range session.LauncherChoices() {
		if item.Value == "" || item.Value == menu.LauncherInstallValue {
			continue
		}
		if item.Value != "auto" && !s.backend.ContainerLauncher(item.Value) {
			continue
		}
		launchers = append(launchers, StartOption{Value: item.Value, Label: item.Label})
	}
	writeJSON(w, http.StatusOK, StartOptionsResponse{Agents: agents, Launchers: launchers})
}

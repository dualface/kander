package web

import "github.com/dualface/kander/v2/internal/agentcmd"

var defaultAgents = newAgentStore()

func (b *sessionBackend) ListAgents() (agentListResponse, error) {
	return defaultAgents.ListAgents()
}

func (b *sessionBackend) GetAgent(name string, builtin bool) (agentDetailResponse, error) {
	return defaultAgents.GetAgent(name, builtin)
}

func (b *sessionBackend) PutAgent(name string, raw []byte) (agentPutResponse, error) {
	return defaultAgents.PutAgent(name, raw)
}

func (b *sessionBackend) DeleteAgent(name string) (agentDeleteResponse, error) {
	return defaultAgents.DeleteAgent(name)
}

func (b *sessionBackend) CheckAgent(name string, probeDiscovery bool) (agentcmd.CheckResult, error) {
	return defaultAgents.CheckAgent(name, probeDiscovery)
}

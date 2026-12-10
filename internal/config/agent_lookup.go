package config

// AgentLookup reads the definition of an agent by name. The zero value reads
// it from the global agent registry via LoadAgent.
type AgentLookup func(name string) (AgentDefinition, error)

// Agent reads the definition of name through l, or through LoadAgent when l
// is nil.
func (l AgentLookup) Agent(name string) (AgentDefinition, error) {
	if l == nil {
		return LoadAgent(name)
	}
	return l(name)
}

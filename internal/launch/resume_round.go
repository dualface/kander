package launch

func (e *UnresolvedError) nextStepsHeader() string {
	if e.adoptBlocked() {
		return "launch.unresolved_unmarked_next_steps"
	}
	return "launch.unresolved_next_steps"
}

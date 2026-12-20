package board

func (tx *Transaction) requireFullExecution(s Snapshot) error {
	if authFrom(s.Text) != (ExecutionAuthorization{}) || TaskGroupFrom(s.Text) != "" {
		return kanbanError("board.groups_retired")
	}
	return nil
}

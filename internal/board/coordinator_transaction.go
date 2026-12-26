package board

func ValidTaskGroup(id string) bool { return taskGroupRe.MatchString(id) }

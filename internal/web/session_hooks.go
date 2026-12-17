package web

func (b *sessionBackend) Hooks() *hookManager { return newHookManager(b.Project()) }

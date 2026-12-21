package menu

import "github.com/dualface/kander/v2/internal/terminal/herdrcore"

type herdrCoreSocketEnv struct {
	getenv   func(string) string
	readFile func(string) ([]byte, error)
	isDir    func(string) bool
	uid      int
}

func (e herdrCoreSocketEnv) shared() herdrcore.SocketEnv {
	return herdrcore.SocketEnv{
		Getenv:   e.getenv,
		ReadFile: e.readFile,
		IsDir:    e.isDir,
		UID:      e.uid,
	}
}

func systemHerdrCoreSocketEnv() herdrCoreSocketEnv {
	env := herdrcore.SystemSocketEnv()
	return herdrCoreSocketEnv{
		getenv:   env.Getenv,
		readFile: env.ReadFile,
		isDir:    env.IsDir,
		uid:      env.UID,
	}
}

func herdrCoreSocket(env herdrCoreSocketEnv) (string, error) {
	return herdrcore.ResolveSocket(env.shared())
}

func probeHerdrCoreServer(env herdrCoreSocketEnv) string {
	return herdrcore.ProbeServerSocket(env.shared())
}

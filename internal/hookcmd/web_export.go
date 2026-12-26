package hookcmd

type ServerHookConfig struct {
	Root      string
	Dir       string
	AllowExec bool
}

func ResolveServerHookConfig(dataDir string) (ServerHookConfig, error) {
	root, dir, allowExec, err := resolveOfflineServerHooksConfig(dataDir)
	if err != nil {
		return ServerHookConfig{}, err
	}
	return ServerHookConfig{Root: root, Dir: dir, AllowExec: allowExec}, nil
}

func AcquireServerLock(dataDir string) (unlock func() error, held bool, err error) {
	return acquireServerLockNoWait(dataDir)
}

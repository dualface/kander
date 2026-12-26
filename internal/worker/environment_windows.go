//go:build windows

package worker

import "golang.org/x/sys/windows"

// defaultResolver resolves the user environment from the registry: no shell and no PowerShell
// profile runs.
func defaultResolver() EnvironmentResolver { return registryResolver(registryEnvironment) }

// registryEnvironment generates the environment the registry holds for the current user now:
// the system and user variables of HKLM and HKCU with REG_EXPAND_SZ expanded and the two Path
// values joined, without inheriting the worker's own environment. CreateEnvironmentBlock needs
// a token with query, duplicate, and impersonate access; the pseudo handle of the current
// process token has query access only.
func registryEnvironment() ([]string, error) {
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY|windows.TOKEN_DUPLICATE|windows.TOKEN_IMPERSONATE, &token); err != nil {
		return nil, err
	}
	defer token.Close()
	return token.Environ(false)
}

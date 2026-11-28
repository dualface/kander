package install

// testInstall is a binary installation plus the rules and the legacy cleanup that the install
// steps of internal/menu add after it.
type testInstall struct {
	Result
	LegacyCleanup LegacyCleanup
}

// performForTest is the fixture of the tests that need an installed rules root: Perform, then
// the rules repair and the legacy cleanup the install steps run.
func performForTest(req Request) (testInstall, error) {
	result, err := Perform(req)
	out := testInstall{Result: result}
	if err != nil {
		return out, err
	}
	if _, err := RepairRules(result.Paths); err != nil {
		return out, err
	}
	out.LegacyCleanup = CleanLegacy(result.Paths, true)
	return out, nil
}

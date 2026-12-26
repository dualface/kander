package config

type RetirementKeys struct {
	Scope   []string `json:"scope"`
	Overlay []string `json:"overlay"`
}

func retirementLayer(tree *jsonTree) (*jsonTree, []string) {
	keys := []string{}
	if tree == nil {
		return nil, keys
	}
	projected := tree.clone()
	if projected.deleteKey("orchestrator_agent") {
		keys = append(keys, "orchestrator_agent")
	}
	if models, ok := projected.get("models"); ok && models.deleteKey("orchestrator") {
		keys = append(keys, "models.orchestrator")
	}
	return projected, keys
}

func InspectRetirementKeys(cwd string) (RetirementKeys, error) {
	var keys RetirementKeys
	path, err := ConfigPath()
	if err != nil {
		return keys, err
	}
	scope, err := readScopeTreeAt(path, false)
	if err != nil {
		return keys, err
	}
	path, err = OverlayPath(cwd)
	if err != nil {
		return keys, err
	}
	var overlay *jsonTree
	if path != "" {
		overlay, _, err = readOverlayTreeAt(path)
		if err != nil {
			return keys, err
		}
	}
	scope, keys.Scope = retirementLayer(scope)
	overlay, keys.Overlay = retirementLayer(overlay)
	if _, _, err := validateLayerTreesWith(scope, nil, LauncherNames); err != nil {
		return keys, err
	}
	_, _, err = validateLayerTreesWith(scope, overlay, LauncherNames)
	return keys, err
}

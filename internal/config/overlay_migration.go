package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
)

const (
	overlayMigrationsFilename      = "overlay-migrations.json"
	overlayMigrationsSchemaVersion = 1
)

type OverlayMigrationResult struct {
	Path       string
	BackupPath string
	Changed    bool
}

type overlayUpgradeHardBaseline struct {
	KanbanAgent  string                       `json:"kanban_agent,omitempty"`
	KanbanAgents map[string]string            `json:"kanban_agents,omitempty"`
	KanbanModels map[string]map[string]string `json:"kanban_models,omitempty"`
}

type overlayMigrationLedger struct {
	SchemaVersion int                         `json:"schema_version"`
	LegacyUpgrade bool                        `json:"legacy_upgrade,omitzero"`
	UpgradeHard   *overlayUpgradeHardBaseline `json:"upgrade_hard,omitempty"`
	Orchestrator  map[string]bool             `json:"orchestrator,omitempty"`
}

var overlayMigrationSuspended atomic.Bool

func SuspendProjectOverlayMigration() (restore func()) {
	previous := overlayMigrationSuspended.Swap(true)
	return func() { overlayMigrationSuspended.Store(previous) }
}

func ProjectOverlayMigrationSuspended() bool {
	return overlayMigrationSuspended.Load()
}

func EmptyOverlayKept() bool {
	return emptyOverlayKept.Load()
}

func overlayMigrationsPath() (string, error) {
	cfgPath, err := ConfigPath()
	if err != nil {
		return "", err
	}
	abs, err := lexicalAbsolute(cfgPath)
	if err != nil {
		return "", err
	}
	return filepath.Join(filepath.Dir(abs), overlayMigrationsFilename), nil
}

func canonicalOverlayMigrationKey(path string) (string, error) {
	abs, err := lexicalAbsolute(path)
	if err != nil {
		return "", err
	}
	cleaned := filepath.Clean(abs)
	if runtime.GOOS == "windows" {
		cleaned = strings.ToLower(cleaned)
	}
	return cleaned, nil
}

func readOverlayMigrationLedger(path string) overlayMigrationLedger {
	data, err := readConfigBytes(path)
	if err != nil || len(data) == 0 {
		return overlayMigrationLedger{SchemaVersion: overlayMigrationsSchemaVersion}
	}
	var ledger overlayMigrationLedger
	if err := json.Unmarshal(data, &ledger); err != nil {
		return overlayMigrationLedger{SchemaVersion: overlayMigrationsSchemaVersion}
	}
	if ledger.SchemaVersion == 0 {
		ledger.SchemaVersion = overlayMigrationsSchemaVersion
	}
	return ledger
}

func isLegacyOrchestratorUpgrade() bool {
	ledgerPath, err := overlayMigrationsPath()
	if err != nil {
		return false
	}
	return readOverlayMigrationLedger(ledgerPath).LegacyUpgrade
}

func buildUpgradeHardBaseline(foldedTree *jsonTree, kanbanAgent string, agents map[string]string, models map[string]map[string]string) overlayUpgradeHardBaseline {
	out := overlayUpgradeHardBaseline{KanbanAgent: kanbanAgent}
	if foldedTree == nil || foldedTree.kind != '{' {
		return out
	}
	if origAgents, ok := foldedTree.get("kanban_agents"); ok && origAgents.kind == '{' {
		keptAgents := map[string]string{}
		for _, tier := range ExecutionTiers {
			if origAgents.has(tier) {
				if val, ok := agents[tier]; ok && val != "" {
					keptAgents[tier] = val
				}
			}
		}
		if len(keptAgents) > 0 {
			out.KanbanAgents = keptAgents
		}
	}
	if origKanban, ok := foldedTree.get("models", "kanban"); ok && origKanban.kind == '{' {
		keptModels := map[string]map[string]string{}
		for _, agent := range origKanban.keys {
			if !HasAgent(agent) {
				continue
			}
			origEntry := origKanban.attrs[agent]
			if origEntry == nil || origEntry.kind != '{' {
				continue
			}
			resolvedEntry := models[agent]
			if len(resolvedEntry) == 0 {
				continue
			}
			entry := map[string]string{}
			for _, key := range origEntry.keys {
				if val, ok := resolvedEntry[key]; ok {
					entry[key] = val
				}
			}
			if len(entry) > 0 {
				keptModels[agent] = entry
			}
		}
		if len(keptModels) > 0 {
			out.KanbanModels = keptModels
		}
	}
	return out
}

func markLegacyOrchestratorUpgrade(baseline overlayUpgradeHardBaseline) error {
	ledgerPath, err := overlayMigrationsPath()
	if err != nil {
		return err
	}
	return withConfigLock(ledgerPath, func() error {
		ledger := readOverlayMigrationLedger(ledgerPath)
		if ledger.LegacyUpgrade {
			return nil
		}
		ledger.SchemaVersion = overlayMigrationsSchemaVersion
		ledger.LegacyUpgrade = true
		saved := baseline
		if len(baseline.KanbanAgents) > 0 {
			saved.KanbanAgents = make(map[string]string, len(baseline.KanbanAgents))
			for k, v := range baseline.KanbanAgents {
				saved.KanbanAgents[k] = v
			}
		}
		if len(baseline.KanbanModels) > 0 {
			saved.KanbanModels = cloneNested(baseline.KanbanModels)
		}
		ledger.UpgradeHard = &saved
		payload, err := json.MarshalIndent(ledger, "", "  ")
		if err != nil {
			return err
		}
		payload = append(payload, '\n')
		return writeTextAtomicAt(ledgerPath, string(payload), true)
	})
}

func upgradeHardBaseline() *overlayUpgradeHardBaseline {
	ledgerPath, err := overlayMigrationsPath()
	if err != nil {
		return nil
	}
	return readOverlayMigrationLedger(ledgerPath).UpgradeHard
}

func applyUpgradeHardBaseline(scopeTree *jsonTree) *jsonTree {
	if scopeTree == nil || scopeTree.kind != '{' {
		return scopeTree
	}
	baseline := upgradeHardBaseline()
	if baseline == nil {
		return scopeTree
	}
	base := scopeTree.clone()
	names := AgentNames()
	if _, err := validateAgentRef(baseline.KanbanAgent, names, "kanban_agent"); err == nil {
		base.setKey("kanban_agent", newStringTree(baseline.KanbanAgent))
	}
	if len(baseline.KanbanAgents) > 0 {
		agentsObj := newObjectTree()
		for _, tier := range ExecutionTiers {
			if agent, ok := baseline.KanbanAgents[tier]; ok {
				if _, err := validateAgentRef(agent, names, "kanban_agents."+tier); err == nil {
					agentsObj.setKey(tier, newStringTree(agent))
				}
			}
		}
		if len(agentsObj.keys) > 0 {
			base.setKey("kanban_agents", agentsObj)
		} else {
			base.deleteKey("kanban_agents")
		}
	} else {
		base.deleteKey("kanban_agents")
	}
	if modelsNode, ok := base.get("models"); ok && modelsNode.kind == '{' {
		modelsNode.deleteKey("kanban")
	}
	if len(baseline.KanbanModels) > 0 {
		filtered := make(map[string]map[string]string, len(baseline.KanbanModels))
		for agent, fields := range baseline.KanbanModels {
			if HasAgent(agent) && len(fields) > 0 {
				filtered[agent] = fields
			}
		}
		if len(filtered) > 0 {
			if kanbanNode, err := treeFromValue(filtered); err == nil {
				ensureObjectPath(base, "models").setKey("kanban", kanbanNode)
			}
		}
	}
	return base
}

func overlayHasLegacyExecutionTierKeys(overlayTree *jsonTree) bool {
	if overlayTree == nil || overlayTree.kind != '{' {
		return false
	}
	if overlayTree.has("kanban_agents", "large") {
		return true
	}
	kanban, ok := overlayTree.get("models", "kanban")
	if !ok || kanban.kind != '{' {
		return false
	}
	for _, agent := range kanban.keys {
		if !HasAgent(agent) {
			continue
		}
		entry := kanban.attrs[agent]
		if entry != nil && entry.kind == '{' && (entry.has("large_model") || entry.has("large_effort")) {
			return true
		}
	}
	return false
}

func shouldAutoMigrateOverlay(overlayPath string, overlayTree *jsonTree) bool {
	if overlayPath == "" || overlayTree == nil || overlayTree.kind != '{' || len(overlayTree.keys) == 0 {
		return false
	}
	if isOverlayOrchestratorMigrated(overlayPath) || overlayAlreadyHasOrchestrator(overlayTree) || !overlayHasHardOverrides(overlayTree) {
		return false
	}
	return isLegacyOrchestratorUpgrade() || overlayHasLegacyExecutionTierKeys(overlayTree)
}

func isOverlayOrchestratorMigrated(overlayPath string) bool {
	if overlayPath == "" {
		return false
	}
	key, err := canonicalOverlayMigrationKey(overlayPath)
	if err != nil {
		return false
	}
	ledgerPath, err := overlayMigrationsPath()
	if err != nil {
		return false
	}
	ledger := readOverlayMigrationLedger(ledgerPath)
	return ledger.Orchestrator[key]
}

func markOverlayOrchestratorMigrated(overlayPath string) error {
	if overlayPath == "" {
		return nil
	}
	key, err := canonicalOverlayMigrationKey(overlayPath)
	if err != nil {
		return err
	}
	ledgerPath, err := overlayMigrationsPath()
	if err != nil {
		return err
	}
	return withConfigLock(ledgerPath, func() error {
		ledger := readOverlayMigrationLedger(ledgerPath)
		if ledger.Orchestrator == nil {
			ledger.Orchestrator = map[string]bool{}
		}
		if ledger.Orchestrator[key] {
			return nil
		}
		ledger.SchemaVersion = overlayMigrationsSchemaVersion
		ledger.Orchestrator[key] = true
		payload, err := json.MarshalIndent(ledger, "", "  ")
		if err != nil {
			return err
		}
		payload = append(payload, '\n')
		return writeTextAtomicAt(ledgerPath, string(payload), true)
	})
}

func overlayAlreadyHasOrchestrator(overlayTree *jsonTree) bool {
	if overlayTree == nil || overlayTree.kind != '{' {
		return false
	}
	return overlayTree.has("orchestrator_agent") || overlayTree.has("models", "orchestrator")
}

func overlayOverridesHardAgent(overlayTree *jsonTree) bool {
	if overlayTree == nil || overlayTree.kind != '{' {
		return false
	}
	return overlayTree.has("kanban_agents", "hard") ||
		overlayTree.has("kanban_agents", "large") ||
		overlayTree.has("kanban_agent")
}

func overlayHardModelAgents(overlayTree *jsonTree) []string {
	if overlayTree == nil || overlayTree.kind != '{' {
		return nil
	}
	kanban, ok := overlayTree.get("models", "kanban")
	if !ok || kanban.kind != '{' {
		return nil
	}
	var agents []string
	for _, agent := range kanban.keys {
		if !HasAgent(agent) {
			continue
		}
		entry := kanban.attrs[agent]
		if entry == nil || entry.kind != '{' {
			continue
		}
		if entry.has("hard_model") || entry.has("hard_effort") ||
			entry.has("large_model") || entry.has("large_effort") ||
			entry.has("model") {
			agents = append(agents, agent)
		}
	}
	return agents
}

func overlayHasHardOverrides(overlayTree *jsonTree) bool {
	return overlayOverridesHardAgent(overlayTree) || len(overlayHardModelAgents(overlayTree)) > 0
}

func ensureObjectPath(root *jsonTree, keys ...string) *jsonTree {
	cur := root
	for _, key := range keys {
		child, ok := cur.get(key)
		if !ok || child.kind != '{' {
			child = newObjectTree()
			cur.setKey(key, child)
		}
		cur = child
	}
	return cur
}

func planOverlayOrchestratorMigrationTree(scopeTree, overlayTree *jsonTree) (*jsonTree, bool, error) {
	if overlayTree == nil || overlayTree.kind != '{' || len(overlayTree.keys) == 0 {
		return overlayTree, false, nil
	}
	if overlayAlreadyHasOrchestrator(overlayTree) || !overlayHasHardOverrides(overlayTree) {
		return overlayTree, false, nil
	}
	scopeCfg, err := Validate(scopeTree.objectMap())
	if err != nil {
		return nil, false, err
	}
	baselineScope := applyUpgradeHardBaseline(scopeTree)
	mergedBaselineCfg, _, err := validateLayerTreesWith(baselineScope, overlayTree, LauncherNames)
	if err != nil {
		return nil, false, err
	}
	outTree := overlayTree.clone()
	changed := false
	scopeHasOrch := scopeTree != nil && scopeTree.has("models", "orchestrator")
	wantAgent := mergedBaselineCfg.KanbanAgents["hard"]
	scopeAgent := OrchestratorAgentFor(scopeCfg)
	if overlayOverridesHardAgent(overlayTree) && wantAgent != "" && wantAgent != scopeAgent {
		outTree.setKey("orchestrator_agent", newStringTree(wantAgent))
		changed = true
	}
	kanbanTree, _ := overlayTree.get("models", "kanban")
	for _, agent := range overlayHardModelAgents(overlayTree) {
		var entry *jsonTree
		if kanbanTree != nil && kanbanTree.kind == '{' {
			entry, _ = kanbanTree.get(agent)
		}
		if entry == nil || entry.kind != '{' {
			continue
		}
		resolved := mergedBaselineCfg.Models.Kanban[agent]
		hasModel := entry.has("hard_model") || entry.has("large_model") ||
			(entry.has("model") && resolved["hard_model"] == "")
		supportsEffort := AgentSupportsEffort(agent)
		hasEffort := supportsEffort && (entry.has("hard_effort") || entry.has("large_effort"))
		wantModel := KanbanModelFor(resolved, "hard")
		wantEffort := ""
		if supportsEffort {
			wantEffort = KanbanEffortFor(resolved, "hard")
		}
		scopeModel, scopeEffort := OrchestratorModelFor(scopeCfg, agent)
		needModel := hasModel && wantModel != scopeModel
		needEffort := hasEffort && wantEffort != scopeEffort
		if !needModel && !needEffort {
			continue
		}
		agentTree := ensureObjectPath(outTree, "models", "orchestrator", agent)
		if needModel {
			agentTree.setKey("model", newStringTree(wantModel))
			changed = true
		} else if !scopeHasOrch {
			agentTree.setKey("model", newStringTree(scopeModel))
		}
		if needEffort {
			agentTree.setKey("effort", newStringTree(wantEffort))
			changed = true
		} else if supportsEffort && !scopeHasOrch {
			agentTree.setKey("effort", newStringTree(scopeEffort))
		}
	}
	if !changed {
		return overlayTree, false, nil
	}
	if _, _, err := validateLayerTreesWith(scopeTree, outTree, LauncherNames); err != nil {
		return nil, false, err
	}
	return outTree, true, nil
}

func MigrateProjectOverlay(cwd string) (OverlayMigrationResult, error) {
	path, err := OverlayPath(cwd)
	if err != nil || path == "" {
		return OverlayMigrationResult{}, err
	}
	return MigrateProjectOverlayFile(path)
}

func MigrateProjectOverlayIfReady(cwd string) {
	if EmptyOverlayKept() {
		return
	}
	if testing.Testing() && os.Getenv(EnvConfig) == "" {
		return
	}
	_, _ = MigrateProjectOverlay(cwd)
}

func MigrateProjectOverlayFile(path string) (OverlayMigrationResult, error) {
	abs, err := inspectOverlayCandidate(path)
	if err != nil || abs == "" {
		return OverlayMigrationResult{}, err
	}
	result := OverlayMigrationResult{Path: abs}
	if isOverlayOrchestratorMigrated(abs) {
		return result, nil
	}
	lockPath, err := overlayAdvisoryLock(abs)
	if err != nil {
		return result, err
	}
	shouldMark := false
	err = withConfigLockFile(abs, lockPath, func() error {
		if isOverlayOrchestratorMigrated(abs) {
			return nil
		}
		data, readErr := readConfigBytesWrapped(abs)
		if readErr != nil || data == nil {
			return readErr
		}
		overlayTree, decodeErr := decodeOverlayTree(abs, data)
		if decodeErr != nil {
			return decodeErr
		}
		if err := validateOverlayTreeKeys(abs, overlayTree); err != nil {
			return err
		}
		if len(overlayTree.keys) == 0 || overlayAlreadyHasOrchestrator(overlayTree) || !overlayHasHardOverrides(overlayTree) {
			shouldMark = true
			return nil
		}
		if !isLegacyOrchestratorUpgrade() && !overlayHasLegacyExecutionTierKeys(overlayTree) {
			return nil
		}
		scopePath, err := ConfigPath()
		if err != nil {
			return err
		}
		_, scopeTree, err := loadScopeTreeAt(scopePath, true)
		if err != nil {
			return err
		}
		outTree, changed, err := planOverlayOrchestratorMigrationTree(scopeTree, overlayTree)
		if err != nil {
			return err
		}
		if !changed {
			shouldMark = true
			return nil
		}
		resolvedAbs, anchor, err := resolveFileAnchor(abs)
		if err != nil {
			return err
		}
		backup, err := writeBackupAt(anchor, resolvedAbs, data)
		if err != nil {
			return err
		}
		if err := writeOverlayTreeAt(abs, outTree); err != nil {
			return err
		}
		result.BackupPath = backup
		result.Changed = true
		shouldMark = true
		return nil
	})
	if err != nil {
		return result, err
	}
	if shouldMark {
		if err := markOverlayOrchestratorMigrated(abs); err != nil {
			return result, err
		}
	}
	return result, nil
}

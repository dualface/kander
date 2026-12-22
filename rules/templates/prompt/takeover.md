{{.Head}} The previous Agent {{.Previous}} has stopped; this is a fresh session without its context. {{.Status}} {{.Preamble}} Then run {{.Command}} show {{.TaskID}}, reconstruct progress from the card, worktree, and records, and address the following:

{{.Message}}

Run {{.Command}} next --read {{.TaskID}} to get the current step with its rule text. After each step, rerun {{.Command}} next {{.TaskID}}. Continue under {{.Agents}} and the loaded rules.{{.PhaseSnippets}}
package board

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/testassert"
)

func TestStandalonePrerequisitesResolutionAndChecks(t *testing.T) {
	resetLang(t)
	root := tempBoard(t)

	prereqA := mustNewCard(t, "chore", "solo-prereq-a", "Solo prereq A", false)
	prereqB := mustNewCard(t, "chore", "solo-prereq-b", "Solo prereq B", false)
	consumer := mustNewCard(t, "chore", "solo-consumer", "Solo consumer", false)
	for _, id := range []string{prereqA, prereqB, consumer} {
		makeReady(t, filepath.Join(root, "backlog", id, "spec.md"))
		mustCmd(t, func() int { return moveCard(id, "todo") }, "todo", id)
	}
	setMeta(t, filepath.Join(root, "todo", consumer, "spec.md"), "## DISCUSSION\n\n", "## DISCUSSION\n\n```text\nPREREQUISITES: "+prereqA+", "+prereqB+"\n```\n\n")

	scanned, err := Scan(root)
	testassert.NoErr(t, err)
	deps, err := TaskDependenciesOf(scanned.Entries[consumer], scanned, nil)
	testassert.NoErr(t, err)
	testassert.Eq(t, len(deps.InternalTasks), 0)
	testassert.Eq(t, strings.Join(deps.ExternalTasks, ","), prereqA+","+prereqB)
	testassert.Eq(t, strings.Join(deps.ExpandedTaskIDs, ","), prereqA+","+prereqB)

	validated, err := ValidateTaskDependencyGraph(scanned, consumer, nil)
	testassert.NoErr(t, err)
	testassert.Eq(t, strings.Join(validated.ExpandedTaskIDs, ","), prereqA+","+prereqB)

	out, _ := mustCmd(t, func() int { return checkBoardCmd(false) }, "check standalone deps")
	testassert.Contains(t, out, "通过: 3")
}

func TestStandalonePrerequisitesMissingDuplicateAndCycle(t *testing.T) {
	resetLang(t)
	root := tempBoard(t)

	missing := mustNewCard(t, "chore", "solo-missing", "Solo missing", false)
	dup := mustNewCard(t, "chore", "solo-dup", "Solo dup", false)
	base := mustNewCard(t, "chore", "solo-base", "Solo base", false)
	selfCycle := mustNewCard(t, "chore", "solo-self-cycle", "Solo self cycle", false)
	cycleA := mustNewCard(t, "chore", "solo-cycle-a", "Solo cycle A", false)
	cycleB := mustNewCard(t, "chore", "solo-cycle-b", "Solo cycle B", false)
	for _, id := range []string{missing, dup, base, selfCycle, cycleA, cycleB} {
		makeReady(t, filepath.Join(root, "backlog", id, "spec.md"))
		mustCmd(t, func() int { return moveCard(id, "todo") }, "todo", id)
	}

	setMeta(t, filepath.Join(root, "todo", missing, "spec.md"), "## DISCUSSION\n\n", "## DISCUSSION\n\n```text\nPREREQUISITES: 20261219-nonexistent-task\n```\n\n")
	setMeta(t, filepath.Join(root, "todo", dup, "spec.md"), "## DISCUSSION\n\n", "## DISCUSSION\n\n```text\nPREREQUISITES: "+base+", "+base+"\n```\n\n")
	setMeta(t, filepath.Join(root, "todo", selfCycle, "spec.md"), "## DISCUSSION\n\n", "## DISCUSSION\n\n```text\nPREREQUISITES: "+selfCycle+"\n```\n\n")
	setMeta(t, filepath.Join(root, "todo", cycleA, "spec.md"), "## DISCUSSION\n\n", "## DISCUSSION\n\n```text\nPREREQUISITES: "+cycleB+"\n```\n\n")
	setMeta(t, filepath.Join(root, "todo", cycleB, "spec.md"), "## DISCUSSION\n\n", "## DISCUSSION\n\n```text\nPREREQUISITES: "+cycleA+"\n```\n\n")

	mustFailCmd(t, func() int { return checkBoardCmd(false, missing) }, "20261219-nonexistent-task")
	mustFailCmd(t, func() int { return checkBoardCmd(false, dup) }, base)
	mustFailCmd(t, func() int { return checkBoardCmd(false, selfCycle) }, "依赖成环")
	mustFailCmd(t, func() int { return checkBoardCmd(false, cycleA) }, "依赖成环")

	scanned, err := Scan(root)
	testassert.NoErr(t, err)
	testassert.Err(t, testassert.ErrOf(ValidateTaskDependencyGraph(scanned, missing, nil)))
	testassert.Err(t, testassert.ErrOf(ValidateTaskDependencyGraph(scanned, dup, nil)))
	testassert.Err(t, testassert.ErrOf(ValidateTaskDependencyGraph(scanned, selfCycle, nil)))
	testassert.Err(t, testassert.ErrOf(ValidateTaskDependencyGraph(scanned, cycleA, nil)))
}

func TestStandaloneLegacyGroupPrerequisiteExpansion(t *testing.T) {
	resetLang(t)
	root := tempBoard(t)

	groupID := "20261219-legacy-ref-group"
	member := mustNewCard(t, "chore", "legacy-member", "Legacy member", false)
	consumer := mustNewCard(t, "chore", "solo-ref-group", "Solo ref group", false)
	for _, id := range []string{member, consumer} {
		makeReady(t, filepath.Join(root, "backlog", id, "spec.md"))
		mustCmd(t, func() int { return moveCard(id, "todo") }, "todo", id)
	}
	setMeta(t, filepath.Join(root, "todo", member, "spec.md"), "- LANGUAGE:", "- TASK_GROUP: "+groupID+"\n- LANGUAGE:")
	setMeta(t, filepath.Join(root, "todo", consumer, "spec.md"), "## DISCUSSION\n\n", "## DISCUSSION\n\n```text\nPREREQUISITES: "+groupID+"\n```\n\n")

	scanned, err := Scan(root)
	testassert.NoErr(t, err)
	deps, err := TaskDependenciesOf(scanned.Entries[consumer], scanned, nil)
	testassert.NoErr(t, err)
	testassert.Eq(t, strings.Join(deps.TaskGroups, ","), groupID)
	testassert.Eq(t, strings.Join(deps.ExpandedTaskIDs, ","), member)
}

func TestTaskSatisfiesPrerequisite(t *testing.T) {
	testassert.True(t, TaskSatisfiesPrerequisite("done", "# Card\n- RESULT: completed\n"))
	testassert.True(t, TaskSatisfiesPrerequisite("archived", "# Card\n- RESULT: completed\n"))
	testassert.False(t, TaskSatisfiesPrerequisite("archived", "# Card\n- RESULT: cancelled\n"))
	testassert.False(t, TaskSatisfiesPrerequisite("archived", "# Card\n- RESULT: duplicate\n"))
	testassert.False(t, TaskSatisfiesPrerequisite("archived", "# Card\n- RESULT: wontfix\n"))
	testassert.False(t, TaskSatisfiesPrerequisite("review", "# Card\n- RESULT:\n"))
	testassert.False(t, TaskSatisfiesPrerequisite("working", "# Card\n- RESULT:\n"))
	testassert.False(t, TaskSatisfiesPrerequisite("todo", "# Card\n- RESULT:\n"))
	testassert.False(t, TaskSatisfiesPrerequisite("trash", "# Card\n- RESULT: trashed\n"))
}

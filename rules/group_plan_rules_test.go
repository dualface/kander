package rules

import (
	"strings"
	"testing"
)

func TestGroupMemberPlanAndRecoveryRulesAreExplicitAndNonCircular(t *testing.T) {
	read := func(name string) string {
		t.Helper()
		data, err := File(name)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}

	groupExec := read("snippets/execute-group-member.md")
	for _, want := range []string{
		"never creates its own review plan",
		"add_members",
		"parallel",
		"refuses to seal a group plan",
	} {
		if !strings.Contains(groupExec, want) {
			t.Fatalf("execute-group-member.md missing %q", want)
		}
	}

	selfGroup := read("snippets/self-executed-group.md")
	for _, want := range []string{
		"never creates its own review plan",
		"add_members",
		"refuses a parallel plan",
		"snippets/failure-recovery.md",
	} {
		if !strings.Contains(selfGroup, want) {
			t.Fatalf("self-executed-group.md missing %q", want)
		}
	}

	single := read("snippets/execute-single.md")
	if !strings.Contains(single, "snippets/execute-group-member.md") {
		t.Fatal("execute-single.md does not point group members to snippets/execute-group-member.md")
	}

	recovery := read("snippets/failure-recovery.md")
	for _, want := range []string{
		"Group members are excluded from this declared-stop release",
		"kander dispatch settle",
		"while still holding the lease",
		"kander resume <task-id> --release --decision <reference>",
		"different execution ID",
		"kander coordinator recover",
		"successor session of the same configured agent continues on the holding host under the recorded `OWNER`",
		"terminate the card under a user decision",
	} {
		if !strings.Contains(recovery, want) {
			t.Fatalf("failure-recovery.md missing %q", want)
		}
	}
	if strings.Contains(recovery, "follow `snippets/self-executed-group.md`") {
		t.Fatal("failure-recovery.md still contains the circular reference to self-executed-group.md")
	}

	move := read("snippets/commands/move.md")
	if !strings.Contains(move, "snippets/failure-recovery.md") {
		t.Fatal("commands/move.md does not point to snippets/failure-recovery.md")
	}

	resume := read("snippets/commands/resume.md")
	if strings.Count(resume, "snippets/failure-recovery.md") < 2 {
		t.Fatal("commands/resume.md does not point both declared-stop clauses for group members to snippets/failure-recovery.md")
	}
}

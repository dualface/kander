import KanderFormal.Semantics

/-! Decisions made while replaying an ordinary prepared board operation. The
caller reads a relocated file only when the first observation asks for it. -/
namespace KanderFormal.Machines.JournalReplay
open KanderFormal

private def action (value : String) := Expr.enumLit "action" value
private def whenArg (name : String) (yes no : Expr) := Expr.ite (.arg name) yes no
private def choose (name : String) (args : List String) (expr : Expr) : EventDecl :=
  { name, args := args.map fun n => ⟨n, .scalar .bool⟩,
    guard := .boolLit true, assigns := [("action", expr)] }

def journalReplayMachine : Machine where
  name := "journalreplay"
  enums := [⟨"action", ["conflict", "keep", "write", "inspect"]⟩]
  params := []
  fields := [⟨"action", .scalar (.enum "action"), enumV 0⟩]
  events := [
    choose "fileOrigin" ["present", "afterMatches", "beforeMatches"]
      (whenArg "present" (whenArg "afterMatches" (action "keep")
        (whenArg "beforeMatches" (action "write") (action "conflict"))) (action "inspect")),
    choose "fileMissing" ["relocated", "expected"]
      (whenArg "relocated" (action "keep") (whenArg "expected" (action "conflict") (action "write"))),
    choose "createEntry" ["present", "afterMatches"]
      (whenArg "present" (whenArg "afterMatches" (action "keep") (action "conflict")) (action "write")),
    choose "renameEntry" ["source", "target"]
      (whenArg "source" (whenArg "target" (action "conflict") (action "write"))
        (whenArg "target" (action "inspect") (action "conflict"))),
    choose "relocatedEntry" ["afterMatches"]
      (whenArg "afterMatches" (action "keep") (action "conflict")),
    choose "version" ["previous", "current", "sameOperation"]
      (whenArg "previous" (action "write") (whenArg "current"
        (whenArg "sameOperation" (action "keep") (action "conflict")) (action "conflict")))]
  queries := []

end KanderFormal.Machines.JournalReplay

import KanderFormal.Proofs.JournalRescan

namespace KanderFormal.Proofs.JournalRescanExamples
open JournalReplay JournalPrefix JournalPaths JournalDisk JournalRescan

private def journal : Journal String :=
  { entries := [.rename "a+", .rename "b+"]
    files := [⟨some "a", "a+", some ⟨0,by decide⟩⟩, ⟨some "b","b+",some ⟨1,by decide⟩⟩,
      ⟨some "pending","response",none⟩]
    versions := [(1,"first"),(1,"second")]
    operation := "joint" }

private def name (i : Fin journal.versions.length) := if i.val = 0 then "a" else "b"
private def index (k : String) : Option (Fin journal.versions.length) :=
  if k = "a" then some ⟨0,by decide⟩ else if k = "b" then some ⟨1,by decide⟩ else none

private def spec (column id : String) : Address := ⟨column,id,["spec.md"]⟩
private def receipt : Address := ⟨".kander","control",["receipts","result"]⟩

private def layout : Layout journal where
  file i := if i.val = 0 then spec "backlog" "a" else if i.val = 1 then spec "backlog" "b" else receipt
  create i := spec "todo" (name i)
  move i := ⟨name i,"backlog","todo",by decide⟩
  doc _ := ["spec.md"]
  key := name
  index := index
  lookup := by decide
  named := by
    intro k i h
    by_cases a : k = "a"
    · subst k; simp [index] at h; subst i; decide
    · by_cases b : k = "b"
      · subst k; simp [index] at h; subst i; decide
      · simp [index,a,b] at h

private def original : Storage String :=
  ⟨fun k => if k = spec "backlog" "a" then some "a" else if k = spec "backlog" "b" then some "b"
    else if k = receipt then some "pending" else none,
   fun k => if k = "a" then some (1,"first") else if k = "b" then some (1,"second") else none, false⟩

private def firstMoved : Cut journal := .entries ⟨1,by decide⟩
private def firstVersion : Cut journal := .versions [⟨1,by decide⟩]

theorem reads_one_moved_and_one_stationary :
    let d := atCut layout original firstMoved
    d.bytes (spec "backlog" "a") = none ∧ d.bytes (spec "todo" "a") = some "a+" ∧
    d.bytes (spec "backlog" "b") = some "b+" ∧ d.bytes (spec "todo" "b") = none ∧
    d.bytes receipt = some "response" ∧ prefixAccepted layout (fun _ => false) firstMoved d = true := by decide

theorem reads_one_advanced_version :
    let d := atCut layout original firstVersion
    d.revisions "a" = some (2,"joint") ∧ d.revisions "b" = some (1,"second") ∧
    prefixAccepted layout (fun _ => false) firstVersion d = true := by decide

theorem duplicate_or_lost_destination_refused :
    let d := atCut layout original firstMoved
    let duplicate := {d with bytes := put d.bytes (spec "backlog" "a", "a+")}
    let lost := {d with bytes := put d.bytes (spec "todo" "a", "other")}
    prefixAccepted layout (fun _ => false) firstMoved duplicate = false ∧
    prefixAccepted layout (fun _ => false) firstMoved lost = false := by decide

def audited := [``reads_one_moved_and_one_stationary,``reads_one_advanced_version,
  ``duplicate_or_lost_destination_refused]

end KanderFormal.Proofs.JournalRescanExamples

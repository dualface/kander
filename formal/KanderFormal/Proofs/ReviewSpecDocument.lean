import KanderFormal.Proofs.ReviewAdvanceEvidence

namespace KanderFormal.Proofs.TaskBoard

structure ContractDecision where
  stamp : Nat
  decision : String
  beforeTarget : String
  afterTarget : String
  deriving DecidableEq, Repr

structure BoardText where
  lines : List String
  crlf : Bool
  derived : Option (List String) := none
  deriving DecidableEq, Repr

def bodyID (lines : List String) (crlf : Bool) : Nat :=
  let text := String.intercalate (if crlf then "\r\n" else "\n") lines
  text.toList.foldl (fun n c => n * 0x110000 + c.toNat) 1

def BoardText.original (b : BoardText) := bodyID b.lines b.crlf

def BoardText.normalized (b : BoardText) (crlf : Bool) :=
  bodyID (b.derived.getD b.lines) crlf

def BoardText.effectiveLines (b : BoardText) : List String :=
  b.derived.getD b.lines

def listPrefix : List Char → List Char → Option (List Char)
  | [], ys => some ys
  | x :: xs, y :: ys => if x == y then listPrefix xs ys else none
  | _ :: _, [] => none

def trimSpaces (s : String) : String :=
  let cs := s.toList.dropWhile (fun c => c == ' ' || c == '\t' || c == '\r')
  String.ofList (cs.reverse.dropWhile (fun c => c == ' ' || c == '\t' || c == '\r')).reverse

def dropPrefix? (pfx s : String) : Option String :=
  (listPrefix pfx.toList s.toList).map String.ofList

def startsWithStr (pfx s : String) : Bool :=
  (listPrefix pfx.toList s.toList).isSome

def isBlankLine (s : String) : Bool := (trimSpaces s).isEmpty

def trimLeadingSpaces (s : String) : String :=
  String.ofList (s.toList.dropWhile (fun c => c == ' ' || c == '\t' || c == '\r'))

def trimTrailingSpaces (s : String) : String :=
  String.ofList (s.toList.reverse.dropWhile (fun c => c == ' ' || c == '\t' || c == '\r')).reverse

def trimSectionLines (ls : List String) : List String :=
  let ls' := ((ls.dropWhile isBlankLine).reverse.dropWhile isBlankLine).reverse
  match ls' with
  | [] => []
  | [x] => [trimSpaces x]
  | x :: rest =>
    match rest.reverse with
    | [] => [trimSpaces x]
    | last :: mid => trimLeadingSpaces x :: (mid.reverse ++ [trimTrailingSpaces last])

def isFrozenHeader (line : String) : Bool :=
  startsWithStr "- TASK_GROUP:" line || startsWithStr "- SIZE:" line ||
  startsWithStr "- HANDOFF_TO:" line || startsWithStr "- DIFFICULTY:" line ||
  startsWithStr "- RISK:" line || startsWithStr "- SCALE:" line ||
  startsWithStr "- INTEGRATION_TARGET:" line ||
  startsWithStr "- EXEC_AGENT:" line || startsWithStr "- EXEC_MODEL:" line ||
  startsWithStr "- EXEC_EFFORT:" line ||
  startsWithStr "- REVIEW_PMQA_AGENT:" line || startsWithStr "- REVIEW_PMQA_MODEL:" line ||
  startsWithStr "- REVIEW_PMQA_EFFORT:" line ||
  startsWithStr "- REVIEW_SECURITY_AGENT:" line || startsWithStr "- REVIEW_SECURITY_MODEL:" line ||
  startsWithStr "- REVIEW_SECURITY_EFFORT:" line

def isFrozenSection (sec : String) : Bool :=
  sec == "GOAL" || sec == "USER_DECISIONS" || sec == "EXPECTED_OUTCOME" ||
  sec == "ACCEPTANCE_CRITERIA" || sec == "OUT_OF_SCOPE"

def isPrerequisitesMarker (line : String) : Bool :=
  let t := trimLeadingSpaces line
  startsWithStr "PREREQUISITES:" t || startsWithStr "- PREREQUISITES:" t

def normalizeAcceptanceTick (line : String) : String :=
  match dropPrefix? "- [x] " line with
  | some rest => "- [ ] " ++ rest
  | none =>
    match dropPrefix? "- [X] " line with
    | some rest => "- [ ] " ++ rest
    | none => line

def flushFrozenSection (normalizeTicks : Bool) (sec : String) (revBuf : List String) : List String :=
  let raw := revBuf.reverse
  if sec == "" then
    raw.filter isFrozenHeader
  else if sec == "ACCEPTANCE_CRITERIA" then
    let body := trimSectionLines raw
    let normed := if normalizeTicks then body.map normalizeAcceptanceTick else body
    ("## " ++ sec) :: normed
  else if isFrozenSection sec then
    ("## " ++ sec) :: trimSectionLines raw
  else if sec == "DISCUSSION" then
    raw.filter isPrerequisitesMarker
  else []

def extractFrozenLinesGo (normalizeTicks : Bool) (sec : String) (revBuf : List String) : List String → List String
  | [] => flushFrozenSection normalizeTicks sec revBuf
  | l :: rest =>
    match dropPrefix? "## " l with
    | some heading =>
      let nextSec := trimSpaces heading
      flushFrozenSection normalizeTicks sec revBuf ++ extractFrozenLinesGo normalizeTicks nextSec [] rest
    | none =>
      extractFrozenLinesGo normalizeTicks sec (l :: revBuf) rest

def extractFrozenLines (normalizeTicks : Bool) (lines : List String) : List String :=
  extractFrozenLinesGo normalizeTicks "" [] lines

def contractDigestOfLines (lines : List String) : List String :=
  extractFrozenLines true lines

def rawFrozenDigestOfLines (lines : List String) : List String :=
  extractFrozenLines false lines

def headerLines : List String → List String
  | [] => []
  | l :: rest => if startsWithStr "## " l then [] else l :: headerLines rest

def headerFieldValue (pfx : String) (lines : List String) : Option String :=
  match (headerLines lines).find? (startsWithStr pfx) with
  | none => none
  | some l =>
    match dropPrefix? pfx l with
    | none => none
    | some rest =>
      let v := trimSpaces rest
      if v.isEmpty then none else some v

def integrationTargetOfLines (lines : List String) : String :=
  (headerFieldValue "- INTEGRATION_TARGET:" lines).getD ""

def handoffToOfLines (lines : List String) : Option String :=
  headerFieldValue "- HANDOFF_TO:" lines

def setHandoffToLine (lines : List String) (succID : Nat) : List String :=
  ("- HANDOFF_TO: " ++ toString succID) :: lines.filter (fun l => !startsWithStr "- HANDOFF_TO:" l)

def BoardText.contractDigest (b : BoardText) : List String :=
  contractDigestOfLines b.effectiveLines

def BoardText.rawFrozenDigest (b : BoardText) : List String :=
  rawFrozenDigestOfLines b.effectiveLines

abbrev ScopedKey := Nat × Nat × Nat × Nat × Nat × Nat × String

structure StoredSpec where
  normalized : Nat
  appended : Option ContractDecision
  deriving DecidableEq, Repr

def ContractDecision.digits (record : ContractDecision) : List Nat :=
  [toString record.stamp, record.decision, record.beforeTarget, record.afterTarget].flatMap
    fun field => field.toList.map Char.toNat ++ [0x110000]

private def extend (acc digit : Nat) := acc * 0x110001 + digit

def StoredSpec.digest (spec : StoredSpec) : Nat :=
  match spec.appended with
  | none => spec.normalized
  | some record => record.digits.foldl extend (spec.normalized + 1)

private theorem extend_bound (digits : List Nat) (start : Nat) :
    start ≤ digits.foldl extend start := by
  induction digits generalizing start with
  | nil => exact Nat.le_refl _
  | cons h t ih =>
    exact Nat.le_trans (by unfold extend; omega : start ≤ extend start h) (ih _)

theorem appended_digest_ne_normalized (received : Nat) (record : ContractDecision) :
    (StoredSpec.mk received (some record)).digest ≠ received :=
  Nat.ne_of_gt (extend_bound record.digits (received + 1))

end KanderFormal.Proofs.TaskBoard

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
  startsWithStr "PREREQUISITES" (trimSpaces line)

def normalizeAcceptanceTick (line : String) : String :=
  match dropPrefix? "- [x] " line with
  | some rest => "- [ ] " ++ rest
  | none =>
    match dropPrefix? "- [X] " line with
    | some rest => "- [ ] " ++ rest
    | none => line

def parseSectionsGo (sec : String) (revBuf : List String) : List String → List (String × List String)
  | [] => [(sec, revBuf.reverse)]
  | l :: rest =>
    match dropPrefix? "## " l with
    | some heading =>
      (sec, revBuf.reverse) :: parseSectionsGo (trimTrailingSpaces heading) [] rest
    | none =>
      parseSectionsGo sec (l :: revBuf) rest

def parseSections (lines : List String) : List (String × List String) :=
  parseSectionsGo "" [] lines

def findSectionRaw (sec : String) (sections : List (String × List String)) : Option (List String) :=
  (sections.find? (fun p => p.1 == sec)).map Prod.snd

def findSectionTrimmed (sec : String) (sections : List (String × List String)) : Option (List String) :=
  (findSectionRaw sec sections).map trimSectionLines

def headerLines : List String → List String
  | [] => []
  | l :: rest => if startsWithStr "## " l then [] else l :: headerLines rest

def headerFieldValueFrom (pfx : String) (hdr : List String) : Option String :=
  match hdr.find? (startsWithStr pfx) with
  | none => none
  | some l =>
    match dropPrefix? pfx l with
    | none => none
    | some rest =>
      let v := trimSpaces rest
      if v.isEmpty then none else some v

def headerFieldValue (pfx : String) (lines : List String) : Option String :=
  headerFieldValueFrom pfx (headerLines lines)

def splitColonChars : List Char → List Char → Option (String × String)
  | [], _ => none
  | c :: cs, acc =>
    if c == ':' then some (String.ofList acc.reverse, String.ofList cs)
    else splitColonChars cs (c :: acc)

def parseHeaderEntry (l : String) : Option (String × String × String) :=
  match dropPrefix? "- " l with
  | none => none
  | some rest =>
    match splitColonChars rest.toList [] with
    | none => none
    | some (k, v) => some (k, trimSpaces v, l)

def parseHeaderEntries : List String → List (String × String × String)
  | [] => []
  | l :: rest =>
    match parseHeaderEntry l with
    | none => parseHeaderEntries rest
    | some e => e :: parseHeaderEntries rest

def parsedHeaderValue (name : String) (entries : List (String × String × String)) : Option String :=
  match entries.find? (fun e => e.1 == name) with
  | none => none
  | some (_, v, _) => if v.isEmpty then none else some v

def legacyTaskGroupOf (sections : List (String × List String)) : String :=
  match findSectionTrimmed "DISCUSSION" sections with
  | none => ""
  | some disc =>
    match disc.find? (startsWithStr "TASK_GROUP:") with
    | none => ""
    | some l =>
      match dropPrefix? "TASK_GROUP:" l with
      | none => ""
      | some rest => trimSpaces rest

def optHeaderKey (key name : String) (entries : List (String × String × String)) : List String :=
  match parsedHeaderValue name entries with
  | none => []
  | some v => [key ++ v]

def pinHeaderKey (key name : String) (entries : List (String × String × String)) : List String :=
  let ls := (entries.filter (fun e => e.1 == name)).map (fun e => e.2.2)
  if ls.isEmpty then [] else key :: ls

def frozenPinSpecs : List (String × String) :=
  [("KEY:EXEC_AGENT", "EXEC_AGENT"),
   ("KEY:EXEC_MODEL", "EXEC_MODEL"),
   ("KEY:EXEC_EFFORT", "EXEC_EFFORT"),
   ("KEY:REVIEW_PMQA_AGENT", "REVIEW_PMQA_AGENT"),
   ("KEY:REVIEW_PMQA_MODEL", "REVIEW_PMQA_MODEL"),
   ("KEY:REVIEW_PMQA_EFFORT", "REVIEW_PMQA_EFFORT"),
   ("KEY:REVIEW_SECURITY_AGENT", "REVIEW_SECURITY_AGENT"),
   ("KEY:REVIEW_SECURITY_MODEL", "REVIEW_SECURITY_MODEL"),
   ("KEY:REVIEW_SECURITY_EFFORT", "REVIEW_SECURITY_EFFORT")]

def frozenSectionSpecs : List (String × String) :=
  [("GOAL", "## GOAL"),
   ("USER_DECISIONS", "## USER_DECISIONS"),
   ("EXPECTED_OUTCOME", "## EXPECTED_OUTCOME"),
   ("ACCEPTANCE_CRITERIA", "## ACCEPTANCE_CRITERIA"),
   ("OUT_OF_SCOPE", "## OUT_OF_SCOPE")]

def frozenSectionKey (normalizeTicks : Bool) (spec : String × String) (sections : List (String × List String)) : List String :=
  match findSectionTrimmed spec.1 sections with
  | none => []
  | some body =>
    let body' := if normalizeTicks && spec.1 == "ACCEPTANCE_CRITERIA" then body.map normalizeAcceptanceTick else body
    spec.2 :: body'

def lastPrerequisitesLine : List String → Option String → Option String
  | [], acc => acc
  | l :: rest, acc =>
    lastPrerequisitesLine rest (if isPrerequisitesMarker l then some l else acc)

def prerequisitesKey (sections : List (String × List String)) : List String :=
  match findSectionTrimmed "DISCUSSION" sections with
  | none => []
  | some disc =>
    match lastPrerequisitesLine disc none with
    | none => []
    | some l => ["KEY:PREREQUISITES", l]

def extractFrozenLines (normalizeTicks : Bool) (lines : List String) : List String :=
  let sections := parseSections lines
  let entries := parseHeaderEntries ((findSectionRaw "" sections).getD [])
  let tg := (parsedHeaderValue "TASK_GROUP" entries).getD (legacyTaskGroupOf sections)
  let sz := (parsedHeaderValue "SIZE" entries).getD ""
  ["KEY:TASK_GROUP=" ++ tg, "KEY:SIZE=" ++ sz] ++
    optHeaderKey "KEY:HANDOFF_TO=" "HANDOFF_TO" entries ++
    optHeaderKey "KEY:DIFFICULTY=" "DIFFICULTY" entries ++
    optHeaderKey "KEY:RISK=" "RISK" entries ++
    optHeaderKey "KEY:SCALE=" "SCALE" entries ++
    optHeaderKey "KEY:INTEGRATION_TARGET=" "INTEGRATION_TARGET" entries ++
    frozenPinSpecs.flatMap (fun p => pinHeaderKey p.1 p.2 entries) ++
    frozenSectionSpecs.flatMap (fun s => frozenSectionKey normalizeTicks s sections) ++
    prerequisitesKey sections

def contractDigestOfLines (lines : List String) : List String :=
  extractFrozenLines true lines

def rawFrozenDigestOfLines (lines : List String) : List String :=
  extractFrozenLines false lines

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

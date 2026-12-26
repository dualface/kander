import KanderFormal.Typing

/-
The Go emitter for the decision kernel (`zz_generated.go`).

Pure (`!mayFail`) subexpressions are inlined directly according to Go operator
precedence so emitted code stays compact and `gofmt`-clean, while operations
that can fail or require loops/clones emit statements and preserve Lean's
strict evaluation of `and`/`or` and lazy branches of `ite`. Natural numbers are
`uint64` inside the kernel and `uint32` in `Params`; since literals stay below
2^32 and there is no multiplication, no expression can overflow `uint64`.
-/
namespace KanderFormal.Gen

def capitalize (s : String) : String :=
  match s.toList with
  | [] => ""
  | c :: cs => String.ofList (c.toUpper :: cs)

def goEnum (e : String) : String := capitalize e
def goCtor (e c : String) : String := goEnum e ++ capitalize c
def goCount (e : String) : String := goEnum e ++ "Count"
def goSet (e : String) : String := goEnum e ++ "Set"

def goBase : EBase → String
  | .bool => "bool"
  | .enum e => goEnum e
  | .nat => "uint64"

def goType : ETy → String
  | .base b => goBase b
  | .map k v => "[" ++ goCount k ++ "]" ++ goBase v
  | .set e => goSet e
  | .arr t => "[]" ++ goType t

def tab (n : Nat) : String := String.ofList (List.replicate n '\t')

def pad (s : String) (w : Nat) : String := s ++ String.ofList (List.replicate (w - s.length) ' ')

/-- A struct body with gofmt's column alignment of field types. -/
def structLines (fields : List (String × String)) : List String :=
  let w := fields.foldl (fun acc (n, _) => max acc n.length) 0
  fields.map fun (n, t) => "\t" ++ pad n (w + 1) ++ t

def goScalarLit (m : Machine) : EBase → Scalar → String
  | _, .bool b => if b then "true" else "false"
  | .enum e, .enum i => goCtor e (((m.ctorsOf e).getD [])[i]?.getD "")
  | _, .enum i => toString i
  | _, .nat n => toString n

def goValLit (m : Machine) : ETy → Val → String
  | .base t, .scalar s => goScalarLit m t s
  | .map k t, .map vs =>
    "[" ++ goCount k ++ "]" ++ goBase t ++ "{" ++ ", ".intercalate (vs.map (goScalarLit m t)) ++ "}"
  | .set _, .set bs =>
    toString ((List.range bs.length).zip bs |>.foldl (fun acc (i, b) => if b then acc + 2 ^ i else acc) 0)
  | _, _ => "0"

/-! ## Expression emission -/

structure EmitCtx where
  m : Machine
  args : List ArgDecl
  /-- Go names and types of the bound variables in scope, innermost first. -/
  bvars : List (String × EBase) := []
  /-- How argument `a` is read, e.g. `ev.A`. -/
  argRef : String → String
  /-- The statement that refuses: `return s, false` in a step function. -/
  fail : String

structure EmitState where
  lines : Array String := #[]
  indent : Nat := 1
  next : Nat := 0

abbrev EmitM := ReaderT EmitCtx (StateT EmitState (Except String))

def emitLine (s : String) : EmitM Unit :=
  modify fun st => { st with lines := st.lines.push (tab st.indent ++ s) }

def withIndent (k : EmitM α) : EmitM α := do
  modify fun st => { st with indent := st.indent + 1 }
  let r ← k
  modify fun st => { st with indent := st.indent - 1 }
  return r

def fresh : EmitM String := do
  let st ← get
  set { st with next := st.next + 1 }
  return "t" ++ toString st.next

def emitFail : EmitM Unit := do
  withIndent (emitLine (← read).fail)

def bind (rhs : String) : EmitM String := do
  let t ← fresh
  emitLine (t ++ " := " ++ rhs)
  return t

def cmpOp : CmpOp → String
  | .eq => "==" | .ne => "!=" | .lt => "<" | .le => "<=" | .gt => ">" | .ge => ">="

/-- A query whose body can be undefined returns `(value, ok)`. -/
partial def mayFail : Expr → Bool
  | .sub _ _ | .aget _ _ | .aput _ _ _ => true
  | .cmp _ a b | .add a b | .and a b | .or a b | .get a b | .mem a b | .insert a b | .erase a b =>
    mayFail a || mayFail b
  | .not a | .setOf _ a | .mapOf _ a => mayFail a
  | .ite a b c | .put a b c | .afill a b c | .any a b c | .first a b c => mayFail a || mayFail b || mayFail c
  | _ => false

def typeOf (e : Expr) : EmitM ETy := do
  let c ← read
  match infer c.m c.args (c.bvars.map Prod.snd) e with
  | some t => return t
  | none => throw s!"ill-typed expression {repr e}"

/-- A rendered Go expression paired with its Go operator precedence:
1 = `||`, 2 = `&&`, 3 = comparison, 4 = `+`/`-`, 6 = unary `!`, 7 = atom/call/index.
`tight` matches `gofmt`'s no-space formatting for additive subexpressions inside
lower-precedence binary operators (e.g., `a+b < c`). -/
structure GoExpr where
  code : String
  tight : String := code
  prec : Nat
  deriving Repr, Inhabited

def atomExpr (s : String) : GoExpr := ⟨s, s, 7⟩

def wrapPrec (minPrec : Nat) (e : GoExpr) : String :=
  if e.prec < minPrec then "(" ++ e.code ++ ")" else e.code

def wrapPrecTight (minPrec : Nat) (e : GoExpr) : String :=
  if e.prec < minPrec then "(" ++ e.code ++ ")" else e.tight

partial def collectPureAnd : Expr → List Expr
  | .and a b => if !mayFail a && !mayFail b then collectPureAnd a ++ collectPureAnd b else [.and a b]
  | e => [e]

partial def collectPureOr : Expr → List Expr
  | .or a b => if !mayFail a && !mayFail b then collectPureOr a ++ collectPureOr b else [.or a b]
  | e => [e]

/-- Runs `k` at `indent + 1`, returning its result and emitted lines while
keeping the fresh-variable counter monotonic. -/
def captureNested (k : EmitM α) : EmitM (α × Array String) := do
  let c ← read
  let st ← get
  let (r, sub) ← (k.run c).run { lines := #[], indent := st.indent + 1, next := st.next }
  set { st with next := sub.next }
  return (r, sub.lines)

mutual
/-- Emits any required statements for `e` and returns a Go expression with its precedence. -/
partial def emitExprPrec (e : Expr) : EmitM GoExpr := do
  let c ← read
  match e with
  | .boolLit b => return atomExpr (if b then "true" else "false")
  | .enumLit en ct => return atomExpr (goCtor en ct)
  | .natLit n => return atomExpr ("uint64(" ++ toString n ++ ")")
  | .field f => return atomExpr ("s." ++ capitalize f)
  | .param x => return atomExpr ("uint64(p." ++ capitalize x ++ ")")
  | .arg a => return atomExpr (c.argRef a)
  | .cmp op a b => do
    let ty ← typeOf a
    let x ← emitExprPrec a; let y ← emitExprPrec b
    -- Go slices are not comparable: arrays compare by content.
    match ty, op with
    | .arr _, .eq => return atomExpr ("slices.Equal(" ++ x.code ++ ", " ++ y.code ++ ")")
    | .arr _, .ne =>
      let s := "!slices.Equal(" ++ x.code ++ ", " ++ y.code ++ ")"
      return ⟨s, s, 6⟩
    | _, _ =>
      let s := wrapPrecTight 4 x ++ " " ++ cmpOp op ++ " " ++ wrapPrecTight 4 y
      return ⟨s, s, 3⟩
  | .add a b => do
    let x ← emitExprPrec a; let y ← emitExprPrec b
    return ⟨wrapPrec 4 x ++ " + " ++ wrapPrec 4 y, wrapPrecTight 4 x ++ "+" ++ wrapPrecTight 4 y, 4⟩
  | .sub a b => do
    let x ← emitBound a; let y ← emitBound b
    emitLine ("if " ++ x ++ " < " ++ y ++ " {"); emitFail; emitLine "}"
    let t ← bind (x ++ " - " ++ y)
    return atomExpr t
  | .and a b => do
    -- Preserve Lean's non-short-circuiting semantics whenever either operand may fail.
    if mayFail a || mayFail b then
      let x ← emitBound a; let y ← emitBound b
      let s := x ++ " && " ++ y
      return ⟨s, s, 2⟩
    else
      let parts ← (collectPureAnd (.and a b)).mapM emitExprPrec
      let dedup := parts.foldl (fun acc p => if acc.any (·.code == p.code) then acc else acc ++ [p]) []
      match dedup with
      | [one] => return one
      | ps =>
        let s := " && ".intercalate (ps.map (wrapPrec 2))
        return ⟨s, s, 2⟩
  | .or a b => do
    if mayFail a || mayFail b then
      let x ← emitBound a; let y ← emitBound b
      let s := x ++ " || " ++ y
      return ⟨s, s, 1⟩
    else
      let parts ← (collectPureOr (.or a b)).mapM emitExprPrec
      let dedup := parts.foldl (fun acc p => if acc.any (·.code == p.code) then acc else acc ++ [p]) []
      match dedup with
      | [one] => return one
      | ps =>
        let s := " || ".intercalate (ps.map (wrapPrec 1))
        return ⟨s, s, 1⟩
  | .not a => do
    let x ← emitExprPrec a
    let s := "!" ++ wrapPrec 6 x
    return ⟨s, s, 6⟩
  | .ite _ _ _ => do
    let ty ← typeOf e
    let t ← fresh
    emitLine ("var " ++ t ++ " " ++ goType ty)
    emitAssign t e
    return atomExpr t
  | .get a k => do
    let x ← emitBound a; let y ← emitExprPrec k
    return atomExpr (x ++ "[" ++ y.code ++ "]")
  | .put a k v => do
    let x ← emitExprPrec a; let y ← emitExprPrec k; let z ← emitExprPrec v
    let t ← bind x.code
    emitLine (t ++ "[" ++ y.code ++ "] = " ++ z.code)
    return atomExpr t
  | .mem s x => do
    let a ← emitBound s; let b ← emitExprPrec x
    return atomExpr (a ++ ".Has(" ++ b.code ++ ")")
  | .insert s x => do
    let a ← emitBound s; let b ← emitExprPrec x
    return atomExpr (a ++ ".With(" ++ b.code ++ ")")
  | .erase s x => do
    let a ← emitBound s; let b ← emitExprPrec x
    return atomExpr (a ++ ".Without(" ++ b.code ++ ")")
  | .aget a i => do
    let x ← emitBound a; let y ← emitBound i
    emitLine ("if " ++ y ++ " >= uint64(len(" ++ x ++ ")) {"); emitFail; emitLine "}"
    return atomExpr (x ++ "[" ++ y ++ "]")
  | .aput a i v => do
    let x ← emitBound a; let y ← emitBound i; let z ← emitExprPrec v
    emitLine ("if " ++ y ++ " >= uint64(len(" ++ x ++ ")) {"); emitFail; emitLine "}"
    let t ← bind ("slices.Clone(" ++ x ++ ")")
    emitLine (t ++ "[" ++ y ++ "] = " ++ z.code)
    return atomExpr t
  | .afill a lo v => do
    let ty ← typeOf a
    let x ← emitExprPrec a; let y ← emitBound lo; let z ← emitBound v
    let t ← match ty with
      | .arr _ => bind ("slices.Clone(" ++ x.code ++ ")")
      | _ => bind x.code
    let i ← fresh
    emitLine ("for " ++ i ++ " := range " ++ t ++ " {")
    withIndent do
      emitLine ("if uint64(" ++ i ++ ") >= " ++ y ++ " {")
      withIndent (emitLine (t ++ "[" ++ i ++ "] = " ++ z))
      emitLine "}"
    emitLine "}"
    return atomExpr t
  | .any lo hi body => do
    let l ← emitExprPrec lo; let h ← emitBound hi
    let t ← bind "false"
    let i ← fresh
    emitLine ("for " ++ i ++ " := " ++ l.code ++ "; " ++ i ++ " < " ++ h ++ "; " ++ i ++ "++ {")
    withIndent do
      let b ← withReader (fun c => { c with bvars := (i, .nat) :: c.bvars }) (emitExprPrec body)
      emitLine (t ++ " = " ++ t ++ " || " ++ b.code)
    emitLine "}"
    return atomExpr t
  | .first lo hi body => do
    let l ← emitExprPrec lo; let h ← emitBound hi
    let t ← bind h
    let i ← fresh
    emitLine ("for " ++ i ++ " := " ++ l.code ++ "; " ++ i ++ " < " ++ h ++ "; " ++ i ++ "++ {")
    withIndent do
      let b ← withReader (fun c => { c with bvars := (i, .nat) :: c.bvars }) (emitExprPrec body)
      emitLine ("if " ++ wrapPrec 2 b ++ " && " ++ t ++ " == " ++ h ++ " {")
      withIndent (emitLine (t ++ " = " ++ i))
      emitLine "}"
    emitLine "}"
    return atomExpr t
  | .setOf en body => do
    let t ← fresh
    emitLine ("var " ++ t ++ " " ++ goSet en)
    let i ← fresh
    emitLine ("for " ++ i ++ " := " ++ goEnum en ++ "(0); " ++ i ++ " < " ++ goCount en ++ "; " ++ i ++ "++ {")
    withIndent do
      let b ← withReader (fun c => { c with bvars := (i, .enum en) :: c.bvars }) (emitExprPrec body)
      emitLine ("if " ++ b.code ++ " {")
      withIndent (emitLine (t ++ " = " ++ t ++ ".With(" ++ i ++ ")"))
      emitLine "}"
    emitLine "}"
    return atomExpr t
  | .mapOf k body => do
    let ty ← typeOf e
    let t ← fresh
    emitLine ("var " ++ t ++ " " ++ goType ty)
    let i ← fresh
    emitLine ("for " ++ i ++ " := " ++ goEnum k ++ "(0); " ++ i ++ " < " ++ goCount k ++ "; " ++ i ++ "++ {")
    withIndent do
      withReader (fun c => { c with bvars := (i, .enum k) :: c.bvars }) (emitAssign (t ++ "[" ++ i ++ "]") body)
    emitLine "}"
    return atomExpr t
  | .bvar k => do
    match c.bvars[k]? with
    | some (n, _) => return atomExpr n
    | none => throw s!"unbound variable {k}"

/-- Evaluates `e` to a Go atom, binding compound expressions once to a temporary. -/
partial def emitBound (e : Expr) : EmitM String := do
  let r ← emitExprPrec e
  if r.prec == 7 then return r.code else bind r.code

/-- Emits `target = e`, pushing top-level `ite` directly into branch assignments. -/
partial def emitAssign (target : String) (e : Expr) : EmitM Unit := do
  match e with
  | .ite cnd th el => do
    let x ← emitExprPrec cnd
    emitLine ("if " ++ x.code ++ " {")
    withIndent (emitAssign target th)
    emitElseAssign target el
  | _ => do
    let r ← emitExprPrec e
    emitLine (target ++ " = " ++ r.code)

partial def emitElseAssign (target : String) (e : Expr) : EmitM Unit := do
  match e with
  | .ite cnd th el => do
    let (x, pre) ← captureNested (emitExprPrec cnd)
    if pre.isEmpty then
      emitLine ("} else if " ++ x.code ++ " {")
      withIndent (emitAssign target th)
      emitElseAssign target el
    else
      emitLine "} else {"
      modify fun st => { st with lines := st.lines ++ pre }
      withIndent do
        emitLine ("if " ++ x.code ++ " {")
        withIndent (emitAssign target th)
        emitElseAssign target el
      emitLine "}"
  | _ => do
    emitLine "} else {"
    withIndent (emitAssign target e)
    emitLine "}"

/-- Emits `return e` (or `return e, true`), pushing top-level `ite` into branch returns. -/
partial def emitReturn (fails : Bool) (e : Expr) : EmitM Unit := do
  match e with
  | .ite cnd th el => do
    let x ← emitExprPrec cnd
    emitLine ("if " ++ x.code ++ " {")
    withIndent (emitReturn fails th)
    emitElseReturn fails el
  | _ => do
    let r ← emitExprPrec e
    emitLine ("return " ++ r.code ++ (if fails then ", true" else ""))

partial def emitElseReturn (fails : Bool) (e : Expr) : EmitM Unit := do
  match e with
  | .ite cnd th el => do
    let (x, pre) ← captureNested (emitExprPrec cnd)
    if pre.isEmpty then
      emitLine ("} else if " ++ x.code ++ " {")
      withIndent (emitReturn fails th)
      emitElseReturn fails el
    else
      emitLine "} else {"
      modify fun st => { st with lines := st.lines ++ pre }
      withIndent do
        emitLine ("if " ++ x.code ++ " {")
        withIndent (emitReturn fails th)
        emitElseReturn fails el
      emitLine "}"
  | _ => do
    emitLine "} else {"
    withIndent (emitReturn fails e)
    emitLine "}"
end

/-- Refuses a value outside the declared bound (`Ty.conforms`). -/
def emitBoundCheck (atom : String) : Ty → EmitM Unit
  | .scalar (.nat b) => do
    emitLine ("if " ++ atom ++ " > uint64(p." ++ capitalize b ++ ") {"); emitFail; emitLine "}"
  | .map _ (.nat b) | .arr _ (.scalar (.nat b)) => do
    emitLine ("for _, v := range " ++ atom ++ " {")
    withIndent do
      emitLine ("if v > uint64(p." ++ capitalize b ++ ") {"); emitFail; emitLine "}"
    emitLine "}"
  | _ => pure ()

/-- Refuses an array whose length is not its parameter. -/
def emitLengthCheck (atom : String) : Ty → EmitM Unit
  | .arr b _ => do
    emitLine ("if uint64(len(" ++ atom ++ ")) != uint64(p." ++ capitalize b ++ ") {"); emitFail; emitLine "}"
  | _ => pure ()

def runEmitAt (indent : Nat) (c : EmitCtx) (k : EmitM α) : Except String (α × Array String) := do
  let (r, st) ← (k.run c).run { indent }
  return (r, st.lines)

def runEmit (c : EmitCtx) (k : EmitM α) : Except String (α × Array String) :=
  runEmitAt 1 c k

/-! ## Declarations -/

/-- The enums of the sets a type mentions. -/
def tySets : Ty → List String
  | .set e => [e]
  | .arr _ t => tySets t
  | _ => []

def eTySets : ETy → List String
  | .set e => [e]
  | .arr t => eTySets t
  | _ => []

/-- The enums of the set comprehensions in an expression. -/
partial def exprSets : Expr → List String
  | .setOf e body => e :: exprSets body
  | .mapOf _ body => exprSets body
  | .cmp _ a b | .add a b | .sub a b | .and a b | .or a b | .get a b | .mem a b | .insert a b
  | .erase a b | .aget a b => exprSets a ++ exprSets b
  | .not a => exprSets a
  | .ite a b c | .put a b c | .aput a b c | .afill a b c | .any a b c | .first a b c =>
    exprSets a ++ exprSets b ++ exprSets c
  | _ => []

def machineExprs (m : Machine) : List Expr :=
  m.events.flatMap (fun ev => ev.guard :: ev.assigns.map Prod.snd) ++ m.queries.map QueryDecl.body

def setEnums (m : Machine) : List String :=
  let used := m.fields.flatMap (tySets ·.ty) ++ m.queries.flatMap (eTySets ·.ty) ++
    m.events.flatMap (fun ev => ev.args.flatMap (tySets ·.ty)) ++ (machineExprs m).flatMap exprSets
  m.enums.map EnumDecl.name |>.filter used.contains



def enumDecl (d : EnumDecl) : List String :=
  let t := goEnum d.name
  ["// " ++ t ++ " enumerates the " ++ d.name ++ " values.", "type " ++ t ++ " uint8", "",
    "// " ++ t ++ " values.", "const ("] ++
  ((List.range d.ctors.length).zip d.ctors |>.map fun (i, c) =>
    "\t" ++ goCtor d.name c ++ (if i = 0 then " " ++ t ++ " = iota" else "")) ++
  [")", "", "// " ++ goCount d.name ++ " is the number of " ++ t ++ " values.",
    "const " ++ goCount d.name ++ " = " ++ toString d.ctors.length, ""]

def setDecl (e : String) : List String :=
  let s := goSet e
  let t := goEnum e
  ["// " ++ s ++ " is a set of " ++ t ++ " values, one bit per value.", "type " ++ s ++ " uint64", "",
    "// Has reports whether v is in the set.", "func (s " ++ s ++ ") Has(v " ++ t ++ ") bool {",
    "\treturn s&(1<<v) != 0", "}", "",
    "// With returns the set with v added.", "func (s " ++ s ++ ") With(v " ++ t ++ ") " ++ s ++ " {",
    "\treturn s | 1<<v", "}", "",
    "// Without returns the set with v removed.", "func (s " ++ s ++ ") Without(v " ++ t ++ ") " ++ s ++ " {",
    "\treturn s &^ (1 << v)", "}", ""]

def eventStruct (ev : EventDecl) : List String :=
  let n := capitalize ev.name
  ["// " ++ n ++ " is the " ++ ev.name ++ " event."] ++
  (if ev.args.isEmpty then ["type " ++ n ++ " struct{}"]
   else ["type " ++ n ++ " struct {"] ++
     structLines (ev.args.map fun a => (capitalize a.name, goType a.ty.erase)) ++ ["}"]) ++
  ["", "func (" ++ n ++ ") isEvent() {}", ""]

def argCheck (a : ArgDecl) : EmitM Unit := do
  let r := "ev." ++ capitalize a.name
  match a.ty with
  | .scalar (.enum e) => do emitLine ("if " ++ r ++ " >= " ++ goCount e ++ " {"); emitFail; emitLine "}"
  | .scalar (.nat b) => do emitLine ("if " ++ r ++ " > uint64(p." ++ capitalize b ++ ") {"); emitFail; emitLine "}"
  | .set e => do emitLine ("if " ++ r ++ ">>" ++ goCount e ++ " != 0 {"); emitFail; emitLine "}"
  | _ => pure ()

def emitGuard (g : Expr) : EmitM Unit := do
  match g with
  | .boolLit true => pure ()
  | .not inner => do
    let x ← emitExprPrec inner
    emitLine ("if " ++ x.code ++ " {"); emitFail; emitLine "}"
  | _ => do
    let x ← emitExprPrec g
    emitLine ("if !" ++ wrapPrec 6 x ++ " {"); emitFail; emitLine "}"

def needsAssignCheck : Ty → Bool
  | .scalar (.nat _) | .map _ (.nat _) | .arr _ _ => true
  | _ => false

def stepCase (m : Machine) (ev : EventDecl) : Except String (String × List String) := do
  let n := capitalize ev.name
  let c : EmitCtx := { m, args := ev.args, argRef := fun a => "ev." ++ capitalize a, fail := "return s, false" }
  let ((), body) ← runEmitAt 2 c do
    for a in ev.args do argCheck a
    emitGuard ev.guard
    if ev.assigns.isEmpty then
      emitLine "return s, true"
    else
      emitLine "next := s"
      for (f, x) in ev.assigns do
        match m.fieldTy f with
        | some t =>
          if needsAssignCheck t then
            let a ← emitBound x
            emitLengthCheck a t
            emitBoundCheck a t
            emitLine ("next." ++ capitalize f ++ " = " ++ a)
          else
            emitAssign ("next." ++ capitalize f) x
        | none => throw s!"unknown field {f}"
      emitLine "return next, true"
  return (n, body.toList)

def queryFunc (m : Machine) (q : QueryDecl) : Except String (List String) := do
  let n := capitalize q.name
  let fails := mayFail q.body
  let c : EmitCtx := { m, args := [], argRef := id, fail := "return result, false" }
  let ((), body) ← runEmit c (emitReturn fails q.body)
  let sig := if fails then "(result " ++ goType q.ty ++ ", ok bool)" else goType q.ty
  let doc := if fails then
      ["// " ++ n ++ " evaluates the " ++ q.name ++ " query; ok is false when it is undefined."]
    else ["// " ++ n ++ " evaluates the " ++ q.name ++ " query."]
  return doc ++ ["func " ++ n ++ "(s State, p Params) " ++ sig ++ " {"] ++ body.toList ++ ["}", ""]

/-- Every exported identifier must be distinct. -/
def checkNames (m : Machine) : Except String Unit := do
  let names := ["Params", "State", "Event", "Initial", "Step"] ++
    m.enums.flatMap (fun d => goEnum d.name :: goCount d.name :: d.ctors.map (goCtor d.name)) ++
    (setEnums m).map goSet ++ m.events.map (capitalize ·.name) ++ m.queries.map (capitalize ·.name)
  if !nodupB names then throw s!"generated Go identifiers collide in {m.name}: {names}"
  if m.events.isEmpty then throw s!"machine {m.name} declares no event"

def isZeroScalar : Scalar → Bool
  | .bool b => !b
  | .enum i | .nat i => i == 0

def isZeroVal : Val → Bool
  | .scalar s => isZeroScalar s
  | .map vs => vs.all isZeroScalar
  | .set bs => bs.all (!·)
  | _ => false

/-- The statements of `Initial` that set field `d`. -/
def initLines (m : Machine) (d : FieldDecl) : List String :=
  let f := "s." ++ capitalize d.name
  match d.ty with
  | .arr b t =>
    ["\t" ++ f ++ " = make(" ++ goType (.arr t.erase) ++ ", p." ++ capitalize b ++ ")"] ++
    (if isZeroVal d.init then [] else
      ["\tfor i := range " ++ f ++ " {", "\t\t" ++ f ++ "[i] = " ++ goValLit m t.erase d.init, "\t}"])
  | t =>
    if isZeroVal d.init then []
    else ["\t" ++ f ++ " = " ++ goValLit m t.erase d.init]

def header (sourcePath digest : String) : List String :=
  ["// Code generated by kander-formal; DO NOT EDIT.",
    "// Source: formal/" ++ sourcePath,
    "// Source SHA-256: " ++ digest, ""]

def kernelFile (m : Machine) (sourcePath digest : String) : Except String String := do
  if !m.wellTyped then throw s!"machine {m.name} is not well typed"
  checkNames m
  let cases ← m.events.mapM (stepCase m)
  let caseLines := cases.flatMap fun (n, ls) => ("\tcase " ++ n ++ ":") :: ls
  let usesEv := cases.any fun (_, ls) => ls.any fun l => (l.splitOn "ev.").length > 1
  let queries ← m.queries.mapM (queryFunc m)
  let inits := m.fields.flatMap (initLines m)
  let initBody := if inits.isEmpty then ["\treturn State{}"] else ["\tvar s State"] ++ inits ++ ["\treturn s"]
  let lines := header sourcePath digest ++
    ["// Package " ++ m.name ++ " is the decision kernel of the " ++ m.name ++ " state machine,",
      "// generated from its Lean definition.",
      "package " ++ m.name, ""] ++
    (if (caseLines ++ queries.flatten).any (fun l => (l.splitOn "slices.").length > 1)
      then ["import \"slices\"", ""] else []) ++
    m.enums.flatMap enumDecl ++ (setEnums m).flatMap setDecl ++
    ["// Params holds the machine parameters.", "type Params struct {"] ++
    structLines (m.params.map fun x => (capitalize x, "uint32")) ++ ["}", "",
    "// State holds the machine state.", "type State struct {"] ++
    structLines (m.fields.map fun d => (capitalize d.name, goType d.ty.erase)) ++ ["}", "",
    "// Event is one of the event types of this package.", "type Event interface {", "\tisEvent()", "}", ""] ++
    m.events.flatMap eventStruct ++
    ["// Initial returns the initial state.", "func Initial(p Params) State {"] ++
    initBody ++
    ["}", "",
      "// Step applies e to s. A refused event returns s unchanged and false.",
      "func Step(s State, e Event, p Params) (State, bool) {",
      if usesEv then "\tswitch ev := e.(type) {" else "\tswitch e.(type) {"] ++
    caseLines ++
    ["\t}", "\treturn s, false", "}", ""] ++
    queries.flatten
  -- Drop the trailing blank line so the file ends with exactly one newline.
  return "\n".intercalate (lines.dropLast) ++ "\n"

end KanderFormal.Gen

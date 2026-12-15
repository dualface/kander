import KanderFormal.Proofs.Scalar
import Lean.Elab.Tactic.Basic
import Lean.Meta.Tactic.Simp.Types
import Lean.Meta.Tactic.Simp.Simproc

namespace KanderFormal.Proofs.ProofKit

open KanderFormal KanderFormal.Proofs.Scalar

theorem bind_ite_none {α β : Type} (c : Prop) [Decidable c] (x : Option α) (f : α → Option β) :
    (if c then x else none).bind f = if c then x.bind f else none := by split <;> rfl

theorem bind_ite_none_left {α β : Type} (c : Prop) [Decidable c] (x : Option α) (f : α → Option β) :
    (if c then none else x).bind f = if c then none else x.bind f := by split <;> rfl

theorem ite_some_some {α : Type} (c : Prop) [Decidable c] (a b : α) :
    (if c then some a else some b) = some (if c then a else b) := by split <;> rfl

theorem ite_val_scalar (c : Prop) [Decidable c] (a b : Scalar) :
    (if c then Val.scalar a else Val.scalar b) = Val.scalar (if c then a else b) := by split <;> rfl

theorem ite_scalar_bool (c : Prop) [Decidable c] (a b : Bool) :
    (if c then Scalar.bool a else Scalar.bool b) = Scalar.bool (if c then a else b) := by split <;> rfl

theorem ite_scalar_nat (c : Prop) [Decidable c] (a b : Nat) :
    (if c then Scalar.nat a else Scalar.nat b) = Scalar.nat (if c then a else b) := by split <;> rfl

theorem ite_scalar_enum (c : Prop) [Decidable c] (a b : Nat) :
    (if c then Scalar.enum a else Scalar.enum b) = Scalar.enum (if c then a else b) := by split <;> rfl

theorem ite_boolV (c : Prop) [Decidable c] (a b : Bool) :
    (if c then boolV a else boolV b) = boolV (if c then a else b) := by split <;> rfl

theorem ite_natV (c : Prop) [Decidable c] (a b : Nat) :
    (if c then natV a else natV b) = natV (if c then a else b) := by split <;> rfl

theorem ite_enumV (c : Prop) [Decidable c] (a b : Nat) :
    (if c then enumV a else enumV b) = enumV (if c then a else b) := by split <;> rfl

def iteBind {α : Type} (v : Val) (t e : Option α) : Option α :=
  match v with
  | .scalar (.bool b) => if b = true then t else e
  | _ => none

theorem eval_ite_bind (env : Env) (c t e : Expr) :
    eval env (.ite c t e) = (eval env c).bind fun x => iteBind x (eval env t) (eval env e) := by
  simp only [eval]
  congr 1; funext x
  cases x with
  | scalar s => cases s with | bool b => cases b <;> rfl | _ => rfl
  | _ => rfl

theorem iteBind_bool (b : Bool) {α : Type} (t e : Option α) :
    iteBind (Val.scalar (.bool b)) t e = if b = true then t else e := rfl

theorem iteBind_ite {α : Type} (c : Prop) [Decidable c] (v1 v2 : Val) (t e : Option α) :
    iteBind (if c then v1 else v2) t e = if c then iteBind v1 t e else iteBind v2 t e := by split <;> rfl

theorem ite_eq_ite_iff {α : Type} {P Q : Prop} [Decidable P] [Decidable Q] {a a' b : α}
    (hiff : P ↔ Q) (heq : P → a = a') : (if P then a else b) = if Q then a' else b := by
  by_cases h : P
  · simp [h, hiff.mp h, heq h]
  · simp [h, show ¬Q from fun hq => h (hiff.mpr hq)]

theorem ite_eq_ite_of_iff {α : Type} {P Q : Prop} [Decidable P] [Decidable Q] {a b : α}
    (hiff : P ↔ Q) : (if P then a else b) = if Q then a else b :=
  ite_eq_ite_iff hiff fun _ => rfl

theorem ite_some {α : Type} {c : Prop} [Decidable c] {a b : α}
    (h : (if c then some a else none) = some b) : c ∧ a = b := by
  split at h
  · exact ⟨‹_›, Option.some.inj h⟩
  · cases h

theorem ite_some_enc {α : Type} {enc : α → State} {c : Prop} [Decidable c] {z : α} {s' : State}
    (h : (if c then some (enc z) else none) = some s') : c ∧ s' = enc z := by
  split at h
  · exact ⟨‹_›, (Option.some.inj h).symm⟩
  · cases h

theorem ite_none {α : Type} {c : Prop} [Decidable c] {v : α} (h : ¬c) :
    (if c then some v else none) = none := by simp [h]

theorem ite_ne_none_iff {α : Type} {c : Prop} [Decidable c] {v : α} :
    (if c then some v else none) ≠ none ↔ c := by by_cases h : c <;> simp [h]

theorem conforms_field_bool {m : Machine} {p : Params} {s : State} {f : String} {v : Val}
    (hc : ∀ f v, lookup f s = some v → ∃ t, m.fieldTy f = some t ∧ t.conforms m p v = true)
    (hl : lookup f s = some v) (ht : m.fieldTy f = some (.scalar .bool)) : ∃ b, v = boolV b := by
  obtain ⟨t, ht', c⟩ := hc f v hl; cases ht.symm.trans ht'; exact conforms_bool c

theorem conforms_field_nat {m : Machine} {p : Params} {s : State} {f b : String} {v : Val}
    (hc : ∀ f v, lookup f s = some v → ∃ t, m.fieldTy f = some t ∧ t.conforms m p v = true)
    (hl : lookup f s = some v) (ht : m.fieldTy f = some (.scalar (.nat b))) : ∃ n, v = natV n ∧ n ≤ p b := by
  obtain ⟨t, ht', c⟩ := hc f v hl; cases ht.symm.trans ht'; exact conforms_nat c

theorem conforms_field_enum {m : Machine} {p : Params} {s : State} {f e : String} {v : Val} {k : Nat}
    (hc : ∀ f v, lookup f s = some v → ∃ t, m.fieldTy f = some t ∧ t.conforms m p v = true)
    (hl : lookup f s = some v) (ht : m.fieldTy f = some (.scalar (.enum e)))
    (hk : m.enumSize e = some k) : ∃ i, v = enumV i ∧ i < k := by
  obtain ⟨t, ht', c⟩ := hc f v hl; cases ht.symm.trans ht'; exact conforms_enum hk c

theorem conforms_field_set {m : Machine} {p : Params} {s : State} {f e : String} {v : Val} {k : Nat}
    (hc : ∀ f v, lookup f s = some v → ∃ t, m.fieldTy f = some t ∧ t.conforms m p v = true)
    (hl : lookup f s = some v) (ht : m.fieldTy f = some (.set e))
    (hk : m.enumSize e = some k) : ∃ bs, v = .set bs ∧ bs.length = k := by
  obtain ⟨t, ht', c⟩ := hc f v hl; cases ht.symm.trans ht'; exact conforms_set hk c

theorem conforms_field_map_enum {m : Machine} {p : Params} {s : State} {f k e : String} {v : Val} {nk ne : Nat}
    (hc : ∀ f v, lookup f s = some v → ∃ t, m.fieldTy f = some t ∧ t.conforms m p v = true)
    (hl : lookup f s = some v) (ht : m.fieldTy f = some (.map k (.enum e)))
    (hk : m.enumSize k = some nk) (he : m.enumSize e = some ne) :
    ∃ is : List Nat, v = .map (is.map Scalar.enum) ∧ is.length = nk ∧ ∀ i ∈ is, i < ne := by
  obtain ⟨t, ht', c⟩ := hc f v hl; cases ht.symm.trans ht'; exact conforms_map_enum hk he c

theorem bool_cons {m : Machine} {p : Params} {n : String} {ds : List ArgDecl} {vs : List Val}
    {args : List (String × Val)}
    (h : bindArgs m p ({ name := n, ty := .scalar .bool } :: ds) vs = some args) :
    ∃ b vs' args', vs = boolV b :: vs' ∧ bindArgs m p ds vs' = some args' := by
  obtain ⟨v, vs', a, rfl, c, h', -⟩ := bindArgs_cons h
  obtain ⟨b, rfl⟩ := conforms_bool c
  exact ⟨b, vs', a, rfl, h'⟩

theorem nat_cons {m : Machine} {p : Params} {n b : String} {ds : List ArgDecl} {vs : List Val}
    {args : List (String × Val)}
    (h : bindArgs m p ({ name := n, ty := .scalar (.nat b) } :: ds) vs = some args) :
    ∃ k vs' args', vs = natV k :: vs' ∧ k ≤ p b ∧ bindArgs m p ds vs' = some args' := by
  obtain ⟨v, vs', a, rfl, c, h', -⟩ := bindArgs_cons h
  obtain ⟨k, rfl, hle⟩ := conforms_nat c
  exact ⟨k, vs', a, rfl, hle, h'⟩

theorem enum_cons {m : Machine} {p : Params} {n e : String} {k : Nat} {ds : List ArgDecl} {vs : List Val}
    {args : List (String × Val)} (hk : m.enumSize e = some k)
    (h : bindArgs m p ({ name := n, ty := .scalar (.enum e) } :: ds) vs = some args) :
    ∃ i vs' args', vs = enumV i :: vs' ∧ i < k ∧ bindArgs m p ds vs' = some args' := by
  obtain ⟨v, vs', a, rfl, c, h', -⟩ := bindArgs_cons h
  obtain ⟨i, rfl, hlt⟩ := conforms_enum hk c
  exact ⟨i, vs', a, rfl, hlt, h'⟩

theorem set_cons {m : Machine} {p : Params} {n e : String} {k : Nat} {ds : List ArgDecl} {vs : List Val}
    {args : List (String × Val)} (hk : m.enumSize e = some k)
    (h : bindArgs m p ({ name := n, ty := .set e } :: ds) vs = some args) :
    ∃ bs vs' args', vs = .set bs :: vs' ∧ bs.length = k ∧ bindArgs m p ds vs' = some args' := by
  obtain ⟨v, vs', a, rfl, c, h', -⟩ := bindArgs_cons h
  obtain ⟨bs, rfl, hlen⟩ := conforms_set hk c
  exact ⟨bs, vs', a, rfl, hlen, h'⟩

private def whnfDef (e : Lean.Expr) : Lean.Meta.MetaM Lean.Expr :=
  Lean.Meta.withTransparency .default (Lean.Meta.whnf e)

private def strLit? : Lean.Expr → Option String
  | .lit (.strVal s) => some s
  | _ => none

private partial def whnfNatVal (e : Lean.Expr) : Lean.Meta.MetaM (Option Nat) := do
  let e ← whnfDef e
  match e with
  | .lit (.natVal n) => return some n
  | _ =>
    if e.isConstOf ``Nat.zero then return some 0
    else if e.isAppOfArity ``Nat.succ 1 then return (← whnfNatVal e.appArg!).map (· + 1)
    else return none

private partial def whnfStringList (e : Lean.Expr) : Lean.Meta.MetaM Lean.Expr := do
  let e ← whnfDef e
  if e.isAppOfArity ``List.cons 3 then
    return Lean.mkApp3 e.getAppFn (e.getArg! 0) (← whnfDef (e.getArg! 1)) (← whnfStringList (e.getArg! 2))
  else return e

private def whnfSTy (e : Lean.Expr) : Lean.Meta.MetaM Lean.Expr := do
  let e ← whnfDef e
  if e.isAppOfArity ``STy.enum 1 || e.isAppOfArity ``STy.nat 1 then
    return Lean.mkApp e.appFn! (← whnfDef e.appArg!)
  else return e

private partial def whnfTy (e : Lean.Expr) : Lean.Meta.MetaM Lean.Expr := do
  let e ← whnfDef e
  if e.isAppOfArity ``Ty.scalar 1 then return Lean.mkApp e.appFn! (← whnfSTy e.appArg!)
  else if e.isAppOfArity ``Ty.map 2 then
    return Lean.mkApp2 e.getAppFn (← whnfDef (e.getArg! 0)) (← whnfSTy (e.getArg! 1))
  else if e.isAppOfArity ``Ty.set 1 then return Lean.mkApp e.appFn! (← whnfDef e.appArg!)
  else if e.isAppOfArity ``Ty.arr 2 then
    return Lean.mkApp2 e.getAppFn (← whnfDef (e.getArg! 0)) (← whnfTy (e.getArg! 1))
  else return e

private def isExprCtor (e : Lean.Expr) : Bool :=
  match e.getAppFn.constName? with
  | some n => n.getPrefix == ``KanderFormal.Expr
  | none => false

private def evalEnumSizeLit (mExpr eExpr : Lean.Expr) : Lean.Meta.MetaM (String × Nat) := do
  let some eName := strLit? eExpr | Lean.throwError "expected string literal enum name"
  let szR ← whnfDef (Lean.mkApp2 (Lean.mkConst ``Machine.enumSize) mExpr eExpr)
  let some sz ← (if szR.isAppOfArity ``Option.some 2 then whnfNatVal szR.appArg! else pure none)
    | Lean.throwError "could not evaluate enumSize for {eName}"
  return (eName, sz)

dsimproc_decl kanderFindEvent (Machine.findEvent _ _) := fun e => do
  let args := e.getAppArgs
  if args.size != 2 || (strLit? args[1]!).isNone then return .continue
  let r ← whnfDef e
  if r.isAppOfArity ``Option.some 2 || r.isAppOfArity ``Option.none 1 then return .done r
  return .continue

dsimproc_decl kanderEnumSize (Machine.enumSize _ _) := fun e => do
  let args := e.getAppArgs
  if args.size != 2 || (strLit? args[1]!).isNone then return .continue
  let r ← whnfDef e
  if r.isAppOfArity ``Option.some 2 then
    match ← whnfNatVal r.appArg! with
    | some n => return .done (Lean.mkApp r.appFn! (Lean.mkNatLit n))
    | none => return .continue
  else if r.isAppOfArity ``Option.none 1 then return .done r
  return .continue

dsimproc_decl kanderCtorsOf (Machine.ctorsOf _ _) := fun e => do
  let args := e.getAppArgs
  if args.size != 2 || (strLit? args[1]!).isNone then return .continue
  let r ← whnfDef e
  if r.isAppOfArity ``Option.some 2 then return .done (Lean.mkApp r.appFn! (← whnfStringList r.appArg!))
  else if r.isAppOfArity ``Option.none 1 then return .done r
  return .continue

dsimproc_decl kanderFieldTy (Machine.fieldTy _ _) := fun e => do
  let args := e.getAppArgs
  if args.size != 2 || (strLit? args[1]!).isNone then return .continue
  let r ← whnfDef e
  if r.isAppOfArity ``Option.some 2 then return .done (Lean.mkApp r.appFn! (← whnfTy r.appArg!))
  else if r.isAppOfArity ``Option.none 1 then return .done r
  return .continue

dsimproc_decl kanderEventArgs (EventDecl.args _) := fun e => do
  let r ← whnfDef e
  if r.isAppOfArity ``List.nil 1 || r.isAppOfArity ``List.cons 3 then return .visit r
  return .continue

dsimproc_decl kanderEventGuard (EventDecl.guard _) := fun e => do
  let r ← whnfDef e
  if isExprCtor r then return .visit r
  return .continue

dsimproc_decl kanderEventAssigns (EventDecl.assigns _) := fun e => do
  let r ← whnfDef e
  if r.isAppOfArity ``List.nil 1 || r.isAppOfArity ``List.cons 3 then return .visit r
  return .continue

dsimproc_decl kanderEvalExpr (eval _ _) := fun e => do
  let args := e.getAppArgs
  if args.size != 2 || isExprCtor args[1]! then return .continue
  let r ← whnfDef args[1]!
  if isExprCtor r then return .visit (Lean.mkApp2 e.getAppFn args[0]! r)
  return .continue

dsimproc_decl kanderBindArgs (bindArgs _ _ _ _) := fun e => do
  let args := e.getAppArgs
  if args.size != 4 then return .continue
  let ds := args[2]!
  let ds' ← if ds.isAppOfArity ``List.nil 1 || ds.isAppOfArity ``List.cons 3 then pure ds else whnfDef ds
  if ds'.isAppOfArity ``List.cons 3 then
    let d := ds'.getArg! 1
    let d' ← if d.isAppOfArity ``ArgDecl.mk 2 then pure d else whnfDef d
    if d'.isAppOfArity ``ArgDecl.mk 2 then
      let dNew := Lean.mkApp2 d'.getAppFn (← whnfDef (d'.getArg! 0)) (← whnfTy (d'.getArg! 1))
      let dsNew := Lean.mkApp3 ds'.getAppFn (ds'.getArg! 0) dNew (ds'.getArg! 2)
      if dsNew != ds then return .visit (Lean.mkApp4 e.getAppFn args[0]! args[1]! dsNew args[3]!)
  else if ds'.isAppOfArity ``List.nil 1 && ds' != ds then
    return .visit (Lean.mkApp4 e.getAppFn args[0]! args[1]! ds' args[3]!)
  return .continue

dsimproc_decl kanderAssigns (evalAssigns _ _) := fun e => do
  let args := e.getAppArgs
  if args.size != 2 then return .continue
  let as := args[1]!
  let as' ← if as.isAppOfArity ``List.nil 1 || as.isAppOfArity ``List.cons 3 then pure as else whnfDef as
  if as'.isAppOfArity ``List.cons 3 then
    let hd := as'.getArg! 1
    let hd' ← if hd.isAppOfArity ``Prod.mk 4 then pure hd else whnfDef hd
    if hd'.isAppOfArity ``Prod.mk 4 then
      let hdNew := Lean.mkApp4 hd'.getAppFn (hd'.getArg! 0) (hd'.getArg! 1) (← whnfDef (hd'.getArg! 2)) (hd'.getArg! 3)
      let asNew := Lean.mkApp3 as'.getAppFn (as'.getArg! 0) hdNew (as'.getArg! 2)
      if asNew != as then return .visit (Lean.mkApp2 e.getAppFn args[0]! asNew)
  else if as'.isAppOfArity ``List.nil 1 && as' != as then
    return .visit (Lean.mkApp2 e.getAppFn args[0]! as')
  return .continue

simproc_decl kanderEvalIte (eval _ (.ite _ _ _)) := fun e => do
  let args := e.getAppArgs
  if args.size != 2 then return .continue
  let expr := args[1]!
  if expr.isAppOfArity ``Expr.ite 3 then
    let proof := Lean.mkApp4 (Lean.mkConst ``eval_ite_bind) args[0]! (expr.getArg! 0) (expr.getArg! 1) (expr.getArg! 2)
    let some (_, _, rhs) := (← Lean.Meta.inferType proof).eq? | return .continue
    return .visit { expr := rhs, proof? := some proof }
  return .continue

scoped macro "kander_step_simp" "[" ts:Lean.Parser.Tactic.simpLemma,* "]" : tactic =>
  `(tactic| simp [step, evalQuery, kanderFindEvent, kanderEnumSize, kanderCtorsOf, kanderFieldTy,
      ↓kanderEventArgs, ↓kanderEventGuard, ↓kanderEventAssigns, ↓kanderEvalExpr, ↓kanderBindArgs, ↓kanderAssigns,
      ↓kanderEvalIte, iteBind_bool, iteBind_ite,
      lookup, bindArgs, Ty.conforms, STy.conforms, eval, evalCmp, natAdd, natSub, boolAnd, boolOr, boolNot,
      mapGet, mapPut, setMem, setWith, arrGet, arrPut, fillFrom, indexOf, enumV, boolV, natV,
      evalAssigns, applyUpdates, gt_iff_lt, ge_iff_le,
      or_assoc, and_assoc, Bool.and_assoc, Bool.or_assoc,
      map_ite, ite_and_self, ite_ite_none, bind_ite_none, bind_ite_none_left,
      ite_some_some, ite_val_scalar, ite_scalar_bool, ite_scalar_nat, ite_scalar_enum,
      ite_boolV, ite_natV, ite_enumV, $ts,*])

scoped macro "kander_step_simp" : tactic => `(tactic| kander_step_simp [])

scoped macro "ite_close" : tactic =>
  `(tactic| first
    | rfl
    | (apply ite_eq_ite_iff
       · first | grind | (constructor <;> intro h <;> simp_all <;> omega)
       · intro _; first | rfl | (simp_all; done) | grind)
    | ((try split) <;> (try split) <;> first
        | rfl | (exfalso; simp_all; done) | (simp_all; done)
        | (exfalso; simp_all; omega) | (simp_all; omega) | grind))

scoped macro "props_close" : tactic =>
  `(tactic| (constructor <;> (intros; first | assumption | rfl | (simp_all; done) | (simp_all <;> omega) | omega | grind)))

scoped macro "props_close" "[" ts:Lean.Parser.Tactic.simpLemma,* "]" : tactic =>
  `(tactic| (constructor <;> (intros; first | assumption | rfl | (simp_all [$ts,*]; done) | (simp_all [$ts,*] <;> omega) | omega | grind)))

scoped syntax (name := proveEncInjTac) "prove_enc_inj" (ident)? : tactic

elab_rules : tactic
  | `(tactic| prove_enc_inj $[$encOpt]?) => Lean.Elab.Tactic.withMainContext do
    let some (_, lhs, rhs) := (← Lean.Elab.Tactic.getMainTarget).eq? | Lean.throwError "prove_enc_inj: expected equality"
    let some xFvar := lhs.fvarId? | Lean.throwError "prove_enc_inj: lhs must be a free variable"
    let some yFvar := rhs.fvarId? | Lean.throwError "prove_enc_inj: rhs must be a free variable"
    let lctx ← Lean.getLCtx
    let xId : Lean.TSyntax `term := Lean.mkIdent (lctx.get! xFvar).userName
    let yId : Lean.TSyntax `term := Lean.mkIdent (lctx.get! yFvar).userName
    let encTerm : Lean.TSyntax `term ← match encOpt with
      | some id => pure id
      | none => do
        let mut found : Option Lean.Name := none
        for decl in lctx do
          if decl.isImplementationDetail then continue
          if let some (_, el, er) := decl.type.eq? then
            if el.isApp && er.isApp && el.appArg! == lhs && er.appArg! == rhs then
              if let some cn := el.getAppFn.constName? then found := some cn; break
        match found with
        | some cn => pure (Lean.mkIdent cn)
        | none => Lean.throwError "prove_enc_inj: could not infer encoding function"
    Lean.Elab.Tactic.evalTactic (← `(tactic| (cases $xId:term; cases $yId:term; simp_all [$encTerm:term, boolV, enumV, natV])))

private partial def extractFields (e : Lean.Expr) : Lean.Meta.MetaM (List (String × Lean.Expr)) := do
  let e ← whnfDef e
  if e.isAppOfArity ``List.nil 1 then return []
  else if e.isAppOfArity ``List.cons 3 then
    let fd ← whnfDef (e.getArg! 1)
    if fd.isAppOfArity ``FieldDecl.mk 3 then
      let some nm := strLit? (← whnfDef (fd.getArg! 0)) | Lean.throwError "prove_shape: expected field name literal"
      return (nm, ← whnfTy (fd.getArg! 1)) :: (← extractFields (e.getArg! 2))
    else Lean.throwError "prove_shape: expected FieldDecl.mk"
  else Lean.throwError "prove_shape: expected concrete field list"

private partial def extractArgDecls (e : Lean.Expr) : Lean.Meta.MetaM (List Lean.Expr) := do
  let e ← whnfDef e
  if e.isAppOfArity ``List.nil 1 then return []
  else if e.isAppOfArity ``List.cons 3 then
    let ad ← whnfDef (e.getArg! 1)
    if ad.isAppOfArity ``ArgDecl.mk 2 then
      return (← whnfTy (ad.getArg! 1)) :: (← extractArgDecls (e.getArg! 2))
    else Lean.throwError "unpack_bindArgs: expected ArgDecl.mk"
  else Lean.throwError "unpack_bindArgs: expected concrete arg list"

private def mkStr (s : String) : Lean.TSyntax `term := Lean.Syntax.mkStrLit s
private def mkNat (n : Nat) : Lean.TSyntax `term := Lean.Syntax.mkNumLit (toString n)

scoped syntax (name := proveShapeTac) "prove_shape" : tactic

elab_rules : tactic
  | `(tactic| prove_shape) => Lean.Elab.Tactic.withMainContext do
    let mainGoal :: siblings ← Lean.Elab.Tactic.getGoals | Lean.throwError "prove_shape: no goals"
    Lean.Elab.Tactic.setGoals [mainGoal]
    let lctx ← Lean.getLCtx
    let mut found : Option (Lean.LocalDecl × Lean.Expr × Lean.Expr) := none
    for decl in lctx do
      if decl.isImplementationDetail then continue
      if decl.type.isAppOfArity ``Machine.StateConforms 3 then
        let args := decl.type.getAppArgs
        found := some (decl, args[0]!, args[2]!); break
    let some (hDecl, mExpr, sExpr) := found | Lean.throwError "prove_shape: no StateConforms hypothesis"
    let some sFvar := sExpr.fvarId? | Lean.throwError "prove_shape: state must be a free variable"
    let hId : Lean.TSyntax `term := Lean.mkIdent hDecl.userName
    let fields ← extractFields (Lean.mkApp (Lean.mkConst ``Machine.fields) mExpr)
    let nameTerms : Array (Lean.TSyntax `term) := fields.toArray.map (fun (nm, _) => mkStr nm)
    let mTerm ← Lean.PrettyPrinter.delab mExpr
    let hnId := Lean.mkIdent (Lean.Name.mkSimple "_pkhn")
    let hcId := Lean.mkIdent (Lean.Name.mkSimple "_pkhc")
    Lean.Elab.Tactic.evalTactic (← `(tactic|
      (obtain ⟨$hnId:ident, $hcId:ident⟩ := $hId:term
       have _pkhfn : ($mTerm).fields.map FieldDecl.name = [$nameTerms,*] := rfl
       rw [_pkhfn] at $hnId:ident; clear _pkhfn)))
    let mut curS : Lean.TSyntax `term := Lean.mkIdent (lctx.get! sFvar).userName
    let mut curHn := hnId
    for idx in [:fields.length] do
      let vId := Lean.mkIdent (Lean.Name.mkSimple s!"_pkv{idx}")
      let kId := Lean.mkIdent (Lean.Name.mkSimple s!"_pkk{idx}")
      let heqId := Lean.mkIdent (Lean.Name.mkSimple s!"_pkeq{idx}")
      let nextHn := Lean.mkIdent (Lean.Name.mkSimple s!"_pkhn{idx}")
      let nextS := Lean.mkIdent (Lean.Name.mkSimple s!"_pks{idx}")
      Lean.Elab.Tactic.evalTactic (← `(tactic| rcases $curS:term with _ | ⟨⟨$kId:ident, $vId:ident⟩, $nextS:ident⟩))
      let [gNil, gCons] ← Lean.Elab.Tactic.getGoals | Lean.throwError "prove_shape: unexpected rcases goals"
      Lean.Elab.Tactic.setGoals [gNil]
      Lean.Elab.Tactic.evalTactic (← `(tactic| simp at $curHn:ident))
      Lean.Elab.Tactic.setGoals [gCons]
      Lean.Elab.Tactic.evalTactic (← `(tactic|
        (simp only [List.map_cons, List.cons.injEq] at $curHn:ident
         obtain ⟨$heqId:ident, $nextHn:ident⟩ := $curHn:term; subst $heqId)))
      curS := nextS; curHn := nextHn
    Lean.Elab.Tactic.evalTactic (← `(tactic| rcases $curS:term with _ | ⟨_, _⟩))
    let [gNil, gCons] ← Lean.Elab.Tactic.getGoals | Lean.throwError "prove_shape: unexpected end goals"
    Lean.Elab.Tactic.setGoals [gCons]
    Lean.Elab.Tactic.evalTactic (← `(tactic| simp at $curHn:ident))
    Lean.Elab.Tactic.setGoals [gNil]
    Lean.Elab.Tactic.evalTactic (← `(tactic| clear $curHn))
    let mut compIds : Array (Lean.TSyntax `term) := #[]
    for idx in [:fields.length] do
      let (nm, tyE) := fields[idx]!
      let nmT := mkStr nm
      let xId := Lean.mkIdent (Lean.Name.mkSimple s!"_pkx{idx}")
      let veqId := Lean.mkIdent (Lean.Name.mkSimple s!"_pkveq{idx}")
      let hbId := Lean.mkIdent (Lean.Name.mkSimple s!"_pkb{idx}")
      if tyE.isAppOfArity ``Ty.scalar 1 then
        let st := tyE.appArg!
        if st.isConstOf ``STy.bool then
          Lean.Elab.Tactic.evalTactic (← `(tactic|
            (obtain ⟨$xId:ident, $veqId:ident⟩ := conforms_field_bool $hcId:term (by rfl) (rfl : ($mTerm).fieldTy $nmT = some (.scalar .bool)); subst $veqId)))
        else if st.isAppOfArity ``STy.nat 1 then
          let some bName := strLit? st.appArg! | Lean.throwError "prove_shape: expected nat bound literal"
          Lean.Elab.Tactic.evalTactic (← `(tactic|
            (obtain ⟨$xId:ident, $veqId:ident, $hbId:ident⟩ := conforms_field_nat $hcId:term (by rfl) (rfl : ($mTerm).fieldTy $nmT = some (.scalar (.nat $(mkStr bName)))); subst $veqId)))
        else if st.isAppOfArity ``STy.enum 1 then
          let (eName, sz) ← evalEnumSizeLit mExpr st.appArg!
          Lean.Elab.Tactic.evalTactic (← `(tactic|
            (obtain ⟨$xId:ident, $veqId:ident, $hbId:ident⟩ := conforms_field_enum $hcId:term (by rfl)
              (rfl : ($mTerm).fieldTy $nmT = some (.scalar (.enum $(mkStr eName))))
              (rfl : ($mTerm).enumSize $(mkStr eName) = some $(mkNat sz)); subst $veqId)))
        else Lean.throwError "prove_shape: unsupported scalar type"
      else if tyE.isAppOfArity ``Ty.set 1 then
        let (eName, sz) ← evalEnumSizeLit mExpr tyE.appArg!
        Lean.Elab.Tactic.evalTactic (← `(tactic|
          (obtain ⟨$xId:ident, $veqId:ident, $hbId:ident⟩ := conforms_field_set $hcId:term (by rfl)
            (rfl : ($mTerm).fieldTy $nmT = some (.set $(mkStr eName)))
            (rfl : ($mTerm).enumSize $(mkStr eName) = some $(mkNat sz)); subst $veqId)))
      else Lean.throwError "prove_shape: unsupported field type"
      compIds := compIds.push xId
    Lean.Elab.Tactic.evalTactic (← `(tactic|
      first | exact ⟨⟨$compIds,*⟩, rfl⟩ | (refine ⟨⟨$compIds,*⟩, rfl, ?_⟩; repeat (first | assumption | constructor))))
    Lean.Elab.Tactic.setGoals ((← Lean.Elab.Tactic.getGoals) ++ siblings)

scoped syntax (name := unpackBindArgsTac) "unpack_bindArgs" ident : tactic

elab_rules : tactic
  | `(tactic| unpack_bindArgs $hId:ident) => Lean.Elab.Tactic.withMainContext do
    let some decl := (← Lean.getLCtx).findFromUserName? hId.getId | Lean.throwError "unpack_bindArgs: unknown {hId}"
    let some (_, lhs, _) := (← whnfDef decl.type).eq? | Lean.throwError "unpack_bindArgs: expected equality"
    if !lhs.isAppOfArity ``bindArgs 4 then Lean.throwError "unpack_bindArgs: expected bindArgs"
    let args := lhs.getAppArgs
    let mExpr := args[0]!
    let argTys ← extractArgDecls args[2]!
    let mTerm ← Lean.PrettyPrinter.delab mExpr
    let mut curH := hId
    for idx in [:argTys.length] do
      let tyE := argTys[idx]!
      let aId := Lean.mkIdent (Lean.Name.mkSimple s!"_pka{idx}")
      let eqId := Lean.mkIdent (Lean.Name.mkSimple s!"_pkaeq{idx}")
      let hbId := Lean.mkIdent (Lean.Name.mkSimple s!"_pkhb{idx}")
      let nextH := Lean.mkIdent (Lean.Name.mkSimple s!"_pkbh{idx}")
      if tyE.isAppOfArity ``Ty.scalar 1 then
        let st := tyE.appArg!
        if st.isConstOf ``STy.bool then
          Lean.Elab.Tactic.evalTactic (← `(tactic| (obtain ⟨$aId:ident, _, _, $eqId:ident, $nextH:ident⟩ := bool_cons $curH:term; subst $eqId)))
        else if st.isAppOfArity ``STy.nat 1 then
          Lean.Elab.Tactic.evalTactic (← `(tactic| (obtain ⟨$aId:ident, _, _, $eqId:ident, $hbId:ident, $nextH:ident⟩ := nat_cons $curH:term; subst $eqId)))
        else if st.isAppOfArity ``STy.enum 1 then
          let (eName, sz) ← evalEnumSizeLit mExpr st.appArg!
          Lean.Elab.Tactic.evalTactic (← `(tactic|
            (obtain ⟨$aId:ident, _, _, $eqId:ident, $hbId:ident, $nextH:ident⟩ := enum_cons (rfl : ($mTerm).enumSize $(mkStr eName) = some $(mkNat sz)) $curH:term; subst $eqId)))
        else Lean.throwError "unpack_bindArgs: unsupported scalar arg"
      else if tyE.isAppOfArity ``Ty.set 1 then
        let (eName, sz) ← evalEnumSizeLit mExpr tyE.appArg!
        Lean.Elab.Tactic.evalTactic (← `(tactic|
          (obtain ⟨$aId:ident, _, _, $eqId:ident, $hbId:ident, $nextH:ident⟩ := set_cons (rfl : ($mTerm).enumSize $(mkStr eName) = some $(mkNat sz)) $curH:term; subst $eqId)))
      else Lean.throwError "unpack_bindArgs: unsupported arg"
      curH := nextH
    let nilEq := Lean.mkIdent (Lean.Name.mkSimple "_pknil")
    Lean.Elab.Tactic.evalTactic (← `(tactic| (obtain ⟨$nilEq:ident, -⟩ := bindArgs_nil $curH:term; subst $nilEq)))

scoped syntax (name := closeAcceptedTac) "close_accepted" : tactic

private partial def peelExists : Lean.Elab.Tactic.TacticM Unit := do
  let ty ← whnfDef (← (← Lean.Elab.Tactic.getMainGoal).getType)
  if ty.isAppOfArity ``Exists 2 then
    Lean.Elab.Tactic.evalTactic (← `(tactic| refine ⟨?_, ?_⟩))
    if let _ :: gBody :: rest ← Lean.Elab.Tactic.getGoals then
      Lean.Elab.Tactic.setGoals (gBody :: rest)
      peelExists

private partial def splitAnds (acc : List Lean.MVarId) : Lean.Elab.Tactic.TacticM (List Lean.MVarId) := do
  let g ← Lean.Elab.Tactic.getMainGoal
  let ty ← whnfDef (← g.getType)
  if ty.isAppOfArity ``And 2 then
    Lean.Elab.Tactic.evalTactic (← `(tactic| refine ⟨?_, ?_⟩))
    if let g1 :: g2 :: _ ← Lean.Elab.Tactic.getGoals then
      Lean.Elab.Tactic.setGoals [g2]
      return ← splitAnds (g1 :: acc)
  return g :: acc

private def tryCloseDisjunct : Lean.Elab.Tactic.TacticM Bool := do
  let s ← Lean.saveState
  try
    peelExists
    let parts ← splitAnds []
    let mut eqPart : Option Lean.MVarId := none
    let mut otherParts : List Lean.MVarId := []
    for p in parts do
      if (← whnfDef (← p.getType)).eq?.isSome && eqPart.isNone then eqPart := some p
      else otherParts := otherParts ++ [p]
    let some gEq := eqPart | do s.restore; return false
    Lean.Elab.Tactic.setGoals [gEq]
    Lean.Elab.Tactic.evalTactic (← `(tactic| rfl))
    for gOther in otherParts do
      Lean.Elab.Tactic.setGoals [gOther]
      Lean.Elab.Tactic.evalTactic (← `(tactic| first | assumption | rfl | omega))
    Lean.Elab.Tactic.setGoals []
    return true
  catch _ =>
    s.restore
    return false

private partial def closeAcceptedLoop : Lean.Elab.Tactic.TacticM Unit := do
  let ty ← whnfDef (← (← Lean.Elab.Tactic.getMainGoal).getType)
  if ty.isAppOfArity ``Or 2 then
    let s ← Lean.saveState
    Lean.Elab.Tactic.evalTactic (← `(tactic| left))
    if ← tryCloseDisjunct then return ()
    s.restore
    Lean.Elab.Tactic.evalTactic (← `(tactic| right))
    closeAcceptedLoop
  else if !(← tryCloseDisjunct) then
    Lean.throwError "close_accepted: failed to close accepted_cases goal"

elab_rules (kind := closeAcceptedTac) : tactic
  | `(tactic| close_accepted) => Lean.Elab.Tactic.withMainContext do
    let mainGoal :: siblings ← Lean.Elab.Tactic.getGoals | Lean.throwError "close_accepted: no goals"
    Lean.Elab.Tactic.setGoals [mainGoal]
    closeAcceptedLoop
    Lean.Elab.Tactic.setGoals ((← Lean.Elab.Tactic.getGoals) ++ siblings)

scoped syntax (name := splitFinTac) "split_fin" term ("with" ident)? : tactic

elab_rules : tactic
  | `(tactic| split_fin $hTerm:term $[with $hOpt:ident]?) => Lean.Elab.Tactic.withMainContext do
    let hType ← whnfDef (← Lean.Meta.inferType (← Lean.Elab.Term.elabTerm hTerm none))
    let some (lhs, rhs) :=
      if hType.isAppOfArity ``LT.lt 4 then some (hType.getArg! 2, hType.getArg! 3)
      else if hType.isAppOfArity ``Nat.lt 2 then some (hType.getArg! 0, hType.getArg! 1)
      else if hType.isAppOfArity ``LE.le 4 && (hType.getArg! 2).isAppOfArity ``Nat.succ 1 then
        some ((hType.getArg! 2).appArg!, hType.getArg! 3)
      else if hType.isAppOfArity ``Nat.le 2 && (hType.getArg! 0).isAppOfArity ``Nat.succ 1 then
        some ((hType.getArg! 0).appArg!, hType.getArg! 1)
      else none
      | Lean.throwError "split_fin: expected `< k` bound, got {hType}"
    let some k ← whnfNatVal rhs | Lean.throwError "split_fin: bound must reduce to Nat literal"
    if k == 0 then
      Lean.Elab.Tactic.evalTactic (← `(tactic| exact absurd $hTerm (Nat.not_lt_zero _)))
      return
    let lhsTerm ← Lean.PrettyPrinter.delab lhs
    let mut disjTerm : Lean.TSyntax `term := ← `($lhsTerm = $(mkNat (k - 1)))
    for j in [:k - 1] do
      disjTerm ← `($lhsTerm = $(mkNat (k - 2 - j)) ∨ $disjTerm)
    let hDisj := hOpt.getD (Lean.mkIdent (Lean.Name.mkSimple "_pkfin"))
    Lean.Elab.Tactic.evalTactic (← `(tactic| have $hDisj : $disjTerm := by have _ := $hTerm; omega))
    let rec splitLoop (rem : Nat) : Lean.Elab.Tactic.TacticM Unit := do
      if rem ≤ 1 then Lean.Elab.Tactic.evalTactic (← `(tactic| try subst $hDisj))
      else
        let hCase := hOpt.getD (Lean.mkIdent (Lean.Name.mkSimple s!"_pkfin_{k - rem}"))
        Lean.Elab.Tactic.evalTactic (← `(tactic| rcases $hDisj:term with $hCase:ident | $hDisj:ident))
        if let g1 :: g2 :: rest ← Lean.Elab.Tactic.getGoals then
          Lean.Elab.Tactic.setGoals [g1]
          Lean.Elab.Tactic.evalTactic (← `(tactic| try subst $hCase))
          let g1Rest ← Lean.Elab.Tactic.getGoals
          Lean.Elab.Tactic.setGoals [g2]
          splitLoop (rem - 1)
          let g2Rest ← Lean.Elab.Tactic.getGoals
          Lean.Elab.Tactic.setGoals (g1Rest ++ g2Rest ++ rest)
    splitLoop k

scoped macro "unpack_step" stepLem:term "using" encInj:term "at" h:ident "with" hCond:ident : tactic =>
  `(tactic| (
    rw [$stepLem:term] at $h:ident
    first
      | (obtain ⟨$hCond:ident, _pkEq⟩ := ite_some $h:term
         try clear $h:ident
         first
           | (have $h:ident := $encInj _pkEq.symm; clear _pkEq; try subst $h:ident)
           | (try subst _pkEq))
      | (try (split at $h:ident <;> first | contradiction | skip)
         have _pkEq := Option.some.inj $h:term
         try clear $h:ident
         first
           | (have $h:ident := $encInj _pkEq.symm; clear _pkEq; try subst $h:ident)
           | (try subst _pkEq))))

scoped macro "unpack_step" stepLem:term "using" encInj:term "at" h:ident : tactic =>
  `(tactic| (
    rw [$stepLem:term] at $h:ident
    first
      | (obtain ⟨_, _pkEq⟩ := ite_some $h:term
         try clear $h:ident
         first
           | (have $h:ident := $encInj _pkEq.symm; clear _pkEq; try subst $h:ident)
           | (try subst _pkEq))
      | (try (split at $h:ident <;> first | contradiction | skip)
         have _pkEq := Option.some.inj $h:term
         try clear $h:ident
         first
           | (have $h:ident := $encInj _pkEq.symm; clear _pkEq; try subst $h:ident)
           | (try subst _pkEq))))

scoped macro "unpack_step" stepLem:term "at" h:ident "with" hCond:ident : tactic => do
  let encInj := Lean.mkIdent `enc_inj
  `(tactic| unpack_step $stepLem using $encInj at $h with $hCond)

scoped macro "unpack_step" stepLem:term "at" h:ident : tactic => do
  let encInj := Lean.mkIdent `enc_inj
  `(tactic| unpack_step $stepLem using $encInj at $h)

scoped syntax (name := preserveInvWithTac) (priority := high) "preserve_inv" "{" term "with" sepBy(ident ":=" term, ",", ",", allowTrailingSep) "}" : tactic
scoped syntax (name := preserveInvPlainTac) "preserve_inv" term : tactic

private def runPreserveInv (hInvTerm : Lean.TSyntax `term)
    (overrides : List (Lean.Name × Lean.TSyntax `term)) : Lean.Elab.Tactic.TacticM Unit :=
  Lean.Elab.Tactic.withMainContext do
    let mainGoal :: siblings ← Lean.Elab.Tactic.getGoals | Lean.throwError "preserve_inv: no goals"
    Lean.Elab.Tactic.setGoals [mainGoal]
    let target ← whnfDef (← mainGoal.getType)
    let some structName := target.getAppFn.constName? | Lean.throwError "preserve_inv: goal is not a structure"
    let env ← Lean.getEnv
    if !Lean.isStructure env structName then Lean.throwError "preserve_inv: {structName} is not a structure"
    let fields := Lean.getStructureFields env structName
    for (fn, _) in overrides do
      if !fields.contains fn then Lean.throwError "preserve_inv: unknown field '{fn}' for '{structName}'"
    Lean.Elab.Tactic.evalTactic (← `(tactic| constructor))
    let subgoals ← Lean.Elab.Tactic.getGoals
    if subgoals.length != fields.size then Lean.throwError "preserve_inv: subgoal count mismatch"
    let mut remaining : List Lean.MVarId := []
    for (fn, g) in fields.toList.zip subgoals do
      Lean.Elab.Tactic.setGoals [g]
      match overrides.lookup fn with
      | some valTerm => Lean.Elab.Tactic.evalTactic (← `(tactic| refine $valTerm))
      | none =>
        let fnId := Lean.mkIdent fn
        let closed ← try
          Lean.Elab.Tactic.evalTactic (← `(tactic| first | exact ($hInvTerm).$fnId | (dsimp only; exact ($hInvTerm).$fnId)))
          pure (← Lean.Elab.Tactic.getGoals).isEmpty
        catch _ => pure false
        if !closed then
          try Lean.Elab.Tactic.evalTactic (← `(tactic|
            (intros; first | (dsimp only; exact ($hInvTerm).$fnId) | (simp_all; done) | (simp_all <;> omega) | omega)))
          catch _ => pure ()
      let left ← Lean.Elab.Tactic.getGoals
      for lg in left do lg.setTag fn
      remaining := remaining ++ left
    Lean.Elab.Tactic.setGoals (remaining ++ siblings)

elab_rules (kind := preserveInvWithTac) : tactic
  | `(tactic| preserve_inv { $hInvTerm:term with $[$fns:ident := $vals:term],* }) =>
    runPreserveInv hInvTerm ((fns.zip vals).toList.map fun (f, v) => (f.getId, v))

elab_rules (kind := preserveInvPlainTac) : tactic
  | `(tactic| preserve_inv $hInvTerm:term) => runPreserveInv hInvTerm []

section SelfTests

private def testIncEvent : EventDecl :=
  { name := "inc",
    args := [{ name := "go", ty := .scalar .bool }, { name := "nextMode", ty := .scalar (.enum "mode") }, { name := "delta", ty := .scalar (.nat "maxN") }],
    guard := .and (.arg "go") (.cmp .eq (.field "mode") (.enumLit "mode" "idle")),
    assigns := [("flag", .ite (.arg "go") (.boolLit true) (.field "flag")), ("mode", .arg "nextMode"), ("cnt", .add (.field "cnt") (.arg "delta"))] }

private def testResetEvent : EventDecl :=
  { name := "reset", args := [], guard := .boolLit true,
    assigns := [("flag", .boolLit false), ("mode", .enumLit "mode" "idle"), ("cnt", .natLit 0)] }

private def testMachine : Machine :=
  { name := "proofkitTest",
    enums := [{ name := "mode", ctors := ["idle", "busy", "done"] }],
    params := ["maxN"],
    fields := [{ name := "flag", ty := .scalar .bool, init := boolV false },
      { name := "mode", ty := .scalar (.enum "mode"), init := enumV 0 },
      { name := "cnt", ty := .scalar (.nat "maxN"), init := natV 0 }],
    events := [testIncEvent, testResetEvent], queries := [] }

private structure TestSt where
  flag : Bool
  mode : Nat
  cnt : Nat

private def testEnc (x : TestSt) : State :=
  [("flag", boolV x.flag), ("mode", enumV x.mode), ("cnt", natV x.cnt)]

private structure TestProps (x : TestSt) : Prop where
  modeLt : x.mode < 3
  flagIfBusy : x.mode = 1 → x.flag = true

private structure TestMultiInv (x : TestSt) (tag : Nat) : Prop where
  modeLt : x.mode < 3
  flagEq : x.flag = true
  tagPos : 0 < tag

private theorem test_dsimproc_findEvent : testMachine.findEvent "inc" = some testIncEvent := by
  simp only [kanderFindEvent]

private theorem test_dsimproc_enumSize : testMachine.enumSize "mode" = some 3 := by
  simp only [kanderEnumSize]

private theorem test_dsimproc_ctorsOf : testMachine.ctorsOf "mode" = some ["idle", "busy", "done"] := by
  simp only [kanderCtorsOf]

private theorem test_dsimproc_fieldTy : testMachine.fieldTy "cnt" = some (.scalar (.nat "maxN")) := by
  simp only [kanderFieldTy]

private theorem test_prove_enc_inj {x y : TestSt} (h : testEnc x = testEnc y) : x = y := by
  prove_enc_inj

private theorem test_prove_shape {p : Params} {s : State} (h : testMachine.StateConforms p s) :
    ∃ x : TestSt, s = testEnc x ∧ x.mode < 3 ∧ x.cnt ≤ p "maxN" := by
  prove_shape

private theorem test_step_inc (p : Params) (x : TestSt) (go : Bool) (nm d : Nat) :
    step testMachine p (testEnc x) ⟨"inc", [boolV go, enumV nm, natV d]⟩ =
      if nm < 3 ∧ d ≤ p "maxN" ∧ go = true ∧ x.mode = 0 ∧ x.cnt + d ≤ p "maxN" then
        some (testEnc { x with flag := true, mode := nm, cnt := x.cnt + d })
      else none := by
  kander_step_simp [testEnc]
  ite_close

private theorem test_step_reset (p : Params) (x : TestSt) :
    step testMachine p (testEnc x) ⟨"reset", []⟩ = some (testEnc ⟨false, 0, 0⟩) := by
  kander_step_simp [testEnc]

private theorem test_unpack_bindArgs {p : Params} {s s' : State} {e : Event}
    (h : step testMachine p s e = some s') :
    (∃ go nm d, nm < 3 ∧ d ≤ p "maxN" ∧ e = ⟨"inc", [boolV go, enumV nm, natV d]⟩) ∨
      e = ⟨"reset", []⟩ := by
  obtain ⟨ev, args, hmem, hname, hb⟩ := accepted_event h
  obtain ⟨n, vs⟩ := e
  simp only at hname hb
  subst hname
  have hcases : ev = testIncEvent ∨ ev = testResetEvent := by simpa [testMachine] using hmem
  rcases hcases with rfl | rfl <;> (unpack_bindArgs hb; close_accepted)

private theorem test_split_fin (x : TestSt) (hm : x.mode < 3) (k : Nat) (hk : k < 2) :
    x.mode + k < 4 := by
  split_fin hm
  all_goals split_fin hk
  all_goals omega

private theorem test_props_close (x : TestSt) (h : x.mode = 0) : TestProps x := by
  props_close

private theorem test_unpack_step {p : Params} {x y : TestSt} {go : Bool} {nm d : Nat}
    (h : step testMachine p (testEnc x) ⟨"inc", [boolV go, enumV nm, natV d]⟩ = some (testEnc y)) :
    y.flag = true ∧ y.mode = nm ∧ y.cnt = x.cnt + d ∧ nm < 3 := by
  unpack_step test_step_inc using test_prove_enc_inj at h with hg
  exact ⟨rfl, rfl, rfl, hg.1⟩

private theorem test_preserve_inv {x : TestSt} {tag : Nat} (hInv : TestMultiInv x tag) :
    TestMultiInv { x with cnt := x.cnt + 1 } tag ∧
    TestMultiInv { x with mode := 2, cnt := x.cnt + 1 } (tag + 1) := by
  constructor
  · preserve_inv hInv
  · preserve_inv { hInv with modeLt := by dsimp; omega, tagPos := by omega }

private theorem test_simp_no_global_simprocs :
    testMachine.findEvent "inc" = some testIncEvent ∧
    testMachine.enumSize "mode" = some 3 ∧
    testMachine.ctorsOf "mode" = some ["idle", "busy", "done"] ∧
    testMachine.fieldTy "cnt" = some (.scalar (.nat "maxN")) := by
  refine ⟨?_, ?_, ?_, ?_⟩
  · fail_if_success simp
    simp only [kanderFindEvent]
  · fail_if_success simp
    simp only [kanderEnumSize]
  · fail_if_success simp
    simp only [kanderCtorsOf]
  · fail_if_success simp
    simp only [kanderFieldTy]

private theorem test_preserve_inv_with_siblings {x : TestSt} {tag : Nat} (hInv : TestMultiInv x tag) :
    (TestMultiInv { x with cnt := x.cnt + 1 } tag ∧ True) ∧
    (TestMultiInv { x with mode := 2, cnt := x.cnt + 1 } (tag + 1) ∧ True) := by
  constructor
  constructor
  preserve_inv hInv
  trivial
  constructor
  preserve_inv { hInv with modeLt := by dsimp; omega, tagPos := by omega }
  trivial

private theorem test_poly_lemmas {x : TestSt} (c : Prop) [Decidable c]
    {s' : State} (h : (if c then some (testEnc x) else none) = some s') :
    c ∧ s' = testEnc x ∧ (if ¬c then some (testEnc x) else none) = none := by
  obtain ⟨hc, hs⟩ := ite_some_enc h
  exact ⟨hc, hs, ite_none (fun hnc => hnc hc)⟩

end SelfTests

end KanderFormal.Proofs.ProofKit

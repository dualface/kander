import KanderFormal.Obligations
import KanderFormal.Proofs.Scalar
import KanderFormal.Proofs.ProofKit
import KanderFormal.Machines.ResidualLedger

namespace KanderFormal.Proofs.ResidualLedger

open KanderFormal KanderFormal.Machines.ResidualLedger KanderFormal.Proofs.Scalar KanderFormal.Proofs.ProofKit

abbrev M := residualLedgerMachine

theorem wellTyped : M.wellTyped = true := by decide

def cert : SafetyCert M where
  Inv := M.StateConforms
  init := initial_conforms wellTyped
  step := fun _ _ _ _ h hs => step_preserves_conforms h hs

theorem reachable_inv {pr : Params} {s : State} (h : Reachable M pr s) :
    M.StateConforms pr s := cert.reachable h

def runEvent (maxW : Nat) (name : String) (args : List Val) : State × Bool :=
  run M (fun _ => maxW) (initial M (fun _ => maxW)) ⟨name, args⟩

def rejectionOf (s : State) : Option Nat :=
  match lookup "rejection" s with
  | some (.scalar (.enum i)) => some i
  | _ => none

def activationOf (s : State) : Option Nat :=
  match lookup "activationAction" s with
  | some (.scalar (.enum i)) => some i
  | _ => none

def actorOf (s : State) : Option Nat :=
  match lookup "actorOutcome" s with
  | some (.scalar (.enum i)) => some i
  | _ => none

def supersedeOf (s : State) : Option Bool :=
  match lookup "supersede" s with
  | some (.scalar (.bool b)) => some b
  | _ => none

def selectedOf (s : State) : Option Bool :=
  match lookup "selected" s with
  | some (.scalar (.bool b)) => some b
  | _ => none

theorem openActivation_spec (found schemaOK stampValid : Bool) :
    let res := runEvent 0 "openActivation" [boolV found, boolV schemaOK, boolV stampValid]
    res.2 = true ∧
    activationOf res.1 = some (if !found then 1 else if schemaOK && stampValid then 2 else 3) ∧
    rejectionOf res.1 = some (if found && !(schemaOK && stampValid) then 21 else 0) := by
  cases found <;> cases schemaOK <;> cases stampValid <;> decide

theorem activation_write_once (schemaOK stampValid : Bool) :
    activationOf (runEvent 0 "openActivation" [boolV true, boolV schemaOK, boolV stampValid]).1 ≠ some 1 := by
  cases schemaOK <;> cases stampValid <;> decide

theorem activation_damaged_refused (schemaOK stampValid : Bool)
    (hBad : !(schemaOK && stampValid) = true) :
    let res := runEvent 0 "openActivation" [boolV true, boolV schemaOK, boolV stampValid]
    activationOf res.1 = some 3 ∧ rejectionOf res.1 = some 21 := by
  cases schemaOK <;> cases stampValid <;> simp_all <;> decide

theorem resolveActor_spec (hooked callerFound callerNonblank : Bool) :
    let res := runEvent 0 "resolveActor" [boolV hooked, boolV callerFound, boolV callerNonblank]
    res.2 = true ∧
    actorOf res.1 = some (if !hooked then 1 else if !callerFound then 3 else if callerNonblank then 2 else 4) ∧
    rejectionOf res.1 = some (if hooked && !(callerFound && callerNonblank) then 22 else 0) := by
  cases hooked <;> cases callerFound <;> cases callerNonblank <;> decide

theorem hooked_never_uses_client (callerFound callerNonblank : Bool) :
    actorOf (runEvent 0 "resolveActor" [boolV true, boolV callerFound, boolV callerNonblank]).1 ≠ some 1 := by
  cases callerFound <;> cases callerNonblank <;> decide

def counterWritable64 (n : Nat) : Bool :=
  (runEvent 4294967295 "checkCounter" [natV (n / 4294967296), natV (n % 4294967296)]).2

theorem checkCounter_uint64_iff (n : Nat) (hRange : n < 2^64) :
    counterWritable64 n = decide (n + 1 < 2^64) := by
  have hi : n / 4294967296 ≤ 4294967295 := by omega
  have lo : n % 4294967296 ≤ 4294967295 := by omega
  by_cases hRoom : n + 1 < 2^64
  · have hLt : n / 4294967296 < 4294967295 ∨ n % 4294967296 < 4294967295 := by omega
    rcases hLt with h | h <;> kander_step_simp [counterWritable64, runEvent, run, hi, lo, h, hRoom]
  · have hEq : n = 18446744073709551615 := by omega
    subst hEq
    decide

theorem checkCounter_overflow_refused :
    counterWritable64 (2^64 - 1) = false := by
  rw [checkCounter_uint64_iff (2^64 - 1) (by omega)]
  decide

theorem checkCardRecord_spec (schemaOK taskMatches : Bool) (next : Nat) (hRange : next < 2^64) :
    (runEvent 4294967295 "checkCardRecord"
      [boolV schemaOK, boolV taskMatches, natV (next / 4294967296), natV (next % 4294967296)]).2 =
      (schemaOK && taskMatches && decide (next > 0)) := by
  have hi : next / 4294967296 ≤ 4294967295 := by omega
  have lo : next % 4294967296 ≤ 4294967295 := by omega
  cases schemaOK <;> cases taskMatches
  case true.true =>
    by_cases hPos : next > 0
    · have hNz : next / 4294967296 > 0 ∨ next % 4294967296 > 0 := by omega
      rcases hNz with h | h <;> kander_step_simp [runEvent, run, hi, lo, h, hPos]
    · have hZ : next = 0 := by omega
      subst hZ
      decide
  all_goals kander_step_simp [runEvent, run, hi, lo]

theorem checkLedgerSchema_spec (found schemaOK : Bool) :
    (runEvent 0 "checkLedgerSchema" [boolV found, boolV schemaOK]).2 = (!found || schemaOK) := by
  cases found <;> cases schemaOK <;> decide

theorem admitRecordState_spec :
    (List.range 6).all (fun c =>
      let res := runEvent 0 "admitRecordState" [enumV c]
      res.2 && (rejectionOf res.1 == some (if c == 1 || c == 2 then 0 else 1))) = true := by
  decide +kernel

theorem admitRecordShape_spec (noneFlag hasItems overLimit : Bool) :
    let res := runEvent 0 "admitRecordShape" [boolV noneFlag, boolV hasItems, boolV overLimit]
    res.2 = true ∧
    rejectionOf res.1 = some (if noneFlag && hasItems then 2
      else if !noneFlag && !hasItems then 3
      else if overLimit then 4
      else 0) := by
  cases noneFlag <;> cases hasItems <;> cases overLimit <;> decide

theorem admitRecordCategory_spec :
    (List.range 11).all (fun cat =>
      (runEvent 0 "admitRecordCategory" [enumV cat]).2 == decide (cat < 6)) = true := by
  decide +kernel

theorem admitAnyCategory_spec :
    (List.range 11).all (fun cat =>
      (runEvent 0 "admitAnyCategory" [enumV cat]).2 == decide (cat < 10)) = true := by
  decide +kernel

theorem supersedeOnRecord_spec (grant : Bool) :
    (List.range 3).all (fun src =>
      let res := runEvent 0 "supersedeOnRecord" [boolV grant, enumV src]
      res.2 && (supersedeOf res.1 == some (!grant && src == 0))) = true := by
  cases grant <;> decide +kernel

theorem wrapUp_grant_never_supersedes (src : Nat) (hSrc : src < 3) :
    supersedeOf (runEvent 0 "supersedeOnRecord" [boolV true, enumV src]).1 = some false := by
  match src, hSrc with
  | 0, _ => decide
  | 1, _ => decide
  | 2, _ => decide

theorem review_source_never_supersedes (grant : Bool) :
    supersedeOf (runEvent 0 "supersedeOnRecord" [boolV grant, enumV 1]).1 = some false := by
  cases grant <;> decide

theorem legacy_other_source_never_supersedes (grant : Bool) :
    supersedeOf (runEvent 0 "supersedeOnRecord" [boolV grant, enumV 2]).1 = some false := by
  cases grant <;> decide

theorem admitTriageAuthor_spec :
    [false, true].all (fun acc =>
      (List.range 4).all (fun kind =>
        [false, true].all (fun authP =>
          [false, true].all (fun decV =>
            [false, true].all (fun decNb =>
              let res := runEvent 0 "admitTriageAuthor"
                [boolV acc, enumV kind, boolV authP, boolV decV, boolV decNb]
              let want :=
                if kind == 0 || (acc && kind == 1) then 6
                else if !authP then 7
                else if kind == 3 then (if decV then 0 else 8)
                else if decNb then 9
                else 0
              res.2 && (rejectionOf res.1 == some want)))))) = true := by
  decide +kernel

theorem agent_cannot_accept_proposals (authP decV decNb : Bool) :
    rejectionOf (runEvent 0 "admitTriageAuthor"
      [boolV true, enumV 1, boolV authP, boolV decV, boolV decNb]).1 = some 6 := by
  cases authP <;> cases decV <;> cases decNb <;> decide

theorem leader_requires_decision (acc decNb : Bool) :
    rejectionOf (runEvent 0 "admitTriageAuthor"
      [boolV acc, enumV 3, boolV true, boolV false, boolV decNb]).1 = some 8 := by
  cases acc <;> cases decNb <;> decide

theorem admitTriageBatch_spec (empty overLimit : Bool) :
    let res := runEvent 0 "admitTriageBatch" [boolV empty, boolV overLimit]
    res.2 = true ∧
    rejectionOf res.1 = some (if empty then 10 else if overLimit then 11 else 0) := by
  cases empty <;> cases overLimit <;> decide

theorem admitLiveItem_spec (syntaxOK cardFound itemFound superseded : Bool) :
    let res := runEvent 0 "admitLiveItem"
      [boolV syntaxOK, boolV cardFound, boolV itemFound, boolV superseded]
    res.2 = true ∧
    rejectionOf res.1 = some (if !syntaxOK || !cardFound || !itemFound then 12
      else if superseded then 13 else 0) := by
  cases syntaxOK <;> cases cardFound <;> cases itemFound <;> cases superseded <;> decide

theorem admitTriageRecord_spec :
    (List.range 7).all (fun st =>
      [false, true].all (fun rEmpty =>
        [false, true].all (fun rCard =>
          [false, true].all (fun rSelf =>
            [false, true].all (fun rDup =>
              [false, true].all (fun rLabel =>
                [false, true].all (fun rReason =>
                  let res := runEvent 0 "admitTriageRecord"
                    [enumV st, boolV rEmpty, boolV rCard, boolV rSelf, boolV rDup, boolV rLabel, boolV rReason]
                  let want :=
                    match st with
                    | 0 => if rEmpty then 0 else 15
                    | 1 => if rCard then 0 else 15
                    | 2 => if rLabel then 0 else 15
                    | 3 => if !rEmpty then 15 else if rReason then 0 else 16
                    | 4 => if rCard then 0 else 15
                    | 5 => if !rSelf && rDup then 0 else 15
                    | _ => 14
                  res.2 && (rejectionOf res.1 == some want)))))))) = true := by
  decide +kernel

theorem duplicate_self_refused (rEmpty rCard rDup rLabel rReason : Bool) :
    rejectionOf (runEvent 0 "admitTriageRecord"
      [enumV 5, boolV rEmpty, boolV rCard, boolV true, boolV rDup, boolV rLabel, boolV rReason]).1 = some 15 := by
  cases rEmpty <;> cases rCard <;> cases rDup <;> cases rLabel <;> cases rReason <;> decide

theorem duplicate_nonlive_refused (rEmpty rCard rSelf rLabel rReason : Bool) :
    rejectionOf (runEvent 0 "admitTriageRecord"
      [enumV 5, boolV rEmpty, boolV rCard, boolV rSelf, boolV false, boolV rLabel, boolV rReason]).1 = some 15 := by
  cases rEmpty <;> cases rCard <;> cases rSelf <;> cases rLabel <;> cases rReason <;> decide

theorem admitListFilter_spec :
    (List.range 4).all (fun fs =>
      (List.range 4).all (fun fsrc =>
        [false, true].all (fun tv =>
          [false, true].all (fun gv =>
            [false, true].all (fun cv =>
              let res := runEvent 0 "admitListFilter"
                [enumV fs, enumV fsrc, boolV tv, boolV gv, boolV cv]
              let want :=
                if fs == 3 then 17
                else if fsrc == 3 then 18
                else if !tv then 19
                else if !gv then 20
                else if !cv then 5
                else 0
              res.2 && (rejectionOf res.1 == some want)))))) = true := by
  decide +kernel

theorem selectAcceptItem_spec (sup hasCat catMatch pend : Bool) :
    let res := runEvent 0 "selectAcceptItem" [boolV sup, boolV hasCat, boolV catMatch, boolV pend]
    res.2 = true ∧
    selectedOf res.1 = some (!sup && (!hasCat || catMatch) && pend) := by
  cases sup <;> cases hasCat <;> cases catMatch <;> cases pend <;> decide

theorem review_deferred_filter_difference :
    selectedOf (runEvent 0 "selectListItem"
      [boolV false, boolV true, boolV true, boolV true, boolV false, boolV false,
       boolV true, boolV false, boolV false, enumV 0, enumV 0]).1 = some false ∧
    selectedOf (runEvent 0 "selectListItem"
      [boolV false, boolV true, boolV true, boolV true, boolV false, boolV false,
       boolV true, boolV true, boolV false, enumV 0, enumV 0]).1 = some true ∧
    selectedOf (runEvent 0 "selectListItem"
      [boolV false, boolV true, boolV true, boolV true, boolV true, boolV true,
       boolV true, boolV false, boolV true, enumV 0, enumV 0]).1 = some true ∧
    selectedOf (runEvent 0 "selectAcceptItem"
      [boolV false, boolV false, boolV false, boolV true]).1 = some true := by
  decide

theorem decided_filter_includes_legacy_unknown_state :
    selectedOf (runEvent 0 "selectListItem"
      [boolV false, boolV true, boolV true, boolV true, boolV false, boolV false,
       boolV false, boolV false, boolV false, enumV 1, enumV 6]).1 = some true ∧
    selectedOf (runEvent 0 "selectListItem"
      [boolV false, boolV true, boolV true, boolV true, boolV false, boolV false,
       boolV false, boolV false, boolV false, enumV 0, enumV 6]).1 = some false := by
  decide

theorem pruneGroupEligible_spec (validTaskGroup reservedPrefix : Bool) :
    (runEvent 0 "pruneGroupEligible" [boolV validTaskGroup, boolV reservedPrefix]).2 =
      (validTaskGroup && !reservedPrefix) := by
  cases validTaskGroup <;> cases reservedPrefix <;> decide

theorem residual_control_group_exempt_from_prune (validTaskGroup : Bool) :
    (runEvent 0 "pruneGroupEligible" [boolV validTaskGroup, boolV true]).2 = false := by
  cases validTaskGroup <;> decide

def audited : List Lean.Name := [
  ``wellTyped,
  ``reachable_inv,
  ``openActivation_spec,
  ``activation_write_once,
  ``activation_damaged_refused,
  ``resolveActor_spec,
  ``hooked_never_uses_client,
  ``checkCounter_uint64_iff,
  ``checkCounter_overflow_refused,
  ``checkCardRecord_spec,
  ``checkLedgerSchema_spec,
  ``admitRecordState_spec,
  ``admitRecordShape_spec,
  ``admitRecordCategory_spec,
  ``admitAnyCategory_spec,
  ``supersedeOnRecord_spec,
  ``wrapUp_grant_never_supersedes,
  ``review_source_never_supersedes,
  ``legacy_other_source_never_supersedes,
  ``admitTriageAuthor_spec,
  ``agent_cannot_accept_proposals,
  ``leader_requires_decision,
  ``admitTriageBatch_spec,
  ``admitLiveItem_spec,
  ``admitTriageRecord_spec,
  ``duplicate_self_refused,
  ``duplicate_nonlive_refused,
  ``admitListFilter_spec,
  ``selectAcceptItem_spec,
  ``review_deferred_filter_difference,
  ``decided_filter_includes_legacy_unknown_state,
  ``pruneGroupEligible_spec,
  ``residual_control_group_exempt_from_prune
]

end KanderFormal.Proofs.ResidualLedger

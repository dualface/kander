import KanderFormal.RegistryTypes
import KanderFormal.Proofs.HostRegistry

/-
The differential vector alphabet and audited theorems of the host registry
machine (`internal/statemachine/hostregistry`).
-/
namespace KanderFormal.Registry

open Lean (Name)

/-- Differential vector alphabet for `hostregistry`: covers hostname conflict
refusal, first registration, same-worker, new-worker, replaced-worker conflict
trigger, bounded recent counts across `maxRecent ∈ {1, 2, 3}`, commit and
rollback, strict window pruning, every `evictOrder` pair, and `viewStatus`
outcomes. -/
def hostRegistryEvents : List Event :=
  let t := boolV true
  let x := boolV false
  let n := natV
  [ ⟨"beginHeartbeat", [t, x, x, n 0]⟩,
    ⟨"beginHeartbeat", [t, t, t, n 1]⟩,
    ⟨"beginHeartbeat", [x, x, x, n 0]⟩,
    ⟨"beginHeartbeat", [x, t, x, n 0]⟩,
    ⟨"beginHeartbeat", [x, x, t, n 0]⟩,
    ⟨"beginHeartbeat", [x, x, x, n 1]⟩,
    ⟨"beginHeartbeat", [x, x, t, n 1]⟩,
    ⟨"beginHeartbeat", [x, t, t, n 1]⟩,
    ⟨"beginHeartbeat", [x, x, x, n 2]⟩,
    ⟨"beginHeartbeat", [x, x, t, n 2]⟩,
    ⟨"beginHeartbeat", [x, x, x, n 3]⟩,
    ⟨"commitWrite", []⟩,
    ⟨"rollbackWrite", []⟩,
    ⟨"pruneEntry", [t]⟩,
    ⟨"pruneEntry", [x]⟩,
    ⟨"evictOrder", [enumV 0, x]⟩,
    ⟨"evictOrder", [enumV 0, t]⟩,
    ⟨"evictOrder", [enumV 1, x]⟩,
    ⟨"evictOrder", [enumV 1, t]⟩,
    ⟨"evictOrder", [enumV 2, x]⟩,
    ⟨"evictOrder", [enumV 2, t]⟩,
    ⟨"viewStatus", [t, x, x]⟩,
    ⟨"viewStatus", [t, x, t]⟩,
    ⟨"viewStatus", [t, t, t]⟩,
    ⟨"viewStatus", [t, t, x]⟩,
    ⟨"viewStatus", [x, x, x]⟩,
    ⟨"viewStatus", [x, t, t]⟩ ]

def hostRegistryTheorems : List Name := [
  ``KanderFormal.Proofs.HostRegistry.wellTyped,
  ``KanderFormal.Proofs.HostRegistry.init,
  ``KanderFormal.Proofs.HostRegistry.step_inv,
  ``KanderFormal.Proofs.HostRegistry.reachable_inv,
  ``KanderFormal.Proofs.HostRegistry.name_conflict_refused_unchanged,
  ``KanderFormal.Proofs.HostRegistry.replaced_worker_conflict_iff,
  ``KanderFormal.Proofs.HostRegistry.same_worker_no_new_conflict,
  ``KanderFormal.Proofs.HostRegistry.new_worker_no_new_conflict,
  ``KanderFormal.Proofs.HostRegistry.unregistered_no_new_conflict,
  ``KanderFormal.Proofs.HostRegistry.recent_count_le_maxRecent,
  ``KanderFormal.Proofs.HostRegistry.rollback_restores_exact_prestate,
  ``KanderFormal.Proofs.HostRegistry.prune_entry_strict_window,
  ``KanderFormal.Proofs.HostRegistry.prune_entry_at_exact_window_drops,
  ``KanderFormal.Proofs.HostRegistry.view_status_strict_window,
  ``KanderFormal.Proofs.HostRegistry.evictLt_iff,
  ``KanderFormal.Proofs.HostRegistry.evict_order_strict_total,
  ``KanderFormal.Proofs.HostRegistry.evict_order_unique_min,
  ``KanderFormal.Proofs.HostRegistry.registry_name_conflict_unchanged,
  ``KanderFormal.Proofs.HostRegistry.registry_write_failure_exact_rollback,
  ``KanderFormal.Proofs.HostRegistry.registry_commit_recent_matches_kernel,
  ``KanderFormal.Proofs.HostRegistry.registry_host_name_unique,
  ``KanderFormal.Proofs.HostRegistry.registry_recent_bounded,
  ``KanderFormal.Proofs.HostRegistry.neg_control_drop_name_conflict_guard,
  ``KanderFormal.Proofs.HostRegistry.neg_control_drop_same_worker_guard,
  ``KanderFormal.Proofs.HostRegistry.neg_control_le_window_boundary
]

def hostRegistryEntries : List Entry := [
  { machine := Machines.HostRegistry.hostRegistryMachine
    source := "KanderFormal/Machines/HostRegistry.lean"
    vectors := {
      depth := 4
      paramSets := [[("maxRecent", 1)], [("maxRecent", 2)], [("maxRecent", 3)]]
      natDomain := []
      events := hostRegistryEvents
    }
    theorems := hostRegistryTheorems }
]

end KanderFormal.Registry

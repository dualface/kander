import KanderFormal.Alphabets.ArchivePrune
import KanderFormal.Alphabets.ReviewCompaction
import KanderFormal.Alphabets.ServerGCReceipt
import KanderFormal.Alphabets.ServerGCRoster
import KanderFormal.Alphabets.ClientGCRemoval

/-! Single aggregate module exporting all 7 archive-pruning, review-compaction,
server-GC-receipt, server-GC-roster, and client-GC-removal registry entries for
single-line inclusion in `KanderFormal.Registry`. -/
namespace KanderFormal.Registry

def pruneCompactionGCEntries : List Entry :=
  archivePruneEntries ++
  reviewCompactionEntries ++
  serverGCReceiptEntries ++
  serverGCRosterEntries ++
  clientGCRemovalEntries

end KanderFormal.Registry

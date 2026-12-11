import KanderFormal.Alphabets.ArchivePrune
import KanderFormal.Alphabets.ReviewCompaction
import KanderFormal.Alphabets.ServerGCReceipt
import KanderFormal.Alphabets.ClientGCRemoval

/-! Single aggregate module exporting all 6 archive-pruning, review-compaction,
server-GC-receipt, and client-GC-removal registry entries for single-line
inclusion in `KanderFormal.Registry`. -/
namespace KanderFormal.Registry

def pruneCompactionGCEntries : List Entry :=
  archivePruneEntries ++
  reviewCompactionEntries ++
  serverGCReceiptEntries ++
  clientGCRemovalEntries

end KanderFormal.Registry

import KanderFormal.Alphabets.ReviewCompaction
import KanderFormal.Alphabets.ClientGCRemoval

namespace KanderFormal.Registry

def pruneCompactionGCEntries : List Entry :=
  reviewCompactionEntries ++
  clientGCRemovalEntries

end KanderFormal.Registry

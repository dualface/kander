package server

import "github.com/dualface/kander/v2/internal/statemachine/boardimport"

func stepBoardImport(ev boardimport.Event) (boardimport.State, bool) {
	p := boardimport.Params{}
	return boardimport.Step(boardimport.Initial(p), ev, p)
}

func boardImportCheckRecordLayout(isAtomicRemnant, underKander, knownRecord bool) boardimport.LayoutDecision {
	next, _ := stepBoardImport(boardimport.CheckRecordLayout{
		IsAtomicRemnant: isAtomicRemnant,
		UnderKander:     underKander,
		KnownRecord:     knownRecord,
	})
	return next.Layout
}

func boardImportChooseMode(targetHasEntries, targetHasProblems, targetHasPersistentRecord bool) boardimport.ImportMode {
	next, _ := stepBoardImport(boardimport.ChooseImportMode{
		TargetHasEntries:          targetHasEntries,
		TargetHasProblems:         targetHasProblems,
		TargetHasPersistentRecord: targetHasPersistentRecord,
	})
	return next.Mode
}

func boardImportClassifyCard(inTarget, filesSame, targetClaim, targetBlocked bool) (identical, blocked bool) {
	next, _ := stepBoardImport(boardimport.ClassifyCard{
		InTarget:      inTarget,
		FilesSame:     filesSame,
		TargetClaim:   targetClaim,
		TargetBlocked: targetBlocked,
	})
	return next.CardIdentical, next.CardBlocked
}

func boardImportClassifyRecord(inTarget, filesSame bool) (same, different, conflictRecorded, propagateOwners bool) {
	next, _ := stepBoardImport(boardimport.ClassifyRecord{
		InTarget:  inTarget,
		FilesSame: filesSame,
	})
	return next.RecordSame, next.RecordDifferent, next.ConflictRecorded, next.PropagateOwners
}

func boardImportPropagateDirectConflict(ownerInSource, ownerIdentical, ownerBlocked bool) (identical, blocked bool) {
	next, _ := stepBoardImport(boardimport.PropagateDirectConflict{
		OwnerInSource:  ownerInSource,
		OwnerIdentical: ownerIdentical,
		OwnerBlocked:   ownerBlocked,
	})
	return next.CardIdentical, next.CardBlocked
}

func boardImportPropagateShared(recordSame, isOperation, anyOwnerBlocked, targetInSource, targetIdentical, targetBlocked bool) (identical, blocked, changed bool) {
	next, _ := stepBoardImport(boardimport.PropagateShared{
		RecordSame:      recordSame,
		IsOperation:     isOperation,
		AnyOwnerBlocked: anyOwnerBlocked,
		TargetInSource:  targetInSource,
		TargetIdentical: targetIdentical,
		TargetBlocked:   targetBlocked,
	})
	return next.CardIdentical, next.CardBlocked, next.Changed
}

func boardImportCardConflict(blocked, identical bool) bool {
	next, _ := stepBoardImport(boardimport.CardConflict{
		Blocked:   blocked,
		Identical: identical,
	})
	return next.CardIsConflict
}

func boardImportAdmitMerge(hasConflicts, skipConflicts bool) bool {
	_, ok := stepBoardImport(boardimport.AdmitMerge{
		HasConflicts:  hasConflicts,
		SkipConflicts: skipConflicts,
	})
	return ok
}

func boardImportSelectCard(identical, blocked bool) (boardimport.CardAction, bool) {
	next, _ := stepBoardImport(boardimport.SelectCard{
		Identical: identical,
		Blocked:   blocked,
	})
	return next.CardAction, next.KeepDefaulted
}

func boardImportSelectRecord(same, different, isOperation, anyOwnerBlocked, hasOwners, anyOwnerAddedOrAbsentBoth bool) boardimport.RecordAction {
	next, _ := stepBoardImport(boardimport.SelectRecord{
		Same:                      same,
		Different:                 different,
		IsOperation:               isOperation,
		AnyOwnerBlocked:           anyOwnerBlocked,
		HasOwners:                 hasOwners,
		AnyOwnerAddedOrAbsentBoth: anyOwnerAddedOrAbsentBoth,
	})
	return next.RecordAction
}

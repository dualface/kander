package server

import (
	"bytes"
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/statemachine/boardimport"
)

type sqliteImportPlan struct {
	merge         bool
	addedCards    []string
	existingCards []string
	skipped       []api.ImportConflict
	copyRecords   map[board.ImportRecordKey]bool
	defaultedSize []string
	tasks, files  int
}

func isSkippedImportRecordKind(kind string) bool {
	return kind == "version" || kind == "operation" || kind == "runtime"
}

func checkImportRecordLayout(files []string) error {
	for _, rel := range files {
		top, _, _ := strings.Cut(rel, "/")
		_, remnant := board.ImportAtomicRemnant(rel)
		if boardImportCheckRecordLayout(remnant, strings.EqualFold(top, ".kander"), board.ImportRecord(rel) != (board.ImportRecordKey{})) == boardimport.LayoutDecisionRejectUnknownRecord {
			return importRejected(fmt.Sprintf("unrecognized or unrecovered v1 board record %q; nothing was published", rel))
		}
	}
	return nil
}

func sharedRecordLocation(rel string) (groupID, docPath string, ok bool) {
	if rest, cut := strings.CutPrefix(rel, ".kander/groups/"); cut {
		g, p, hasSlash := strings.Cut(rest, "/")
		return g, p, hasSlash
	}
	if rest, cut := strings.CutPrefix(rel, ".kander/issue-results/v1/"); cut {
		return board.V1IssueResultsGroup, rest, rest != ""
	}
	return "", "", false
}

func targetCardMatchesV1(r *board.ReadTx, targetState string, card board.V1Card) (bool, error) {
	if targetState != card.State {
		return false, nil
	}
	targetPaths, err := r.ListDocuments(card.TaskID)
	if err != nil || !slices.Equal(targetPaths, slices.Sorted(maps.Keys(card.Documents))) {
		return false, err
	}
	for _, docPath := range targetPaths {
		got, found, err := r.ReadDocument(card.TaskID, docPath)
		if err != nil || !found || !bytes.Equal(got, card.Documents[docPath]) {
			return false, err
		}
	}
	return true, nil
}

func targetRecordStatus(r *board.ReadTx, files []string, shared map[string][]byte) (present, filesSame bool, err error) {
	foundCount, allEqual := 0, true
	for _, rel := range files {
		groupID, docPath, ok := sharedRecordLocation(rel)
		if !ok {
			continue
		}
		got, found, err := r.ReadGroupDocument(groupID, docPath)
		if err != nil {
			return false, false, err
		}
		if found {
			foundCount++
			allEqual = allEqual && bytes.Equal(got, shared[rel])
		} else {
			allEqual = false
		}
	}
	return foundCount > 0, foundCount > 0 && allEqual && foundCount == len(files), nil
}

func targetHasPersistentRecordsTx(r *board.ReadTx, claims []board.StoredClaim) (bool, error) {
	if len(claims) > 0 {
		return true, nil
	}
	groups, err := r.ListGroupIDs()
	if err != nil {
		return false, err
	}
	for _, grp := range groups {
		if grp == serviceGroup {
			continue
		}
		if docs, err := r.ListGroupDocuments(grp, ""); err != nil || len(docs) > 0 {
			return len(docs) > 0, err
		}
	}
	return false, nil
}

func planSQLiteImport(r *board.ReadTx, snap board.V1DirectorySnapshot, skipConflicts bool) (sqliteImportPlan, error) {
	targetView, err := r.BoardView()
	if err != nil {
		return sqliteImportPlan{}, err
	}
	targetClaimList, err := r.ListClaims()
	if err != nil {
		return sqliteImportPlan{}, err
	}
	hasPersistent, err := targetHasPersistentRecordsTx(r, targetClaimList)
	if err != nil {
		return sqliteImportPlan{}, err
	}
	if boardImportChooseMode(len(targetView.Entries) > 0, len(targetView.Problems) > 0, hasPersistent) == boardimport.ImportModeDirectCopy {
		plan := sqliteImportPlan{
			addedCards: slices.Sorted(maps.Keys(snap.Cards)), copyRecords: map[board.ImportRecordKey]bool{},
			defaultedSize: slices.Clone(snap.DefaultedSize), tasks: len(snap.Cards), files: snap.FileCount,
		}
		for key := range snap.Records {
			if !isSkippedImportRecordKind(key.Kind) {
				plan.copyRecords[key] = true
			}
		}
		return plan, nil
	}
	claims := make(map[string]bool, len(targetClaimList))
	for _, c := range targetClaimList {
		claims[c.TaskID] = true
	}
	identical, blocked, defaulted := map[string]bool{}, map[string]bool{}, map[string]bool{}
	conflicts := map[api.ImportConflict]struct{}{}
	for _, id := range snap.DefaultedSize {
		defaulted[id] = true
	}
	for _, id := range slices.Sorted(maps.Keys(snap.Cards)) {
		existing, inTarget := targetView.Entries[id]
		filesSame := false
		if inTarget {
			if filesSame, err = targetCardMatchesV1(r, existing.State, snap.Cards[id]); err != nil {
				return sqliteImportPlan{}, err
			}
		}
		ci, cb := boardImportClassifyCard(inTarget, filesSame, claims[id], targetView.Blocked[id] != "")
		if ci {
			identical[id] = true
		}
		if cb {
			blocked[id] = true
		}
	}
	same, different := map[board.ImportRecordKey]bool{}, map[board.ImportRecordKey]bool{}
	for key, files := range snap.Records {
		if isSkippedImportRecordKind(key.Kind) {
			continue
		}
		present, filesSame, err := targetRecordStatus(r, files, snap.SharedFiles)
		if err != nil {
			return sqliteImportPlan{}, err
		}
		recSame, recDifferent, recordConflict, propagateOwners := boardImportClassifyRecord(present, filesSame)
		same[key], different[key] = recSame, recDifferent
		if recordConflict {
			conflicts[api.ImportConflict{Kind: key.Kind, ID: key.ID}] = struct{}{}
		}
		if propagateOwners {
			for _, owner := range snap.RecordOwners[key] {
				_, inSource := snap.Cards[owner]
				ni, nb := boardImportPropagateDirectConflict(inSource, identical[owner], blocked[owner])
				identical[owner], blocked[owner] = identical[owner] || ni, blocked[owner] || nb
			}
		}
	}
	for changed := true; changed; {
		changed = false
		for key, ids := range snap.RecordOwners {
			anyBlocked := slices.ContainsFunc(ids, func(id string) bool { return blocked[id] })
			for _, id := range ids {
				_, inSource := snap.Cards[id]
				if _, nb, sc := boardImportPropagateShared(same[key], key.Kind == "operation", anyBlocked, inSource, identical[id], blocked[id]); sc {
					blocked[id], changed = nb, true
				}
			}
		}
	}
	for id, isBlocked := range blocked {
		if boardImportCardConflict(isBlocked, identical[id]) {
			conflicts[api.ImportConflict{Kind: "task", ID: id}] = struct{}{}
		}
	}
	skipped := slices.Collect(maps.Keys(conflicts))
	slices.SortFunc(skipped, func(a, b api.ImportConflict) int { return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.ID, b.ID)) })
	if !boardImportAdmitMerge(len(skipped) != 0, skipConflicts) {
		ids := make([]string, 0, len(skipped))
		for _, conflict := range skipped {
			ids = append(ids, conflict.Kind+" "+conflict.ID)
		}
		return sqliteImportPlan{}, importRejected("board import conflicts; nothing was published: " + strings.Join(ids, ", "))
	}
	plan := sqliteImportPlan{merge: true, skipped: skipped, copyRecords: map[board.ImportRecordKey]bool{}, tasks: len(snap.Cards), files: snap.FileCount}
	added := map[string]bool{}
	for _, id := range slices.Sorted(maps.Keys(snap.Cards)) {
		action, keepDefaulted := boardImportSelectCard(identical[id], blocked[id])
		if !keepDefaulted {
			delete(defaulted, id)
		}
		switch action {
		case boardimport.CardActionExisting:
			plan.existingCards = append(plan.existingCards, id)
		case boardimport.CardActionAdd:
			added[id] = true
			plan.addedCards = append(plan.addedCards, id)
		}
	}
	for key := range snap.Records {
		if isSkippedImportRecordKind(key.Kind) {
			continue
		}
		ids := snap.RecordOwners[key]
		anyBlocked := slices.ContainsFunc(ids, func(id string) bool { return blocked[id] })
		anyAddedOrAbsent := slices.ContainsFunc(ids, func(id string) bool {
			_, inSource := snap.Cards[id]
			_, inTarget := targetView.Entries[id]
			return added[id] || (!inSource && !inTarget)
		})
		if boardImportSelectRecord(same[key], different[key], key.Kind == "operation", anyBlocked, len(ids) != 0, anyAddedOrAbsent) == boardimport.RecordActionCopy {
			plan.copyRecords[key] = true
		}
	}
	plan.defaultedSize = slices.Sorted(maps.Keys(defaulted))
	return plan, nil
}

import { ARCHIVE_STATES, BOARD_STATES, type BoardResponse, type Card } from "../types";

export type NavDirection = "left" | "right" | "up" | "down";

export function columnStates(includeArchived: boolean): string[] {
  return includeArchived ? [...BOARD_STATES, ...ARCHIVE_STATES] : [...BOARD_STATES];
}

export function cardsByState(cards: Card[]): Map<string, Card[]> {
  const result = new Map<string, Card[]>();
  for (const card of cards) {
    const list = result.get(card.state);
    if (list) {
      list.push(card);
    } else {
      result.set(card.state, [card]);
    }
  }
  return result;
}

function visibleColumns(data: BoardResponse): { state: string; cards: Card[] }[] {
  const grouped = cardsByState(data.tasks);
  const columns: { state: string; cards: Card[] }[] = [];
  for (const state of columnStates(data.include_archived)) {
    const visible = grouped.get(state) ?? [];
    if (visible.length > 0) {
      columns.push({ state, cards: visible });
    }
  }
  return columns;
}

export function moveBoardSelection(data: BoardResponse, currentId: string | null, direction: NavDirection): string | null {
  const columns = visibleColumns(data);
  if (columns.length === 0) {
    return null;
  }
  let colIndex = -1;
  let rowIndex = -1;
  if (currentId !== null) {
    for (let c = 0; c < columns.length; c += 1) {
      const idx = columns[c].cards.findIndex((card) => card.task_id === currentId);
      if (idx !== -1) {
        colIndex = c;
        rowIndex = idx;
        break;
      }
    }
  }
  if (colIndex === -1) {
    if (direction === "up") {
      const firstCol = columns[0].cards;
      return firstCol[firstCol.length - 1].task_id;
    }
    return columns[0].cards[0].task_id;
  }
  if (direction === "down") {
    const nextRow = Math.min(rowIndex + 1, columns[colIndex].cards.length - 1);
    return columns[colIndex].cards[nextRow].task_id;
  }
  if (direction === "up") {
    const prevRow = Math.max(rowIndex - 1, 0);
    return columns[colIndex].cards[prevRow].task_id;
  }
  if (direction === "right") {
    const nextCol = Math.min(colIndex + 1, columns.length - 1);
    const nextRow = Math.min(rowIndex, columns[nextCol].cards.length - 1);
    return columns[nextCol].cards[nextRow].task_id;
  }
  const prevCol = Math.max(colIndex - 1, 0);
  const nextRow = Math.min(rowIndex, columns[prevCol].cards.length - 1);
  return columns[prevCol].cards[nextRow].task_id;
}

import { ARCHIVE_STATES, BOARD_STATES, type BoardResponse, type Card } from "../types";

export type NavDirection = "left" | "right" | "up" | "down";

export const COLUMN_PAGE_SIZE = 50;

const NARROW_PRIORITY = ["working", "review", "todo", "backlog", "done"] as const;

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

export function displayedColumnStates(data: BoardResponse, grouped: Map<string, Card[]> = cardsByState(data.tasks)): string[] {
  return columnStates(data.include_archived).filter((state) => state !== "handed_off" || (grouped.get(state)?.length ?? 0) > 0);
}

export function defaultNarrowColumn(columns: readonly string[], grouped: Map<string, Card[]>): string {
  for (const preferred of NARROW_PRIORITY) {
    if (columns.includes(preferred) && (grouped.get(preferred)?.length ?? 0) > 0) {
      return preferred;
    }
  }
  for (const state of columns) {
    if ((grouped.get(state)?.length ?? 0) > 0) {
      return state;
    }
  }
  return columns[0] ?? "backlog";
}

export function stepNarrowColumn(columns: readonly string[], current: string, direction: "left" | "right"): string {
  if (columns.length === 0) {
    return current;
  }
  const index = columns.indexOf(current);
  if (index === -1) {
    return columns[0];
  }
  const nextIndex = direction === "right" ? Math.min(index + 1, columns.length - 1) : Math.max(index - 1, 0);
  return columns[nextIndex];
}

export function moveColumnCardSelection(cards: readonly Card[], currentId: string | null, direction: "up" | "down"): string | null {
  if (cards.length === 0) {
    return null;
  }
  const index = currentId === null ? -1 : cards.findIndex((card) => card.task_id === currentId);
  if (index === -1) {
    return direction === "up" ? cards[cards.length - 1].task_id : cards[0].task_id;
  }
  const next = direction === "down" ? Math.min(index + 1, cards.length - 1) : Math.max(index - 1, 0);
  return cards[next].task_id;
}

export function requiredColumnLimit(cards: readonly Card[], currentLimit: number, targetIds: readonly (string | null)[]): number {
  let limit = currentLimit;
  for (const id of targetIds) {
    if (!id) {
      continue;
    }
    const index = cards.findIndex((card) => card.task_id === id);
    if (index >= limit) {
      limit = Math.ceil((index + 1) / COLUMN_PAGE_SIZE) * COLUMN_PAGE_SIZE;
    }
  }
  return limit;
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

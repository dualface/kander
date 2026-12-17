import { ARCHIVE_STATES, BOARD_STATES, type Card } from "../types";

export type Block = { kind: "card"; card: Card } | { kind: "group"; group: string; cards: Card[] };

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

export function buildBlocks(cards: Card[]): Block[] {
  const blocks: Block[] = [];
  const groups = new Map<string, Card[]>();
  for (const card of cards) {
    const group = card.task_group ?? "";
    if (group === "") {
      blocks.push({ kind: "card", card });
      continue;
    }
    const existing = groups.get(group);
    if (existing) {
      existing.push(card);
    } else {
      const list = [card];
      groups.set(group, list);
      blocks.push({ kind: "group", group, cards: list });
    }
  }
  return blocks;
}

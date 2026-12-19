import { useId } from "react";
import { useI18n } from "../i18n";
import type { BoardResponse, Card } from "../types";
import { buildBlocks, cardsByState, columnStates } from "./boardModel";
import { CardTile } from "./CardTile";

interface GroupProps {
  id: string;
  group: string;
  cards: Card[];
  open: boolean;
  activeId: string | null;
  selectedId: string | null;
  onSelect: (id: string) => void;
  onToggle: () => void;
}

function Group({ id, group, cards, open, activeId, selectedId, onSelect, onToggle }: GroupProps) {
  const { t } = useI18n();
  return (
    <li className="group">
      <button type="button" className="group-toggle" aria-expanded={open} aria-controls={open ? id : undefined} aria-label={t("web.group_toggle", group, cards.length)} onClick={onToggle}>
        <span className="group-caret" aria-hidden="true">
          {open ? "▾" : "▸"}
        </span>
        <span className="group-name">{group}</span>
        <span className="count">{cards.length}</span>
      </button>
      {open && (
        <ul id={id} className="card-list">
          {cards.map((card) => (
            <CardTile key={card.task_id} card={card} active={card.task_id === activeId} selected={card.task_id === selectedId} onSelect={onSelect} />
          ))}
        </ul>
      )}
    </li>
  );
}

interface ColumnProps {
  state: string;
  cards: Card[];
  activeId: string | null;
  selectedId: string | null;
  folded: ReadonlySet<string>;
  onSelect: (id: string) => void;
  onToggle: (key: string) => void;
}

function Column({ state, cards, activeId, selectedId, folded, onSelect, onToggle }: ColumnProps) {
  const { t } = useI18n();
  const base = useId();
  const headingId = `${base}-heading`;
  return (
    <section className={`column column-${state}`} aria-labelledby={headingId} data-state={state}>
      <h2 id={headingId} className="column-title">
        <span>{t(`web.col_${state}`)}</span>
        <span className="count">{cards.length}</span>
      </h2>
      {cards.length === 0 ? (
        <p className="column-empty">{t("web.col_empty")}</p>
      ) : (
        <ul className="card-list">
          {buildBlocks(cards).map((block) => {
            if (block.kind === "card") {
              return <CardTile key={block.card.task_id} card={block.card} active={block.card.task_id === activeId} selected={block.card.task_id === selectedId} onSelect={onSelect} />;
            }
            const key = `${state}|${block.group}`;
            return (
              <Group
                key={key}
                id={`${base}-${block.group}`}
                group={block.group}
                cards={block.cards}
                open={!folded.has(key)}
                activeId={activeId}
                selectedId={selectedId}
                onSelect={onSelect}
                onToggle={() => onToggle(key)}
              />
            );
          })}
        </ul>
      )}
    </section>
  );
}

interface BoardProps {
  data: BoardResponse;
  query: string;
  activeId: string | null;
  selectedId: string | null;
  folded: ReadonlySet<string>;
  onSelect: (id: string) => void;
  onToggleGroup: (key: string) => void;
}

export function Board({ data, query, activeId, selectedId, folded, onSelect, onToggleGroup }: BoardProps) {
  const { t } = useI18n();
  const grouped = cardsByState(data.tasks);
  return (
    <div className="board-wrap">
      {data.tasks.length === 0 && (
        <p className="board-note" role="status">
          {query === "" ? t("web.board_empty") : t("web.no_results", query)}
        </p>
      )}
      <div className="board" role="group" aria-label={t("web.board_title")}>
        {columnStates(data.include_archived).filter((state) => state !== "handed_off" || grouped.has(state)).map((state) => (
          <Column key={state} state={state} cards={grouped.get(state) ?? []} activeId={activeId} selectedId={selectedId} folded={folded} onSelect={onSelect} onToggle={onToggleGroup} />
        ))}
      </div>
    </div>
  );
}

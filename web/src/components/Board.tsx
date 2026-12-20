import { useId } from "react";
import { useI18n } from "../i18n";
import type { BoardResponse, Card } from "../types";
import { cardsByState, columnStates } from "./boardModel";
import { CardTile } from "./CardTile";

interface ColumnProps {
  state: string;
  cards: Card[];
  activeId: string | null;
  selectedId: string | null;
  onSelect: (id: string) => void;
}

function Column({ state, cards, activeId, selectedId, onSelect }: ColumnProps) {
  const { t } = useI18n();
  const headingId = useId();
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
          {cards.map((card) => (
            <CardTile key={card.task_id} card={card} active={card.task_id === activeId} selected={card.task_id === selectedId} onSelect={onSelect} />
          ))}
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
  onSelect: (id: string) => void;
}

export function Board({ data, query, activeId, selectedId, onSelect }: BoardProps) {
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
          <Column key={state} state={state} cards={grouped.get(state) ?? []} activeId={activeId} selectedId={selectedId} onSelect={onSelect} />
        ))}
      </div>
    </div>
  );
}

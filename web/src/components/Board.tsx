import { useEffect, useId, useMemo, useRef, useState } from "react";
import type { LayoutTier } from "../hooks/useLayoutTier";
import { useI18n } from "../i18n";
import type { BoardResponse, Card } from "../types";
import { Button, FilterChip } from "../ui";
import { AttentionList, type AttentionItem } from "./AttentionList";
import { COLUMN_PAGE_SIZE, cardsByState, displayedColumnStates, requiredColumnLimit } from "./boardModel";
import type { CardStatusInfo } from "./cardStatus";
import { CardTile } from "./CardTile";

interface ColumnProps {
  state: string;
  cards: Card[];
  limit: number;
  statuses: ReadonlyMap<string, CardStatusInfo>;
  now: Date;
  activeId: string | null;
  selectedId: string | null;
  onSelect: (id: string) => void;
  onShowMore: (state: string, nextLimit: number) => void;
}

function Column({ state, cards, limit, statuses, now, activeId, selectedId, onSelect, onShowMore }: ColumnProps) {
  const { t } = useI18n();
  const headingId = useId();
  const isEmpty = cards.length === 0;
  const visible = isEmpty ? [] : cards.slice(0, limit);
  const remaining = cards.length - visible.length;
  const step = Math.min(COLUMN_PAGE_SIZE, remaining);

  return (
    <section
      className={`column column-${state} ${isEmpty ? "column-is-empty" : "column-has-cards"}`}
      aria-labelledby={headingId}
      data-state={state}
      data-empty={isEmpty ? "true" : "false"}
    >
      <h2 id={headingId} className="column-title">
        <span className="column-title-name">{t(`web.col_${state}`)}</span>
        <span className="column-title-count">{cards.length}</span>
      </h2>
      <div className="column-body">
        {isEmpty ? (
          <div className="column-empty-box">
            <p className="column-empty">{t("web.col_empty")}</p>
          </div>
        ) : (
          <>
            <ul className="card-list">
              {visible.map((card) => (
                <CardTile
                  key={card.task_id}
                  card={card}
                  status={statuses.get(card.task_id) ?? null}
                  now={now}
                  active={card.task_id === activeId}
                  selected={card.task_id === selectedId}
                  onSelect={onSelect}
                />
              ))}
            </ul>
            {remaining > 0 && (
              <div className="column-more-wrap">
                <Button
                  variant="secondary"
                  fullWidth
                  className="column-more"
                  onClick={() => onShowMore(state, limit + COLUMN_PAGE_SIZE)}
                >
                  {t("web.col_show_more", step)}
                </Button>
              </div>
            )}
          </>
        )}
      </div>
    </section>
  );
}

const SKELETON_COLUMNS = [
  { id: "sk-1", cards: 0 },
  { id: "sk-2", cards: 3 },
  { id: "sk-3", cards: 2 },
  { id: "sk-4", cards: 0 },
  { id: "sk-5", cards: 3 },
] as const;

export function BoardSkeleton() {
  const { t } = useI18n();
  return (
    <div className="board-wrap board-skeleton" role="status" aria-live="polite" aria-label={t("web.board_loading")}>
      <span className="visually-hidden">{t("web.board_loading")}</span>
      <div className="board" aria-hidden="true">
        {SKELETON_COLUMNS.map((col) => (
          <div key={col.id} className={`column ${col.cards === 0 ? "column-is-empty" : "column-has-cards"}`}>
            <div className="column-title">
              <span className="skeleton-bar skeleton-col-title" />
            </div>
            <div className="column-body">
              {col.cards === 0 ? (
                <div className="column-empty-box" />
              ) : (
                <div className="card-list">
                  {Array.from({ length: col.cards }, (_, idx) => (
                    <div key={idx} className="skeleton-card">
                      <span className="skeleton-bar skeleton-line-lg" />
                      <span className="skeleton-bar skeleton-line-md" />
                      <span className="skeleton-bar skeleton-line-sm" />
                    </div>
                  ))}
                </div>
              )}
            </div>
          </div>
        ))}
      </div>
    </div>
  );
}

interface BoardProps {
  data: BoardResponse;
  query: string;
  layoutTier: LayoutTier;
  narrowColumn: string;
  onSelectNarrowColumn: (state: string) => void;
  activeId: string | null;
  selectedId: string | null;
  onSelect: (id: string) => void;
  attentionItems: readonly AttentionItem[];
  statuses: ReadonlyMap<string, CardStatusInfo>;
  now: Date;
  readOnly: boolean;
  focusingTaskId: string | null;
  onFocusCard: (taskId: string) => void;
  onViewCard: (taskId: string) => void;
}

export function Board({
  data,
  query,
  layoutTier,
  narrowColumn,
  onSelectNarrowColumn,
  activeId,
  selectedId,
  onSelect,
  attentionItems,
  statuses,
  now,
  readOnly,
  focusingTaskId,
  onFocusCard,
  onViewCard,
}: BoardProps) {
  const { t } = useI18n();
  const boardRef = useRef<HTMLDivElement>(null);
  const [limits, setLimits] = useState<Record<string, number>>({});

  useEffect(() => {
    setLimits({});
  }, [data.project, query]);

  const grouped = useMemo(() => cardsByState(data.tasks), [data.tasks]);
  const allColumns = useMemo(() => displayedColumnStates(data, grouped), [data, grouped]);
  const renderedColumns = useMemo(
    () => (layoutTier === "narrow" ? allColumns.filter((state) => state === narrowColumn) : allColumns),
    [layoutTier, allColumns, narrowColumn],
  );
  const renderedColumnsKey = renderedColumns.join(",");

  const effectiveLimits = useMemo(() => {
    const next: Record<string, number> = {};
    for (const state of allColumns) {
      const cards = grouped.get(state) ?? [];
      const base = limits[state] ?? COLUMN_PAGE_SIZE;
      next[state] = requiredColumnLimit(cards, base, [selectedId]);
    }
    return next;
  }, [allColumns, grouped, limits, selectedId]);

  useEffect(() => {
    setLimits((previous) => {
      let changed = false;
      const merged: Record<string, number> = { ...previous };
      for (const state of allColumns) {
        const eff = effectiveLimits[state] ?? COLUMN_PAGE_SIZE;
        const prev = previous[state] ?? COLUMN_PAGE_SIZE;
        if (eff > prev) {
          merged[state] = eff;
          changed = true;
        }
      }
      return changed ? merged : previous;
    });
  }, [allColumns, effectiveLimits]);

  const focusTargetId = selectedId ?? activeId;
  const lastScrolledRef = useRef<{ id: string; colKey: string } | null>(null);
  useEffect(() => {
    if (!focusTargetId) {
      lastScrolledRef.current = null;
      return;
    }
    const previous = lastScrolledRef.current;
    if (previous && previous.id === focusTargetId && previous.colKey === renderedColumnsKey) {
      return;
    }
    if (!boardRef.current) {
      return;
    }
    const links = boardRef.current.querySelectorAll<HTMLElement>("[data-task-id]");
    for (const element of links) {
      if (element.dataset.taskId === focusTargetId) {
        element.scrollIntoView?.({ block: "nearest", inline: "nearest" });
        lastScrolledRef.current = { id: focusTargetId, colKey: renderedColumnsKey };
        break;
      }
    }
  }, [focusTargetId, renderedColumnsKey]);

  const handleShowMore = (state: string, nextLimit: number) => {
    setLimits((previous) => ({ ...previous, [state]: nextLimit }));
  };

  return (
    <div className="board-wrap">
      <AttentionList
        project={data.project}
        items={attentionItems}
        readOnly={readOnly}
        focusingTaskId={focusingTaskId}
        onFocus={onFocusCard}
        onView={onViewCard}
      />

      {layoutTier === "narrow" && (
        <div className="board-chips" role="group" aria-label={t("web.board_columns_label")}>
          {allColumns.map((state) => (
            <FilterChip
              key={state}
              label={t(`web.col_${state}`)}
              count={grouped.get(state)?.length ?? 0}
              selected={state === narrowColumn}
              onClick={() => onSelectNarrowColumn(state)}
            />
          ))}
        </div>
      )}

      {data.tasks.length === 0 && (
        <p className="board-note" role="status">
          {query === "" ? t("web.board_empty") : t("web.no_results", query)}
        </p>
      )}

      <div
        ref={boardRef}
        className={layoutTier === "narrow" ? "board board-narrow" : "board"}
        role="group"
        aria-label={t("web.board_title")}
      >
        {renderedColumns.map((state) => (
          <Column
            key={state}
            state={state}
            cards={grouped.get(state) ?? []}
            limit={effectiveLimits[state] ?? COLUMN_PAGE_SIZE}
            statuses={statuses}
            now={now}
            activeId={activeId}
            selectedId={selectedId}
            onSelect={onSelect}
            onShowMore={handleShowMore}
          />
        ))}
      </div>
    </div>
  );
}

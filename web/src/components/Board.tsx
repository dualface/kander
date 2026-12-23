import { useEffect, useId, useMemo, useRef, useState } from "react";
import type { LayoutTier } from "../hooks/useLayoutTier";
import { useI18n } from "../i18n";
import type { BoardResponse, Card } from "../types";
import { Button, FilterChip } from "../ui";
import { AttentionList, type AttentionItem } from "./AttentionList";
import {
  COLUMN_PAGE_SIZE,
  cardsByState,
  displayedColumnStates,
  resolveColumnWindow,
  type ColumnWindow,
} from "./boardModel";
import type { CardStatusInfo } from "./cardStatus";
import { CardTile } from "./CardTile";

interface ColumnProps {
  state: string;
  cards: Card[];
  window: ColumnWindow;
  statuses: ReadonlyMap<string, CardStatusInfo>;
  now: Date;
  activeId: string | null;
  selectedId: string | null;
  onSelect: (id: string) => void;
  onShowEarlier: (state: string, nextStart: number) => void;
  onShowMore: (state: string, nextEnd: number) => void;
}

function Column({ state, cards, window: colWindow, statuses, now, activeId, selectedId, onSelect, onShowEarlier, onShowMore }: ColumnProps) {
  const { t } = useI18n();
  const headingId = useId();
  const isEmpty = cards.length === 0;
  const start = isEmpty ? 0 : Math.min(colWindow.start, cards.length);
  const end = isEmpty ? 0 : Math.min(colWindow.end, cards.length);
  const visible = isEmpty ? [] : cards.slice(start, end);
  const earlier = start;
  const remaining = cards.length - end;
  const earlierStep = Math.min(COLUMN_PAGE_SIZE, earlier);
  const moreStep = Math.min(COLUMN_PAGE_SIZE, remaining);

  return (
    <section
      className={`column column-${state}`}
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
            {earlier > 0 && (
              <div className="column-earlier-wrap">
                <Button
                  variant="secondary"
                  fullWidth
                  className="column-more"
                  onClick={() => onShowEarlier(state, Math.max(0, start - COLUMN_PAGE_SIZE))}
                >
                  {t("web.col_show_earlier", earlierStep)}
                </Button>
              </div>
            )}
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
                  onClick={() => onShowMore(state, end + COLUMN_PAGE_SIZE)}
                >
                  {t("web.col_show_more", moreStep)}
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
          <div key={col.id} className="column">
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
  const chipsRef = useRef<HTMLDivElement>(null);
  const contextKey = `${data.project}\0${data.query ?? ""}`;
  const [windowState, setWindowState] = useState<{ key: string; byState: Record<string, ColumnWindow> }>({
    key: contextKey,
    byState: {},
  });
  const [appliedActive, setAppliedActive] = useState<{ key: string; id: string | null; state: string | null }>({
    key: contextKey,
    id: null,
    state: null,
  });
  const [appliedSelected, setAppliedSelected] = useState<{ key: string; id: string | null; state: string | null }>({
    key: contextKey,
    id: null,
    state: null,
  });

  const activeCardState = useMemo(
    () => (activeId !== null ? (data.tasks.find((card) => card.task_id === activeId)?.state ?? null) : null),
    [data.tasks, activeId],
  );
  const selectedCardState = useMemo(
    () => (selectedId !== null ? (data.tasks.find((card) => card.task_id === selectedId)?.state ?? null) : null),
    [data.tasks, selectedId],
  );

  const currentWindows = useMemo(
    () => (windowState.key === contextKey ? windowState.byState : {}),
    [windowState, contextKey],
  );
  const pendingActiveId =
    activeId !== null &&
    activeCardState !== null &&
    (appliedActive.key !== contextKey || appliedActive.id !== activeId || appliedActive.state !== activeCardState)
      ? activeId
      : null;
  const pendingSelectedId =
    selectedId !== null &&
    selectedCardState !== null &&
    (appliedSelected.key !== contextKey || appliedSelected.id !== selectedId || appliedSelected.state !== selectedCardState)
      ? selectedId
      : null;

  const grouped = useMemo(() => cardsByState(data.tasks), [data.tasks]);
  const allColumns = useMemo(() => displayedColumnStates(data, grouped), [data, grouped]);
  const allColumnsKey = allColumns.join(",");
  const renderedColumns = useMemo(
    () => (layoutTier === "narrow" ? allColumns.filter((state) => state === narrowColumn) : allColumns),
    [layoutTier, allColumns, narrowColumn],
  );
  const renderedColumnsKey = renderedColumns.join(",");

  const effectiveWindows = useMemo(() => {
    const next: Record<string, ColumnWindow> = {};
    for (const state of allColumns) {
      const cards = grouped.get(state) ?? [];
      next[state] = resolveColumnWindow(cards, currentWindows[state], pendingSelectedId, pendingActiveId);
    }
    return next;
  }, [allColumns, grouped, currentWindows, pendingSelectedId, pendingActiveId]);

  useEffect(() => {
    setWindowState((previous) => {
      const base = previous.key === contextKey ? previous.byState : {};
      let changed = previous.key !== contextKey;
      const merged: Record<string, ColumnWindow> = { ...base };
      for (const state of allColumns) {
        const eff = effectiveWindows[state] ?? { start: 0, end: COLUMN_PAGE_SIZE };
        const prev = base[state];
        if (!prev) {
          if (eff.start !== 0 || eff.end !== COLUMN_PAGE_SIZE) {
            merged[state] = eff;
            changed = true;
          }
        } else if (eff.start !== prev.start || eff.end !== prev.end) {
          merged[state] = eff;
          changed = true;
        }
      }
      return changed ? { key: contextKey, byState: merged } : previous;
    });
    if (activeId === null) {
      if (appliedActive.key !== contextKey || appliedActive.id !== null || appliedActive.state !== null) {
        setAppliedActive({ key: contextKey, id: null, state: null });
      }
    } else if (pendingActiveId !== null && activeCardState !== null) {
      setAppliedActive({ key: contextKey, id: pendingActiveId, state: activeCardState });
    }
    if (selectedId === null) {
      if (appliedSelected.key !== contextKey || appliedSelected.id !== null || appliedSelected.state !== null) {
        setAppliedSelected({ key: contextKey, id: null, state: null });
      }
    } else if (pendingSelectedId !== null && selectedCardState !== null) {
      setAppliedSelected({ key: contextKey, id: pendingSelectedId, state: selectedCardState });
    }
  }, [
    contextKey,
    allColumns,
    effectiveWindows,
    activeId,
    activeCardState,
    pendingActiveId,
    appliedActive,
    selectedId,
    selectedCardState,
    pendingSelectedId,
    appliedSelected,
  ]);

  const lastScrollRef = useRef<{
    activeId: string | null;
    selectedId: string | null;
    colKey: string;
    contextKey: string;
    activeState: string | null;
    selectedState: string | null;
    scrolledId: string | null;
  } | null>(null);

  const scrollCardIntoView = (targetId: string): boolean => {
    if (!boardRef.current) {
      return false;
    }
    for (const element of boardRef.current.querySelectorAll<HTMLElement>("[data-task-id]")) {
      if (element.dataset.taskId === targetId) {
        element.scrollIntoView?.({ block: "nearest", inline: "nearest" });
        return true;
      }
    }
    return false;
  };

  useEffect(() => {
    const prev = lastScrollRef.current;
    const contextChanged = !prev || prev.colKey !== renderedColumnsKey || prev.contextKey !== contextKey;
    const activeVisible = activeId !== null && activeCardState !== null && renderedColumns.includes(activeCardState);
    const selectedVisible = selectedId !== null && selectedCardState !== null && renderedColumns.includes(selectedCardState);
    const activeChanged = activeVisible && (!prev || prev.activeId !== activeId || prev.activeState !== activeCardState);
    const selectedChanged = selectedVisible && (!prev || prev.selectedId !== selectedId || prev.selectedState !== selectedCardState);

    let target: string | null = null;
    if (activeVisible && (activeChanged || contextChanged)) {
      target = activeId;
    } else if (selectedVisible && (selectedChanged || contextChanged)) {
      target = selectedId;
    }

    if (target === null) {
      lastScrollRef.current =
        activeId === null && selectedId === null
          ? null
          : {
              activeId,
              selectedId,
              colKey: renderedColumnsKey,
              contextKey,
              activeState: activeCardState,
              selectedState: selectedCardState,
              scrolledId: prev?.scrolledId ?? null,
            };
      return;
    }

    const sameTarget =
      !contextChanged &&
      prev !== null &&
      prev.scrolledId === target &&
      (target === activeId ? prev.activeState === activeCardState : prev.selectedState === selectedCardState);
    if (sameTarget || scrollCardIntoView(target)) {
      lastScrollRef.current = {
        activeId,
        selectedId,
        colKey: renderedColumnsKey,
        contextKey,
        activeState: activeCardState,
        selectedState: selectedCardState,
        scrolledId: target,
      };
    }
  }, [activeId, selectedId, renderedColumns, renderedColumnsKey, contextKey, activeCardState, selectedCardState]);

  useEffect(() => {
    if (layoutTier !== "narrow") {
      return;
    }
    const activeChip = chipsRef.current?.querySelector<HTMLElement>('[aria-pressed="true"]');
    activeChip?.scrollIntoView?.({ block: "nearest", inline: "nearest" });
  }, [layoutTier, narrowColumn, allColumnsKey]);

  const handleShowEarlier = (state: string, nextStart: number) => {
    setWindowState((previous) => {
      const base = previous.key === contextKey ? previous.byState : {};
      const current = effectiveWindows[state] ?? { start: 0, end: COLUMN_PAGE_SIZE };
      return { key: contextKey, byState: { ...base, [state]: { start: nextStart, end: current.end } } };
    });
  };

  const handleShowMore = (state: string, nextEnd: number) => {
    setWindowState((previous) => {
      const base = previous.key === contextKey ? previous.byState : {};
      const current = effectiveWindows[state] ?? { start: 0, end: COLUMN_PAGE_SIZE };
      return { key: contextKey, byState: { ...base, [state]: { start: current.start, end: nextEnd } } };
    });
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
        <div ref={chipsRef} className="board-chips" role="group" aria-label={t("web.board_columns_label")}>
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
            window={effectiveWindows[state] ?? { start: 0, end: COLUMN_PAGE_SIZE }}
            statuses={statuses}
            now={now}
            activeId={activeId}
            selectedId={selectedId}
            onSelect={onSelect}
            onShowEarlier={handleShowEarlier}
            onShowMore={handleShowMore}
          />
        ))}
      </div>
    </div>
  );
}

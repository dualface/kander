import { useEffect, useId, useState } from "react";
import { useI18n } from "../i18n";
import type { Card } from "../types";
import { Button, GroupedList, Icon, ListRow } from "../ui";
import { AgentAvatar } from "./Badges";
import { cardExecutor, formatCardStatus, type CardStatusInfo } from "./cardStatus";

export interface AttentionItem {
  card: Card;
  status: CardStatusInfo;
}

interface AttentionListProps {
  project: string;
  items: readonly AttentionItem[];
  readOnly: boolean;
  focusingTaskId: string | null;
  onFocus: (taskId: string) => void;
  onView: (taskId: string) => void;
}

const MAX_COLLAPSED_ROWS = 3;

export function AttentionList({ project, items, readOnly, focusingTaskId, onFocus, onView }: AttentionListProps) {
  const { t } = useI18n();
  const headingId = useId();
  const rowPrefix = useId();
  const [expanded, setExpanded] = useState(false);

  useEffect(() => {
    setExpanded(false);
  }, [project]);

  if (items.length === 0) {
    return null;
  }

  const hasOverflow = items.length > MAX_COLLAPSED_ROWS;
  const visible = hasOverflow && !expanded ? items.slice(0, MAX_COLLAPSED_ROWS) : items;
  const hiddenCount = items.length - MAX_COLLAPSED_ROWS;
  const heading = t("web.attention_heading", items.length);

  return (
    <section className="attention-section" aria-labelledby={headingId}>
      <h2 id={headingId} className="attention-heading">
        <Icon name="warning" size={14} className="attention-heading-icon" />
        <span>{heading}</span>
      </h2>
      <GroupedList className={expanded ? "attention-list attention-list-expanded" : "attention-list"}>
        {visible.map(({ card, status }) => {
          const exec = cardExecutor(card);
          const canFocus = Boolean(card.local) && !readOnly;
          const titleId = `${rowPrefix}-${card.task_id}`;
          return (
            <ListRow
              key={card.task_id}
              className="attention-row"
              leading={<AgentAvatar agent={exec?.agent ?? ""} size="md" />}
              title={
                <span id={titleId} className="attention-row-title">
                  {card.title}
                </span>
              }
              subtitle={<span className="attention-row-status">{formatCardStatus(status, t)}</span>}
              trailing={
                canFocus ? (
                  <Button
                    variant="soft"
                    size="sm"
                    busy={focusingTaskId === card.task_id}
                    disabled={focusingTaskId !== null}
                    aria-describedby={titleId}
                    onClick={() => onFocus(card.task_id)}
                  >
                    {t("web.attention_open_window")}
                  </Button>
                ) : (
                  <Button variant="secondary" size="sm" aria-describedby={titleId} onClick={() => onView(card.task_id)}>
                    {t("web.attention_view")}
                  </Button>
                )
              }
            />
          );
        })}
        {hasOverflow && (
          <ListRow
            className="attention-toggle-row"
            title={expanded ? t("web.attention_less") : t("web.attention_more", hiddenCount)}
            onClick={() => setExpanded((value) => !value)}
          />
        )}
      </GroupedList>
    </section>
  );
}

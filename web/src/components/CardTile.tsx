import { taskHash } from "../hooks/useHashRoute";
import { useI18n } from "../i18n";
import type { Card } from "../types";
import { AssessmentBadges, ExecutionLine } from "./Badges";

export function CardTile({ card, active, selected = false, onSelect }: { card: Card; active: boolean; selected?: boolean; onSelect?: (id: string) => void }) {
  const { t } = useI18n();
  const className = ["card-tile", active ? "is-active" : "", selected ? "is-selected" : ""].filter(Boolean).join(" ");
  return (
    <li className="card-item">
      <a
        className={className}
        href={taskHash(card.task_id)}
        aria-current={active ? "true" : undefined}
        data-selected={selected ? "true" : undefined}
        data-task-id={card.task_id}
        onClick={() => onSelect?.(card.task_id)}
      >
        <span className="card-title">{card.title}</span>
        <span className="card-id">{card.task_id}</span>
        <span className="card-meta">
          {card.type && <span className="badge badge-type">{card.type}</span>}
          {card.request && <span className="badge badge-request">{t("web.request_badge")}</span>}
        </span>
        <AssessmentBadges card={card} />
        <ExecutionLine card={card} />
        {card.flow && (
          <span className="chain-line" data-attention={!!card.flow.reason}>
            {[card.flow.role, card.flow.status ?? t("web.not_authorized"), card.flow.finish ?? card.flow.start?.state, card.flow.outcome, card.flow.reason].filter(Boolean).join(" · ")}
            {card.flow.next && <span> → {card.flow.next}</span>}
          </span>
        )}
      </a>
    </li>
  );
}

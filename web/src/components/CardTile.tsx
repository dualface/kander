import { useId } from "react";
import { formatRelativeTime } from "../format";
import { taskHash } from "../hooks/useHashRoute";
import { useI18n } from "../i18n";
import type { Card } from "../types";
import { Icon } from "../ui";
import { AgentAvatar, RiskBadge } from "./Badges";
import { cardExecutor, formatCardStatus, type CardStatusInfo } from "./cardStatus";

interface CardTileProps {
  card: Card;
  status: CardStatusInfo | null;
  now: Date;
  active: boolean;
  selected?: boolean;
  onSelect?: (id: string) => void;
}

export function CardTile({ card, status, now, active, selected = false, onSelect }: CardTileProps) {
  const { t, language } = useI18n();
  const descId = useId();
  const highlighted = active || selected;
  const className = ["card-tile", active ? "is-active" : "", selected ? "is-selected" : "", highlighted ? "is-highlighted" : ""]
    .filter(Boolean)
    .join(" ");

  const exec = cardExecutor(card);
  let metaText = "";
  if (card.state === "done") {
    const relative = formatRelativeTime(card.completed_at || card.time || card.created_at, now, language);
    metaText = [card.type, relative].filter(Boolean).join(" · ");
  } else if (exec !== null) {
    metaText = [exec.agent, exec.host].filter(Boolean).join(" · ");
  } else {
    metaText = [card.type, card.scale].filter(Boolean).join(" · ");
  }

  const hasRiskBadge = card.risk === "high" || card.risk === "critical";
  const showMeta = exec !== null || metaText !== "" || hasRiskBadge;

  return (
    <li className="card-item">
      <a
        className={className}
        href={taskHash(card.task_id)}
        aria-current={active ? "true" : undefined}
        aria-describedby={descId}
        data-selected={selected ? "true" : undefined}
        data-task-id={card.task_id}
        onClick={() => onSelect?.(card.task_id)}
      >
        <span className="card-title">{card.title}</span>
        {status && (
          <span className={`card-status card-status-${status.tone}`}>
            <Icon name={status.icon} size={14} spin={status.tone === "running"} className="card-status-icon" />
            <span className="card-status-text">{formatCardStatus(status, t)}</span>
          </span>
        )}
        {showMeta && (
          <span className="card-meta">
            {exec !== null && <AgentAvatar agent={exec.agent} size="sm" />}
            {metaText !== "" && <span className="card-meta-text">{metaText}</span>}
            {hasRiskBadge && (
              <span className="card-meta-badge">
                <RiskBadge risk={card.risk} />
              </span>
            )}
          </span>
        )}
      </a>
      <span id={descId} className="visually-hidden">
        {card.task_id}
      </span>
    </li>
  );
}

import { taskHash } from "../hooks/useHashRoute";
import { useI18n } from "../i18n";
import type { Card } from "../types";
import { AssessmentBadges, ExecutionLine } from "./Badges";

export function CardTile({ card, active }: { card: Card; active: boolean }) {
  const { t } = useI18n();
  return (
    <li className="card-item">
      <a className={active ? "card-tile is-active" : "card-tile"} href={taskHash(card.task_id)} aria-current={active ? "true" : undefined}>
        <span className="card-title">{card.title}</span>
        <span className="card-id">{card.task_id}</span>
        <span className="card-meta">
          {card.type && <span className="badge badge-type">{card.type}</span>}
          {card.request && <span className="badge badge-request">{t("web.request_badge")}</span>}
        </span>
        <AssessmentBadges card={card} />
        <ExecutionLine card={card} />
      </a>
    </li>
  );
}

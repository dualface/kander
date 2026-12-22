import { useI18n } from "../i18n";
import type { AgentStatus, Card } from "../types";
import { Icon, type IconName } from "../ui/Icon";

const AGENT_ICONS: Record<string, IconName> = {
  working: "spinner",
  blocked: "warning",
  waiting: "clock",
  lost: "error",
  unreported: "circle-dashed",
  unknown: "question",
};

const AVATAR_VARIANTS = 5;

function avatarInfo(agent: string): { variant: string; letter: string } {
  const normalized = agent.trim().toLowerCase();
  if (normalized === "") {
    return { variant: "empty", letter: "" };
  }
  if (normalized.startsWith("claude")) {
    return { variant: "claude", letter: "C" };
  }
  if (normalized.startsWith("codex")) {
    return { variant: "codex", letter: "X" };
  }
  let hash = 0;
  for (let i = 0; i < normalized.length; i += 1) {
    hash = (hash * 31 + normalized.charCodeAt(i)) % AVATAR_VARIANTS;
  }
  return { variant: String(hash), letter: normalized[0].toUpperCase() };
}

export function AgentAvatar({ agent, size = "sm" }: { agent: string; size?: "sm" | "md" }) {
  const { variant, letter } = avatarInfo(agent);
  const className = `agent-avatar agent-avatar-${size} agent-avatar-${variant}`;
  return (
    <span className={className} aria-hidden="true">
      {letter !== "" ? letter : <Icon name="warning" size={size === "sm" ? 12 : 14} />}
    </span>
  );
}

export function RiskBadge({ risk }: { risk?: string }) {
  const { t } = useI18n();
  if (risk !== "high" && risk !== "critical") {
    return null;
  }
  return (
    <span className="card-risk-badge">
      {t(risk === "critical" ? "web.risk_badge_critical" : "web.risk_badge_high")}
    </span>
  );
}

export function agentClass(status: AgentStatus): string {
  return status.class in AGENT_ICONS ? status.class : "unknown";
}

export function AgentStatusView({ status }: { status: AgentStatus }) {
  const { t } = useI18n();
  const name = agentClass(status);
  return (
    <span className={`agent-status agent-${name}`} title={status.reason || undefined}>
      <Icon name={AGENT_ICONS[name]} size={14} />
      <span className="visually-hidden">{t("web.agent_status_label")}: </span>
      {t(`web.agent_${name}`)}
    </span>
  );
}

const ASSESSMENTS = ["difficulty", "risk", "scale"] as const;

function slug(value: string): string {
  return value.toLowerCase().replace(/[^a-z0-9]+/g, "-");
}

export function AssessmentBadges({ card }: { card: Card }) {
  const { t } = useI18n();
  const items = ASSESSMENTS.filter((key) => card[key]);
  if (items.length === 0) {
    return null;
  }
  return (
    <ul className="badges" aria-label={t("web.badge_assessment")}>
      {items.map((key) => (
        <li key={key} className={`badge badge-${key} badge-${key}-${slug(card[key] as string)}`} title={t(`web.badge_${key}`)}>
          <span className="visually-hidden">{t(`web.badge_${key}`)}: </span>
          {card[key]}
        </li>
      ))}
    </ul>
  );
}

export function ExecutionLine({ card }: { card: Card }) {
  const { t } = useI18n();
  const claimStatus = card.claim && card.claim.status !== "active" ? card.claim.status : "";
  if (!card.execution_label && !card.agent_status && !claimStatus) {
    return null;
  }
  return (
    <span className="execution">
      {card.execution_label && (
        <span className="execution-label" title={t("web.execution_label")}>
          {card.execution_label}
        </span>
      )}
      {card.agent_status && <AgentStatusView status={card.agent_status} />}
      {claimStatus && <span className="claim-status">{t(`web.claim_${claimStatus}`)}</span>}
    </span>
  );
}

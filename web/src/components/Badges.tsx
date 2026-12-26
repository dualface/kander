import { useI18n } from "../i18n";
import { Icon } from "../ui/Icon";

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

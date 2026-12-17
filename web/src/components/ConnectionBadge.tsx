import { useI18n } from "../i18n";
import type { ConnectionState } from "../types";

const GLYPH: Record<ConnectionState, string> = { connecting: "…", live: "●", reconnecting: "↻" };

export function ConnectionBadge({ state }: { state: ConnectionState }) {
  const { t } = useI18n();
  return (
    <span className={`connection connection-${state}`} role="status" aria-label={t("web.conn_label")}>
      <span aria-hidden="true">{GLYPH[state]}</span> {t(`web.conn_${state}`)}
    </span>
  );
}

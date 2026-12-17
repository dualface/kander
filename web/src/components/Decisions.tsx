import { useI18n } from "../i18n";
import { formatTime } from "../format";
import type { DecisionRecord } from "../types";

const HEADLINE = new Set(["id", "kind", "created_at"]);

function display(value: unknown): string {
  if (typeof value === "string") {
    return value;
  }
  if (typeof value === "number" || typeof value === "boolean") {
    return String(value);
  }
  return JSON.stringify(value);
}

function Decision({ record, index }: { record: DecisionRecord; index: number }) {
  const { t, language } = useI18n();
  const id = typeof record.id === "string" ? record.id : "";
  const kind = typeof record.kind === "string" ? record.kind : "";
  const created = typeof record.created_at === "string" ? record.created_at : "";
  const rows = Object.entries(record).filter(([key, value]) => !HEADLINE.has(key) && value !== null && value !== undefined && display(value) !== "");
  return (
    <li className="decision" data-testid={`decision-${index}`}>
      <div className="decision-head">
        {id && <span className="decision-id">{id}</span>}
        {kind && <span className="badge">{kind}</span>}
        {created && <time dateTime={created}>{formatTime(created, language)}</time>}
      </div>
      <dl className="kv">
        {rows.map(([key, value]) => (
          <div key={key} className="kv-row">
            <dt>{key}</dt>
            <dd>{display(value)}</dd>
          </div>
        ))}
      </dl>
      {rows.length === 0 && !id && <p className="muted">{t("web.decision_empty_record")}</p>}
    </li>
  );
}

export function Decisions({ decisions }: { decisions: DecisionRecord[] }) {
  const { t } = useI18n();
  if (decisions.length === 0) {
    return <p className="muted">{t("web.decisions_empty")}</p>;
  }
  return (
    <ol className="decisions">
      {decisions.map((record, index) => (
        <Decision key={typeof record.id === "string" && record.id !== "" ? record.id : `index-${index}`} record={record} index={index} />
      ))}
    </ol>
  );
}

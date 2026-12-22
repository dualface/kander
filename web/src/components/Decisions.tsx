import { formatTime } from "../format";
import { useI18n } from "../i18n";
import type { DecisionRecord } from "../types";

const OMITTED_FIELDS = new Set(["id", "kind", "created_at", "schema", "task_id"]);

const KIND_LABEL_KEYS: Record<string, string> = {
  human: "web.decision_kind_human",
  leader: "web.decision_kind_leader",
};

const FIELD_LABEL_KEYS: Record<string, string> = {
  question: "web.decision_field_question",
  answer: "web.decision_field_answer",
  options: "web.decision_field_options",
  recorded_by: "web.decision_field_recorded_by",
  channel: "web.decision_field_channel",
  authorization: "web.decision_field_authorization",
  reason: "web.decision_field_reason",
};

const CHANNEL_LABEL_KEYS: Record<string, string> = {
  web: "web.decision_ch_web",
  cli: "web.decision_ch_cli",
  pane: "web.decision_ch_pane",
  notify: "web.decision_ch_notify",
};

function formatFieldValue(key: string, value: unknown, t: (k: string) => string): string {
  if (key === "channel" && typeof value === "string") {
    const chKey = CHANNEL_LABEL_KEYS[value];
    return chKey ? t(chKey) : value;
  }
  if (key === "options" && Array.isArray(value)) {
    if (value.length === 0) {
      return "";
    }
    const formatted = value
      .map((item) => {
        if (item && typeof item === "object") {
          const opt = item as Record<string, unknown>;
          const k = typeof opt.key === "string" ? opt.key : "";
          const l = typeof opt.label === "string" ? opt.label : "";
          if (k && l) {
            return `${k}: ${l}`;
          }
          return l || k;
        }
        return typeof item === "string" ? item : JSON.stringify(item);
      })
      .filter(Boolean);
    return formatted.join("\n");
  }
  if (key === "authorization" && value && typeof value === "object" && !Array.isArray(value)) {
    const auth = value as Record<string, unknown>;
    const grantedBy = typeof auth.granted_by === "string" ? auth.granted_by : "";
    const date = typeof auth.date === "string" ? auth.date : "";
    const wording = typeof auth.wording === "string" ? auth.wording : "";
    const head = [grantedBy, date].filter(Boolean).join(" · ");
    if (head && wording) {
      return `${head}\n${wording}`;
    }
    if (head || wording) {
      return head || wording;
    }
  }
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
  const kindLabel = kind !== "" ? (KIND_LABEL_KEYS[kind] ? t(KIND_LABEL_KEYS[kind]) : kind) : "";
  const created = typeof record.created_at === "string" ? record.created_at : "";

  const rows: Array<[string, string, string]> = [];
  for (const [key, value] of Object.entries(record)) {
    if (OMITTED_FIELDS.has(key) || value === null || value === undefined) {
      continue;
    }
    const text = formatFieldValue(key, value, t);
    if (text === "") {
      continue;
    }
    const label = FIELD_LABEL_KEYS[key] ? t(FIELD_LABEL_KEYS[key]) : key;
    rows.push([key, label, text]);
  }

  return (
    <li className="decision" data-testid={`decision-${index}`}>
      {(kindLabel !== "" || created !== "" || id !== "") && (
        <div className="decision-head">
          {kindLabel !== "" && <span className="badge decision-kind">{kindLabel}</span>}
          {id !== "" && <span className="decision-id">{id}</span>}
          {created !== "" && <time dateTime={created}>{formatTime(created, language)}</time>}
        </div>
      )}
      {rows.length > 0 && (
        <dl className="kv">
          {rows.map(([key, label, text]) => (
            <div key={key} className="kv-row">
              <dt>{label}</dt>
              <dd>{text}</dd>
            </div>
          ))}
        </dl>
      )}
      {rows.length === 0 && id === "" && kindLabel === "" && <p className="muted">{t("web.decision_empty_record")}</p>}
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

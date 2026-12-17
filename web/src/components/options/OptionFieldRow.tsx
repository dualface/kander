import { useId } from "react";
import { useI18n } from "../../i18n";
import type { OptionField } from "../../typesM2";

interface OptionFieldRowProps {
  field: OptionField;
  value: string | boolean | number;
  dirty: boolean;
  policyRevision: number;
  onChange: (id: string, value: string | boolean | number) => void;
}

export function OptionFieldRow({ field, value, dirty, policyRevision, onChange }: OptionFieldRowProps) {
  const { t } = useI18n();
  const inputId = useId();
  const listId = useId();
  const choices = field.choices ?? [];

  return (
    <div className={dirty ? "option-row option-row-dirty" : "option-row"}>
      <div className="option-row-head">
        <label htmlFor={inputId} className="option-field-name">
          {field.id}
        </label>
        <div className="option-badges">
          <span className={`badge option-source option-source-${field.source}`}>{t(`web.opt_source_${field.source}`)}</span>
          {field.policy_backed && <span className="badge option-policy-badge">{t("web.opt_policy_rev", policyRevision)}</span>}
          {dirty && <span className="badge option-dirty-badge">{t("web.opt_modified")}</span>}
        </div>
      </div>
      <div className="option-row-control">
        {field.type === "bool" && (
          <label className="toggle">
            <input id={inputId} type="checkbox" checked={Boolean(value)} onChange={(event) => onChange(field.id, event.target.checked)} />
            <span>{Boolean(value) ? t("web.opt_enabled") : t("web.opt_disabled")}</span>
          </label>
        )}
        {field.type === "enum" && (
          <select id={inputId} value={String(value)} onChange={(event) => onChange(field.id, event.target.value)}>
            {choices.map((choice) => (
              <option key={choice.value} value={choice.value}>
                {choice.label || choice.value}
              </option>
            ))}
          </select>
        )}
        {field.type === "int" && (
          <input
            id={inputId}
            type="number"
            value={String(value)}
            onChange={(event) => {
              const parsed = Number.parseInt(event.target.value, 10);
              onChange(field.id, Number.isNaN(parsed) ? 0 : parsed);
            }}
          />
        )}
        {field.type === "string" && (
          <>
            <input
              id={inputId}
              type="text"
              value={String(value)}
              list={choices.length > 0 ? listId : undefined}
              placeholder={field.allow_custom ? t("web.opt_custom_placeholder") : undefined}
              onChange={(event) => onChange(field.id, event.target.value)}
            />
            {choices.length > 0 && (
              <datalist id={listId}>
                {choices.map((choice) => (
                  <option key={choice.value} value={choice.value}>
                    {choice.label}
                  </option>
                ))}
              </datalist>
            )}
          </>
        )}
      </div>
    </div>
  );
}

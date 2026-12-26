import { useId } from "react";
import { useI18n } from "../../i18n";
import type { OptionField } from "../../typesSettings";
import { ListRow, SelectMenu, Switch } from "../../ui";
import { formatChoiceLabel, formatFieldText } from "./fieldLabels";

export interface OptionFieldRowProps {
  field: OptionField;
  value: string | boolean | number;
  dirty: boolean;
  pendingUpdate?: boolean;
  policyRevision: number;
  onChange: (id: string, value: string | boolean | number) => void;
}

export function OptionFieldRow({
  field,
  value,
  dirty,
  pendingUpdate = false,
  policyRevision,
  onChange,
}: OptionFieldRowProps) {
  const { t } = useI18n();
  const inputId = useId();
  const choices = field.choices ?? [];
  const text = formatFieldText(field, t);

  const sourceLabel = field.policy_backed ? t("web.opt_policy_rev", policyRevision) : t(`web.opt_source_${field.source}`);
  const selectOptions = choices.map((choice) => ({
    value: choice.value,
    label: formatChoiceLabel(field.id, choice, t),
  }));

  const subtitle = (
    <span className="option-row-sub">
      {text.description && <span className="option-row-desc">{text.description}</span>}
      <span className="option-row-meta">
        {text.known && (
          <>
            <code className="option-row-key">{field.id}</code>
            <span className="option-meta-sep" aria-hidden="true">
              ·
            </span>
          </>
        )}
        <span className={`option-meta-source option-meta-source-${field.source}`}>{sourceLabel}</span>
        {dirty && (
          <>
            <span className="option-meta-sep" aria-hidden="true">
              ·
            </span>
            <span className="option-meta-dirty">{t("web.opt_modified")}</span>
          </>
        )}
      </span>
    </span>
  );

  let control;
  if (pendingUpdate) {
    control = (
      <SelectMenu
        id={inputId}
        ariaLabel={text.accessibleLabel}
        align="end"
        value=""
        options={[]}
        allowCustom={field.allow_custom !== false}
        placeholder={t("web.opt_updated_on_save")}
        emptyLabel={t("web.opt_updated_on_save_hint")}
        customPlaceholder={t("web.opt_custom_placeholder")}
        onChange={(next) => onChange(field.id, next)}
      />
    );
  } else if (field.type === "bool") {
    control = (
      <Switch
        id={inputId}
        checked={Boolean(value)}
        ariaLabel={text.accessibleLabel}
        onChange={(next) => onChange(field.id, next)}
      />
    );
  } else if (field.type === "enum") {
    control = (
      <SelectMenu
        id={inputId}
        ariaLabel={text.accessibleLabel}
        align="end"
        value={String(value)}
        options={selectOptions}
        onChange={(next) => onChange(field.id, next)}
      />
    );
  } else if (field.type === "int") {
    control = (
      <input
        id={inputId}
        type="number"
        className="ui-input option-inline-input"
        aria-label={text.accessibleLabel}
        value={String(value)}
        onChange={(event) => {
          const parsed = Number.parseInt(event.target.value, 10);
          onChange(field.id, Number.isNaN(parsed) ? 0 : parsed);
        }}
      />
    );
  } else if (choices.length > 0 || field.allow_custom) {
    const stringOptions = selectOptions.some((option) => option.value === "")
      ? selectOptions
      : [{ value: "", label: t("web.opt_val_default") }, ...selectOptions];
    control = (
      <SelectMenu
        id={inputId}
        ariaLabel={text.accessibleLabel}
        align="end"
        value={String(value)}
        options={stringOptions}
        allowCustom={Boolean(field.allow_custom)}
        placeholder={t("web.opt_val_default")}
        customPlaceholder={t("web.opt_custom_placeholder")}
        onChange={(next) => onChange(field.id, next)}
      />
    );
  } else {
    control = (
      <input
        id={inputId}
        type="text"
        className="ui-input option-inline-input"
        aria-label={text.accessibleLabel}
        value={String(value)}
        onChange={(event) => onChange(field.id, event.target.value)}
      />
    );
  }

  const rowClasses = [
    "option-list-row",
    field.type === "bool" && !pendingUpdate ? "option-list-row-switch" : "",
    dirty ? "option-list-row-dirty" : "",
  ]
    .filter(Boolean)
    .join(" ");

  return (
    <ListRow
      className={rowClasses}
      title={text.title}
      subtitle={subtitle}
      trailing={
        <div className={field.type === "bool" && !pendingUpdate ? "option-control-switch" : "option-control-field"}>
          {control}
        </div>
      }
    />
  );
}

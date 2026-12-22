import { forwardRef, useId, type InputHTMLAttributes, type TextareaHTMLAttributes } from "react";
import { useI18n } from "../i18n";
import { Icon } from "./Icon";

interface TextFieldBaseProps {
  label: string;
  value: string;
  onChange: (value: string) => void;
  hint?: string;
  error?: string;
  id?: string;
  autoFocusTarget?: boolean;
  className?: string;
  inputClassName?: string;
}

export type TextFieldProps =
  | (TextFieldBaseProps & {
      multiline?: false;
      rows?: never;
    } & Omit<InputHTMLAttributes<HTMLInputElement>, "value" | "onChange" | "id" | "className">)
  | (TextFieldBaseProps & {
      multiline: true;
      rows?: number;
    } & Omit<TextareaHTMLAttributes<HTMLTextAreaElement>, "value" | "onChange" | "id" | "className">);

export function TextField(props: TextFieldProps) {
  const autoId = useId();
  const id = props.id ?? autoId;
  const hintId = props.hint ? `${id}-hint` : undefined;
  const errorId = props.error ? `${id}-error` : undefined;
  const describedBy = [hintId, errorId].filter(Boolean).join(" ") || undefined;
  const hasError = Boolean(props.error);

  if (props.multiline) {
    const {
      label,
      value,
      onChange,
      hint,
      error,
      id: _id,
      autoFocusTarget,
      className,
      inputClassName,
      multiline: _multiline,
      rows = 4,
      ...textareaProps
    } = props;

    return (
      <div className={["ui-field", className ?? ""].filter(Boolean).join(" ")}>
        <label htmlFor={id} className="ui-field-label">
          {label}
        </label>
        {hint && (
          <p id={hintId} className="ui-field-hint">
            {hint}
          </p>
        )}
        <textarea
          {...textareaProps}
          id={id}
          rows={rows}
          value={value}
          data-autofocus={autoFocusTarget ? "" : undefined}
          aria-invalid={hasError}
          aria-describedby={describedBy}
          className={["ui-input", "ui-textarea", inputClassName ?? ""].filter(Boolean).join(" ")}
          onChange={(event) => onChange(event.target.value)}
        />
        {error && (
          <p id={errorId} className="ui-field-error">
            {error}
          </p>
        )}
      </div>
    );
  }

  const {
    label,
    value,
    onChange,
    hint,
    error,
    id: _id,
    autoFocusTarget,
    className,
    inputClassName,
    multiline: _multiline,
    type = "text",
    ...inputProps
  } = props;

  return (
    <div className={["ui-field", className ?? ""].filter(Boolean).join(" ")}>
      <label htmlFor={id} className="ui-field-label">
        {label}
      </label>
      {hint && (
        <p id={hintId} className="ui-field-hint">
          {hint}
        </p>
      )}
      <input
        {...inputProps}
        id={id}
        type={type}
        value={value}
        data-autofocus={autoFocusTarget ? "" : undefined}
        aria-invalid={hasError}
        aria-describedby={describedBy}
        className={["ui-input", inputClassName ?? ""].filter(Boolean).join(" ")}
        onChange={(event) => onChange(event.target.value)}
      />
      {error && (
        <p id={errorId} className="ui-field-error">
          {error}
        </p>
      )}
    </div>
  );
}

export interface SearchFieldProps extends Omit<InputHTMLAttributes<HTMLInputElement>, "value" | "onChange" | "type"> {
  value: string;
  onChange: (value: string) => void;
  label: string;
  clearLabel?: string;
}

export const SearchField = forwardRef<HTMLInputElement, SearchFieldProps>(function SearchField(
  { value, onChange, label, clearLabel, placeholder, className, disabled, ...rest },
  ref,
) {
  const { t } = useI18n();
  const resolvedClearLabel = clearLabel ?? t("web.clear");
  return (
    <div className={["ui-search", className ?? ""].filter(Boolean).join(" ")}>
      <Icon name="search" size={16} className="ui-search-icon" />
      <input
        {...rest}
        ref={ref}
        type="search"
        value={value}
        disabled={disabled}
        aria-label={label}
        placeholder={placeholder}
        className="ui-search-input"
        onChange={(event) => onChange(event.target.value)}
      />
      {value !== "" && !disabled && (
        <button
          type="button"
          className="ui-search-clear"
          aria-label={resolvedClearLabel}
          onClick={() => onChange("")}
        >
          <Icon name="close" size={14} />
        </button>
      )}
    </div>
  );
});

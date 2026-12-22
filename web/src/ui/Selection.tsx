import { useId, useRef, type KeyboardEvent } from "react";
import { Icon, type IconName } from "./Icon";

export interface SegmentOption<T extends string = string> {
  value: T;
  label: string;
  count?: number;
  disabled?: boolean;
}

export interface SegmentedControlProps<T extends string = string> {
  options: readonly SegmentOption<T>[];
  value: T;
  onChange: (value: T) => void;
  label: string;
  idPrefix?: string;
  className?: string;
}

export function SegmentedControl<T extends string = string>({
  options,
  value,
  onChange,
  label,
  idPrefix,
  className,
}: SegmentedControlProps<T>) {
  const buttonRefs = useRef<Array<HTMLButtonElement | null>>([]);

  const moveSelection = (startIndex: number, delta: number) => {
    const count = options.length;
    if (count === 0) {
      return;
    }
    let idx = startIndex;
    for (let step = 0; step < count; step += 1) {
      idx = (idx + delta + count) % count;
      if (!options[idx].disabled) {
        onChange(options[idx].value);
        buttonRefs.current[idx]?.focus();
        return;
      }
    }
  };

  const onKeyDown = (event: KeyboardEvent<HTMLButtonElement>, index: number) => {
    if (event.key === "ArrowRight") {
      event.preventDefault();
      moveSelection(index, 1);
    } else if (event.key === "ArrowLeft") {
      event.preventDefault();
      moveSelection(index, -1);
    } else if (event.key === "Home") {
      event.preventDefault();
      moveSelection(options.length - 1, 1);
    } else if (event.key === "End") {
      event.preventDefault();
      moveSelection(0, -1);
    }
  };

  return (
    <div className={["ui-segmented", className ?? ""].filter(Boolean).join(" ")} role="tablist" aria-label={label}>
      {options.map((option, index) => {
        const selected = option.value === value;
        return (
          <button
            key={option.value}
            id={idPrefix ? `${idPrefix}-${index}` : undefined}
            ref={(el) => {
              buttonRefs.current[index] = el;
            }}
            type="button"
            role="tab"
            aria-selected={selected}
            tabIndex={selected ? 0 : -1}
            disabled={option.disabled}
            className={selected ? "ui-segment ui-segment-selected" : "ui-segment"}
            onClick={() => {
              onChange(option.value);
              buttonRefs.current[index]?.scrollIntoView?.({ block: "nearest", inline: "nearest" });
            }}
            onKeyDown={(event) => onKeyDown(event, index)}
          >
            <span className="ui-segment-label">{option.label}</span>
            {option.count !== undefined && <span className="ui-segment-count">{option.count}</span>}
          </button>
        );
      })}
    </div>
  );
}

export interface FilterChipProps {
  label: string;
  selected?: boolean;
  count?: number;
  compact?: boolean;
  icon?: IconName;
  disabled?: boolean;
  onClick?: () => void;
  onRemove?: () => void;
  removeLabel?: string;
  className?: string;
}

export function FilterChip({
  label,
  selected = false,
  count,
  compact = false,
  icon,
  disabled = false,
  onClick,
  onRemove,
  removeLabel,
  className,
}: FilterChipProps) {
  const classes = [
    "ui-chip",
    selected ? "ui-chip-selected" : "",
    compact ? "ui-chip-compact" : "",
    onRemove ? "ui-chip-removable" : "",
    className ?? "",
  ]
    .filter(Boolean)
    .join(" ");

  if (onRemove) {
    return (
      <span className={classes}>
        {icon && <Icon name={icon} size={14} className="ui-chip-icon" />}
        <span className="ui-chip-label">{label}</span>
        {count !== undefined && <span className="ui-chip-count">{count}</span>}
        <button
          type="button"
          className="ui-chip-remove"
          aria-label={removeLabel ?? label}
          disabled={disabled}
          onClick={onRemove}
        >
          <Icon name="close" size={12} />
        </button>
      </span>
    );
  }

  return (
    <button
      type="button"
      className={classes}
      aria-pressed={selected}
      disabled={disabled}
      onClick={onClick}
    >
      {icon && <Icon name={icon} size={14} className="ui-chip-icon" />}
      <span className="ui-chip-label">{label}</span>
      {count !== undefined && <span className="ui-chip-count">{count}</span>}
    </button>
  );
}

export interface SwitchProps {
  checked: boolean;
  onChange: (checked: boolean) => void;
  label?: string;
  ariaLabel?: string;
  description?: string;
  disabled?: boolean;
  id?: string;
  className?: string;
}

export function Switch({
  checked,
  onChange,
  label,
  ariaLabel,
  description,
  disabled = false,
  id,
  className,
}: SwitchProps) {
  const autoId = useId();
  const controlId = id ?? autoId;
  const labelId = label ? `${controlId}-label` : undefined;
  const descId = description ? `${controlId}-desc` : undefined;

  return (
    <div className={["ui-switch-field", disabled ? "ui-switch-disabled" : "", className ?? ""].filter(Boolean).join(" ")}>
      <button
        id={controlId}
        type="button"
        role="switch"
        aria-checked={checked}
        aria-label={!label ? ariaLabel : undefined}
        aria-labelledby={labelId}
        aria-describedby={descId}
        disabled={disabled}
        className={checked ? "ui-switch ui-switch-on" : "ui-switch"}
        onClick={() => onChange(!checked)}
      >
        <span className="ui-switch-knob" aria-hidden="true" />
      </button>
      {(label || description) && (
        <div className="ui-switch-text">
          {label && (
            <label id={labelId} htmlFor={controlId} className="ui-switch-label">
              {label}
            </label>
          )}
          {description && (
            <span id={descId} className="ui-switch-desc">
              {description}
            </span>
          )}
        </div>
      )}
    </div>
  );
}

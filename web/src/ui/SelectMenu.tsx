import {
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent as ReactKeyboardEvent,
} from "react";
import { createPortal } from "react-dom";
import { Icon } from "./Icon";
import { computeFloatingPosition, focusables, isComposingKey, isEditableElement, isTopOverlay, popOverlay, pushOverlay, type FloatingPosition } from "./overlay";

export interface SelectOption {
  value: string;
  label: string;
  subtitle?: string;
  disabled?: boolean;
}

interface SelectMenuBaseProps {
  options: readonly SelectOption[];
  label?: string;
  ariaLabel?: string;
  placeholder?: string;
  hint?: string;
  error?: string;
  disabled?: boolean;
  allowCustom?: boolean;
  customPlaceholder?: string;
  emptyLabel?: string;
  align?: "start" | "end";
  id?: string;
  autoFocusTarget?: boolean;
  className?: string;
}

export type SelectMenuProps =
  | (SelectMenuBaseProps & {
      multiple?: false;
      value: string;
      onChange: (value: string) => void;
    })
  | (SelectMenuBaseProps & {
      multiple: true;
      value: readonly string[];
      onChange: (value: string[]) => void;
    });

export function SelectMenu(props: SelectMenuProps) {
  const {
    options,
    label,
    ariaLabel,
    placeholder = "",
    hint,
    error,
    disabled = false,
    allowCustom = false,
    customPlaceholder = "",
    emptyLabel = "",
    align = "start",
    id,
    autoFocusTarget = false,
    className,
  } = props;

  const isMultiple = props.multiple === true;
  const selectedSet = useMemo<Set<string>>(() => {
    if (isMultiple) {
      return new Set(props.value);
    }
    const matchesOption = options.some((opt) => opt.value === props.value);
    return new Set(props.value !== "" || matchesOption ? [props.value] : []);
  }, [isMultiple, options, props.value]);

  const [open, setOpen] = useState(false);
  const [activeIndex, setActiveIndex] = useState(-1);
  const [customDraft, setCustomDraft] = useState("");
  const [pos, setPos] = useState<FloatingPosition | null>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const popupRef = useRef<HTMLDivElement>(null);
  const listboxRef = useRef<HTMLDivElement>(null);
  const customInputRef = useRef<HTMLInputElement>(null);
  const optionRefs = useRef<Array<HTMLDivElement | null>>([]);
  const overlayIdRef = useRef<symbol>(Symbol("select-menu"));
  const typeaheadRef = useRef<{ buffer: string; timer: ReturnType<typeof setTimeout> | null }>({
    buffer: "",
    timer: null,
  });

  const autoId = useId();
  const controlId = id ?? autoId;
  const listboxId = `${controlId}-listbox`;
  const hintId = hint ? `${controlId}-hint` : undefined;
  const errorId = error ? `${controlId}-error` : undefined;
  const describedBy = [hintId, errorId].filter(Boolean).join(" ") || undefined;

  const firstEnabled = useCallback((): number => {
    return options.findIndex((option) => !option.disabled);
  }, [options]);

  const lastEnabled = useCallback((): number => {
    for (let i = options.length - 1; i >= 0; i -= 1) {
      if (!options[i].disabled) {
        return i;
      }
    }
    return -1;
  }, [options]);

  const moveActive = useCallback(
    (from: number, delta: number): number => {
      const count = options.length;
      if (count === 0) {
        return -1;
      }
      let idx = from < 0 ? (delta > 0 ? -1 : count) : from;
      for (let step = 0; step < count; step += 1) {
        idx = (idx + delta + count) % count;
        if (!options[idx].disabled) {
          return idx;
        }
      }
      return -1;
    },
    [options],
  );

  const closeMenu = useCallback((restoreFocus: boolean) => {
    setOpen(false);
    setActiveIndex(-1);
    setCustomDraft("");
    if (restoreFocus) {
      triggerRef.current?.focus();
    }
  }, []);

  const openMenu = useCallback(
    (initial: "selected" | "first" | "last" = "selected") => {
      if (disabled) {
        return;
      }
      let next = -1;
      if (initial === "selected") {
        const selectedIdx = options.findIndex((option) => !option.disabled && selectedSet.has(option.value));
        next = selectedIdx !== -1 ? selectedIdx : firstEnabled();
      } else if (initial === "last") {
        next = lastEnabled();
      } else {
        next = firstEnabled();
      }
      setActiveIndex(next);
      setOpen(true);
    },
    [disabled, firstEnabled, lastEnabled, options, selectedSet],
  );

  const updatePosition = useCallback(() => {
    const trigger = triggerRef.current;
    const popup = popupRef.current;
    if (!trigger) {
      return;
    }
    const anchor = trigger.getBoundingClientRect();
    const popupRect = popup?.getBoundingClientRect();
    const width = Math.max(anchor.width, popupRect && popupRect.width > 0 ? popupRect.width : 270);
    const naturalHeight = popup ? Math.max(popup.scrollHeight, popupRect?.height ?? 0) : 0;
    const height =
      naturalHeight > 0 ? naturalHeight : Math.min(340, options.length * 44 + (allowCustom ? 64 : 16));
    setPos(computeFloatingPosition(anchor, width, height, window.innerWidth, window.innerHeight, align));
  }, [align, allowCustom, options.length]);

  useLayoutEffect(() => {
    if (!open) {
      return;
    }
    updatePosition();
  }, [open, updatePosition]);

  useEffect(() => {
    if (!open) {
      return;
    }
    const overlayId = overlayIdRef.current;
    pushOverlay(overlayId);

    const onWindowKeyDown = (event: KeyboardEvent) => {
      if (isComposingKey(event)) {
        return;
      }
      if (event.key === "Escape" && isTopOverlay(overlayId)) {
        event.preventDefault();
        event.stopImmediatePropagation();
        closeMenu(true);
      }
    };

    const onPointerDown = (event: MouseEvent) => {
      const target = event.target as Node | null;
      if (!target) {
        return;
      }
      if (popupRef.current?.contains(target) || triggerRef.current?.contains(target)) {
        return;
      }
      if (isEditableElement(target)) {
        closeMenu(false);
        return;
      }
      event.preventDefault();
      closeMenu(true);
    };

    const onViewportChange = () => updatePosition();

    window.addEventListener("keydown", onWindowKeyDown, true);
    document.addEventListener("mousedown", onPointerDown, true);
    window.addEventListener("resize", onViewportChange);
    window.addEventListener("scroll", onViewportChange, true);
    return () => {
      popOverlay(overlayId);
      window.removeEventListener("keydown", onWindowKeyDown, true);
      document.removeEventListener("mousedown", onPointerDown, true);
      window.removeEventListener("resize", onViewportChange);
      window.removeEventListener("scroll", onViewportChange, true);
    };
  }, [open, closeMenu, updatePosition]);

  useEffect(() => {
    if (!open) {
      return;
    }
    if (document.activeElement === customInputRef.current) {
      return;
    }
    listboxRef.current?.focus();
  }, [open]);

  useEffect(() => {
    if (open && activeIndex >= 0) {
      optionRefs.current[activeIndex]?.scrollIntoView?.({ block: "nearest" });
    }
  }, [open, activeIndex]);

  useEffect(() => {
    return () => {
      if (typeaheadRef.current.timer) {
        clearTimeout(typeaheadRef.current.timer);
      }
    };
  }, []);

  const selectValue = (nextVal: string) => {
    if (props.multiple === true) {
      const exists = props.value.includes(nextVal);
      const updated = exists ? props.value.filter((item) => item !== nextVal) : [...props.value, nextVal];
      props.onChange(updated);
      return;
    }
    props.onChange(nextVal);
    closeMenu(true);
  };

  const commitCustomValue = () => {
    const trimmed = customDraft.trim();
    if (trimmed === "") {
      return;
    }
    if (props.multiple === true) {
      if (!props.value.includes(trimmed)) {
        props.onChange([...props.value, trimmed]);
      }
      setCustomDraft("");
      return;
    }
    props.onChange(trimmed);
    closeMenu(true);
  };

  const onTriggerKeyDown = (event: ReactKeyboardEvent<HTMLButtonElement>) => {
    if (disabled) {
      return;
    }
    if (event.key === "ArrowDown" || event.key === "Enter" || event.key === " ") {
      event.preventDefault();
      openMenu("selected");
    } else if (event.key === "ArrowUp") {
      event.preventDefault();
      openMenu("last");
    }
  };

  const onListboxKeyDown = (event: ReactKeyboardEvent<HTMLDivElement>) => {
    if (event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation();
      closeMenu(true);
      return;
    }
    if (event.key === "Tab") {
      event.preventDefault();
      event.stopPropagation();
      if (allowCustom) {
        if (event.shiftKey) {
          closeMenu(true);
        } else {
          customInputRef.current?.focus();
        }
        return;
      }
      const trigger = triggerRef.current;
      const container = trigger?.closest<HTMLElement>('[role="dialog"], [role="alertdialog"]');
      if (trigger && container) {
        const items = focusables(container);
        const idx = items.indexOf(trigger);
        closeMenu(false);
        if (idx !== -1 && items.length > 0) {
          items[(idx + (event.shiftKey ? -1 : 1) + items.length) % items.length].focus();
        } else {
          trigger.focus();
        }
        return;
      }
      closeMenu(true);
      return;
    }
    if (event.key === "ArrowDown") {
      event.preventDefault();
      setActiveIndex((current) => moveActive(current, 1));
      return;
    }
    if (event.key === "ArrowUp") {
      event.preventDefault();
      setActiveIndex((current) => moveActive(current, -1));
      return;
    }
    if (event.key === "Home") {
      event.preventDefault();
      setActiveIndex(firstEnabled());
      return;
    }
    if (event.key === "End") {
      event.preventDefault();
      setActiveIndex(lastEnabled());
      return;
    }
    if (event.key === "Enter" || event.key === " ") {
      if (activeIndex >= 0 && options[activeIndex] && !options[activeIndex].disabled) {
        event.preventDefault();
        selectValue(options[activeIndex].value);
      }
      return;
    }
    if (event.key.length === 1 && !event.ctrlKey && !event.metaKey && !event.altKey) {
      event.preventDefault();
      const state = typeaheadRef.current;
      if (state.timer) {
        clearTimeout(state.timer);
      }
      const nextBuffer = (state.buffer + event.key).toLowerCase();
      state.buffer = nextBuffer;
      state.timer = setTimeout(() => {
        state.buffer = "";
        state.timer = null;
      }, 600);

      const start = activeIndex >= 0 ? activeIndex : 0;
      const findMatch = (query: string, fromOffset: number): number => {
        for (let step = 0; step < options.length; step += 1) {
          const idx = (fromOffset + step) % options.length;
          const option = options[idx];
          if (!option.disabled && option.label.toLowerCase().startsWith(query)) {
            return idx;
          }
        }
        return -1;
      };

      let match = findMatch(nextBuffer, start);
      if (match === -1 && nextBuffer.length > 1) {
        const single = event.key.toLowerCase();
        state.buffer = single;
        match = findMatch(single, (start + 1) % Math.max(1, options.length));
      }
      if (match !== -1) {
        setActiveIndex(match);
      }
    }
  };

  const displayText = useMemo(() => {
    if (props.multiple === true) {
      if (props.value.length === 0) {
        return placeholder;
      }
      return props.value
        .map((val) => options.find((opt) => opt.value === val)?.label ?? val)
        .join(", ");
    }
    const found = options.find((opt) => opt.value === props.value);
    if (found) {
      return found.label;
    }
    return props.value !== "" ? props.value : placeholder;
  }, [options, placeholder, props.multiple, props.value]);

  const isPlaceholder = props.multiple === true ? props.value.length === 0 : props.value === "" && !options.some((opt) => opt.value === "");
  const activeOptionId = activeIndex >= 0 ? `${controlId}-opt-${activeIndex}` : undefined;

  const trigger = (
    <button
      ref={triggerRef}
      id={controlId}
      type="button"
      role="combobox"
      aria-haspopup="listbox"
      aria-expanded={open}
      aria-controls={open ? listboxId : undefined}
      aria-label={!label ? ariaLabel : undefined}
      aria-invalid={Boolean(error)}
      aria-describedby={describedBy}
      disabled={disabled}
      data-autofocus={autoFocusTarget ? "" : undefined}
      className={["ui-select-trigger", open ? "ui-select-trigger-open" : "", isPlaceholder ? "ui-select-placeholder" : ""]
        .filter(Boolean)
        .join(" ")}
      onClick={() => {
        if (open) {
          closeMenu(true);
        } else {
          openMenu("selected");
        }
      }}
      onKeyDown={onTriggerKeyDown}
    >
      <span className="ui-select-value">{displayText}</span>
      <Icon name="chevrons-up-down" size={15} className="ui-select-chevron" />
    </button>
  );

  const popup =
    open &&
    createPortal(
      <div
        ref={popupRef}
        className="ui-menu ui-select-popup"
        data-placement={pos?.placement ?? "bottom"}
        style={
          pos
            ? {
                top: `${pos.top}px`,
                left: `${pos.left}px`,
                maxWidth: `${pos.maxWidth}px`,
                maxHeight: `${pos.maxHeight}px`,
              }
            : undefined
        }
      >
        <div
          ref={listboxRef}
          id={listboxId}
          role="listbox"
          aria-label={label ?? ariaLabel}
          aria-multiselectable={isMultiple || undefined}
          aria-activedescendant={activeOptionId}
          tabIndex={-1}
          className="ui-select-listbox"
          onKeyDown={onListboxKeyDown}
        >
          {options.length === 0 && emptyLabel && <div className="ui-select-empty">{emptyLabel}</div>}
          {options.map((option, index) => {
            const selected = selectedSet.has(option.value);
            const active = activeIndex === index;
            return (
              <div
                key={`${option.value}-${index}`}
                ref={(el) => {
                  optionRefs.current[index] = el;
                }}
                id={`${controlId}-opt-${index}`}
                role="option"
                aria-selected={selected}
                aria-disabled={option.disabled || undefined}
                className={[
                  "ui-menu-item",
                  "ui-select-option",
                  selected ? "ui-select-option-selected" : "",
                  active ? "ui-select-option-active" : "",
                  option.disabled ? "ui-select-option-disabled" : "",
                ]
                  .filter(Boolean)
                  .join(" ")}
                onMouseEnter={() => {
                  if (!option.disabled) {
                    setActiveIndex(index);
                  }
                }}
                onMouseDown={(event) => {
                  event.preventDefault();
                }}
                onClick={() => {
                  if (!option.disabled) {
                    selectValue(option.value);
                  }
                }}
              >
                <span className="ui-select-check" aria-hidden="true">
                  {selected && <Icon name="check" size={15} />}
                </span>
                <span className="ui-menu-item-text">
                  <span className="ui-menu-item-label">{option.label}</span>
                  {option.subtitle && <span className="ui-menu-item-subtitle">{option.subtitle}</span>}
                </span>
              </div>
            );
          })}
        </div>
        {allowCustom && (
          <div className="ui-select-custom">
            <input
              ref={customInputRef}
              type="text"
              className="ui-input ui-select-custom-input"
              value={customDraft}
              placeholder={customPlaceholder}
              aria-label={customPlaceholder || label || ariaLabel}
              onChange={(event) => setCustomDraft(event.target.value)}
              onKeyDown={(event) => {
                if (isComposingKey(event)) {
                  return;
                }
                if (event.key === "Enter") {
                  event.preventDefault();
                  event.stopPropagation();
                  commitCustomValue();
                } else if (event.key === "Escape") {
                  event.preventDefault();
                  event.stopPropagation();
                  closeMenu(true);
                } else if (event.key === "ArrowUp") {
                  event.preventDefault();
                  listboxRef.current?.focus();
                  setActiveIndex(lastEnabled());
                } else if (event.key === "Tab") {
                  event.preventDefault();
                  event.stopPropagation();
                  if (event.shiftKey) {
                    listboxRef.current?.focus();
                  } else {
                    closeMenu(true);
                  }
                }
              }}
            />
          </div>
        )}
      </div>,
      document.body,
    );

  if (!label && !hint && !error) {
    return (
      <div className={["ui-select-inline", className ?? ""].filter(Boolean).join(" ")}>
        {trigger}
        {popup}
      </div>
    );
  }

  return (
    <div className={["ui-field", className ?? ""].filter(Boolean).join(" ")}>
      {label && (
        <label htmlFor={controlId} className="ui-field-label">
          {label}
        </label>
      )}
      {hint && (
        <p id={hintId} className="ui-field-hint">
          {hint}
        </p>
      )}
      {trigger}
      {error && (
        <p id={errorId} className="ui-field-error">
          {error}
        </p>
      )}
      {popup}
    </div>
  );
}

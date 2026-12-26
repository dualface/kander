import {
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent as ReactKeyboardEvent,
  type ReactNode,
  type RefObject,
} from "react";
import { createPortal } from "react-dom";
import { Icon, type IconName } from "./Icon";
import { computeFloatingPosition, isComposingKey, isEditableElement, isTopOverlay, popOverlay, pushOverlay, type FloatingPosition } from "./overlay";

export interface MenuItem {
  id: string;
  label: string;
  subtitle?: string;
  icon?: IconName;
  danger?: boolean;
  disabled?: boolean;
  onSelect: () => void;
}

export interface MenuGroup {
  id?: string;
  label?: string;
  items: readonly MenuItem[];
}

export interface MenuTriggerRenderProps {
  ref: RefObject<HTMLButtonElement | null>;
  open: boolean;
  props: {
    id: string;
    type: "button";
    "aria-haspopup": "menu";
    "aria-expanded": boolean;
    "aria-controls": string | undefined;
    onClick: () => void;
    onKeyDown: (event: ReactKeyboardEvent<HTMLButtonElement>) => void;
  };
}

export interface MenuProps {
  groups?: readonly MenuGroup[];
  items?: readonly MenuItem[];
  label: string;
  align?: "start" | "end";
  disabled?: boolean;
  triggerLabel?: string;
  triggerIcon?: IconName;
  openTick?: number;
  renderTrigger?: (ctx: MenuTriggerRenderProps) => ReactNode;
  className?: string;
}

interface FlatMenuItem {
  item: MenuItem;
  groupIndex: number;
  index: number;
}

export function Menu({
  groups,
  items,
  label,
  align = "start",
  disabled = false,
  triggerLabel,
  triggerIcon = "more",
  openTick = 0,
  renderTrigger,
  className,
}: MenuProps) {
  const [open, setOpen] = useState(false);
  const [activeIndex, setActiveIndex] = useState(-1);
  const [pos, setPos] = useState<FloatingPosition | null>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const menuRef = useRef<HTMLDivElement>(null);
  const itemRefs = useRef<Array<HTMLButtonElement | null>>([]);
  const overlayIdRef = useRef<symbol>(Symbol("menu"));
  const typeaheadRef = useRef<{ buffer: string; timer: ReturnType<typeof setTimeout> | null }>({
    buffer: "",
    timer: null,
  });
  const triggerId = useId();
  const menuId = useId();
  const lastOpenTickRef = useRef(0);

  const normalizedGroups = useMemo<readonly MenuGroup[]>(() => {
    if (groups && groups.length > 0) {
      return groups.filter((group) => group.items.length > 0);
    }
    if (items && items.length > 0) {
      return [{ items }];
    }
    return [];
  }, [groups, items]);

  const flatItems = useMemo<FlatMenuItem[]>(() => {
    const list: FlatMenuItem[] = [];
    normalizedGroups.forEach((group, groupIndex) => {
      group.items.forEach((item) => {
        list.push({ item, groupIndex, index: list.length });
      });
    });
    return list;
  }, [normalizedGroups]);

  const firstEnabled = useCallback((): number => {
    return flatItems.findIndex((entry) => !entry.item.disabled);
  }, [flatItems]);

  const lastEnabled = useCallback((): number => {
    for (let i = flatItems.length - 1; i >= 0; i -= 1) {
      if (!flatItems[i].item.disabled) {
        return i;
      }
    }
    return -1;
  }, [flatItems]);

  const moveActive = useCallback(
    (from: number, delta: number): number => {
      const count = flatItems.length;
      if (count === 0) {
        return -1;
      }
      let idx = from < 0 ? (delta > 0 ? -1 : count) : from;
      for (let step = 0; step < count; step += 1) {
        idx = (idx + delta + count) % count;
        if (!flatItems[idx].item.disabled) {
          return idx;
        }
      }
      return -1;
    },
    [flatItems],
  );

  const closeMenu = useCallback((restoreFocus: boolean) => {
    setOpen(false);
    setActiveIndex(-1);
    if (restoreFocus) {
      triggerRef.current?.focus();
    }
  }, []);

  const openMenu = useCallback(
    (initial: "first" | "last" = "first") => {
      if (disabled || flatItems.length === 0) {
        return;
      }
      const next = initial === "last" ? lastEnabled() : firstEnabled();
      setActiveIndex(next);
      setOpen(true);
    },
    [disabled, flatItems.length, firstEnabled, lastEnabled],
  );

  useEffect(() => {
    if (openTick > lastOpenTickRef.current) {
      lastOpenTickRef.current = openTick;
      openMenu("first");
    }
  }, [openTick, openMenu]);

  const updatePosition = useCallback(() => {
    const trigger = triggerRef.current;
    const popup = menuRef.current;
    if (!trigger) {
      return;
    }
    const anchor = trigger.getBoundingClientRect();
    const popupRect = popup?.getBoundingClientRect();
    const width = popupRect && popupRect.width > 0 ? popupRect.width : 270;
    const naturalHeight = popup ? Math.max(popup.scrollHeight, popupRect?.height ?? 0) : 0;
    const height = naturalHeight > 0 ? naturalHeight : Math.min(320, flatItems.length * 46 + 16);
    setPos(computeFloatingPosition(anchor, width, height, window.innerWidth, window.innerHeight, align));
  }, [align, flatItems.length]);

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
    const id = overlayIdRef.current;
    pushOverlay(id);

    const onWindowKeyDown = (event: KeyboardEvent) => {
      if (isComposingKey(event)) {
        return;
      }
      if (event.key === "Escape" && isTopOverlay(id)) {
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
      if (menuRef.current?.contains(target) || triggerRef.current?.contains(target)) {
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
      popOverlay(id);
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
    if (activeIndex >= 0 && itemRefs.current[activeIndex]) {
      itemRefs.current[activeIndex]?.focus();
    } else {
      menuRef.current?.focus();
    }
  }, [open, activeIndex]);

  useEffect(() => {
    return () => {
      if (typeaheadRef.current.timer) {
        clearTimeout(typeaheadRef.current.timer);
      }
    };
  }, []);

  const onTriggerKeyDown = (event: ReactKeyboardEvent<HTMLButtonElement>) => {
    if (disabled) {
      return;
    }
    if (event.key === "ArrowDown" || event.key === "Enter" || event.key === " ") {
      event.preventDefault();
      openMenu("first");
    } else if (event.key === "ArrowUp") {
      event.preventDefault();
      openMenu("last");
    }
  };

  const onMenuKeyDown = (event: ReactKeyboardEvent<HTMLDivElement>) => {
    if (event.key === "Escape") {
      event.preventDefault();
      event.stopPropagation();
      closeMenu(true);
      return;
    }
    if (event.key === "Tab") {
      closeMenu(false);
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
      if (activeIndex >= 0 && flatItems[activeIndex] && !flatItems[activeIndex].item.disabled) {
        event.preventDefault();
        const chosen = flatItems[activeIndex].item;
        closeMenu(true);
        chosen.onSelect();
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

      const start = activeIndex >= 0 ? activeIndex : -1;
      const findMatch = (query: string, fromOffset: number): number => {
        for (let step = 0; step < flatItems.length; step += 1) {
          const idx = (fromOffset + step) % flatItems.length;
          const entry = flatItems[idx];
          if (!entry.item.disabled && entry.item.label.toLowerCase().startsWith(query)) {
            return idx;
          }
        }
        return -1;
      };

      let match = findMatch(nextBuffer, Math.max(0, start));
      if (match === -1 && nextBuffer.length > 1) {
        const single = event.key.toLowerCase();
        state.buffer = single;
        match = findMatch(single, (start + 1 + flatItems.length) % flatItems.length);
      }
      if (match !== -1) {
        setActiveIndex(match);
      }
    }
  };

  const triggerProps = {
    id: triggerId,
    type: "button" as const,
    "aria-haspopup": "menu" as const,
    "aria-expanded": open,
    "aria-controls": open ? menuId : undefined,
    onClick: () => {
      if (open) {
        closeMenu(true);
      } else {
        openMenu("first");
      }
    },
    onKeyDown: onTriggerKeyDown,
  };

  let flatCursor = 0;
  return (
    <>
      {renderTrigger ? (
        renderTrigger({ ref: triggerRef, open, props: triggerProps })
      ) : (
        <button
          ref={triggerRef}
          {...triggerProps}
          disabled={disabled}
          aria-label={triggerLabel ? undefined : label}
          className={[
            triggerLabel ? "ui-btn ui-btn-secondary ui-btn-sm" : "ui-icon-btn ui-icon-btn-default ui-icon-btn-sm",
            open ? "ui-icon-btn-pressed" : "",
            className ?? "",
          ]
            .filter(Boolean)
            .join(" ")}
        >
          <Icon name={triggerIcon} size={16} />
          {triggerLabel && <span className="ui-btn-label">{triggerLabel}</span>}
        </button>
      )}
      {open &&
        createPortal(
          <div
            ref={menuRef}
            id={menuId}
            role="menu"
            aria-label={label}
            tabIndex={-1}
            className="ui-menu"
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
            onKeyDown={onMenuKeyDown}
          >
            {normalizedGroups.map((group, groupIndex) => (
              <div key={group.id ?? `group-${groupIndex}`} role="group" aria-label={group.label} className="ui-menu-group">
                {groupIndex > 0 && <div className="ui-menu-separator" role="separator" />}
                {group.items.map((item) => {
                  const index = flatCursor;
                  flatCursor += 1;
                  return (
                    <button
                      key={item.id}
                      ref={(el) => {
                        itemRefs.current[index] = el;
                      }}
                      type="button"
                      role="menuitem"
                      disabled={item.disabled}
                      tabIndex={activeIndex === index ? 0 : -1}
                      className={["ui-menu-item", item.danger ? "ui-menu-item-danger" : ""].filter(Boolean).join(" ")}
                      onMouseEnter={() => {
                        if (!item.disabled) {
                          setActiveIndex(index);
                        }
                      }}
                      onClick={() => {
                        if (item.disabled) {
                          return;
                        }
                        closeMenu(true);
                        item.onSelect();
                      }}
                    >
                      {item.icon && <Icon name={item.icon} size={16} className="ui-menu-item-icon" />}
                      <span className="ui-menu-item-text">
                        <span className="ui-menu-item-label">{item.label}</span>
                        {item.subtitle && <span className="ui-menu-item-subtitle">{item.subtitle}</span>}
                      </span>
                    </button>
                  );
                })}
              </div>
            ))}
          </div>,
          document.body,
        )}
    </>
  );
}

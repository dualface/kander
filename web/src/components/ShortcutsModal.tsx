import { useEffect, useId, useRef, type KeyboardEvent } from "react";
import { useI18n } from "../i18n";

interface ShortcutItem {
  keys: string[];
  labelKey: string;
}

const GROUPS: { titleKey: string; items: ShortcutItem[] }[] = [
  {
    titleKey: "web.sc_group_navigation",
    items: [
      { keys: ["h", "l", "←", "→"], labelKey: "web.sc_nav_columns" },
      { keys: ["j", "k", "↓", "↑"], labelKey: "web.sc_nav_cards" },
      { keys: ["Enter"], labelKey: "web.sc_open_detail" },
      { keys: ["/"], labelKey: "web.sc_focus_search" },
      { keys: ["Esc"], labelKey: "web.sc_escape" },
    ],
  },
  {
    titleKey: "web.sc_group_actions",
    items: [
      { keys: ["m"], labelKey: "web.sc_card_actions" },
      { keys: ["c"], labelKey: "web.sc_chat" },
      { keys: ["a"], labelKey: "web.sc_toggle_archived" },
      { keys: ["z"], labelKey: "web.sc_toggle_group" },
      { keys: ["y"], labelKey: "web.sc_copy_id" },
      { keys: ["r"], labelKey: "web.sc_refresh" },
    ],
  },
  {
    titleKey: "web.sc_group_views",
    items: [
      { keys: ["g"], labelKey: "web.sc_issues" },
      { keys: ["o"], labelKey: "web.sc_options" },
      { keys: ["t"], labelKey: "web.sc_cycle_theme" },
      { keys: ["?"], labelKey: "web.sc_help" },
    ],
  },
];

interface ShortcutsModalProps {
  onClose: () => void;
}

export function ShortcutsModal({ onClose }: ShortcutsModalProps) {
  const { t } = useI18n();
  const titleId = useId();
  const closeRef = useRef<HTMLButtonElement>(null);

  useEffect(() => {
    const previous = document.activeElement as HTMLElement | null;
    closeRef.current?.focus();
    return () => previous?.focus?.();
  }, []);

  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    if (event.key === "Escape") {
      event.stopPropagation();
      event.preventDefault();
      onClose();
    }
  };

  return (
    <div
      className="dialog-backdrop"
      onMouseDown={(event) => {
        if (event.target === event.currentTarget) {
          onClose();
        }
      }}
    >
      <div className="dialog dialog-wide" role="dialog" aria-modal="true" aria-labelledby={titleId} onKeyDown={onKeyDown}>
        <div className="panel-head">
          <h2 id={titleId} className="dialog-title">
            {t("web.sc_title")}
          </h2>
          <button ref={closeRef} type="button" className="button" onClick={onClose}>
            {t("web.close")}
          </button>
        </div>
        <div className="shortcuts-grid">
          {GROUPS.map((group) => (
            <section key={group.titleKey} className="shortcuts-group">
              <h3 className="subsection-title">{t(group.titleKey)}</h3>
              <dl className="shortcuts-list">
                {group.items.map((item) => (
                  <div key={item.labelKey} className="shortcut-row">
                    <dt className="shortcut-keys">
                      {item.keys.map((key) => (
                        <kbd key={key} className="kbd">
                          {key}
                        </kbd>
                      ))}
                    </dt>
                    <dd className="shortcut-desc">{t(item.labelKey)}</dd>
                  </div>
                ))}
              </dl>
            </section>
          ))}
        </div>
      </div>
    </div>
  );
}

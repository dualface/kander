import { useI18n } from "../i18n";
import { Button, Sheet } from "../ui";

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

  return (
    <Sheet
      title={t("web.sc_title")}
      wide
      onClose={onClose}
      headerAction={
        <Button variant="secondary" size="sm" data-autofocus onClick={onClose}>
          {t("web.close")}
        </Button>
      }
    >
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
    </Sheet>
  );
}

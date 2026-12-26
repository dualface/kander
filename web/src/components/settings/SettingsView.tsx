import type { MutableRefObject } from "react";
import type { ApiClient } from "../../api";
import { useI18n } from "../../i18n";
import type { ThemeChoice } from "../../types";
import type { SettingsSection } from "../../typesSettings";
import { Icon, type IconName, type ToastMessage } from "../../ui";
import { AgentsView } from "../agents/AgentsView";
import { DoctorView } from "../doctor/DoctorView";
import { HooksView } from "../hooks/HooksView";
import { OptionsView, type OptionsController } from "../options/OptionsView";
import { BrowserPrefs } from "./BrowserPrefs";

export interface SettingsViewProps {
  api: ApiClient;
  project: string;
  readOnly: boolean;
  refreshTick: number;
  discardTick?: number;
  adminDiscardTick?: number;
  section: SettingsSection;
  showSectionDetailOnNarrow: boolean;
  onSelectSection: (section: SettingsSection) => void;
  onShowShortcuts: () => void;
  optionsControllerRef?: MutableRefObject<OptionsController | null>;
  onDirtyChange: (dirty: boolean) => void;
  onAdminDirtyChange?: (dirty: boolean) => void;
  onToast: (toast: ToastMessage) => void;
  theme: ThemeChoice;
  onTheme: (value: ThemeChoice) => void;
  language: string;
  languages: string[];
  onLanguage: (value: string) => void;
}

interface SectionNavItem {
  id: SettingsSection;
  icon: IconName;
  labelKey: string;
}

interface SectionNavGroup {
  id: string;
  titleKey: string;
  items: readonly SectionNavItem[];
}

const OPTION_SECTION_MAP: Partial<Record<SettingsSection, readonly string[]>> = {
  general: ["interface"],
  execution: ["execution"],
  review: ["review", "review_stages"],
  workflow: ["workflow"],
};

const NAV_GROUPS: readonly SectionNavGroup[] = [
  {
    id: "general",
    titleKey: "web.settings_grp_general",
    items: [{ id: "general", icon: "window", labelKey: "web.settings_sec_general" }],
  },
  {
    id: "workflow",
    titleKey: "web.settings_grp_workflow",
    items: [
      { id: "execution", icon: "play", labelKey: "web.settings_sec_execution" },
      { id: "review", icon: "check", labelKey: "web.settings_sec_review" },
      { id: "workflow", icon: "board", labelKey: "web.settings_sec_workflow" },
    ],
  },
  {
    id: "extensions",
    titleKey: "web.settings_grp_extensions",
    items: [
      { id: "agents", icon: "settings", labelKey: "web.settings_sec_agents" },
      { id: "hooks", icon: "refresh", labelKey: "web.settings_sec_hooks" },
      { id: "doctor", icon: "info", labelKey: "web.settings_sec_doctor" },
    ],
  },
];

export function isOptionSettingsSection(section: SettingsSection): boolean {
  return OPTION_SECTION_MAP[section] !== undefined;
}

export function SettingsView({
  api,
  project,
  readOnly,
  refreshTick,
  discardTick = 0,
  adminDiscardTick = 0,
  section,
  showSectionDetailOnNarrow,
  onSelectSection,
  onShowShortcuts,
  optionsControllerRef,
  onDirtyChange,
  onAdminDirtyChange,
  onToast,
  theme,
  onTheme,
  language,
  languages,
  onLanguage,
}: SettingsViewProps) {
  const { t } = useI18n();
  const optionSectionIds = OPTION_SECTION_MAP[section];

  return (
    <div className={showSectionDetailOnNarrow ? "settings-layout settings-layout-detail" : "settings-layout settings-layout-list"}>
      <nav className="settings-nav-pane" aria-label={t("web.settings_sections_label")}>
        {NAV_GROUPS.map((group) => (
          <div key={group.id} className="settings-nav-group">
            <div className="settings-nav-heading">{t(group.titleKey)}</div>
            {group.items.map((item) => {
              const active = section === item.id;
              return (
                <button
                  key={item.id}
                  type="button"
                  className={active ? "sidebar-item sidebar-item-active" : "sidebar-item"}
                  aria-current={active ? "true" : undefined}
                  onClick={() => onSelectSection(item.id)}
                >
                  <span className="settings-nav-icon" aria-hidden="true">
                    <Icon name={item.icon} size={16} />
                  </span>
                  <span className="sidebar-item-label">{t(item.labelKey)}</span>
                </button>
              );
            })}
          </div>
        ))}
        <div className="settings-nav-group">
          <div className="settings-nav-heading">{t("web.settings_grp_help")}</div>
          <button type="button" className="sidebar-item" onClick={onShowShortcuts}>
            <span className="settings-nav-icon" aria-hidden="true">
              <Icon name="keyboard" size={16} />
            </span>
            <span className="sidebar-item-label">{t("web.nav_shortcuts")}</span>
          </button>
        </div>
      </nav>

      <div className="settings-content-pane">
        <div className="settings-content-inner">
          {optionSectionIds !== undefined && (
            <OptionsView
              api={api}
              project={project}
              section={section}
              sectionIds={optionSectionIds}
              readOnly={readOnly}
              refreshTick={refreshTick}
              discardTick={discardTick}
              controllerRef={optionsControllerRef}
              leadingContent={
                section === "general" ? (
                  <BrowserPrefs
                    theme={theme}
                    onTheme={onTheme}
                    language={language}
                    languages={languages}
                    onLanguage={onLanguage}
                  />
                ) : undefined
              }
              onDirtyChange={onDirtyChange}
              onToast={onToast}
            />
          )}
          {section === "agents" && (
            <AgentsView
              api={api}
              discardTick={adminDiscardTick}
              onDirtyChange={onAdminDirtyChange}
              onToast={onToast}
            />
          )}
          {section === "hooks" && (
            <HooksView
              api={api}
              discardTick={adminDiscardTick}
              onDirtyChange={onAdminDirtyChange}
              onToast={onToast}
            />
          )}
          {section === "doctor" && <DoctorView api={api} />}
        </div>
      </div>
    </div>
  );
}

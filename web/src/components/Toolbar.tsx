import type { RefObject } from "react";
import { useI18n } from "../i18n";
import { THEMES } from "../theme";
import type { BoardResponse, ConnectionState, ProjectEntry, ThemeChoice } from "../types";
import type { AppView } from "../typesM2";
import { ConnectionBadge } from "./ConnectionBadge";

const VIEWS: AppView[] = ["board", "issues", "options", "doctor", "agents", "hooks"];

interface ToolbarProps {
  project: string;
  projects: ProjectEntry[];
  selectedProjectId: string;
  onProjectChange: (id: string) => void;
  readOnly: boolean;
  view: AppView;
  onView: (value: AppView) => void;
  search: string;
  onSearch: (value: string) => void;
  searchRef?: RefObject<HTMLInputElement | null>;
  includeArchived: boolean;
  onIncludeArchived: (value: boolean) => void;
  board: BoardResponse | null;
  loading: boolean;
  connection: ConnectionState | null;
  chatEnabled: boolean;
  onChat: () => void;
  onShowShortcuts: () => void;
  theme: ThemeChoice;
  onTheme: (value: ThemeChoice) => void;
  language: string;
  languages: string[];
  onLanguage: (value: string) => void;
}

export function Toolbar(props: ToolbarProps) {
  const { t } = useI18n();
  const { board } = props;
  return (
    <header className="toolbar" aria-label={t("web.toolbar_label")}>
      <div className="toolbar-brand">
        <span className="brand">Kander</span>
        {props.projects.length > 1 ? (
          <label className="field">
            <span className="visually-hidden">{t("web.project_label")}</span>
            <select className="project-select" value={props.selectedProjectId} onChange={(event) => props.onProjectChange(event.target.value)}>
              {props.projects.map((item) => (
                <option key={item.id} value={item.id}>
                  {item.is_local_cwd ? item.name : t("web.project_readonly_option", item.name)}
                </option>
              ))}
            </select>
          </label>
        ) : (
          <span className="project-name" title={t("web.project_label")}>
            {props.project}
          </span>
        )}
        {props.readOnly && <span className="badge readonly-badge">{t("web.readonly_badge")}</span>}
      </div>
      <nav className="toolbar-nav" aria-label={t("web.nav_label")}>
        {VIEWS.map((item) => {
          const disabled = item === "issues" && props.readOnly;
          return (
            <button
              key={item}
              type="button"
              className={props.view === item ? "nav-tab nav-tab-active" : "nav-tab"}
              aria-current={props.view === item ? "page" : undefined}
              disabled={disabled}
              onClick={() => props.onView(item)}
            >
              {t(`web.nav_${item}`)}
            </button>
          );
        })}
      </nav>
      {props.view === "board" && (
        <>
          <label className="field field-search">
            <span className="visually-hidden">{t("web.search_label")}</span>
            <input ref={props.searchRef} type="search" value={props.search} placeholder={t("web.search_placeholder")} onChange={(event) => props.onSearch(event.target.value)} />
          </label>
          <label className="toggle">
            <input type="checkbox" checked={props.includeArchived} onChange={(event) => props.onIncludeArchived(event.target.checked)} />
            <span>{t("web.show_archived")}</span>
            {board && <span className="toggle-counts">{t("web.archived_summary", board.archived_count, board.trash_count)}</span>}
          </label>
          <span className="loading" role="status">
            {props.loading ? t("web.loading") : ""}
          </span>
        </>
      )}
      <div className="toolbar-spacer" />
      {props.connection && <ConnectionBadge state={props.connection} />}
      {props.chatEnabled && (
        <button type="button" className="button" disabled={props.readOnly} onClick={props.onChat}>
          {t("web.chat_button")}
        </button>
      )}
      <button type="button" className="button button-quiet" aria-label={t("web.sc_title")} title={t("web.sc_title")} onClick={props.onShowShortcuts}>
        ?
      </button>
      <label className="field">
        <span className="field-label">{t("web.theme_label")}</span>
        <select value={props.theme} onChange={(event) => props.onTheme(event.target.value as ThemeChoice)}>
          {THEMES.map((theme) => (
            <option key={theme} value={theme}>
              {t(`web.theme_${theme}`)}
            </option>
          ))}
        </select>
      </label>
      <label className="field">
        <span className="field-label">{t("web.language_label")}</span>
        <select value={props.language} onChange={(event) => props.onLanguage(event.target.value)}>
          {props.languages.map((language) => (
            <option key={language} value={language}>
              {t(`web.lang_${language}`)}
            </option>
          ))}
        </select>
      </label>
    </header>
  );
}

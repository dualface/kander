import { useI18n } from "../i18n";
import { THEMES } from "../theme";
import type { BoardResponse, ConnectionState, ThemeChoice } from "../types";
import type { AppView } from "../typesM2";
import { ConnectionBadge } from "./ConnectionBadge";

const VIEWS: AppView[] = ["board", "options", "doctor", "agents", "hooks"];

interface ToolbarProps {
  project: string;
  view: AppView;
  onView: (value: AppView) => void;
  search: string;
  onSearch: (value: string) => void;
  includeArchived: boolean;
  onIncludeArchived: (value: boolean) => void;
  board: BoardResponse | null;
  loading: boolean;
  connection: ConnectionState | null;
  chatEnabled: boolean;
  onChat: () => void;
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
        <span className="project-name" title={t("web.project_label")}>
          {props.project}
        </span>
      </div>
      <nav className="toolbar-nav" aria-label={t("web.nav_label")}>
        {VIEWS.map((item) => (
          <button
            key={item}
            type="button"
            className={props.view === item ? "nav-tab nav-tab-active" : "nav-tab"}
            aria-current={props.view === item ? "page" : undefined}
            onClick={() => props.onView(item)}
          >
            {t(`web.nav_${item}`)}
          </button>
        ))}
      </nav>
      {props.view === "board" && (
        <>
          <label className="field field-search">
            <span className="visually-hidden">{t("web.search_label")}</span>
            <input type="search" value={props.search} placeholder={t("web.search_placeholder")} onChange={(event) => props.onSearch(event.target.value)} />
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
        <button type="button" className="button" onClick={props.onChat}>
          {t("web.chat_button")}
        </button>
      )}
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

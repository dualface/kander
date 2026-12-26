import { useI18n } from "../../i18n";
import { THEMES } from "../../theme";
import type { ThemeChoice } from "../../types";
import { GroupedList, ListRow, SelectMenu } from "../../ui";

export interface BrowserPrefsProps {
  theme: ThemeChoice;
  onTheme: (value: ThemeChoice) => void;
  language: string;
  languages: string[];
  onLanguage: (value: string) => void;
}

export function BrowserPrefs({ theme, onTheme, language, languages, onLanguage }: BrowserPrefsProps) {
  const { t } = useI18n();

  const themeOptions = THEMES.map((item) => ({
    value: item,
    label: t(`web.theme_${item}`),
  }));

  const languageOptions = languages.map((item) => ({
    value: item,
    label: t(`web.lang_${item}`),
  }));

  return (
    <GroupedList title={t("web.settings_browser_group")} footer={t("web.settings_browser_footer")}>
      <ListRow
        title={t("web.theme_label")}
        trailing={
          <div className="browser-prefs-control">
            <SelectMenu
              ariaLabel={t("web.theme_label")}
              align="end"
              value={theme}
              options={themeOptions}
              onChange={(next) => onTheme(next as ThemeChoice)}
            />
          </div>
        }
      />
      <ListRow
        title={t("web.language_label")}
        trailing={
          <div className="browser-prefs-control">
            <SelectMenu
              ariaLabel={t("web.language_label")}
              align="end"
              value={language}
              options={languageOptions}
              onChange={onLanguage}
            />
          </div>
        }
      />
    </GroupedList>
  );
}

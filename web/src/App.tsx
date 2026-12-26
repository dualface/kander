import { useEffect, useMemo, useState } from "react";
import { ApiClient } from "./api";
import { I18nProvider } from "./i18n";
import { useTheme } from "./theme";
import { useMeta } from "./hooks/useMeta";
import { useScrollActivity } from "./hooks/useScrollActivity";
import { Workspace } from "./Workspace";

const LANGUAGE_TAGS: Record<string, string> = { cn: "zh-CN", tw: "zh-TW", en: "en", ja: "ja", ko: "ko" };

export function App() {
  useScrollActivity();
  const api = useMemo(() => new ApiClient(), []);
  const [sessionLost, setSessionLost] = useState(false);
  useEffect(() => {
    api.onUnauthorized = () => setSessionLost(true);
  }, [api]);
  const [metaState, changeLanguage] = useMeta(api);
  const [theme, setTheme] = useTheme(metaState.meta?.theme_default);
  const language = metaState.meta?.language;
  useEffect(() => {
    if (language) {
      document.documentElement.lang = LANGUAGE_TAGS[language] ?? language;
    }
  }, [language]);

  if (metaState.status === "loading") {
    return (
      <p className="bootstrap" role="status">
        Loading Kander…
      </p>
    );
  }
  if (metaState.status === "error" || metaState.meta === null) {
    return (
      <p className="bootstrap" role="alert">
        {sessionLost ? "The session ended. Restart kander web and open the new URL." : `Could not load Kander: ${metaState.error}`}
      </p>
    );
  }
  return (
    <I18nProvider bundle={metaState.meta.i18n} language={metaState.meta.language}>
      <Workspace api={api} meta={metaState.meta} theme={theme} onTheme={setTheme} onLanguage={changeLanguage} sessionLost={sessionLost} />
    </I18nProvider>
  );
}

import { createContext, useContext, useMemo, type ReactNode } from "react";
import { format } from "./format";

export type Translate = (key: string, ...args: (string | number)[]) => string;

interface I18nValue {
  t: Translate;
  language: string;
}

const I18nContext = createContext<I18nValue>({ t: (key) => key, language: "en" });

export function I18nProvider({ bundle, language, children }: { bundle: Record<string, string>; language: string; children: ReactNode }) {
  const value = useMemo<I18nValue>(
    () => ({
      language,
      t: (key, ...args) => format(bundle[key] ?? key, args),
    }),
    [bundle, language],
  );
  return <I18nContext.Provider value={value}>{children}</I18nContext.Provider>;
}

export function useI18n(): I18nValue {
  return useContext(I18nContext);
}

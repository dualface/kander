import { useCallback, useEffect, useState } from "react";
import { readStored, THEME_KEY, writeStored } from "./storage";
import type { ThemeChoice } from "./types";

export const THEMES: ThemeChoice[] = ["light", "dark", "auto"];

export function asTheme(value: string | null | undefined): ThemeChoice | null {
  return value === "light" || value === "dark" || value === "auto" ? value : null;
}

export function useTheme(serverDefault: string | undefined): [ThemeChoice, (theme: ThemeChoice) => void] {
  const [stored, setStored] = useState<ThemeChoice | null>(() => asTheme(readStored(THEME_KEY)));
  const effective = stored ?? asTheme(serverDefault) ?? "auto";
  useEffect(() => {
    document.documentElement.dataset.theme = effective;
  }, [effective]);
  const choose = useCallback((theme: ThemeChoice) => {
    writeStored(THEME_KEY, theme);
    setStored(theme);
  }, []);
  return [effective, choose];
}

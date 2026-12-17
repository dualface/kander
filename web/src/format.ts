export function format(template: string, args: readonly (string | number)[]): string {
  return template.replace(/\{\{\.V(\d+)\}\}/g, (_match, index: string) => {
    const value = args[Number(index)];
    return value === undefined ? "" : String(value);
  });
}

const LOCALES: Record<string, string> = { cn: "zh-CN", en: "en", ja: "ja" };

export function localeOf(language: string): string {
  return LOCALES[language] ?? "en";
}

export function formatTime(value: string | undefined, language: string): string {
  if (!value) {
    return "";
  }
  const parsed = new Date(value);
  if (Number.isNaN(parsed.getTime())) {
    return value;
  }
  return parsed.toLocaleString(localeOf(language), { dateStyle: "medium", timeStyle: "short" });
}

export function isBlank(value: string): boolean {
  return value.trim() === "";
}

export function format(template: string, args: readonly (string | number)[]): string {
  return template.replace(/\{\{\.V(\d+)\}\}/g, (_match, index: string) => {
    const value = args[Number(index)];
    return value === undefined ? "" : String(value);
  });
}

const LOCALES: Record<string, string> = { cn: "zh-CN", tw: "zh-TW", en: "en", ja: "ja", ko: "ko" };

export function localeOf(language: string): string {
  return LOCALES[language] ?? "en";
}

export function parseTimestamp(value: string | undefined): Date | null {
  if (!value) {
    return null;
  }
  const trimmed = value.trim();
  if (trimmed === "") {
    return null;
  }
  const normalized = /^\d{4}-\d{2}-\d{2} \d{2}:\d{2}/.test(trimmed) ? trimmed.replace(" ", "T") : trimmed;
  const parsed = new Date(normalized);
  return Number.isNaN(parsed.getTime()) ? null : parsed;
}

export function formatTime(value: string | undefined, language: string): string {
  if (!value) {
    return "";
  }
  const parsed = parseTimestamp(value);
  if (parsed === null) {
    return value;
  }
  return parsed.toLocaleString(localeOf(language), { dateStyle: "medium", timeStyle: "short" });
}

interface DurationParts {
  days?: number;
  hours?: number;
  minutes?: number;
  seconds?: number;
}

interface DurationFormatter {
  format(duration: DurationParts): string;
}

type DurationFormatConstructor = new (locales?: string | string[], options?: { style?: "long" | "short" | "narrow" | "digital" }) => DurationFormatter;

export function formatDuration(startedAt: string | undefined, now: Date, language: string): string {
  const start = parseTimestamp(startedAt);
  if (start === null) {
    return "";
  }
  const diffMs = Math.max(0, now.getTime() - start.getTime());
  const totalSeconds = Math.floor(diffMs / 1000);
  const totalMinutes = Math.floor(totalSeconds / 60);
  let parts: DurationParts;
  if (totalMinutes < 1) {
    parts = totalSeconds < 1 ? { minutes: 0 } : { seconds: totalSeconds };
  } else if (totalMinutes < 60) {
    parts = { minutes: totalMinutes };
  } else if (totalMinutes < 24 * 60) {
    const hours = Math.floor(totalMinutes / 60);
    const minutes = totalMinutes % 60;
    parts = minutes > 0 ? { hours, minutes } : { hours };
  } else {
    const days = Math.floor(totalMinutes / (24 * 60));
    const hours = Math.floor((totalMinutes % (24 * 60)) / 60);
    parts = hours > 0 ? { days, hours } : { days };
  }

  const locale = localeOf(language);
  const DurationFormatCtor = (Intl as { DurationFormat?: DurationFormatConstructor }).DurationFormat;
  if (typeof DurationFormatCtor === "function") {
    return new DurationFormatCtor(locale, { style: "short" }).format(parts);
  }
  const unitEntries: Array<[keyof DurationParts, "day" | "hour" | "minute" | "second"]> = [
    ["days", "day"],
    ["hours", "hour"],
    ["minutes", "minute"],
    ["seconds", "second"],
  ];
  return unitEntries
    .filter(([key]) => parts[key] !== undefined)
    .map(([key, unit]) => new Intl.NumberFormat(locale, { style: "unit", unit, unitDisplay: "short" }).format(parts[key] ?? 0))
    .join(" ");
}

export function formatRelativeTime(value: string | undefined, now: Date, language: string): string {
  const target = parseTimestamp(value);
  if (target === null) {
    return "";
  }
  const diffSeconds = Math.round((target.getTime() - now.getTime()) / 1000);
  const abs = Math.abs(diffSeconds);
  const rtf = new Intl.RelativeTimeFormat(localeOf(language), { numeric: "auto" });
  if (abs < 60) {
    return rtf.format(abs < 10 ? 0 : diffSeconds, "second");
  }
  if (abs < 3600) {
    return rtf.format(Math.trunc(diffSeconds / 60), "minute");
  }
  if (abs < 86400) {
    return rtf.format(Math.trunc(diffSeconds / 3600), "hour");
  }
  if (abs < 86400 * 30) {
    return rtf.format(Math.trunc(diffSeconds / 86400), "day");
  }
  if (abs < 86400 * 365) {
    return rtf.format(Math.trunc(diffSeconds / (86400 * 30)), "month");
  }
  return rtf.format(Math.trunc(diffSeconds / (86400 * 365)), "year");
}

export function isBlank(value: string): boolean {
  return value.trim() === "";
}

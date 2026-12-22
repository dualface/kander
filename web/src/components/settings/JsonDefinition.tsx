import { useId, useRef, type ReactNode } from "react";
import { useI18n } from "../../i18n";
import type { ValidationIssue } from "../../typesSettings";
import { Banner, Spinner } from "../../ui";

export type TranslateFn = (key: string, ...args: (string | number)[]) => string;

export function readRecord(value: unknown, key: string): Record<string, unknown> | undefined {
  if (typeof value !== "object" || value === null || Array.isArray(value)) {
    return undefined;
  }
  const next = (value as Record<string, unknown>)[key];
  if (typeof next !== "object" || next === null || Array.isArray(next)) {
    return undefined;
  }
  return next as Record<string, unknown>;
}

export function readString(value: unknown, key: string): string | undefined {
  if (typeof value !== "object" || value === null || Array.isArray(value)) {
    return undefined;
  }
  const next = (value as Record<string, unknown>)[key];
  if (typeof next !== "string") {
    return undefined;
  }
  const trimmed = next.trim();
  return trimmed === "" ? undefined : trimmed;
}

export function readBoolean(value: unknown, key: string): boolean | undefined {
  if (typeof value !== "object" || value === null || Array.isArray(value)) {
    return undefined;
  }
  const next = (value as Record<string, unknown>)[key];
  return typeof next === "boolean" ? next : undefined;
}

export function readStringArray(value: unknown, key: string): string[] | undefined {
  if (typeof value !== "object" || value === null || Array.isArray(value)) {
    return undefined;
  }
  const next = (value as Record<string, unknown>)[key];
  if (!Array.isArray(next)) {
    return undefined;
  }
  const items = next.filter((item): item is string => typeof item === "string" && item.trim() !== "").map((item) => item.trim());
  return items.length > 0 ? items : undefined;
}

export function parseJsonObject(
  raw: string,
  t: TranslateFn,
): { ok: true; value: Record<string, unknown> } | { ok: false; error: string } {
  try {
    const parsed: unknown = JSON.parse(raw);
    if (typeof parsed !== "object" || parsed === null || Array.isArray(parsed)) {
      return { ok: false, error: t("web.json_object_required") };
    }
    return { ok: true, value: parsed as Record<string, unknown> };
  } catch (failure) {
    const detail = failure instanceof Error && failure.message ? failure.message : String(failure);
    return { ok: false, error: t("web.json_parse_error", detail) };
  }
}

export interface JsonFieldLocation {
  line: number;
  start: number;
  end: number;
}

export function locateFieldInJson(raw: string, field: string): JsonFieldLocation | null {
  const segments = field
    .split(".")
    .map((part) => part.replace(/\[\d+\]$/, "").replace(/^"|"$/g, "").trim())
    .filter((part) => part !== "");
  if (segments.length === 0) {
    return null;
  }
  let searchFrom = 0;
  let matchStart = -1;
  let matchEnd = -1;
  for (const segment of segments) {
    const token = `"${segment}"`;
    const idx = raw.indexOf(token, searchFrom);
    if (idx === -1) {
      if (matchStart === -1) {
        return null;
      }
      break;
    }
    matchStart = idx;
    matchEnd = idx + token.length;
    searchFrom = matchEnd;
  }
  if (matchStart === -1) {
    return null;
  }
  let line = 1;
  for (let i = 0; i < matchStart; i += 1) {
    if (raw.charCodeAt(i) === 10) {
      line += 1;
    }
  }
  return { line, start: matchStart, end: matchEnd };
}

export interface JsonDefinitionProps {
  title?: string;
  label: string;
  value: string;
  onChange: (value: string) => void;
  readOnly?: boolean;
  loading?: boolean;
  rows?: number;
  dirty?: boolean;
  error?: string;
  issues?: readonly ValidationIssue[];
  notice?: ReactNode;
  actions?: ReactNode;
}

export function JsonDefinition({
  title,
  label,
  value,
  onChange,
  readOnly = false,
  loading = false,
  rows = 16,
  dirty = false,
  error = "",
  issues = [],
  notice,
  actions,
}: JsonDefinitionProps) {
  const { t } = useI18n();
  const fieldId = useId();
  const headingId = useId();
  const textareaRef = useRef<HTMLTextAreaElement>(null);

  const focusRange = (loc: JsonFieldLocation) => {
    const el = textareaRef.current;
    if (!el) {
      return;
    }
    el.focus();
    el.setSelectionRange(loc.start, loc.end);
  };

  return (
    <section className="admin-section" aria-labelledby={headingId}>
      <div className="admin-section-head">
        <div className="admin-section-title-group">
          <h3 id={headingId} className="admin-section-title">
            {title ?? t("web.admin_definition_title")}
          </h3>
          {dirty && <span className="admin-pill admin-pill-attention">{t("web.admin_unsaved_badge")}</span>}
        </div>
        {actions && <div className="admin-section-actions">{actions}</div>}
      </div>

      <div className="admin-surface">
        {notice}

        {(error !== "" || issues.length > 0) && (
          <Banner tone="error">
            {error !== "" && <p className="admin-error-title">{error}</p>}
            {issues.length > 0 && (
              <ul className="admin-issue-list">
                {issues.map((issue, idx) => {
                  const loc = issue.field ? locateFieldInJson(value, issue.field) : null;
                  return (
                    <li key={`${issue.field ?? "err"}-${idx}`} className="admin-issue-item">
                      {issue.field ? (
                        loc ? (
                          <button
                            type="button"
                            className="admin-issue-locate"
                            onClick={() => focusRange(loc)}
                          >
                            <code>{issue.field}</code>
                            <span className="admin-issue-line">{t("web.admin_json_line", loc.line)}</span>
                          </button>
                        ) : (
                          <code>{issue.field}</code>
                        )
                      ) : null}
                      {issue.field ? ": " : ""}
                      <span>{issue.message}</span>
                      {issue.detail ? <span>{` (${issue.detail})`}</span> : null}
                    </li>
                  );
                })}
              </ul>
            )}
          </Banner>
        )}

        {loading ? (
          <div className="admin-loading-state">
            <Spinner size="page" label={t("web.loading")} />
          </div>
        ) : (
          <div className="ui-field">
            <label htmlFor={fieldId} className="ui-field-label">
              {label}
            </label>
            <textarea
              ref={textareaRef}
              id={fieldId}
              className="ui-input ui-textarea admin-code-editor"
              rows={rows}
              value={value}
              readOnly={readOnly}
              spellCheck={false}
              aria-invalid={error !== "" || issues.length > 0}
              onChange={(event) => onChange(event.target.value)}
            />
          </div>
        )}
      </div>
    </section>
  );
}

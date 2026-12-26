import { useEffect, useMemo, useRef, useState } from "react";
import { ApiError, errorMessage, type ApiClient } from "../../api";
import { useI18n } from "../../i18n";
import type { DoctorDone, DoctorLine } from "../../typesSettings";
import { Banner, Button, Disclosure, GroupedList, Icon, ListRow, Spinner, type BannerTone, type IconName } from "../../ui";

interface DoctorViewProps {
  api: ApiClient;
}

export interface DoctorGroups {
  attention: DoctorLine[];
  actions: DoctorLine[];
  other: DoctorLine[];
}

const LEVEL_ICON: Record<string, IconName> = {
  ok: "check",
  warn: "warning",
  error: "error",
  action: "arrow-right",
  note: "info",
  info: "info",
};

export function groupDoctorLines(lines: readonly DoctorLine[]): DoctorGroups {
  const attention: DoctorLine[] = [];
  const actions: DoctorLine[] = [];
  const other: DoctorLine[] = [];
  let resultContinuation: "attention" | "actions" | null = null;

  for (const line of lines) {
    if (line.section !== "result") {
      resultContinuation = null;
    }
    if (line.level === "error" || line.level === "warn") {
      attention.push(line);
      resultContinuation = line.section === "result" ? "attention" : null;
    } else if (line.level === "action") {
      actions.push(line);
      resultContinuation = line.section === "result" ? "actions" : null;
    } else if (line.section === "result" && line.level === "info" && resultContinuation !== null) {
      if (line.text.trim() === "") {
        resultContinuation = null;
        other.push(line);
      } else if (resultContinuation === "actions") {
        actions.push(line);
      } else {
        attention.push(line);
      }
    } else {
      resultContinuation = null;
      other.push(line);
    }
  }
  return { attention, actions, other };
}

export function formatRawDoctorOutput(lines: readonly DoctorLine[]): string {
  return lines
    .map((line) => {
      const level = line.level.toUpperCase();
      return line.section !== "" ? `[${level}] [${line.section}] ${line.text}` : `[${level}] ${line.text}`;
    })
    .join("\n");
}

function levelClass(level: string): string {
  switch (level) {
    case "ok":
    case "warn":
    case "error":
    case "action":
    case "note":
    case "info":
      return `doctor-line doctor-level-${level}`;
    default:
      return "doctor-line doctor-level-info";
  }
}

function levelKey(level: string): string {
  switch (level) {
    case "ok":
    case "warn":
    case "error":
    case "action":
    case "note":
    case "info":
      return `web.doc_lvl_${level}`;
    default:
      return "web.doc_lvl_info";
  }
}

function legacyCopyText(text: string): boolean {
  if (typeof document === "undefined" || typeof document.execCommand !== "function") {
    return false;
  }
  const previousFocus = document.activeElement as HTMLElement | null;
  const field = document.createElement("textarea");
  field.value = text;
  field.setAttribute("readonly", "");
  field.className = "visually-hidden";
  document.body.append(field);
  field.select();
  try {
    return document.execCommand("copy");
  } catch {
    return false;
  } finally {
    field.remove();
    previousFocus?.focus?.({ preventScroll: true });
  }
}

function DoctorLineList({ lines, live = false }: { lines: readonly DoctorLine[]; live?: boolean }) {
  const { t } = useI18n();
  return (
    <ol className="doctor-log" aria-live={live ? "polite" : undefined}>
      {lines.map((line) => {
        const iconName = LEVEL_ICON[line.level] ?? "info";
        return (
          <li key={line.seq} className={levelClass(line.level)}>
            <span className="doctor-badge">
              <Icon name={iconName} size={14} />
              <span>{t(levelKey(line.level))}</span>
            </span>
            {line.section !== "" && <span className="admin-pill admin-pill-muted doctor-section">{line.section}</span>}
            <span className="doctor-text">{line.text}</span>
          </li>
        );
      })}
    </ol>
  );
}

export function DoctorView({ api }: DoctorViewProps) {
  const { t } = useI18n();
  const [running, setRunning] = useState(false);
  const [stoppedEarly, setStoppedEarly] = useState(false);
  const [lines, setLines] = useState<DoctorLine[]>([]);
  const [done, setDone] = useState<DoctorDone | null>(null);
  const [error, setError] = useState("");
  const [copyState, setCopyState] = useState<"idle" | "copied" | "failed">("idle");
  const [copyAnnouncement, setCopyAnnouncement] = useState("");
  const sourceRef = useRef<EventSource | null>(null);
  const copyTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const lastAnnouncementRef = useRef("");

  const closeStream = () => {
    if (sourceRef.current) {
      sourceRef.current.close();
      sourceRef.current = null;
    }
  };

  useEffect(() => {
    return () => {
      closeStream();
      if (copyTimerRef.current !== null) {
        clearTimeout(copyTimerRef.current);
      }
    };
  }, []);

  const stopRun = () => {
    closeStream();
    setRunning(false);
    setStoppedEarly(true);
  };

  const startRun = async () => {
    closeStream();
    setError("");
    setLines([]);
    setDone(null);
    setStoppedEarly(false);
    setCopyState("idle");
    setCopyAnnouncement("");
    setRunning(true);
    try {
      const response = await api.doctorRun();
      const source = new EventSource(api.doctorStreamUrl(response.run_id));
      sourceRef.current = source;

      source.addEventListener("line", (event) => {
        const raw = (event as MessageEvent<string>).data;
        if (!raw) {
          return;
        }
        try {
          const line = JSON.parse(raw) as DoctorLine;
          setLines((current) => [...current, line]);
        } catch {
          return;
        }
      });

      source.addEventListener("done", (event) => {
        const raw = (event as MessageEvent<string>).data;
        if (raw) {
          try {
            setDone(JSON.parse(raw) as DoctorDone);
          } catch {
            setDone(null);
          }
        }
        source.close();
        if (sourceRef.current === source) {
          sourceRef.current = null;
        }
        setRunning(false);
      });

      source.addEventListener("error", () => {
        if (sourceRef.current === source) {
          source.close();
          sourceRef.current = null;
          setRunning(false);
          setError(t("web.doctor_stream_error"));
        }
      });
    } catch (failure) {
      setRunning(false);
      if (failure instanceof ApiError && failure.code === "doctor_running") {
        setError(t("web.doctor_running_conflict"));
      } else {
        setError(errorMessage(failure));
      }
    }
  };

  const copyRawOutput = async () => {
    const raw = formatRawDoctorOutput(lines);
    if (raw === "") {
      return;
    }
    let ok = false;
    try {
      if (navigator.clipboard?.writeText) {
        await navigator.clipboard.writeText(raw);
        ok = true;
      } else {
        ok = legacyCopyText(raw);
      }
    } catch {
      ok = legacyCopyText(raw);
    }
    if (copyTimerRef.current !== null) {
      clearTimeout(copyTimerRef.current);
    }
    let message = ok ? t("web.doctor_copied") : t("web.doctor_copy_failed");
    if (message === lastAnnouncementRef.current) {
      message += "\u00A0";
    }
    lastAnnouncementRef.current = message;
    setCopyState(ok ? "copied" : "failed");
    setCopyAnnouncement(message);
    copyTimerRef.current = setTimeout(() => {
      copyTimerRef.current = null;
      setCopyState("idle");
      setCopyAnnouncement("");
    }, 2000);
  };

  const groups = useMemo(() => groupDoctorLines(lines), [lines]);
  const attentionCount = useMemo(
    () => groups.attention.filter((line) => line.level === "error" || line.level === "warn").length,
    [groups.attention],
  );
  const actionsCount = useMemo(
    () => groups.actions.filter((line) => line.level === "action").length,
    [groups.actions],
  );
  const hasResults = !running && (done !== null || lines.length > 0);
  const isIdle = !running && done === null && lines.length === 0;

  let summaryTone: BannerTone = "info";
  let verdictTitle = "";
  let summarySentence = "";
  if (done !== null) {
    if (done.canceled) {
      summaryTone = "warning";
      verdictTitle = t("web.doctor_canceled");
      summarySentence = t("web.doctor_conclusion_canceled");
    } else if (!done.healthy || done.summary.errors > 0) {
      summaryTone = "error";
      verdictTitle = t("web.doctor_unhealthy");
      summarySentence = t("web.doctor_conclusion_issues", done.summary.errors, done.summary.warnings);
    } else if (done.summary.warnings > 0) {
      summaryTone = "warning";
      verdictTitle = t("web.doctor_healthy");
      summarySentence = t("web.doctor_conclusion_warnings", done.summary.warnings);
    } else {
      summaryTone = "success";
      verdictTitle = t("web.doctor_healthy");
      summarySentence = t("web.doctor_conclusion_ok");
    }
  } else if (stoppedEarly && !running) {
    summaryTone = "warning";
    verdictTitle = t("web.doctor_canceled");
    summarySentence = t("web.doctor_conclusion_canceled");
  }

  return (
    <div className="admin-page" aria-label={t("web.settings_sec_doctor")}>
      <div className="admin-page-head">
        <div className="admin-page-heading">
          <h2 className="admin-page-title">{t("web.doctor_title")}</h2>
          <p className="admin-page-subtitle">{t("web.doctor_subtitle")}</p>
        </div>
        <div className="admin-page-actions">
          {running && (
            <Button variant="secondary" size="sm" icon="close" onClick={stopRun}>
              {t("web.doctor_stop")}
            </Button>
          )}
          {hasResults && lines.length > 0 && (
            <span className="doctor-copy-wrap">
              <Button
                variant="secondary"
                size="sm"
                icon={copyState === "copied" ? "check" : "copy"}
                onClick={() => void copyRawOutput()}
              >
                {t("web.doctor_copy_raw")}
              </Button>
              <span
                className={copyAnnouncement !== "" ? "doctor-copy-status doctor-copy-status-visible" : "doctor-copy-status"}
                role="status"
              >
                {copyAnnouncement}
              </span>
            </span>
          )}
          {!isIdle && (
            <Button
              variant="primary"
              size="sm"
              icon={running ? undefined : "refresh"}
              disabled={running}
              busy={running}
              onClick={() => void startRun()}
            >
              {running ? t("web.doctor_running") : t("web.doctor_run")}
            </Button>
          )}
        </div>
      </div>

      {error !== "" && <Banner tone="error">{error}</Banner>}

      {isIdle && (
        <section className="admin-section" aria-label={t("web.doctor_intro_title")}>
          <GroupedList title={t("web.doctor_intro_title")}>
            <ListRow
              icon="check"
              title={t("web.doctor_intro_checks_title")}
              subtitle={t("web.doctor_intro_checks_body")}
            />
            <ListRow
              icon="info"
              title={t("web.doctor_intro_readonly_title")}
              subtitle={t("web.doctor_intro_readonly_body")}
            />
          </GroupedList>
          <Banner tone="info">{t("web.doctor_intro_cli_note")}</Banner>
          <div className="doctor-intro-actions">
            <Button variant="primary" icon="play" onClick={() => void startRun()}>
              {t("web.doctor_run")}
            </Button>
          </div>
        </section>
      )}

      {running && (
        <section className="admin-section" aria-label={t("web.doctor_log_label")} aria-busy="true">
          <div className="admin-surface">
            <div className="doctor-progress-bar">
              <Spinner size="page" label={lines.length === 0 ? t("web.doctor_streaming") : t("web.doctor_progress", lines.length)} />
            </div>
            {lines.length > 0 && <DoctorLineList lines={lines} live />}
          </div>
        </section>
      )}

      {hasResults && (
        <>
          {verdictTitle !== "" && (
            <Banner tone={summaryTone}>
              <div className="doctor-conclusion">
                <div className="doctor-conclusion-verdict">
                  {verdictTitle} — {summarySentence}
                </div>
                <div className="doctor-conclusion-meta">
                  {done !== null && (
                    <span>
                      {t(
                        "web.doctor_counts",
                        done.summary.ok,
                        done.summary.warnings,
                        done.summary.errors,
                        done.summary.actions,
                      )}
                    </span>
                  )}
                  {done !== null && done.summary.conclusion !== "" && <span>{done.summary.conclusion}</span>}
                  {done !== null && done.summary.truncated && <span>{t("web.doctor_truncated")}</span>}
                </div>
              </div>
            </Banner>
          )}

          {groups.attention.length > 0 && (
            <section className="admin-section" aria-label={t("web.doctor_grp_attention")}>
              <div className="admin-section-head">
                <div className="admin-section-title-group">
                  <h3 className="admin-section-title">{t("web.doctor_grp_attention")}</h3>
                  <span className="admin-pill admin-pill-error">{attentionCount}</span>
                </div>
              </div>
              <div className="admin-surface">
                <DoctorLineList lines={groups.attention} />
              </div>
            </section>
          )}

          {groups.actions.length > 0 && (
            <section className="admin-section" aria-label={t("web.doctor_grp_actions")}>
              <div className="admin-section-head">
                <div className="admin-section-title-group">
                  <h3 className="admin-section-title">{t("web.doctor_grp_actions")}</h3>
                  <span className="admin-pill admin-pill-info">{actionsCount}</span>
                </div>
              </div>
              <div className="admin-surface">
                <DoctorLineList lines={groups.actions} />
              </div>
            </section>
          )}

          {groups.other.length > 0 && (
            <div className="doctor-group-disclosure">
              <Disclosure
                title={t("web.doctor_grp_other")}
                meta={t("web.doctor_grp_count", groups.other.length)}
                defaultOpen={false}
              >
                <div className="doctor-group-body">
                  <DoctorLineList lines={groups.other} />
                </div>
              </Disclosure>
            </div>
          )}
        </>
      )}
    </div>
  );
}

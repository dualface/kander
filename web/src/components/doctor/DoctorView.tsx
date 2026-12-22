import { useEffect, useRef, useState } from "react";
import { ApiError, errorMessage, type ApiClient } from "../../api";
import { useI18n } from "../../i18n";
import type { DoctorDone, DoctorLine } from "../../typesM2";
import { Icon, type IconName } from "../../ui/Icon";

interface DoctorViewProps {
  api: ApiClient;
}

const LEVEL_ICON: Record<string, IconName> = {
  ok: "check",
  warn: "warning",
  error: "error",
  action: "arrow-right",
  note: "info",
  info: "info",
};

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

export function DoctorView({ api }: DoctorViewProps) {
  const { t } = useI18n();
  const [running, setRunning] = useState(false);
  const [lines, setLines] = useState<DoctorLine[]>([]);
  const [done, setDone] = useState<DoctorDone | null>(null);
  const [error, setError] = useState("");
  const sourceRef = useRef<EventSource | null>(null);

  const closeStream = () => {
    if (sourceRef.current) {
      sourceRef.current.close();
      sourceRef.current = null;
    }
  };

  useEffect(() => {
    return () => closeStream();
  }, []);

  const stopRun = () => {
    closeStream();
    setRunning(false);
  };

  const startRun = async () => {
    closeStream();
    setError("");
    setLines([]);
    setDone(null);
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

  return (
    <div className="settings-embedded-page" aria-label={t("web.settings_sec_doctor")}>
      <div className="page-head">
        <div>
          <h2 className="page-title">{t("web.doctor_title")}</h2>
          <p className="muted">{t("web.doctor_subtitle")}</p>
        </div>
        <div className="page-actions">
          {running && (
            <button type="button" className="button" onClick={stopRun}>
              {t("web.doctor_stop")}
            </button>
          )}
          <button type="button" className="button button-primary" disabled={running} aria-busy={running} onClick={() => void startRun()}>
            {running ? t("web.doctor_running") : t("web.doctor_run")}
          </button>
        </div>
      </div>

      {error !== "" && (
        <div className="banner banner-error" role="alert">
          {error}
        </div>
      )}

      {done !== null && (
        <div
          className={done.healthy ? "banner banner-success doctor-summary" : done.canceled ? "banner banner-warning doctor-summary" : "banner banner-error doctor-summary"}
          role="status"
        >
          <strong>{done.healthy ? t("web.doctor_healthy") : done.canceled ? t("web.doctor_canceled") : t("web.doctor_unhealthy")}</strong>
          <span>{t("web.doctor_counts", done.summary.ok, done.summary.warnings, done.summary.errors, done.summary.actions)}</span>
          {done.summary.conclusion !== "" && <span className="muted">{done.summary.conclusion}</span>}
          {done.summary.truncated && <span>{t("web.doctor_truncated")}</span>}
        </div>
      )}

      <section className="panel-card doctor-log-panel" aria-label={t("web.doctor_log_label")} aria-busy={running}>
        {lines.length === 0 && !running && done === null && <p className="muted">{t("web.doctor_idle")}</p>}
        {lines.length === 0 && running && <p className="muted">{t("web.doctor_streaming")}</p>}
        {lines.length > 0 && (
          <ol className="doctor-log" aria-live="polite">
            {lines.map((line) => {
              const iconName = LEVEL_ICON[line.level] ?? "info";
              return (
                <li key={line.seq} className={levelClass(line.level)}>
                  <span className="doctor-badge">
                    <Icon name={iconName} size={14} />
                    <span>{t(levelKey(line.level))}</span>
                  </span>
                  {line.section !== "" && <span className="badge doctor-section">{line.section}</span>}
                  <span className="doctor-text">{line.text}</span>
                </li>
              );
            })}
          </ol>
        )}
      </section>
    </div>
  );
}

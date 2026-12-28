import { useEffect, useId, useMemo, useState } from "react";
import { errorMessage, isAbort, type ApiClient } from "../../api";
import { useI18n } from "../../i18n";
import type { FlowChart, FlowLoop, FlowScale, FlowStep, OptionScope } from "../../typesSettings";
import { Banner, SegmentedControl } from "../../ui";
import { formatRoleName, formatTierName, type Translate } from "./fieldLabels";

interface WorkflowFlowPanelProps {
  api: ApiClient;
  refreshKey: number;
  scope: OptionScope;
}

const KNOWN_STEP_KINDS = new Set(["plan", "execute", "integrate", "done"]);
const KNOWN_STAGE_MODES = new Set(["auto", "required", "self", "skip"]);

function formatStepKind(kind: string, t: Translate): string {
  if (KNOWN_STEP_KINDS.has(kind)) {
    return t(`web.flow_step_${kind}`);
  }
  return kind;
}

function formatStagePolicy(mode: string | undefined, t: Translate): string {
  if (!mode) {
    return "";
  }
  if (KNOWN_STAGE_MODES.has(mode)) {
    return t(`web.opt_val_stage_${mode}`);
  }
  return mode;
}

function formatLoopLabel(loop: FlowLoop, t: Translate): string {
  const cond =
    loop.condition === "needs_fix"
      ? t("web.flow_loop_needs_fix")
      : loop.condition === "decide_fix"
        ? t("web.flow_loop_decide_fix")
        : loop.condition;
  const fix =
    loop.fix === "fix"
      ? t("web.flow_loop_fix")
      : loop.fix === "security_fix"
        ? t("web.flow_loop_security_fix")
        : loop.fix;
  return `${cond} → ${fix}`;
}

function reviewDetailLine(step: FlowStep): string {
  if (step.kind !== "review") {
    return "";
  }
  return [step.agent, step.model, step.effort].filter((part) => part && part !== "").join(" · ");
}

function stepNodeClass(step: FlowStep): string {
  if (step.kind === "review") {
    return "flow-node flow-node-review";
  }
  if (step.kind === "done") {
    return "flow-node flow-node-done";
  }
  return "flow-node flow-node-core";
}

function buildFlowSummary(chart: FlowChart, scaleLabel: string, t: Translate): string {
  const parts = chart.steps.map((step) => {
    if (step.kind !== "review") {
      return formatStepKind(step.kind, t);
    }
    const role = formatRoleName(step.role ?? step.stage ?? "review", t);
    const mode = formatStagePolicy(step.mode, t);
    const detail = reviewDetailLine(step);
    const loop = step.loop ? formatLoopLabel(step.loop, t) : "";
    const meta = [mode, detail, loop].filter(Boolean).join(", ");
    return meta ? `${role} (${meta})` : role;
  });
  return `${t("web.flow_diagram_label", scaleLabel)}: ${parts.join(" → ")}`;
}

function FlowDiagram({ chart, scaleLabel }: { chart: FlowChart; scaleLabel: string }) {
  const { t } = useI18n();
  const descId = useId();
  const summaryText = useMemo(() => buildFlowSummary(chart, scaleLabel, t), [chart, scaleLabel, t]);

  return (
    <figure className="flow-diagram" aria-label={t("web.flow_diagram_label", scaleLabel)} aria-describedby={descId}>
      <p id={descId} className="visually-hidden">
        {summaryText}
      </p>
      <ol className="flow-steps">
        {chart.steps.map((step, index) => {
          const isReview = step.kind === "review";
          const title = isReview
            ? formatRoleName(step.role ?? step.stage ?? "review", t)
            : formatStepKind(step.kind, t);
          const policyLabel = isReview ? formatStagePolicy(step.mode, t) : "";
          const details = reviewDetailLine(step);
          return (
            <li
              key={`${step.kind}-${step.stage ?? ""}-${step.role ?? ""}-${index}`}
              className={isReview ? "flow-step flow-step-review" : "flow-step"}
            >
              <div className="flow-step-main">
                <div className={stepNodeClass(step)}>
                  <span className="flow-node-title">{title}</span>
                  {policyLabel !== "" && <span className="flow-node-policy">{policyLabel}</span>}
                </div>
                {details !== "" && <div className="flow-node-details">{details}</div>}
                {step.loop && (
                  <div className="flow-node-loop">
                    <svg className="flow-loop-icon" viewBox="0 0 16 16" width={14} height={14} aria-hidden="true">
                      <path d="M12.5 6.5A4.5 4.5 0 1 0 12 10.5M12.5 3.5v3h-3" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" />
                    </svg>
                    <span>{formatLoopLabel(step.loop, t)}</span>
                  </div>
                )}
              </div>
              {index < chart.steps.length - 1 && (
                <span className="flow-connector" aria-hidden="true">
                  <svg className="flow-connector-svg" viewBox="0 0 20 12" width={20} height={12}>
                    <path d="M1 6h16M13 2l4 4-4 4" fill="none" stroke="currentColor" strokeWidth="1.6" strokeLinecap="round" strokeLinejoin="round" />
                  </svg>
                </span>
              )}
            </li>
          );
        })}
      </ol>
    </figure>
  );
}

export function WorkflowFlowPanel({ api, refreshKey, scope }: WorkflowFlowPanelProps) {
  const { t } = useI18n();
  const [scale, setScale] = useState<FlowScale>("large");
  const [loaded, setLoaded] = useState<{ scope: OptionScope; chart: FlowChart } | null>(null);
  const chart = loaded?.scope === scope && loaded.chart.scale === scale ? loaded.chart : null;
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");

  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    setError("");
    api
      .workflowFlow(scope, scale, controller.signal)
      .then((response) => {
        const next = response.charts[0];
        setLoaded(next ? { scope, chart: next } : null);
        setLoading(false);
      })
      .catch((failure) => {
        if (!isAbort(failure)) {
          setError(errorMessage(failure));
          setLoading(false);
        }
      });
    return () => controller.abort();
  }, [api, scope, scale, refreshKey]);

  const scaleOptions = useMemo(
    () => [
      { value: "large" as const, label: t("web.flow_scale_large") },
      { value: "small" as const, label: t("web.flow_scale_small") },
    ],
    [t],
  );

  const scaleLabel = t(`web.flow_scale_${scale}`);

  return (
    <section className="flow-panel" aria-label={t("web.flow_title")}>
      <div className="flow-panel-head">
        <div className="flow-panel-heading">
          <h3 className="flow-panel-title">{t("web.flow_title")}</h3>
          <p className="flow-panel-subtitle">{t("web.flow_subtitle")}</p>
        </div>
        <SegmentedControl label={t("web.flow_scale_label")} value={scale} options={scaleOptions} onChange={setScale} />
      </div>

      {error !== "" && <Banner tone="error">{t("web.flow_error", error)}</Banner>}
      {loading && chart === null && <p className="muted">{t("web.loading")}</p>}
      {chart !== null && (
        <div className="flow-card">
          <FlowDiagram chart={chart} scaleLabel={scaleLabel} />
          <div className="flow-executions">
            <h4 className="flow-executions-title">{t("web.flow_executions_title")}</h4>
            <div className="flow-tier-grid">
              {chart.executions.map((exec) => (
                <div key={exec.tier} className="flow-tier-card">
                  <span className="flow-tier-label">{formatTierName(exec.tier, t)}</span>
                  <strong className="flow-tier-agent">{exec.agent}</strong>
                  <span className="flow-tier-model">{[exec.model, exec.effort].filter(Boolean).join(" · ") || "—"}</span>
                </div>
              ))}
            </div>
          </div>
        </div>
      )}
    </section>
  );
}

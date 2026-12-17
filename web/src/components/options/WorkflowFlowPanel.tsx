import { useEffect, useState } from "react";
import { errorMessage, isAbort, type ApiClient } from "../../api";
import { useI18n } from "../../i18n";
import type { FlowChart, FlowScale, FlowStep } from "../../typesM2";

interface WorkflowFlowPanelProps {
  api: ApiClient;
  refreshKey: number;
}

const NODE_WIDTH = 148;
const NODE_HEIGHT = 64;
const NODE_GAP = 40;
const PAD_X = 24;
const TOP_Y = 24;
const LOOP_EXTRA = 54;

function stepSubtitle(step: FlowStep): string {
  if (step.kind !== "review") {
    return "";
  }
  const parts = [step.agent, step.model, step.effort].filter((part) => part && part !== "");
  return parts.join(" · ");
}

function stepClass(step: FlowStep): string {
  if (step.kind === "review") {
    return "flow-node flow-node-review";
  }
  if (step.kind === "done") {
    return "flow-node flow-node-done";
  }
  return "flow-node flow-node-core";
}

function FlowSvg({ chart }: { chart: FlowChart }) {
  const { t } = useI18n();
  const steps = chart.steps;
  const hasLoop = steps.some((step) => step.loop !== undefined);
  const width = Math.max(360, PAD_X * 2 + steps.length * NODE_WIDTH + Math.max(0, steps.length - 1) * NODE_GAP);
  const height = TOP_Y + NODE_HEIGHT + (hasLoop ? LOOP_EXTRA : 24);

  return (
    <div className="flow-svg-wrap">
      <svg className="flow-svg" viewBox={`0 0 ${width} ${height}`} width={width} height={height} role="img" aria-label={t("web.flow_svg_label", chart.scale)}>
        <defs>
          <marker id={`flow-arrow-${chart.scale}`} viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
            <path d="M 0 1 L 10 5 L 0 9 z" className="flow-arrow-head" />
          </marker>
        </defs>
        {steps.map((step, index) => {
          const x = PAD_X + index * (NODE_WIDTH + NODE_GAP);
          const y = TOP_Y;
          const nextX = x + NODE_WIDTH + NODE_GAP;
          const title = step.kind === "review" ? `${step.role ?? step.stage ?? "review"} (${step.mode ?? ""})` : step.kind;
          const subtitle = stepSubtitle(step);
          return (
            <g key={`${step.kind}-${step.stage ?? ""}-${index}`}>
              <rect x={x} y={y} width={NODE_WIDTH} height={NODE_HEIGHT} rx={10} className={stepClass(step)} />
              <text x={x + NODE_WIDTH / 2} y={y + (subtitle ? 26 : 36)} textAnchor="middle" className="flow-node-title">
                {title}
              </text>
              {subtitle !== "" && (
                <text x={x + NODE_WIDTH / 2} y={y + 46} textAnchor="middle" className="flow-node-sub">
                  {subtitle}
                </text>
              )}
              {index < steps.length - 1 && (
                <line
                  x1={x + NODE_WIDTH}
                  y1={y + NODE_HEIGHT / 2}
                  x2={nextX - 2}
                  y2={y + NODE_HEIGHT / 2}
                  className="flow-edge"
                  markerEnd={`url(#flow-arrow-${chart.scale})`}
                />
              )}
              {step.loop && (
                <g>
                  <path
                    d={`M ${x + NODE_WIDTH - 24} ${y + NODE_HEIGHT} C ${x + NODE_WIDTH - 24} ${y + NODE_HEIGHT + 34}, ${x + 24} ${y + NODE_HEIGHT + 34}, ${x + 24} ${y + NODE_HEIGHT + 2}`}
                    className="flow-loop-edge"
                    markerEnd={`url(#flow-arrow-${chart.scale})`}
                  />
                  <text x={x + NODE_WIDTH / 2} y={y + NODE_HEIGHT + 44} textAnchor="middle" className="flow-loop-label">
                    {`${step.loop.condition} → ${step.loop.fix}`}
                  </text>
                </g>
              )}
            </g>
          );
        })}
      </svg>
    </div>
  );
}

export function WorkflowFlowPanel({ api, refreshKey }: WorkflowFlowPanelProps) {
  const { t } = useI18n();
  const [scale, setScale] = useState<FlowScale>("large");
  const [chart, setChart] = useState<FlowChart | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");

  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    setError("");
    api
      .workflowFlow(scale, controller.signal)
      .then((response) => {
        setChart(response.charts[0] ?? null);
        setLoading(false);
      })
      .catch((failure) => {
        if (!isAbort(failure)) {
          setError(errorMessage(failure));
          setLoading(false);
        }
      });
    return () => controller.abort();
  }, [api, scale, refreshKey]);

  return (
    <section className="panel-card flow-panel" aria-label={t("web.flow_title")}>
      <div className="panel-head">
        <div>
          <h2 className="panel-title">{t("web.flow_title")}</h2>
          <p className="muted">{t("web.flow_subtitle")}</p>
        </div>
        <div className="segmented" role="group" aria-label={t("web.flow_scale_label")}>
          {(["large", "small"] as const).map((item) => (
            <button
              key={item}
              type="button"
              className={scale === item ? "segment segment-active" : "segment"}
              aria-pressed={scale === item}
              onClick={() => setScale(item)}
            >
              {t(`web.flow_scale_${item}`)}
            </button>
          ))}
        </div>
      </div>

      {error !== "" && (
        <p className="inline-error" role="alert">
          {t("web.flow_error", error)}
        </p>
      )}
      {loading && chart === null && <p className="muted">{t("web.loading")}</p>}
      {chart !== null && (
        <>
          <FlowSvg chart={chart} />
          <div className="flow-executions">
            <h3 className="subsection-title">{t("web.flow_executions_title")}</h3>
            <div className="flow-tier-grid">
              {chart.executions.map((exec) => (
                <div key={exec.tier} className="flow-tier-card">
                  <span className="badge">{exec.tier}</span>
                  <strong>{exec.agent}</strong>
                  <span className="muted">{[exec.model, exec.effort].filter(Boolean).join(" · ") || "—"}</span>
                </div>
              ))}
            </div>
          </div>
        </>
      )}
    </section>
  );
}

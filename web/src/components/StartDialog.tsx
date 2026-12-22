import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { isAbort } from "../api";
import { useI18n } from "../i18n";
import type { StartOptionsResponse, StartPreview } from "../types";
import { Banner, Button, SelectMenu, Sheet, Spinner, type SelectOption } from "../ui";
import type { ActionContext } from "./actionContext";
import { formatActionError } from "./actionError";
import { useSubmit } from "./useSubmit";

interface StartDialogProps {
  ctx: ActionContext;
  taskId: string;
  title: string;
  state: string;
  onClose: () => void;
}

const KNOWN_TIERS = new Set(["routine", "standard", "hard", "frontier"]);

export function StartDialog({ ctx, taskId, title, state, onClose }: StartDialogProps) {
  const { t } = useI18n();
  const [agent, setAgent] = useState("");
  const [launcher, setLauncher] = useState("");
  const [options, setOptions] = useState<StartOptionsResponse>({ agents: [], launchers: [] });
  const [optionsError, setOptionsError] = useState("");
  const [defaultAgent, setDefaultAgent] = useState("");
  const [defaultLauncher, setDefaultLauncher] = useState("");
  const [preview, setPreview] = useState<StartPreview | null>(null);
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState("");
  const previewControllerRef = useRef<AbortController | null>(null);
  const previewSeqRef = useRef(0);
  const selectionRef = useRef({ agent: "", launcher: "" });
  selectionRef.current = { agent, launcher };

  const loadPreview = useCallback(
    async (nextAgent: string, nextLauncher: string) => {
      previewControllerRef.current?.abort();
      const current = new AbortController();
      previewControllerRef.current = current;
      const seq = previewSeqRef.current + 1;
      previewSeqRef.current = seq;
      setLoading(true);
      setLoadError("");
      try {
        const result = await ctx.api.startPreview(ctx.project, taskId, nextAgent, nextLauncher, current.signal);
        if (!current.signal.aborted && seq === previewSeqRef.current) {
          setPreview(result);
          if (nextAgent === "") {
            setDefaultAgent(result.agent);
          }
          if (nextLauncher === "") {
            setDefaultLauncher(result.launcher);
          }
        }
      } catch (failure) {
        if (!current.signal.aborted && !isAbort(failure) && seq === previewSeqRef.current) {
          setPreview(null);
          setLoadError(formatActionError(failure, t));
        }
      } finally {
        if (!current.signal.aborted && seq === previewSeqRef.current) {
          setLoading(false);
        }
      }
    },
    [ctx.api, ctx.project, taskId, t],
  );

  const handleConflict = useCallback(() => {
    ctx.onChanged();
    void loadPreview(selectionRef.current.agent, selectionRef.current.launcher);
  }, [ctx, loadPreview]);

  const { busy, error, run } = useSubmit(handleConflict);

  useEffect(() => {
    const optionsController = new AbortController();
    setOptionsError("");
    ctx.api
      .startOptions(ctx.project, optionsController.signal)
      .then((result) => {
        if (!optionsController.signal.aborted) {
          setOptions({
            agents: Array.isArray(result.agents) ? result.agents : [],
            launchers: Array.isArray(result.launchers) ? result.launchers : [],
          });
        }
      })
      .catch((failure: unknown) => {
        if (!optionsController.signal.aborted && !isAbort(failure)) {
          setOptionsError(formatActionError(failure, t));
        }
      });

    void loadPreview("", "");

    return () => {
      optionsController.abort();
      previewControllerRef.current?.abort();
    };
  }, [ctx.api, ctx.project, loadPreview, t]);

  const handleAgentChange = (next: string) => {
    const normalized = next.trim();
    if (normalized === agent && loadError === "") {
      return;
    }
    setAgent(normalized);
    void loadPreview(normalized, launcher);
  };

  const handleLauncherChange = (next: string) => {
    const normalized = next.trim();
    if (normalized === launcher && loadError === "") {
      return;
    }
    setLauncher(normalized);
    void loadPreview(agent, normalized);
  };

  const agentOptions = useMemo<SelectOption[]>(() => {
    const defaultLabel = defaultAgent !== "" ? t("web.start_default_with_value", defaultAgent) : t("web.start_default_option");
    const list: SelectOption[] = [{ value: "", label: defaultLabel }];
    const seen = new Set<string>([""]);
    for (const item of options.agents) {
      if (item.value === "" || seen.has(item.value)) {
        continue;
      }
      seen.add(item.value);
      list.push({ value: item.value, label: item.label || item.value });
    }
    return list;
  }, [defaultAgent, options.agents, t]);

  const launcherOptions = useMemo<SelectOption[]>(() => {
    const defaultLabel = defaultLauncher !== "" ? t("web.start_default_with_value", defaultLauncher) : t("web.start_default_option");
    const list: SelectOption[] = [{ value: "", label: defaultLabel }];
    const seen = new Set<string>([""]);
    for (const item of options.launchers) {
      if (item.value === "" || seen.has(item.value)) {
        continue;
      }
      seen.add(item.value);
      list.push({ value: item.value, label: item.label || item.value });
    }
    return list;
  }, [defaultLauncher, options.launchers, t]);

  let blocked = "";
  if (preview && !loading) {
    if (!preview.container_supported) {
      blocked = t("web.start_not_container");
    } else if (!preview.startable) {
      blocked = t("web.start_not_startable");
    }
  }

  const submit = () =>
    run(async () => {
      const revision = ctx.getRevision(taskId);
      if (revision === null) {
        throw new Error(t("web.task_unknown"));
      }
      const result = await ctx.api.start(ctx.project, taskId, {
        ...(agent !== "" ? { agent } : {}),
        ...(launcher !== "" ? { launcher } : {}),
        ...(preview?.digest ? { confirm: preview.digest } : {}),
        expected_revision: revision,
      });
      const warnings = (result.warnings ?? []).join(" ");
      const message = result.authorization ? t("web.authorized", result.authorization) : t("web.started", taskId, result.agent, result.launcher);
      ctx.onDone(`${message} ${warnings}`.trim());
    });

  const effectiveState = preview?.state ?? state;
  const showBacklogNotice = effectiveState === "backlog" && !preview?.plan;
  const warnings = preview?.warnings ?? [];
  const tierLabel = preview?.tier ? (KNOWN_TIERS.has(preview.tier) ? t(`web.diff_${preview.tier}`) : preview.tier) : "";
  const sizeLabel =
    preview?.size === "small" ? t("web.flow_scale_small") : preview?.size === "large" ? t("web.flow_scale_large") : (preview?.size ?? "");

  return (
    <Sheet
      title={preview?.plan ? t("web.authorize_chain") : t("web.start_title", title)}
      onClose={onClose}
      onSubmit={() => void submit()}
      submitLabel={t(preview?.plan ? "web.authorize_chain" : "web.start_confirm")}
      submitDisabled={!preview || loading || loadError !== "" || blocked !== ""}
      busy={busy}
      error={error}
    >
      {showBacklogNotice && <Banner tone="info">{t("web.start_backlog_notice")}</Banner>}
      {optionsError !== "" && <Banner tone="warning">{t("web.start_options_error", optionsError)}</Banner>}
      <SelectMenu
        label={t("web.field_agent")}
        value={agent}
        options={agentOptions}
        allowCustom
        customPlaceholder={t("web.start_custom_agent_placeholder")}
        autoFocusTarget
        disabled={busy}
        onChange={handleAgentChange}
      />
      <SelectMenu
        label={t("web.field_launcher")}
        value={launcher}
        options={launcherOptions}
        allowCustom
        customPlaceholder={t("web.start_custom_launcher_placeholder")}
        disabled={busy}
        onChange={handleLauncherChange}
      />
      <div className="preview" aria-live="polite">
        {loading && <Spinner size="row" label={t("web.start_loading")} />}
        {!loading && loadError !== "" && (
          <Banner
            tone="error"
            action={
              <Button variant="secondary" size="sm" onClick={() => void loadPreview(agent, launcher)}>
                {t("web.retry")}
              </Button>
            }
          >
            {loadError}
          </Banner>
        )}
        {!loading && preview?.plan && <pre className="chain-report">{preview.plan}</pre>}
        {!loading && preview && !preview.plan && (
          <dl className="kv">
            <div className="kv-row">
              <dt>{t("web.field_agent")}</dt>
              <dd>{preview.agent}</dd>
            </div>
            <div className="kv-row">
              <dt>{t("web.field_launcher")}</dt>
              <dd>{preview.launcher}</dd>
            </div>
            {sizeLabel !== "" && (
              <div className="kv-row">
                <dt>{t("web.field_size")}</dt>
                <dd>{sizeLabel}</dd>
              </div>
            )}
            {tierLabel !== "" && (
              <div className="kv-row">
                <dt>{t("web.field_tier")}</dt>
                <dd>{tierLabel}</dd>
              </div>
            )}
          </dl>
        )}
        {!loading && blocked !== "" && <Banner tone="error">{blocked}</Banner>}
        {!loading && warnings.length > 0 && (
          <ul className="warnings" aria-label={t("web.warnings_title")}>
            {warnings.map((warning) => (
              <li key={warning}>{warning}</li>
            ))}
          </ul>
        )}
      </div>
    </Sheet>
  );
}

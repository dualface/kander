import { useCallback, useEffect, useRef, useState } from "react";
import { errorMessage, isAbort } from "../api";
import { useI18n } from "../i18n";
import type { StartPreview } from "../types";
import type { ActionContext } from "./actionContext";
import { Dialog } from "./Dialog";
import { Field } from "./Field";
import { useSubmit } from "./useSubmit";

interface StartDialogProps {
  ctx: ActionContext;
  taskId: string;
  title: string;
  onClose: () => void;
}

export function StartDialog({ ctx, taskId, title, onClose }: StartDialogProps) {
  const { t } = useI18n();
  const [agent, setAgent] = useState("");
  const [launcher, setLauncher] = useState("");
  const [preview, setPreview] = useState<StartPreview | null>(null);
  const [previewed, setPreviewed] = useState({ agent: "", launcher: "" });
  const [loading, setLoading] = useState(true);
  const [loadError, setLoadError] = useState("");
  const controller = useRef<AbortController | null>(null);
  const { busy, error, run } = useSubmit(ctx.onChanged);

  const load = useCallback(
    async (nextAgent: string, nextLauncher: string) => {
      controller.current?.abort();
      const current = new AbortController();
      controller.current = current;
      setLoading(true);
      setLoadError("");
      try {
        const result = await ctx.api.startPreview(ctx.project, taskId, nextAgent, nextLauncher, current.signal);
        if (!current.signal.aborted) {
          setPreview(result);
          setPreviewed({ agent: nextAgent, launcher: nextLauncher });
        }
      } catch (failure) {
        if (!current.signal.aborted && !isAbort(failure)) {
          setLoadError(errorMessage(failure));
        }
      } finally {
        if (!current.signal.aborted) {
          setLoading(false);
        }
      }
    },
    [ctx.api, ctx.project, taskId],
  );

  useEffect(() => {
    void load("", "");
    return () => controller.current?.abort();
  }, [load]);

  const wantedAgent = agent.trim();
  const wantedLauncher = launcher.trim();
  const dirty = wantedAgent !== previewed.agent || wantedLauncher !== previewed.launcher;
  let blocked = "";
  if (preview && !dirty) {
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
        ...(wantedAgent !== "" ? { agent: wantedAgent } : {}),
        ...(wantedLauncher !== "" ? { launcher: wantedLauncher } : {}),
        ...(preview?.digest ? { confirm: preview.digest } : {}),
        expected_revision: revision,
      });
      const warnings = (result.warnings ?? []).join(" ");
      const message = result.authorization ? t("web.authorized", result.authorization) : t("web.started", taskId, result.agent, result.launcher);
      ctx.onDone(`${message} ${warnings}`.trim());
    });

  const warnings = preview?.warnings ?? [];
  return (
    <Dialog title={preview?.plan ? t("web.authorize_chain") : t("web.start_title", title)} onClose={onClose} onSubmit={() => void submit()} submitLabel={t(preview?.plan ? "web.authorize_chain" : "web.start_confirm")} submitDisabled={!preview || loading || dirty || loadError !== "" || blocked !== ""} busy={busy} error={error}>
      <p className="muted">{t("web.start_override_hint")}</p>
      <Field label={t("web.field_agent")}>
        {(props) => <input {...props} type="text" value={agent} placeholder={preview?.agent ?? ""} data-autofocus onChange={(event) => setAgent(event.target.value)} />}
      </Field>
      <Field label={t("web.field_launcher")}>
        {(props) => <input {...props} type="text" value={launcher} placeholder={preview?.launcher ?? ""} onChange={(event) => setLauncher(event.target.value)} />}
      </Field>
      <button type="button" className="button" disabled={loading || !dirty} onClick={() => void load(wantedAgent, wantedLauncher)}>
        {t("web.start_refresh")}
      </button>
      <div className="preview" aria-live="polite">
        {loading && <p className="muted">{t("web.start_loading")}</p>}
        {loadError !== "" && (
          <p className="inline-error" role="alert">
            {loadError}
          </p>
        )}
        {preview?.plan && !loading && <pre className="chain-report">{preview.plan}</pre>}
        {preview && !preview.plan && !loading && (
          <dl className="kv">
            <div className="kv-row">
              <dt>{t("web.field_agent")}</dt>
              <dd>{preview.agent}</dd>
            </div>
            <div className="kv-row">
              <dt>{t("web.field_launcher")}</dt>
              <dd>{preview.launcher}</dd>
            </div>
            {preview.size && (
              <div className="kv-row">
                <dt>{t("web.field_size")}</dt>
                <dd>{preview.size}</dd>
              </div>
            )}
            {preview.tier && (
              <div className="kv-row">
                <dt>{t("web.field_tier")}</dt>
                <dd>{preview.tier}</dd>
              </div>
            )}
          </dl>
        )}
        {blocked !== "" && (
          <p className="inline-error" role="alert">
            {blocked}
          </p>
        )}
        {!loading && warnings.length > 0 && (
          <ul className="warnings" aria-label={t("web.warnings_title")}>
            {warnings.map((warning) => (
              <li key={warning}>{warning}</li>
            ))}
          </ul>
        )}
      </div>
    </Dialog>
  );
}

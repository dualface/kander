import { useEffect, useState } from "react";
import { errorMessage, isAbort } from "../api";
import { isBlank } from "../format";
import { useI18n } from "../i18n";
import type { ChatPreview } from "../types";
import { Sheet, TextField } from "../ui";
import type { ActionContext } from "./actionContext";
import { useSubmit } from "./useSubmit";

interface ChatDialogProps {
  ctx: ActionContext;
  draft: string;
  onClose: () => void;
}

export function ChatDialog({ ctx, draft, onClose }: ChatDialogProps) {
  const { t } = useI18n();
  const [message, setMessage] = useState(draft);
  const [fieldError, setFieldError] = useState("");
  const [preview, setPreview] = useState<ChatPreview | null>(null);
  const [loadError, setLoadError] = useState("");
  const { busy, error, run } = useSubmit(ctx.onChanged);

  useEffect(() => {
    const controller = new AbortController();
    ctx.api
      .chatPreview(ctx.project, controller.signal)
      .then((result) => {
        if (!controller.signal.aborted) {
          setPreview(result);
        }
      })
      .catch((failure: unknown) => {
        if (!controller.signal.aborted && !isAbort(failure)) {
          setLoadError(errorMessage(failure));
        }
      });
    return () => controller.abort();
  }, [ctx.api, ctx.project]);

  const submit = () => {
    if (isBlank(message)) {
      setFieldError(t("actions.required"));
      return;
    }
    setFieldError("");
    void run(async () => {
      const result = await ctx.api.chatStart(ctx.project, message);
      const warnings = (result.warnings ?? []).join(" ");
      ctx.onDone(`${t("web.chat_started", result.agent, result.launcher)} ${warnings}`.trim());
    });
  };

  const blocked = preview !== null && !preview.container_supported ? t("web.chat_not_container") : "";
  return (
    <Sheet
      title={t("web.chat_title")}
      onClose={onClose}
      onSubmit={submit}
      submitLabel={t("web.chat_send")}
      submitDisabled={preview === null || blocked !== ""}
      busy={busy}
      error={error || loadError}
    >
      <div aria-live="polite">
        {preview === null && loadError === "" && <p className="muted">{t("web.chat_loading")}</p>}
        {preview && (
          <p className="muted">
            {t("web.field_agent")}: {preview.agent} · {t("web.field_launcher")}: {preview.launcher}
          </p>
        )}
        {blocked !== "" && (
          <p className="inline-error" role="alert">
            {blocked}
          </p>
        )}
      </div>
      <TextField
        label={t("web.chat_message")}
        multiline
        rows={10}
        value={message}
        error={fieldError}
        autoFocusTarget
        required
        onChange={setMessage}
      />
    </Sheet>
  );
}

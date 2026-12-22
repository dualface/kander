import { useCallback, useEffect, useRef, useState, type KeyboardEvent as ReactKeyboardEvent } from "react";
import { isAbort } from "../api";
import { isBlank } from "../format";
import { useI18n } from "../i18n";
import type { ChatPreview } from "../types";
import { Banner, Button, Sheet, Spinner, TextField } from "../ui";
import type { ActionContext } from "./actionContext";
import { formatActionError } from "./actionError";
import { useSubmit } from "./useSubmit";

interface ChatDialogProps {
  ctx: ActionContext;
  talkPrompt?: string;
  onClose: () => void;
}

export function ChatDialog({ ctx, talkPrompt, onClose }: ChatDialogProps) {
  const { t } = useI18n();
  const initialStateRef = useRef<{ message: string; pendingPrompt: string | null; seedDraft: string | null } | null>(null);
  if (initialStateRef.current === null) {
    const savedDraft = ctx.getChatDraft(ctx.project);
    const incoming = talkPrompt && talkPrompt.trim() !== "" ? talkPrompt : "";
    const conflict = incoming !== "" && savedDraft.trim() !== "" && savedDraft.trim() !== incoming.trim();
    initialStateRef.current = {
      message: conflict ? savedDraft : incoming !== "" ? incoming : savedDraft,
      pendingPrompt: conflict ? incoming : null,
      seedDraft: !conflict && incoming !== "" ? incoming : null,
    };
  }
  const [message, setMessage] = useState<string>(initialStateRef.current.message);
  const [pendingPrompt, setPendingPrompt] = useState<string | null>(initialStateRef.current.pendingPrompt);
  const [fieldError, setFieldError] = useState("");
  const [preview, setPreview] = useState<ChatPreview | null>(null);
  const [previewLoading, setPreviewLoading] = useState(true);
  const [loadError, setLoadError] = useState("");
  const previewControllerRef = useRef<AbortController | null>(null);
  const textareaRef = useRef<HTMLTextAreaElement>(null);
  const seededRef = useRef(false);
  const { busy, error, run } = useSubmit(ctx.onChanged);

  useEffect(() => {
    if (!seededRef.current && initialStateRef.current?.seedDraft) {
      seededRef.current = true;
      ctx.setChatDraft(ctx.project, initialStateRef.current.seedDraft);
    }
  }, [ctx]);

  const loadPreview = useCallback(() => {
    previewControllerRef.current?.abort();
    const controller = new AbortController();
    previewControllerRef.current = controller;
    setPreviewLoading(true);
    setLoadError("");
    ctx.api
      .chatPreview(ctx.project, controller.signal)
      .then((result) => {
        if (!controller.signal.aborted) {
          setPreview(result);
        }
      })
      .catch((failure: unknown) => {
        if (!controller.signal.aborted && !isAbort(failure)) {
          setPreview(null);
          setLoadError(formatActionError(failure, t));
        }
      })
      .finally(() => {
        if (!controller.signal.aborted) {
          setPreviewLoading(false);
        }
      });
  }, [ctx.api, ctx.project, t]);

  useEffect(() => {
    loadPreview();
    return () => previewControllerRef.current?.abort();
  }, [loadPreview]);

  const handleMessageChange = (next: string) => {
    setMessage(next);
    ctx.setChatDraft(ctx.project, next);
    if (fieldError !== "" && !isBlank(next)) {
      setFieldError("");
    }
  };

  const keepExistingDraft = () => {
    setPendingPrompt(null);
    textareaRef.current?.focus();
  };

  const useTalkPrompt = () => {
    if (pendingPrompt === null) {
      return;
    }
    setMessage(pendingPrompt);
    ctx.setChatDraft(ctx.project, pendingPrompt);
    setPendingPrompt(null);
    setFieldError("");
    textareaRef.current?.focus();
  };

  const blocked = preview !== null && !preview.container_supported ? t("web.chat_not_container") : "";

  const submit = () => {
    if (isBlank(message)) {
      setFieldError(t("actions.required"));
      textareaRef.current?.focus();
      return;
    }
    setFieldError("");
    void run(async () => {
      const result = await ctx.api.chatStart(ctx.project, message);
      ctx.clearChatDraft(ctx.project);
      const warnings = (result.warnings ?? []).join(" ");
      ctx.onDone(`${t("web.chat_started", result.agent, result.launcher)} ${warnings}`.trim());
    });
  };

  const handleTextareaKeyDown = (event: ReactKeyboardEvent<HTMLTextAreaElement>) => {
    if (event.nativeEvent.isComposing || event.keyCode === 229) {
      return;
    }
    if (event.key === "Enter" && (event.ctrlKey || event.metaKey)) {
      event.preventDefault();
      if (!busy && preview !== null && blocked === "") {
        submit();
      }
    }
  };

  return (
    <Sheet
      title={t("web.chat_title")}
      onClose={onClose}
      onSubmit={submit}
      submitLabel={t("web.chat_send")}
      submitDisabled={previewLoading || preview === null || loadError !== "" || blocked !== ""}
      busy={busy}
      error={error}
    >
      <div aria-live="polite">
        {previewLoading && <Spinner size="row" label={t("web.chat_loading")} />}
        {!previewLoading && loadError !== "" && (
          <Banner
            tone="error"
            action={
              <Button variant="secondary" size="sm" onClick={loadPreview}>
                {t("web.retry")}
              </Button>
            }
          >
            {loadError}
          </Banner>
        )}
        {!previewLoading && preview && (
          <p className="muted">
            {t("web.field_agent")}: {preview.agent} · {t("web.field_launcher")}: {preview.launcher}
          </p>
        )}
        {!previewLoading && blocked !== "" && <Banner tone="error">{blocked}</Banner>}
      </div>
      {pendingPrompt !== null && (
        <div className="chat-conflict" role="region" aria-label={t("web.chat_draft_conflict_title")}>
          <p className="chat-conflict-text">{t("web.chat_draft_conflict")}</p>
          <pre className="chat-conflict-preview">{pendingPrompt}</pre>
          <div className="chat-conflict-actions">
            <Button variant="secondary" size="sm" disabled={busy} onClick={keepExistingDraft}>
              {t("web.chat_keep_draft")}
            </Button>
            <Button variant="soft" size="sm" disabled={busy} onClick={useTalkPrompt}>
              {t("web.chat_use_talk_prompt")}
            </Button>
          </div>
        </div>
      )}
      <TextField
        label={t("web.chat_message")}
        multiline
        rows={10}
        value={message}
        hint={t("web.chat_shortcut_hint")}
        error={fieldError}
        textareaRef={textareaRef}
        autoFocusTarget
        required
        onChange={handleMessageChange}
        onKeyDown={handleTextareaKeyDown}
      />
    </Sheet>
  );
}

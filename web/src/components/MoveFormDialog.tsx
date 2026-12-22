import { useRef, useState } from "react";
import { isBlank } from "../format";
import { useI18n } from "../i18n";
import type { MoveRequest } from "../types";
import { Banner, SelectMenu, Sheet, TextField } from "../ui";
import type { ActionContext } from "./actionContext";
import { useSubmit } from "./useSubmit";

interface MoveFormDialogProps {
  ctx: ActionContext;
  action: "archive" | "trash";
  taskId: string;
  title: string;
  state: string;
  onClose: () => void;
}

const RESULTS = ["cancelled", "duplicate", "wontfix"] as const;

interface FieldErrors {
  duplicate_of?: string;
  reason?: string;
  decision?: string;
}

export function MoveFormDialog({ ctx, action, taskId, title, state, onClose }: MoveFormDialogProps) {
  const { t } = useI18n();
  const needsResult = action === "archive" && state !== "done";
  const [result, setResult] = useState<string>(RESULTS[0]);
  const [duplicateOf, setDuplicateOf] = useState("");
  const [reason, setReason] = useState("");
  const [decision, setDecision] = useState("");
  const [errors, setErrors] = useState<FieldErrors>({});
  const duplicateRef = useRef<HTMLInputElement>(null);
  const reasonRef = useRef<HTMLTextAreaElement>(null);
  const decisionRef = useRef<HTMLInputElement>(null);
  const { busy, error, run } = useSubmit(ctx.onChanged);
  const duplicate = needsResult && result === "duplicate";

  const validate = (): FieldErrors => {
    const found: FieldErrors = {};
    const required = t("actions.required");
    if (duplicate && isBlank(duplicateOf)) {
      found.duplicate_of = required;
    }
    if (isBlank(reason)) {
      found.reason = required;
    }
    if (isBlank(decision)) {
      found.decision = required;
    }
    return found;
  };

  const focusFirstInvalid = (found: FieldErrors) => {
    if (found.duplicate_of) {
      duplicateRef.current?.focus();
    } else if (found.reason) {
      reasonRef.current?.focus();
    } else if (found.decision) {
      decisionRef.current?.focus();
    }
  };

  const submit = () => {
    const found = validate();
    setErrors(found);
    if (Object.keys(found).length > 0) {
      focusFirstInvalid(found);
      return;
    }
    void run(async () => {
      const revision = ctx.getRevision(taskId);
      if (revision === null) {
        throw new Error(t("web.task_unknown"));
      }
      const body: MoveRequest = { action, expected_revision: revision, reason: reason.trim(), decision: decision.trim() };
      if (needsResult) {
        body.result = result;
      }
      if (duplicate) {
        body.duplicate_of = duplicateOf.trim();
      }
      await ctx.api.move(ctx.project, taskId, body);
      ctx.onDone(action === "archive" ? t("web.moved_to_archived") : t("web.moved_to_trash"));
    });
  };

  const resultOptions = RESULTS.map((value) => ({
    value,
    label: t(`web.result_${value}`),
  }));

  const actionLabel = t(`web.detail_act_${action}`);

  return (
    <Sheet
      title={`${actionLabel}: ${title}`}
      onClose={onClose}
      onSubmit={submit}
      submitLabel={actionLabel}
      submitVariant={action === "trash" ? "danger" : "primary"}
      busy={busy}
      error={error}
    >
      {action === "archive" && <Banner tone="warning">{t("actions.archive_final_warning")}</Banner>}
      {action === "trash" && <Banner tone="warning">{t("web.trash_consequence")}</Banner>}
      {needsResult && (
        <SelectMenu
          label={t("actions.result")}
          value={result}
          options={resultOptions}
          autoFocusTarget
          onChange={(next) => {
            setResult(next);
            if (next !== "duplicate" && errors.duplicate_of) {
              setErrors((prev) => ({ ...prev, duplicate_of: undefined }));
            }
          }}
        />
      )}
      {duplicate && (
        <TextField
          label={t("actions.duplicate_of")}
          value={duplicateOf}
          error={errors.duplicate_of}
          inputRef={duplicateRef}
          required
          onChange={(next) => {
            setDuplicateOf(next);
            if (errors.duplicate_of && !isBlank(next)) {
              setErrors((prev) => ({ ...prev, duplicate_of: undefined }));
            }
          }}
        />
      )}
      <TextField
        label={t("actions.reason")}
        multiline
        rows={3}
        value={reason}
        error={errors.reason}
        textareaRef={reasonRef}
        required
        autoFocusTarget={!needsResult}
        onChange={(next) => {
          setReason(next);
          if (errors.reason && !isBlank(next)) {
            setErrors((prev) => ({ ...prev, reason: undefined }));
          }
        }}
      />
      <TextField
        label={t("actions.decision")}
        value={decision}
        hint={t("web.decision_hint")}
        error={errors.decision}
        inputRef={decisionRef}
        required
        onChange={(next) => {
          setDecision(next);
          if (errors.decision && !isBlank(next)) {
            setErrors((prev) => ({ ...prev, decision: undefined }));
          }
        }}
      />
    </Sheet>
  );
}

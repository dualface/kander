import { useState } from "react";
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

  const submit = () => {
    const found = validate();
    setErrors(found);
    if (Object.keys(found).length > 0) {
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
      const moved = await ctx.api.move(ctx.project, taskId, body);
      ctx.onDone(t("actions.moved", taskId, moved.state));
    });
  };

  const resultOptions = RESULTS.map((value) => ({
    value,
    label: t(`actions.${value}`),
  }));

  return (
    <Sheet
      title={`${t(`actions.${action}`)}: ${title}`}
      onClose={onClose}
      onSubmit={submit}
      submitLabel={t(`actions.${action}`)}
      submitVariant={action === "trash" ? "danger" : "primary"}
      busy={busy}
      error={error}
    >
      {action === "archive" && <Banner tone="warning">{t("actions.archive_final_warning")}</Banner>}
      {needsResult && (
        <SelectMenu
          label={t("actions.result")}
          value={result}
          options={resultOptions}
          autoFocusTarget
          onChange={setResult}
        />
      )}
      {duplicate && (
        <TextField
          label={t("actions.duplicate_of")}
          value={duplicateOf}
          error={errors.duplicate_of}
          required
          onChange={setDuplicateOf}
        />
      )}
      <TextField
        label={t("actions.reason")}
        multiline
        rows={3}
        value={reason}
        error={errors.reason}
        required
        autoFocusTarget={!needsResult}
        onChange={setReason}
      />
      <TextField
        label={t("actions.decision")}
        value={decision}
        error={errors.decision}
        required
        onChange={setDecision}
      />
    </Sheet>
  );
}

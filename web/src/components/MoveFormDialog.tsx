import { useState } from "react";
import { isBlank } from "../format";
import { useI18n } from "../i18n";
import type { MoveRequest } from "../types";
import type { ActionContext } from "./actionContext";
import { Dialog } from "./Dialog";
import { Field } from "./Field";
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

  return (
    <Dialog title={`${t(`actions.${action}`)}: ${title}`} onClose={onClose} onSubmit={submit} submitLabel={t(`actions.${action}`)} busy={busy} error={error}>
      {action === "archive" && (
        <p className="warning-note" role="note">
          {t("actions.archive_final_warning")}
        </p>
      )}
      {needsResult && (
        <Field label={t("actions.result")}>
          {(props) => (
            <select {...props} value={result} data-autofocus onChange={(event) => setResult(event.target.value)}>
              {RESULTS.map((value) => (
                <option key={value} value={value}>
                  {t(`actions.${value}`)}
                </option>
              ))}
            </select>
          )}
        </Field>
      )}
      {duplicate && (
        <Field label={t("actions.duplicate_of")} error={errors.duplicate_of}>
          {(props) => <input {...props} type="text" value={duplicateOf} required onChange={(event) => setDuplicateOf(event.target.value)} />}
        </Field>
      )}
      <Field label={t("actions.reason")} error={errors.reason}>
        {(props) => <textarea {...props} rows={3} value={reason} required data-autofocus={needsResult ? undefined : true} onChange={(event) => setReason(event.target.value)} />}
      </Field>
      <Field label={t("actions.decision")} error={errors.decision}>
        {(props) => <input {...props} type="text" value={decision} required onChange={(event) => setDecision(event.target.value)} />}
      </Field>
    </Dialog>
  );
}

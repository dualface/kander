import { useI18n } from "../i18n";
import { AlertDialog } from "../ui";
import type { ActionContext } from "./actionContext";
import { useSubmit } from "./useSubmit";

interface ConfirmMoveDialogProps {
  ctx: ActionContext;
  action: "pick" | "backlog";
  taskId: string;
  title: string;
  onClose: () => void;
}

export function ConfirmMoveDialog({ ctx, action, taskId, title, onClose }: ConfirmMoveDialogProps) {
  const { t } = useI18n();
  const { busy, error, run } = useSubmit(ctx.onChanged);
  const submit = () =>
    run(async () => {
      const revision = ctx.getRevision(taskId);
      if (revision === null) {
        throw new Error(t("web.task_unknown"));
      }
      const result = await ctx.api.move(ctx.project, taskId, { action, expected_revision: revision });
      ctx.onDone(t("actions.moved", taskId, result.state));
    });
  return (
    <AlertDialog
      title={t(`actions.${action}`)}
      description={t(action === "pick" ? "web.confirm_pick" : "web.confirm_backlog", title)}
      confirmLabel={t("web.confirm")}
      busy={busy}
      error={error}
      onClose={onClose}
      onConfirm={() => void submit()}
    />
  );
}

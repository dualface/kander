import { useI18n } from "../i18n";
import type { ActionContext } from "./actionContext";
import { Dialog } from "./Dialog";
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
    <Dialog title={t(`actions.${action}`)} onClose={onClose} onSubmit={() => void submit()} submitLabel={t("web.confirm")} busy={busy} error={error}>
      <p data-autofocus tabIndex={-1}>
        {t(action === "pick" ? "web.confirm_pick" : "web.confirm_backlog", title)}
      </p>
    </Dialog>
  );
}

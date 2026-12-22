import { useI18n } from "../i18n";
import { AlertDialog } from "../ui";
import type { ActionContext, DialogState } from "./actionContext";
import { ChatDialog } from "./ChatDialog";
import { MoveFormDialog } from "./MoveFormDialog";
import { StartDialog } from "./StartDialog";
import { useSubmit } from "./useSubmit";

interface ActionLayerProps {
  ctx: ActionContext;
  dialog: DialogState | null;
  onClose: () => void;
}

interface ActiveBacklogDialogProps {
  ctx: ActionContext;
  taskId: string;
  host?: string;
  onClose: () => void;
}

function ActiveBacklogDialog({ ctx, taskId, host, onClose }: ActiveBacklogDialogProps) {
  const { t } = useI18n();
  const { busy, error, run } = useSubmit(ctx.onChanged);
  const submit = () =>
    run(async () => {
      const revision = ctx.getRevision(taskId);
      if (revision === null) {
        throw new Error(t("web.task_unknown"));
      }
      const moved = await ctx.api.move(ctx.project, taskId, { action: "backlog", expected_revision: revision });
      ctx.onMoveSuccess(taskId, "backlog", moved.revision);
    });
  return (
    <AlertDialog
      title={t("web.confirm_backlog_active_title")}
      description={host ? t("web.confirm_backlog_active_host", host) : t("web.confirm_backlog_active")}
      confirmLabel={t("web.confirm_backlog_action")}
      cancelLabel={t("web.cancel")}
      busy={busy}
      error={error}
      onClose={onClose}
      onConfirm={() => void submit()}
    />
  );
}

export function ActionLayer({ ctx, dialog, onClose }: ActionLayerProps) {
  if (dialog === null) {
    return null;
  }
  switch (dialog.kind) {
    case "start":
      return <StartDialog ctx={ctx} taskId={dialog.taskId} title={dialog.title} state={dialog.state} onClose={onClose} />;
    case "confirm_backlog":
      return <ActiveBacklogDialog ctx={ctx} taskId={dialog.taskId} host={dialog.host} onClose={onClose} />;
    case "archive":
    case "trash":
      return <MoveFormDialog ctx={ctx} action={dialog.kind} taskId={dialog.taskId} title={dialog.title} state={dialog.state} onClose={onClose} />;
    case "chat":
      return <ChatDialog ctx={ctx} talkPrompt={dialog.talkPrompt} onClose={onClose} />;
  }
}

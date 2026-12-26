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

interface ConfirmBacklogDialogProps {
  ctx: ActionContext;
  taskId: string;
  activeFlow: boolean;
  host?: string;
  isRequest: boolean;
  onClose: () => void;
}

function ConfirmBacklogDialog({ ctx, taskId, activeFlow, host, isRequest, onClose }: ConfirmBacklogDialogProps) {
  const { t } = useI18n();
  const { busy, error, run } = useSubmit(ctx.onChanged);
  const submit = () =>
    run(async () => {
      const revision = ctx.getRevision(taskId);
      if (revision === null) {
        throw new Error(t("web.task_unknown"));
      }
      const moved = await ctx.api.move(ctx.project, taskId, { action: "backlog", expected_revision: revision });
      ctx.onMoveSuccess(taskId, "backlog", moved.revision, !isRequest);
    });
  const title = isRequest && !activeFlow ? t("web.confirm_backlog_request_title") : t("web.confirm_backlog_active_title");
  let description: string;
  if (activeFlow && isRequest) {
    description = host
      ? t("web.confirm_backlog_active_host_request", host)
      : t("web.confirm_backlog_active_request");
  } else if (isRequest) {
    description = t("web.confirm_backlog_request");
  } else {
    description = host ? t("web.confirm_backlog_active_host", host) : t("web.confirm_backlog_active");
  }
  return (
    <AlertDialog
      title={title}
      description={description}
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
      return (
        <ConfirmBacklogDialog
          ctx={ctx}
          taskId={dialog.taskId}
          activeFlow={dialog.activeFlow}
          host={dialog.host}
          isRequest={dialog.isRequest}
          onClose={onClose}
        />
      );
    case "archive":
    case "trash":
      return <MoveFormDialog ctx={ctx} action={dialog.kind} taskId={dialog.taskId} title={dialog.title} state={dialog.state} onClose={onClose} />;
    case "chat":
      return <ChatDialog ctx={ctx} talkPrompt={dialog.talkPrompt} onClose={onClose} />;
  }
}

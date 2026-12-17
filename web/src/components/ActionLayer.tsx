import type { ActionContext, DialogState } from "./actionContext";
import { ChatDialog } from "./ChatDialog";
import { ConfirmMoveDialog } from "./ConfirmMoveDialog";
import { MoveFormDialog } from "./MoveFormDialog";
import { StartDialog } from "./StartDialog";

interface ActionLayerProps {
  ctx: ActionContext;
  dialog: DialogState | null;
  onClose: () => void;
}

export function ActionLayer({ ctx, dialog, onClose }: ActionLayerProps) {
  if (dialog === null) {
    return null;
  }
  switch (dialog.kind) {
    case "start":
      return <StartDialog ctx={ctx} taskId={dialog.taskId} title={dialog.title} onClose={onClose} />;
    case "pick":
    case "backlog":
      return <ConfirmMoveDialog ctx={ctx} action={dialog.kind} taskId={dialog.taskId} title={dialog.title} onClose={onClose} />;
    case "archive":
    case "trash":
      return <MoveFormDialog ctx={ctx} action={dialog.kind} taskId={dialog.taskId} title={dialog.title} state={dialog.state} onClose={onClose} />;
    case "chat":
      return <ChatDialog ctx={ctx} draft={dialog.draft} onClose={onClose} />;
  }
}

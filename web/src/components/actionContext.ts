import type { ApiClient } from "../api";

export interface ActionContext {
  api: ApiClient;
  project: string;
  getRevision: (taskId: string) => number | null;
  onDone: (message: string) => void;
  onChanged: () => void;
  onMoveSuccess: (taskId: string, action: "pick" | "backlog", revision: number, allowUndo?: boolean) => void;
  getChatDraft: (project: string) => string;
  setChatDraft: (project: string, draft: string) => void;
  clearChatDraft: (project: string) => void;
}

export type DialogState =
  | { kind: "start"; taskId: string; title: string; state: string }
  | { kind: "confirm_backlog"; taskId: string; title: string; activeFlow: boolean; host?: string; isRequest: boolean }
  | { kind: "archive" | "trash"; taskId: string; title: string; state: string }
  | { kind: "chat"; talkPrompt?: string };

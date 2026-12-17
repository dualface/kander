import type { ApiClient } from "../api";

export interface ActionContext {
  api: ApiClient;
  project: string;
  getRevision: (taskId: string) => number | null;
  onDone: (message: string) => void;
  onChanged: () => void;
}

export type DialogState =
  | { kind: "start"; taskId: string; title: string }
  | { kind: "pick" | "backlog"; taskId: string; title: string }
  | { kind: "archive" | "trash"; taskId: string; title: string; state: string }
  | { kind: "chat"; draft: string };

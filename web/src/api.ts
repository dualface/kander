import type {
  BoardResponse,
  ChatPreview,
  ChatResult,
  DocumentResponse,
  FocusResult,
  HistoryResponse,
  Meta,
  MoveRequest,
  MoveResult,
  StartPreview,
  StartRequest,
  StartResult,
  TaskDetail,
} from "./types";

export class ApiError extends Error {
  readonly status: number;
  readonly code: string;

  constructor(status: number, code: string, message: string) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.code = code;
  }
}

export function isAbort(error: unknown): boolean {
  return typeof error === "object" && error !== null && (error as { name?: string }).name === "AbortError";
}

export function errorMessage(error: unknown): string {
  if (error instanceof Error && error.message) {
    return error.message;
  }
  return String(error);
}

function query(params: Record<string, string | number | boolean | undefined>): string {
  const search = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value !== undefined && value !== "") {
      search.set(key, String(value));
    }
  }
  const text = search.toString();
  return text === "" ? "" : `?${text}`;
}

export function documentPath(path: string): string {
  return path.split("/").map(encodeURIComponent).join("/");
}

export class ApiClient {
  csrf = "";
  onUnauthorized: () => void = () => undefined;

  async request<T>(method: "GET" | "POST", path: string, body?: unknown, signal?: AbortSignal): Promise<T> {
    const headers: Record<string, string> = { Accept: "application/json" };
    const init: RequestInit = { method, headers, credentials: "same-origin", signal };
    if (method !== "GET") {
      headers["Content-Type"] = "application/json";
      headers["X-Kander-CSRF"] = this.csrf;
      init.body = JSON.stringify(body ?? {});
    }
    let response: Response;
    try {
      response = await fetch(path, init);
    } catch (error) {
      if (isAbort(error)) {
        throw error;
      }
      throw new ApiError(0, "network", errorMessage(error));
    }
    const raw = await response.text();
    let payload: unknown = null;
    if (raw !== "") {
      try {
        payload = JSON.parse(raw);
      } catch {
        payload = null;
      }
    }
    if (!response.ok) {
      const failure = (payload as { error?: { code?: string; message?: string } } | null)?.error;
      if (response.status === 401) {
        this.onUnauthorized();
      }
      throw new ApiError(response.status, failure?.code ?? "http_error", failure?.message ?? `HTTP ${response.status}`);
    }
    return payload as T;
  }

  project(name: string): string {
    return `/api/projects/${encodeURIComponent(name)}`;
  }

  meta(lang?: string): Promise<Meta> {
    return this.request("GET", `/api/meta${query({ lang })}`);
  }

  board(project: string, includeArchived: boolean, q: string, signal?: AbortSignal): Promise<BoardResponse> {
    return this.request("GET", `${this.project(project)}/board${query({ include_archived: includeArchived, q })}`, undefined, signal);
  }

  task(project: string, id: string, lang: string, signal?: AbortSignal): Promise<TaskDetail> {
    return this.request("GET", `${this.project(project)}/tasks/${encodeURIComponent(id)}${query({ lang })}`, undefined, signal);
  }

  document(project: string, id: string, path: string, signal?: AbortSignal): Promise<DocumentResponse> {
    return this.request("GET", `${this.project(project)}/tasks/${encodeURIComponent(id)}/documents/${documentPath(path)}`, undefined, signal);
  }

  history(project: string, task: string, before: number | undefined, signal?: AbortSignal): Promise<HistoryResponse> {
    return this.request("GET", `${this.project(project)}/events/history${query({ task, limit: 50, before })}`, undefined, signal);
  }

  eventsUrl(project: string, cursor: string): string {
    return `${this.project(project)}/events${query({ cursor })}`;
  }

  startPreview(project: string, id: string, agent: string, launcher: string, signal?: AbortSignal): Promise<StartPreview> {
    return this.request("GET", `${this.project(project)}/tasks/${encodeURIComponent(id)}/start-preview${query({ agent, launcher })}`, undefined, signal);
  }

  start(project: string, id: string, body: StartRequest): Promise<StartResult> {
    return this.request("POST", `${this.project(project)}/tasks/${encodeURIComponent(id)}/start`, body);
  }

  move(project: string, id: string, body: MoveRequest): Promise<MoveResult> {
    return this.request("POST", `${this.project(project)}/tasks/${encodeURIComponent(id)}/move`, body);
  }

  focus(project: string, id: string): Promise<FocusResult> {
    return this.request("POST", `${this.project(project)}/tasks/${encodeURIComponent(id)}/focus`, {});
  }

  chatPreview(project: string, signal?: AbortSignal): Promise<ChatPreview> {
    return this.request("GET", `${this.project(project)}/chat/preview`, undefined, signal);
  }

  chatStart(project: string, message: string): Promise<ChatResult> {
    return this.request("POST", `${this.project(project)}/chat/start`, { message });
  }
}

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
  OverviewResponse,
  StartOptionsResponse,
  StartPreview,
  StartRequest,
  StartResult,
  TaskDetail,
} from "./types";
import type {
  AgentCheckResponse,
  AgentDeleteResponse,
  AgentDetailResponse,
  AgentPutResponse,
  AgentsListResponse,
  DoctorRunResponse,
  FlowResponse,
  FlowScale,
  HookDeleteResponse,
  HookDeliveriesResponse,
  HookDetailResponse,
  HookPutResponse,
  HookReloadResponse,
  HookRetryRequest,
  HookRetryResponse,
  HookScope,
  HookScopeFilter,
  HooksListResponse,
  HookTestResponse,
  OptionScope,
  OptionsCatalog,
  OptionsResetRequest,
  OptionsWriteRequest,
  OptionsWriteResponse,
  ValidationIssue,
} from "./typesSettings";
import type {
  IssueActionRequest,
  IssueActionResponse,
  IssueDetailResponse,
  IssueImportRequest,
  IssueImportResponse,
  IssueStateFilter,
  IssuesListResponse,
} from "./typesIssues";

export interface ApiErrorMeta {
  policyWritten?: boolean;
  policyRevision?: number;
  policyValues?: Record<string, string | boolean | number>;
}

export class ApiError extends Error {
  readonly status: number;
  readonly code: string;
  readonly details: ValidationIssue[];
  readonly policyWritten: boolean;
  readonly policyRevision?: number;
  readonly policyValues?: Record<string, string | boolean | number>;

  constructor(status: number, code: string, message: string, details: ValidationIssue[] = [], meta?: ApiErrorMeta) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.code = code;
    this.details = details;
    this.policyWritten = Boolean(meta?.policyWritten);
    this.policyRevision = meta?.policyRevision;
    this.policyValues = meta?.policyValues;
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

  async request<T>(method: "GET" | "POST" | "PUT" | "DELETE", path: string, body?: unknown, signal?: AbortSignal): Promise<T> {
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
      const failure = (
        payload as {
          error?: {
            code?: string;
            message?: string;
            errors?: ValidationIssue[];
            details?: ValidationIssue[];
            policy_written?: boolean;
            policy_revision?: number;
            policy_values?: Record<string, string | boolean | number>;
          };
        } | null
      )?.error;
      if (response.status === 401) {
        this.onUnauthorized();
      }
      const details = Array.isArray(failure?.errors) ? failure.errors : Array.isArray(failure?.details) ? failure.details : [];
      const meta: ApiErrorMeta | undefined = failure?.policy_written
        ? {
            policyWritten: true,
            policyRevision: typeof failure.policy_revision === "number" ? failure.policy_revision : undefined,
            policyValues: failure.policy_values && typeof failure.policy_values === "object" ? failure.policy_values : undefined,
          }
        : undefined;
      throw new ApiError(response.status, failure?.code ?? "http_error", failure?.message ?? `HTTP ${response.status}`, details, meta);
    }
    return payload as T;
  }

  project(name: string): string {
    return `/api/projects/${encodeURIComponent(name)}`;
  }

  meta(lang?: string): Promise<Meta> {
    return this.request("GET", `/api/meta${query({ lang })}`);
  }

  overview(signal?: AbortSignal): Promise<OverviewResponse> {
    return this.request("GET", "/api/overview", undefined, signal);
  }

  overviewEventsUrl(cursor: string): string {
    return `/api/overview/events${query({ cursor })}`;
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

  startOptions(project: string, signal?: AbortSignal): Promise<StartOptionsResponse> {
    return this.request("GET", `${this.project(project)}/start-options`, undefined, signal);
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

  options(scope: OptionScope, project?: string, signal?: AbortSignal): Promise<OptionsCatalog> {
    return this.request("GET", `/api/options${query({ scope, project: scope === "project" ? project : undefined })}`, undefined, signal);
  }

  saveOptions(body: OptionsWriteRequest): Promise<OptionsWriteResponse> {
    return this.request("PUT", "/api/options", body);
  }

  resetProjectOptions(body: OptionsResetRequest): Promise<OptionsWriteResponse> {
    return this.request("POST", "/api/options/reset-project", body);
  }

  workflowFlow(scope: OptionScope, scale?: FlowScale, signal?: AbortSignal): Promise<FlowResponse> {
    return this.request("GET", `/api/workflow/flow${query({ scope, scale })}`, undefined, signal);
  }

  doctorRun(): Promise<DoctorRunResponse> {
    return this.request("POST", "/api/doctor/run", {});
  }

  doctorStreamUrl(runId: string): string {
    return `/api/doctor/stream/${encodeURIComponent(runId)}`;
  }

  agents(signal?: AbortSignal): Promise<AgentsListResponse> {
    return this.request("GET", "/api/agents", undefined, signal);
  }

  agent(name: string, builtin = false, signal?: AbortSignal): Promise<AgentDetailResponse> {
    return this.request("GET", `/api/agents/${encodeURIComponent(name)}${query({ builtin: builtin ? true : undefined })}`, undefined, signal);
  }

  saveAgent(name: string, definition: Record<string, unknown>): Promise<AgentPutResponse> {
    return this.request("PUT", `/api/agents/${encodeURIComponent(name)}`, definition);
  }

  deleteAgent(name: string): Promise<AgentDeleteResponse> {
    return this.request("DELETE", `/api/agents/${encodeURIComponent(name)}`, {});
  }

  checkAgent(name: string, probeDiscovery = false): Promise<AgentCheckResponse> {
    return this.request("POST", `/api/agents/${encodeURIComponent(name)}/check${query({ probe_discovery: probeDiscovery ? true : undefined })}`, {});
  }

  hooks(scope: HookScopeFilter = "all", signal?: AbortSignal): Promise<HooksListResponse> {
    return this.request("GET", `/api/hooks${query({ scope })}`, undefined, signal);
  }

  hook(scope: HookScope, name: string, signal?: AbortSignal): Promise<HookDetailResponse> {
    return this.request("GET", `/api/hooks/${encodeURIComponent(scope)}/${encodeURIComponent(name)}`, undefined, signal);
  }

  saveHook(scope: HookScope, name: string, definition: Record<string, unknown>): Promise<HookPutResponse> {
    return this.request("PUT", `/api/hooks/${encodeURIComponent(scope)}/${encodeURIComponent(name)}`, { definition });
  }

  deleteHook(scope: HookScope, name: string): Promise<HookDeleteResponse> {
    return this.request("DELETE", `/api/hooks/${encodeURIComponent(scope)}/${encodeURIComponent(name)}`, {});
  }

  testHook(scope: HookScope, name: string, event?: Record<string, unknown>): Promise<HookTestResponse> {
    return this.request("POST", `/api/hooks/${encodeURIComponent(scope)}/${encodeURIComponent(name)}/test`, event ? { event } : {});
  }

  hookDeliveries(params: { scope?: HookScopeFilter; hook?: string; status?: string; limit?: number } = {}, signal?: AbortSignal): Promise<HookDeliveriesResponse> {
    return this.request("GET", `/api/hooks/deliveries${query(params)}`, undefined, signal);
  }

  retryHooks(body: HookRetryRequest): Promise<HookRetryResponse> {
    return this.request("POST", "/api/hooks/retry", body);
  }

  reloadHooks(scope: HookScope): Promise<HookReloadResponse> {
    return this.request("POST", "/api/hooks/reload", { scope });
  }

  issues(
    project: string,
    params: { state?: IssueStateFilter; labels?: string[]; q?: string; limit?: number } = {},
    signal?: AbortSignal,
  ): Promise<IssuesListResponse> {
    const search = new URLSearchParams();
    if (params.state) {
      search.set("state", params.state);
    }
    if (params.labels) {
      for (const label of params.labels) {
        const trimmed = label.trim();
        if (trimmed !== "") {
          search.append("label", trimmed);
        }
      }
    }
    if (params.q && params.q.trim() !== "") {
      search.set("q", params.q.trim());
    }
    if (params.limit !== undefined) {
      search.set("limit", String(params.limit));
    }
    const qs = search.toString();
    return this.request("GET", `${this.project(project)}/issues${qs === "" ? "" : `?${qs}`}`, undefined, signal);
  }

  issue(project: string, number: number, signal?: AbortSignal): Promise<IssueDetailResponse> {
    return this.request("GET", `${this.project(project)}/issues/${number}`, undefined, signal);
  }

  importIssue(project: string, number: number, body: IssueImportRequest): Promise<IssueImportResponse> {
    return this.request("POST", `${this.project(project)}/issues/${number}/import`, body);
  }

  takeoverIssue(project: string, number: number, body: IssueActionRequest): Promise<IssueActionResponse> {
    return this.request("POST", `${this.project(project)}/issues/${number}/takeover`, body);
  }

  refineIssue(project: string, number: number, body: IssueActionRequest): Promise<IssueActionResponse> {
    return this.request("POST", `${this.project(project)}/issues/${number}/refine`, body);
  }

  resultIssue(project: string, number: number, body: IssueActionRequest): Promise<IssueActionResponse> {
    return this.request("POST", `${this.project(project)}/issues/${number}/result`, body);
  }
}

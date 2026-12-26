import { vi } from "vitest";
import { ACTIVE_CARDS, ARCHIVED_CARDS, CSRF, makeBoard, makeDetail, makeMeta, PROJECT } from "./fixtures";
import type { Card } from "../types";

export interface Call {
  method: string;
  path: string;
  search: URLSearchParams;
  body: Record<string, unknown> | null;
  headers: Record<string, string>;
  signal?: AbortSignal | null;
}

export interface Reply {
  status?: number;
  body: unknown;
}

export type Handler = Reply | ((call: Call) => Reply | Promise<Reply>);

interface Route {
  method: string;
  pattern: string | RegExp;
  handler: Handler;
}

export class MockServer {
  calls: Call[] = [];
  private routes: Route[] = [];

  on(method: string, pattern: string | RegExp, handler: Handler): this {
    this.routes.push({ method, pattern, handler });
    return this;
  }

  callsTo(method: string, pattern: string | RegExp): Call[] {
    return this.calls.filter((call) => call.method === method && matches(pattern, call.path));
  }

  install(): void {
    vi.stubGlobal("fetch", async (input: string, init?: RequestInit) => {
      const url = new URL(input, "http://localhost");
      const headers = (init?.headers ?? {}) as Record<string, string>;
      const call: Call = {
        method: init?.method ?? "GET",
        path: url.pathname,
        search: url.searchParams,
        body: typeof init?.body === "string" ? (JSON.parse(init.body) as Record<string, unknown>) : null,
        headers,
        signal: init?.signal ?? null,
      };
      this.calls.push(call);
      for (let index = this.routes.length - 1; index >= 0; index -= 1) {
        const route = this.routes[index];
        if (route.method === call.method && matches(route.pattern, call.path)) {
          const reply = typeof route.handler === "function" ? await route.handler(call) : route.handler;
          return new Response(JSON.stringify(reply.body), { status: reply.status ?? 200, headers: { "Content-Type": "application/json" } });
        }
      }
      return new Response(JSON.stringify({ error: { code: "not_found", message: `no mock for ${call.method} ${call.path}` } }), { status: 404 });
    });
  }
}

function matches(pattern: string | RegExp, path: string): boolean {
  return typeof pattern === "string" ? pattern === path : pattern.test(path);
}

export function failure(status: number, code: string, message: string): Reply {
  return { status, body: { error: { code, message } } };
}

const BASE = `/api/projects/${PROJECT}`;

export function defaultServer(cards: Card[] = ACTIVE_CARDS, archived: Card[] = ARCHIVED_CARDS): MockServer {
  const server = new MockServer();
  server.on("GET", "/api/meta", (call) => ({ body: makeMeta(call.search.get("lang") ?? "en") }));
  server.on("GET", `${BASE}/board`, (call) => {
    const includeArchived = call.search.get("include_archived") === "true";
    const query = (call.search.get("q") ?? "").toLowerCase();
    const pool = includeArchived ? [...cards, ...archived] : cards;
    const tasks = pool.filter((card) => card.title.toLowerCase().includes(query));
    return { body: makeBoard(tasks, { include_archived: includeArchived, query }) };
  });
  server.on("GET", new RegExp(`^${BASE}/tasks/[^/]+$`), (call) => {
    const id = decodeURIComponent(call.path.split("/").pop() ?? "");
    const card = [...cards, ...archived].find((item) => item.task_id === id);
    return card ? { body: makeDetail(card) } : failure(404, "not_found", "task not found");
  });
  server.on("GET", new RegExp(`^${BASE}/tasks/[^/]+/documents/`), (call) => {
    const path = decodeURIComponent(call.path.split("/documents/")[1]);
    if (path.endsWith(".json")) {
      return { body: { path, text: '{"number":42}', html: "", sha256: "x", revision: 3 } };
    }
    return { body: { path, text: `# ${path}`, html: `<h1>Document ${path}</h1>`, sha256: "x", revision: 3 } };
  });
  server.on("GET", `${BASE}/events/history`, {
    body: { epoch: "e1", pruned_through_seq: 0, head_seq: 3, has_more: false, events: [{ seq: 3, type: "task.moved", task_id: "x", state: "todo", revision: 4, at: "2026-12-15T10:00:00Z", actor: "dualface" }] },
  });
  server.on("GET", `${BASE}/start-options`, {
    body: {
      agents: [
        { value: "agy", label: "agy" },
        { value: "codex", label: "codex" },
      ],
      launchers: [
        { value: "auto", label: "Auto" },
        { value: "tmux", label: "tmux" },
      ],
    },
  });
  server.on("GET", new RegExp(`^${BASE}/tasks/[^/]+/start-preview$`), { body: { task_id: "x", state: "backlog", size: "M", tier: "standard", agent: "agy", launcher: "tmux", container_supported: true, startable: true, warnings: [] } });
  server.on("GET", `${BASE}/chat/preview`, { body: { agent: "agy", launcher: "tmux", container_supported: true } });
  return server;
}

type Listener = (event: { data?: string }) => void;

export class FakeEventSource {
  static instances: FakeEventSource[] = [];
  url: string;
  closed = false;
  private listeners = new Map<string, Listener[]>();

  constructor(url: string) {
    this.url = url;
    FakeEventSource.instances.push(this);
  }

  static reset(): void {
    FakeEventSource.instances = [];
  }

  static latest(): FakeEventSource {
    return FakeEventSource.instances[FakeEventSource.instances.length - 1];
  }

  addEventListener(type: string, listener: Listener): void {
    this.listeners.set(type, [...(this.listeners.get(type) ?? []), listener]);
  }

  close(): void {
    this.closed = true;
  }

  emit(type: string, data?: unknown): void {
    if (this.closed) {
      return;
    }
    for (const listener of this.listeners.get(type) ?? []) {
      listener({ data: data === undefined ? undefined : JSON.stringify(data) });
    }
  }
}

export function installEventSource(): void {
  FakeEventSource.reset();
  vi.stubGlobal("EventSource", FakeEventSource);
}

export const CSRF_HEADER = { "X-Kander-CSRF": CSRF, "Content-Type": "application/json" };

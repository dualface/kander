import { screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import type { HookDeliveriesResponse, HookDetailResponse, HooksListResponse } from "../typesM2";
import { CSRF_HEADER, defaultServer } from "../test/mocks";
import { renderApp } from "../test/render";

const HOOKS_LIST: HooksListResponse = {
  hooks: [
    {
      scope: "worker",
      name: "local-exec",
      file: "local-exec.json",
      display_name: "Local Exec",
      mode: "exec",
      enabled: true,
      active: true,
      events: ["task.moved"],
      projects: ["kander"],
      counts: { pending: 0, running: 0, retry_wait: 0, succeeded: 5, dead: 1 },
      last_seq: 10,
      lag: 0,
      reset_count: 0,
    },
  ],
  server_scope_available: false,
  server_scope: { available: false, reason: "remote_server", online: false },
  worker_service: { checked: true, installed: false },
  hints: [{ code: "worker_service_not_installed", message: "install worker service" }],
  warnings: [],
};

const HOOK_DETAIL: HookDetailResponse = {
  ...HOOKS_LIST.hooks[0],
  valid: true,
  definition: {
    schema_version: 1,
    name: "local-exec",
    mode: "exec",
    enabled: true,
    match: { events: ["task.moved"] },
    exec: { command: "./run.sh", env: { SECRET_TOKEN: "<redacted>" } },
  },
  env_references: { "exec.env.SECRET_TOKEN": ["MY_SECRET"] },
  warnings: [],
};

const DELIVERIES: HookDeliveriesResponse = {
  deliveries: [
    {
      scope: "worker",
      id: 15,
      server_key: "http://127.0.0.1:7979",
      hook_name: "local-exec",
      event_id: "e1:10",
      seq: 10,
      event_type: "task.moved",
      project_id: "p-1",
      status: "dead",
      dead: true,
      attempts: 1,
      max_attempts: 1,
      last_status_code: 1,
      last_error: "exit status 1",
      created_at: "2026-12-16T10:00:00Z",
      updated_at: "2026-12-16T10:00:02Z",
    },
  ],
  server_scope_available: false,
  warnings: [],
};

describe("hooks view", () => {
  it("shows server_scope_available=false notice, worker hint, redacted fields, and dry-run preview", async () => {
    const server = defaultServer();
    server.on("GET", "/api/hooks", { body: HOOKS_LIST });
    server.on("GET", "/api/hooks/worker/local-exec", { body: HOOK_DETAIL });
    server.on("POST", "/api/hooks/worker/local-exec/test", {
      body: {
        dry_run: true,
        scope: "worker",
        hook: "local-exec",
        mode: "exec",
        matched: true,
        reason: "",
        event: { event_id: "test:0", type: "task.moved" },
        exec: {
          command: "/home/u/.local/share/kander/hooks/run.sh",
          args: ["--task", "20261215-sample-task"],
          custom_env: { SECRET_TOKEN: "<redacted>" },
          injected_env: { KANDER_EVENT_TYPE: "task.moved" },
        },
        problems: [],
      },
    });

    await renderApp(server, "#/hooks", false);
    expect(await screen.findByRole("heading", { name: "Hooks" })).toBeInTheDocument();
    expect(await screen.findByText(/Server hook scope is unavailable \(remote_server\)/)).toBeInTheDocument();
    expect(screen.getByText(/kander service install worker/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Server" })).toBeDisabled();
    expect(screen.getByRole("button", { name: "Reload server hooks" })).toBeDisabled();

    expect(await screen.findByText(/Masked <redacted> fields are preserved/)).toBeInTheDocument();
    expect(screen.getByText("${MY_SECRET}")).toBeInTheDocument();

    await userEvent.click(screen.getByRole("button", { name: "Run dry-run test" }));
    expect(await screen.findByText("DRY-RUN ONLY")).toBeInTheDocument();
    expect(screen.getByText("Matched")).toBeInTheDocument();
    expect(screen.getByText(/\/home\/u\/\.local\/share\/kander\/hooks\/run\.sh/)).toBeInTheDocument();
    expect(server.callsTo("POST", "/api/hooks/worker/local-exec/test")[0].headers).toMatchObject(CSRF_HEADER);
  });

  it("loads deliveries, retries single item and DLQ, and reloads worker hooks", async () => {
    const server = defaultServer();
    server.on("GET", "/api/hooks", { body: HOOKS_LIST });
    server.on("GET", "/api/hooks/worker/local-exec", { body: HOOK_DETAIL });
    server.on("GET", "/api/hooks/deliveries", { body: DELIVERIES });
    server.on("POST", "/api/hooks/retry", { body: { scope: "worker", online: false, requeued: 1, delivery_ids: [15] } });
    server.on("POST", "/api/hooks/reload", { body: { scope: "worker", online: false, loaded: 1, failed: 0, hooks: [], warnings: [] } });

    await renderApp(server, "#/hooks", false);
    await screen.findByRole("heading", { name: "Hooks" });
    await screen.findByRole("button", { name: /Local Exec/ });

    await userEvent.click(screen.getByRole("button", { name: "Validate worker hooks" }));
    await screen.findByText("Reloaded Worker hooks: 1 loaded, 0 failed.");
    expect(server.callsTo("POST", "/api/hooks/reload")[0].body).toEqual({ scope: "worker" });

    await userEvent.click(screen.getByRole("tab", { name: "Deliveries & DLQ" }));
    expect(await screen.findByText("exit status 1")).toBeInTheDocument();

    await userEvent.click(screen.getByRole("button", { name: "Retry" }));
    await screen.findByText("Requeued 1 delivery item(s).");
    const retryCall = server.callsTo("POST", "/api/hooks/retry")[0];
    expect(retryCall.headers).toMatchObject(CSRF_HEADER);
    expect(retryCall.body).toEqual({ scope: "worker", delivery_id: 15 });
  });
});

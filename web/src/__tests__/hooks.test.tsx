import { act, fireEvent, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import type { HookDeliveriesResponse, HookDetailResponse, HooksListResponse } from "../typesSettings";
import { CSRF_HEADER, defaultServer } from "../test/mocks";
import { renderApp } from "../test/render";
import { setViewportWidth } from "../test/viewport";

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
    {
      scope: "worker",
      name: "minimal-hook",
      file: "minimal-hook.json",
      display_name: "Minimal Hook",
      mode: "exec",
      enabled: false,
      active: false,
      events: [],
      projects: [],
      counts: { pending: 0, running: 0, retry_wait: 0, succeeded: 0, dead: 0 },
      last_seq: 0,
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
    exec: { command: ["./run.sh"], env: { SECRET_TOKEN: "<redacted>" } },
  },
  env_references: { "exec.env.SECRET_TOKEN": ["MY_SECRET"] },
  warnings: [],
};

const MINIMAL_HOOK_DETAIL: HookDetailResponse = {
  ...HOOKS_LIST.hooks[1],
  valid: true,
  definition: {
    schema_version: 1,
    name: "minimal-hook",
    mode: "exec",
  },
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
    {
      scope: "worker",
      id: 16,
      server_key: "http://127.0.0.1:7979",
      hook_name: "local-exec",
      event_id: "e1:11",
      seq: 11,
      event_type: "task.created",
      project_id: "p-1",
      status: "succeeded",
      dead: false,
      attempts: 1,
      max_attempts: 3,
      last_status_code: 200,
      last_error: "",
      created_at: "2026-12-16T10:05:00Z",
      updated_at: "2026-12-16T10:05:02Z",
    },
  ],
  server_scope_available: false,
  warnings: [],
};

describe("hooks view", () => {
  it("shows list metadata, summary with omitted missing fields, redacted fields, env variable names only, and dry-run preview", async () => {
    const server = defaultServer();
    server.on("GET", "/api/hooks", { body: HOOKS_LIST });
    server.on("GET", "/api/hooks/worker/local-exec", { body: HOOK_DETAIL });
    server.on("GET", "/api/hooks/worker/minimal-hook", { body: MINIMAL_HOOK_DETAIL });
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

    const listPane = screen.getByRole("complementary", { name: "Hook subscriptions" });
    expect(within(listPane).getByText("Enabled")).toBeInTheDocument();
    expect(within(listPane).getByText("Disabled")).toBeInTheDocument();

    const summary = await screen.findByRole("region", { name: "Summary" });
    expect(within(summary).getByText("task.moved")).toBeInTheDocument();
    expect(within(summary).getByText("${MY_SECRET}")).toBeInTheDocument();
    expect(within(summary).getByText("Enabled")).toBeInTheDocument();

    expect(await screen.findByText(/Masked <redacted> fields are preserved/)).toBeInTheDocument();

    await userEvent.click(screen.getByRole("button", { name: "Run dry-run test" }));
    expect(await screen.findByText("DRY-RUN ONLY")).toBeInTheDocument();
    expect(screen.getByText("Matched")).toBeInTheDocument();
    expect(screen.getByText(/\/home\/u\/\.local\/share\/kander\/hooks\/run\.sh/)).toBeInTheDocument();
    expect(server.callsTo("POST", "/api/hooks/worker/local-exec/test")[0].headers).toMatchObject(CSRF_HEADER);

    await userEvent.click(screen.getByRole("button", { name: /Minimal Hook/ }));
    const minSummary = await screen.findByRole("region", { name: "Summary" });
    expect(within(minSummary).getByText("minimal-hook")).toBeInTheDocument();
    expect(within(minSummary).queryByText("Matching events")).not.toBeInTheDocument();
    expect(within(minSummary).queryByText("Referenced environment variables")).not.toBeInTheDocument();
    expect(within(minSummary).queryByText("Status")).not.toBeInTheDocument();
  });

  it("rejects new hook definitions containing <redacted> and guards unsaved JSON changes on item and page leave", async () => {
    const server = defaultServer();
    server.on("GET", "/api/hooks", { body: HOOKS_LIST });
    server.on("GET", "/api/hooks/worker/local-exec", { body: HOOK_DETAIL });
    server.on("GET", "/api/hooks/worker/minimal-hook", { body: MINIMAL_HOOK_DETAIL });
    server.on("GET", "/api/hooks/deliveries", { body: DELIVERIES });

    await renderApp(server, "#/settings/hooks", false);
    const editor = await screen.findByLabelText("Hook Schema v1 JSON");
    fireEvent.change(editor, { target: { value: '{"schema_version":1,"name":"local-exec","edited":true}' } });

    await userEvent.click(screen.getByRole("button", { name: /Minimal Hook/ }));
    const itemDialog = await screen.findByRole("alertdialog", { name: "Unsaved JSON changes" });
    await userEvent.click(within(itemDialog).getByRole("button", { name: "Keep editing" }));
    expect(screen.getByLabelText("Hook Schema v1 JSON")).toHaveValue('{"schema_version":1,"name":"local-exec","edited":true}');

    await userEvent.click(screen.getByRole("button", { name: "New hook" }));
    const newDialog = await screen.findByRole("alertdialog", { name: "Unsaved JSON changes" });
    await userEvent.click(within(newDialog).getByRole("button", { name: "Discard changes" }));

    await userEvent.type(await screen.findByLabelText("Hook name"), "bad-new");
    fireEvent.change(screen.getByLabelText("Hook Schema v1 JSON"), {
      target: { value: '{"schema_version":1,"name":"bad-new","exec":{"env":{"TOKEN":"<redacted>"}}}' },
    });
    await userEvent.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByRole("alert")).toHaveTextContent(/cannot contain literal <redacted>/i);
    expect(server.callsTo("PUT", /\/api\/hooks\//)).toHaveLength(0);

    const nav = screen.getByRole("navigation", { name: "Settings sections" });
    await userEvent.click(within(nav).getByRole("button", { name: "Diagnostics" }));
    const leaveDialog = await screen.findByRole("alertdialog", { name: "Unsaved JSON changes" });
    await userEvent.click(within(leaveDialog).getByRole("button", { name: "Discard changes" }));
    expect(await screen.findByRole("heading", { name: "Diagnostics" })).toBeInTheDocument();
  });

  it("loads deliveries with readable statuses, filters by status, retries single item and DLQ, and reloads worker hooks", async () => {
    const server = defaultServer();
    server.on("GET", "/api/hooks", { body: HOOKS_LIST });
    server.on("GET", "/api/hooks/worker/local-exec", { body: HOOK_DETAIL });
    server.on("GET", "/api/hooks/deliveries", (call) => {
      const filterStatus = call.search.get("status");
      const filtered = filterStatus ? DELIVERIES.deliveries.filter((d) => d.status === filterStatus) : DELIVERIES.deliveries;
      return { body: { ...DELIVERIES, deliveries: filtered } };
    });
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
    expect(screen.getByText("Dead letter")).toBeInTheDocument();
    expect(screen.getByText("Succeeded")).toBeInTheDocument();

    const statusCombo = screen.getByRole("combobox", { name: "Status" });
    await userEvent.click(statusCombo);
    await userEvent.click(within(screen.getByRole("listbox", { name: "Status" })).getByRole("option", { name: "Dead letter" }));
    expect(server.callsTo("GET", "/api/hooks/deliveries").at(-1)?.search.get("status")).toBe("dead");

    await userEvent.click(screen.getByRole("button", { name: "Retry" }));
    await screen.findByText("Requeued 1 delivery item(s).");
    const retryCall = server.callsTo("POST", "/api/hooks/retry")[0];
    expect(retryCall.headers).toMatchObject(CSRF_HEADER);
    expect(retryCall.body).toEqual({ scope: "worker", delivery_id: 15 });
  });

  it("shows list first and detail with Back on narrow viewports", async () => {
    setViewportWidth(390);
    const server = defaultServer();
    server.on("GET", "/api/hooks", { body: HOOKS_LIST });
    server.on("GET", "/api/hooks/worker/local-exec", { body: HOOK_DETAIL });

    await renderApp(server, "#/settings/hooks", false);
    expect(await screen.findByRole("complementary", { name: "Hook subscriptions" })).toBeInTheDocument();
    expect(screen.queryByLabelText("Hook Schema v1 JSON")).not.toBeInTheDocument();

    await userEvent.click(screen.getByRole("button", { name: /Local Exec/ }));
    expect(await screen.findByLabelText("Hook Schema v1 JSON")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Back to hooks" }));
    expect(await screen.findByRole("complementary", { name: "Hook subscriptions" })).toBeInTheDocument();
  });

  it("guards unsaved JSON edits when changing create-form scope and preserves drafts when shrinking from 900px to 390px", async () => {
    setViewportWidth(900);
    const server = defaultServer();
    server.on("GET", "/api/hooks", {
      body: {
        ...HOOKS_LIST,
        server_scope_available: true,
        server_scope: { available: true, online: true },
        hints: [],
      },
    });
    server.on("GET", "/api/hooks/worker/local-exec", { body: HOOK_DETAIL });

    await renderApp(server, "#/settings/hooks", false);
    const initialEditor = await screen.findByLabelText("Hook Schema v1 JSON");
    const autoDraft = '{"schema_version":1,"name":"local-exec","draft":"resize-safe"}';
    fireEvent.change(initialEditor, { target: { value: autoDraft } });

    act(() => {
      setViewportWidth(390);
    });
    expect(screen.getByLabelText("Hook Schema v1 JSON")).toHaveValue(autoDraft);
    expect(screen.getByRole("button", { name: "Back to hooks" })).toBeInTheDocument();

    act(() => {
      setViewportWidth(1440);
    });
    await userEvent.click(screen.getByRole("button", { name: "New hook" }));
    const leaveDialog = await screen.findByRole("alertdialog", { name: "Unsaved JSON changes" });
    await userEvent.click(within(leaveDialog).getByRole("button", { name: "Discard changes" }));

    const createEditor = await screen.findByLabelText("Hook Schema v1 JSON");
    const workerDraft = (createEditor as HTMLTextAreaElement).value.replace("Local Exec Hook", "Draft");
    fireEvent.change(createEditor, { target: { value: workerDraft } });

    const scopeCombo = screen.getByRole("combobox", { name: "Hook scope" });
    await userEvent.click(scopeCombo);
    await userEvent.click(within(screen.getByRole("listbox", { name: "Hook scope" })).getByRole("option", { name: "Server" }));
    const keepDialog = await screen.findByRole("alertdialog", { name: "Unsaved JSON changes" });
    await userEvent.click(within(keepDialog).getByRole("button", { name: "Keep editing" }));
    expect(scopeCombo).toHaveTextContent("Worker");
    expect(screen.getByLabelText("Hook Schema v1 JSON")).toHaveValue(workerDraft);

    await userEvent.click(scopeCombo);
    await userEvent.click(within(screen.getByRole("listbox", { name: "Hook scope" })).getByRole("option", { name: "Server" }));
    const discardDialog = await screen.findByRole("alertdialog", { name: "Unsaved JSON changes" });
    await userEvent.click(within(discardDialog).getByRole("button", { name: "Discard changes" }));
    expect(scopeCombo).toHaveTextContent("Server");
    expect((screen.getByLabelText("Hook Schema v1 JSON") as HTMLTextAreaElement).value).toContain('"mode": "webhook"');
  });

  it("preserves create-form draft when reloading worker or server hooks with a non-empty list", async () => {
    setViewportWidth(1440);
    const server = defaultServer();
    server.on("GET", "/api/hooks", {
      body: {
        ...HOOKS_LIST,
        server_scope_available: true,
        server_scope: { available: true, online: true },
        hints: [],
      },
    });
    server.on("GET", "/api/hooks/worker/local-exec", { body: HOOK_DETAIL });
    server.on("POST", "/api/hooks/reload", (call) => ({
      body: { scope: call.body?.scope ?? "worker", online: true, loaded: 2, failed: 0, hooks: [], warnings: [] },
    }));

    await renderApp(server, "#/settings/hooks", false);
    await screen.findByLabelText("Hook Schema v1 JSON");

    await userEvent.click(screen.getByRole("button", { name: "New hook" }));
    const nameInput1 = await screen.findByLabelText("Hook name");
    await userEvent.type(nameInput1, "draft-hook");
    const jsonInput1 = screen.getByLabelText("Hook Schema v1 JSON") as HTMLTextAreaElement;
    const edited1 = jsonInput1.value.replace("Local Exec Hook", "Draft");
    fireEvent.change(jsonInput1, { target: { value: edited1 } });

    await userEvent.click(screen.getByRole("button", { name: "Validate worker hooks" }));
    await screen.findByText("Reloaded Worker hooks: 2 loaded, 0 failed.");
    expect(screen.getByLabelText("Hook name")).toHaveValue("draft-hook");
    expect(screen.getByLabelText("Hook Schema v1 JSON")).toHaveValue(edited1);

    await userEvent.click(screen.getByRole("button", { name: "Reload server hooks" }));
    await screen.findByText("Reloaded Server hooks: 2 loaded, 0 failed.");
    expect(screen.getByLabelText("Hook name")).toHaveValue("draft-hook");
    expect(screen.getByLabelText("Hook Schema v1 JSON")).toHaveValue(edited1);
  });
});

import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { ACTIVE_CARDS, ALPHA, BETA, DELTA, EPSILON, makeBoard, makeCard, makeMeta, PROJECT } from "../test/fixtures";
import { defaultServer, FakeEventSource } from "../test/mocks";
import { renderApp } from "../test/render";
import { setViewportWidth } from "../test/viewport";
import type { OptionsCatalog } from "../typesSettings";

const FULL_CATALOG: OptionsCatalog = {
  scope: "project",
  project: PROJECT,
  policy_backed: false,
  policy_revision: 0,
  policy: { bound: false, backed: false, revision: 0 },
  files: { global: "/g", project: "/p", project_exists: true },
  sections: [
    {
      id: "interface",
      has_overrides: false,
      fields: [
        {
          id: "language",
          section: "interface",
          type: "enum",
          value: "en",
          choices: [
            { value: "en", label: "English" },
            { value: "cn", label: "中文" },
          ],
          source: "inherited",
          policy_backed: false,
          overridden: false,
        },
      ],
    },
    {
      id: "execution",
      has_overrides: false,
      fields: [
        {
          id: "extended_launch_timeouts",
          section: "execution",
          type: "bool",
          value: false,
          source: "inherited",
          policy_backed: false,
          overridden: false,
        },
      ],
    },
    {
      id: "review",
      has_overrides: false,
      fields: [
        {
          id: "review.mode.large",
          section: "review",
          type: "enum",
          value: "combined",
          choices: [{ value: "combined", label: "Combined" }],
          source: "inherited",
          policy_backed: false,
          overridden: false,
        },
      ],
    },
    {
      id: "review_stages",
      has_overrides: false,
      fields: [
        {
          id: "review_stages.large.PMQA",
          section: "review_stages",
          type: "enum",
          value: "auto",
          choices: [{ value: "auto", label: "Auto" }],
          source: "inherited",
          policy_backed: false,
          overridden: false,
        },
      ],
    },
    {
      id: "workflow",
      has_overrides: false,
      fields: [
        {
          id: "git.branch_mode",
          section: "workflow",
          type: "enum",
          value: "main-only",
          choices: [{ value: "main-only", label: "main-only" }],
          source: "inherited",
          policy_backed: false,
          overridden: false,
        },
      ],
    },
  ],
  warnings: [],
  ignored: [],
};

function shellServer(language = "en") {
  const queuedCard = makeCard({
    ...BETA,
    flow: { role: "standalone", status: "active", start: { state: "waiting", attempt: 1, reason: "awaiting_completion" }, action: "kander start status" },
  });
  const server = defaultServer([ALPHA, queuedCard, DELTA, EPSILON]);
  server.on("GET", "/api/meta", (call) => ({
    body: makeMeta(call.search.get("lang") ?? language, {
      projects: [
        { id: "p-1", name: PROJECT, is_local_cwd: true },
        { id: "p-2", name: "readonly-proj", is_local_cwd: false },
      ],
    }),
  }));
  server.on("GET", `/api/projects/${PROJECT}/board`, (call) => ({
    body: makeBoard(
      call.search.get("include_archived") === "true" ? [ALPHA, queuedCard, DELTA, EPSILON] : [ALPHA, queuedCard, DELTA, EPSILON],
      { include_archived: call.search.get("include_archived") === "true" },
    ),
  }));
  server.on("GET", "/api/options", { body: FULL_CATALOG });
  server.on("GET", "/api/workflow/flow", { body: { charts: [] } });
  server.on("GET", "/api/agents", { body: { user_dir: "/u", agents: [], invalid: [] } });
  server.on("GET", "/api/hooks", {
    body: {
      hooks: [],
      server_scope_available: false,
      server_scope: { available: false, reason: "remote", online: false },
      hints: [],
      warnings: [],
    },
  });
  return server;
}

describe("application shell and responsive tiers", () => {
  it("renders permanent sidebar on wide screens with all Spec 4 items and board summary counts", async () => {
    const server = shellServer();
    await renderApp(server);

    const sidebar = screen.getByRole("complementary", { name: "Sidebar" });
    expect(within(sidebar).getByText("Kander")).toBeInTheDocument();
    expect(within(sidebar).getByRole("button", { name: "New chat" })).toBeInTheDocument();
    expect(within(sidebar).getByRole("button", { name: "Board" })).toHaveAttribute("aria-current", "page");
    expect(within(sidebar).getByRole("button", { name: "Issues" })).toBeInTheDocument();
    expect(within(sidebar).getByRole("list", { name: "Projects" })).toBeInTheDocument();
    expect(within(sidebar).getByRole("button", { name: "Shortcuts" })).toBeInTheDocument();
    expect(within(sidebar).getByRole("button", { name: "Settings" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Show sidebar" })).not.toBeInTheDocument();

    expect(screen.getByRole("heading", { level: 1, name: PROJECT })).toBeInTheDocument();
    expect(screen.getByText("2 in progress · 1 queued")).toBeInTheDocument();
    expect(screen.getByRole("searchbox", { name: "Search tasks" })).toBeInTheDocument();

    const beforeRefresh = server.callsTo("GET", `/api/projects/${PROJECT}/board`).length;
    await userEvent.click(screen.getByRole("button", { name: "More actions" }));
    await userEvent.click(within(screen.getByRole("menu", { name: "More actions" })).getByRole("menuitem", { name: "Refresh" }));
    await waitFor(() => expect(server.callsTo("GET", `/api/projects/${PROJECT}/board`).length).toBeGreaterThan(beforeRefresh));
  });

  it("displays Chinese reconnecting and live connection summary states", async () => {
    const server = shellServer("cn");
    await renderApp(server, "", false);
    await screen.findByRole("group", { name: "看板" });

    expect(screen.getByText("2 个进行中 · 1 个排队")).toBeInTheDocument();
    const stream = FakeEventSource.latest();
    act(() => stream.emit("open"));
    expect(screen.getByRole("status", { name: "实时更新" })).toHaveTextContent("实时");

    act(() => stream.emit("stream_error", { code: "unreachable", message: "down" }));
    const reconnecting = screen.getByRole("status", { name: "实时更新" });
    expect(reconnecting).toHaveTextContent("正在重连");
    expect(reconnecting).toHaveClass("page-header-conn-reconnecting");

    act(() => stream.emit("events", { cursor: "c2", events: [] }));
    expect(screen.getByRole("status", { name: "实时更新" })).toHaveTextContent("实时");
  });

  it("collapses sidebar to a focus-trapped overlay drawer on medium and narrow screens and closes on Esc, scrim click, or target selection", async () => {
    setViewportWidth(900);
    const server = shellServer();
    await renderApp(server);

    expect(screen.queryByRole("complementary", { name: "Sidebar" })).not.toBeInTheDocument();
    const openBtn = screen.getByRole("button", { name: "Show sidebar" });
    expect(openBtn).toHaveAttribute("aria-expanded", "false");

    await userEvent.click(openBtn);
    const drawer = screen.getByRole("dialog", { name: "Sidebar" });
    expect(drawer).toHaveAttribute("aria-modal", "true");
    expect(openBtn).toHaveAttribute("aria-expanded", "true");
    expect(drawer.contains(document.activeElement)).toBe(true);

    await userEvent.keyboard("{Escape}");
    expect(screen.queryByRole("dialog", { name: "Sidebar" })).not.toBeInTheDocument();
    await waitFor(() => expect(openBtn).toHaveFocus());

    await userEvent.click(openBtn);
    const scrim = document.querySelector(".shell-drawer-scrim");
    expect(scrim).not.toBeNull();
    fireEvent.mouseDown(scrim!);
    expect(screen.queryByRole("dialog", { name: "Sidebar" })).not.toBeInTheDocument();

    setViewportWidth(390);
    await userEvent.click(screen.getByRole("button", { name: "Show sidebar" }));
    const narrowDrawer = screen.getByRole("dialog", { name: "Sidebar" });
    await userEvent.click(within(narrowDrawer).getByRole("button", { name: "Settings" }));
    expect(screen.queryByRole("dialog", { name: "Sidebar" })).not.toBeInTheDocument();
    expect(window.location.hash).toBe("#/settings");
  });

  it("auto-collapses the sidebar when opening task detail below 1424px and restores it on close", async () => {
    setViewportWidth(1200);
    const server = shellServer();
    await renderApp(server);

    expect(screen.getByRole("complementary", { name: "Sidebar" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Show sidebar" })).not.toBeInTheDocument();

    await userEvent.click(screen.getByText(ALPHA.title));
    expect(await screen.findByRole("heading", { level: 2, name: ALPHA.title })).toBeInTheDocument();
    expect(screen.queryByRole("complementary", { name: "Sidebar" })).not.toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Show sidebar" })).toBeInTheDocument();

    await userEvent.click(screen.getByRole("button", { name: "Close" }));
    await waitFor(() => expect(screen.queryByRole("heading", { level: 2, name: ALPHA.title })).not.toBeInTheDocument());
    expect(screen.getByRole("complementary", { name: "Sidebar" })).toBeInTheDocument();
  });

  it("keeps sidebar open when opening task detail at or above 1424px", async () => {
    setViewportWidth(1440);
    const server = shellServer();
    await renderApp(server, `#/task/${ALPHA.task_id}`);
    expect(await screen.findByRole("heading", { level: 2, name: ALPHA.title })).toBeInTheDocument();
    expect(screen.getByRole("complementary", { name: "Sidebar" })).toBeInTheDocument();
  });
});

describe("settings view and routing", () => {
  it("redirects legacy routes via history.replaceState and renders each settings section", async () => {
    const server = shellServer();
    await renderApp(server, "#/options", false);
    expect(await screen.findByRole("heading", { name: "This browser" })).toBeInTheDocument();
    expect(window.location.hash).toBe("#/settings/general");
    expect(screen.queryByRole("searchbox")).not.toBeInTheDocument();

    act(() => {
      window.location.hash = "#/agents";
      window.dispatchEvent(new HashChangeEvent("hashchange"));
    });
    expect(await screen.findByRole("heading", { name: "Agent Definitions" })).toBeInTheDocument();
    expect(window.location.hash).toBe("#/settings/agents");

    act(() => {
      window.location.hash = "#/hooks";
      window.dispatchEvent(new HashChangeEvent("hashchange"));
    });
    expect(await screen.findByRole("heading", { name: "Hooks" })).toBeInTheDocument();
    expect(window.location.hash).toBe("#/settings/hooks");

    act(() => {
      window.location.hash = "#/doctor";
      window.dispatchEvent(new HashChangeEvent("hashchange"));
    });
    expect(await screen.findByRole("heading", { name: "Diagnostics" })).toBeInTheDocument();
    expect(window.location.hash).toBe("#/settings/doctor");
  });

  it("renders review together with review_stages under #/settings/review and falls back unknown sections to general", async () => {
    const server = shellServer();
    await renderApp(server, "#/settings/review", false);
    expect(await screen.findByRole("combobox", { name: "Review mode (Large tasks (large))" })).toBeInTheDocument();
    expect(screen.getByRole("combobox", { name: "PMQA stage policy (Large tasks (large))" })).toBeInTheDocument();

    act(() => {
      window.location.hash = "#/settings/unknown-section";
      window.dispatchEvent(new HashChangeEvent("hashchange"));
    });
    expect(await screen.findByRole("heading", { name: "This browser" })).toBeInTheDocument();
    expect(screen.getByRole("combobox", { name: "CLI & terminal language" })).toBeInTheDocument();
  });

  it("groups settings sections per Spec 8 and opens Shortcuts modal from Help group", async () => {
    const server = shellServer();
    await renderApp(server, "#/settings/general", false);
    const nav = await screen.findByRole("navigation", { name: "Settings sections" });
    expect(within(nav).getByText("General")).toBeInTheDocument();
    expect(within(nav).getByText("Workflow")).toBeInTheDocument();
    expect(within(nav).getByText("Extensions & Diagnostics")).toBeInTheDocument();
    expect(within(nav).getByText("Help")).toBeInTheDocument();

    await userEvent.click(within(nav).getByRole("button", { name: "Shortcuts" }));
    expect(await screen.findByRole("dialog", { name: "Keyboard Shortcuts" })).toBeInTheDocument();
  });

  it("prompts before leaving unsaved options to another settings category or view", async () => {
    const server = shellServer();
    await renderApp(server, "#/settings/general", false);
    const langCombo = await screen.findByRole("combobox", { name: "CLI & terminal language" });
    await userEvent.click(langCombo);
    await userEvent.click(within(screen.getByRole("listbox", { name: "CLI & terminal language" })).getByRole("option", { name: "中文" }));

    const settingsNav = screen.getByRole("navigation", { name: "Settings sections" });
    await userEvent.click(within(settingsNav).getByRole("button", { name: "Diagnostics" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Unsaved changes" });
    await userEvent.click(within(dialog).getByRole("button", { name: "Keep editing" }));
    expect(window.location.hash).toBe("#/settings/general");
    expect(screen.getByRole("combobox", { name: "CLI & terminal language" })).toHaveTextContent("中文");

    await userEvent.click(within(settingsNav).getByRole("button", { name: "Diagnostics" }));
    const confirmDialog = await screen.findByRole("alertdialog", { name: "Unsaved changes" });
    await userEvent.click(within(confirmDialog).getByRole("button", { name: "Discard changes" }));
    expect(await screen.findByRole("heading", { name: "Diagnostics" })).toBeInTheDocument();
    expect(window.location.hash).toBe("#/settings/doctor");
  });

  it("uses full-page list/detail navigation with a Back button in narrow settings", async () => {
    setViewportWidth(390);
    const server = shellServer();
    await renderApp(server, "#/settings/doctor", false);
    expect(await screen.findByRole("heading", { level: 2, name: "Diagnostics" })).toBeInTheDocument();
    expect(screen.getByRole("heading", { level: 1, name: "Diagnostics" })).toBeInTheDocument();

    const backBtn = screen.getByRole("button", { name: "Back to settings" });
    await userEvent.click(backBtn);
    expect(window.location.hash).toBe("#/settings");
    expect(screen.getByRole("heading", { level: 1, name: "Settings" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Show sidebar" })).toBeInTheDocument();
  });

  it("clears OptionsView drafts when confirming discard on narrow settings Back", async () => {
    setViewportWidth(390);
    const server = shellServer();
    await renderApp(server, "#/settings/general", false);
    const langCombo = await screen.findByRole("combobox", { name: "CLI & terminal language" });
    await userEvent.click(langCombo);
    await userEvent.click(within(screen.getByRole("listbox", { name: "CLI & terminal language" })).getByRole("option", { name: "中文" }));
    expect(screen.getByRole("button", { name: "Save" })).toBeEnabled();

    await userEvent.click(screen.getByRole("button", { name: "Back to settings" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Unsaved changes" });
    await userEvent.click(within(dialog).getByRole("button", { name: "Discard changes" }));
    expect(window.location.hash).toBe("#/settings");

    const settingsNav = screen.getByRole("navigation", { name: "Settings sections" });
    await userEvent.click(within(settingsNav).getByRole("button", { name: "Appearance & Language" }));
    expect(await screen.findByRole("combobox", { name: "CLI & terminal language" })).toHaveTextContent("English");
    expect(screen.queryByRole("button", { name: "Save" })).not.toBeInTheDocument();
  });

  it("returns to board and focuses task search when pressing / from narrow task detail or local Issues", async () => {
    setViewportWidth(390);
    const server = shellServer();
    server.on("GET", `/api/projects/${PROJECT}/issues`, {
      body: {
        repository: { host: "github.com", owner: "dualface", name: "kander", url: "https://github.com/dualface/kander", private: false },
        state: "open",
        query: "",
        labels: [],
        more: false,
        issues: [],
        warnings: [],
      },
    });
    await renderApp(server, `#/task/${ALPHA.task_id}`);
    await screen.findByRole("heading", { level: 2, name: ALPHA.title });

    fireEvent.keyDown(window, { key: "/" });
    await waitFor(() => expect(window.location.hash).toBe("#/"));
    const narrowSearch = await screen.findByRole("searchbox", { name: "Search tasks" });
    await waitFor(() => expect(narrowSearch).toHaveFocus());

    setViewportWidth(1440);
    act(() => {
      window.location.hash = "#/issues";
      window.dispatchEvent(new HashChangeEvent("hashchange"));
    });
    await screen.findByRole("heading", { level: 1, name: "GitHub Issues" });

    fireEvent.keyDown(window, { key: "/" });
    await waitFor(() => expect(window.location.hash).toBe("#/"));
    const wideSearch = await screen.findByRole("searchbox", { name: "Search tasks" });
    await waitFor(() => expect(wideSearch).toHaveFocus());
  });

  it("consumes / search focus once so subsequent returns to board do not hijack shortcuts like o", async () => {
    setViewportWidth(1440);
    const server = shellServer();
    server.on("GET", `/api/projects/${PROJECT}/issues`, {
      body: {
        repository: { host: "github.com", owner: "dualface", name: "kander", url: "https://github.com/dualface/kander", private: false },
        state: "open",
        query: "",
        labels: [],
        more: false,
        issues: [],
        warnings: [],
      },
    });
    await renderApp(server, "#/settings/general", false);
    await screen.findByRole("heading", { name: "This browser" });

    fireEvent.keyDown(window, { key: "/" });
    const search1 = await screen.findByRole("searchbox", { name: "Search tasks" });
    await waitFor(() => expect(search1).toHaveFocus());

    const sidebar = screen.getByRole("complementary", { name: "Sidebar" });
    await userEvent.click(within(sidebar).getByRole("button", { name: "Issues" }));
    await screen.findByRole("heading", { level: 1, name: "GitHub Issues" });

    await userEvent.click(within(sidebar).getByRole("button", { name: "Board" }));
    await screen.findByRole("group", { name: "Board" });
    expect(screen.getByRole("searchbox", { name: "Search tasks" })).not.toHaveFocus();

    fireEvent.keyDown(window, { key: "o" });
    await waitFor(() => expect(window.location.hash).toBe("#/settings/general"));
    await screen.findByRole("heading", { name: "This browser" });

    setViewportWidth(390);
    act(() => {
      window.location.hash = `#/task/${ALPHA.task_id}`;
      window.dispatchEvent(new HashChangeEvent("hashchange"));
    });
    await screen.findByRole("heading", { level: 2, name: ALPHA.title });

    fireEvent.keyDown(window, { key: "/" });
    const narrowSearch = await screen.findByRole("searchbox", { name: "Search tasks" });
    await waitFor(() => expect(narrowSearch).toHaveFocus());
    expect(narrowSearch).toHaveValue("");

    await userEvent.click(screen.getByText(ALPHA.title));
    await screen.findByRole("heading", { level: 2, name: ALPHA.title });

    fireEvent.keyDown(window, { key: "Escape" });
    await waitFor(() => expect(window.location.hash).toBe("#/"));
    const searchAfterEsc = await screen.findByRole("searchbox", { name: "Search tasks" });
    expect(searchAfterEsc).not.toHaveFocus();
    expect(searchAfterEsc).toHaveValue("");

    fireEvent.keyDown(window, { key: "o" });
    await waitFor(() => expect(window.location.hash).toBe("#/settings/general"));
  });
});

describe("default board fixture sanity", () => {
  it("loads standard board fixture without regressions", async () => {
    await renderApp(defaultServer(ACTIVE_CARDS));
    expect(screen.getByText("2 in progress · 0 queued")).toBeInTheDocument();
  });
});

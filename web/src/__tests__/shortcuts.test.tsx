import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { ALPHA, BETA, GAMMA, PROJECT } from "../test/fixtures";
import { defaultServer } from "../test/mocks";
import { renderApp } from "../test/render";
import { setViewportWidth } from "../test/viewport";

const BASE = `/api/projects/${PROJECT}`;

function shortcutServer() {
  const server = defaultServer();
  server.on("GET", `${BASE}/issues`, {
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
  server.on("GET", "/api/options", {
    body: {
      scope: "project",
      project: PROJECT,
      policy_backed: false,
      policy_revision: 0,
      policy: { bound: false, backed: false, revision: 0 },
      files: { global: "/g", project: "/p", project_exists: true },
      sections: [{ id: "interface", has_overrides: false, fields: [] }],
      warnings: [],
      ignored: [],
    },
  });
  server.on("GET", "/api/workflow/flow", { body: { charts: [] } });
  return server;
}

describe("keyboard shortcuts and help modal", () => {
  it("supports h/j/k/l, arrows, Enter, m, /, a, r, t, y, g, o, c, ?, and Esc", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });

    const server = shortcutServer();
    await renderApp(server);

    fireEvent.keyDown(window, { key: "j" });
    expect(document.querySelector(`[data-task-id="${ALPHA.task_id}"][data-selected="true"]`)).not.toBeNull();

    fireEvent.keyDown(window, { key: "l" });
    expect(document.querySelector(`[data-task-id="${BETA.task_id}"][data-selected="true"]`)).not.toBeNull();

    fireEvent.keyDown(window, { key: "ArrowDown" });
    expect(document.querySelector(`[data-task-id="${GAMMA.task_id}"][data-selected="true"]`)).not.toBeNull();

    fireEvent.keyDown(window, { key: "ArrowUp" });
    expect(document.querySelector(`[data-task-id="${BETA.task_id}"][data-selected="true"]`)).not.toBeNull();

    fireEvent.keyDown(window, { key: "y" });
    expect(writeText).toHaveBeenCalledWith(BETA.task_id);
    expect(await screen.findByText(`Copied task ID ${BETA.task_id}.`)).toBeInTheDocument();

    fireEvent.keyDown(window, { key: "z" });
    expect(screen.getByText(BETA.title)).toBeInTheDocument();

    fireEvent.keyDown(window, { key: "h" });
    expect(document.querySelector(`[data-task-id="${ALPHA.task_id}"][data-selected="true"]`)).not.toBeNull();

    fireEvent.keyDown(window, { key: "Enter" });
    expect(await screen.findByRole("heading", { name: ALPHA.title })).toBeInTheDocument();

    fireEvent.keyDown(window, { key: "m" });
    await waitFor(() => {
      const menu = screen.getByRole("menu", { name: "More actions" });
      const items = within(menu).getAllByRole("menuitem");
      expect(items.length).toBeGreaterThan(0);
      expect(items[0]).toHaveFocus();
    });

    fireEvent.keyDown(window, { key: "Escape" });
    await waitFor(() => {
      expect(screen.queryByRole("menu", { name: "More actions" })).not.toBeInTheDocument();
    });

    fireEvent.keyDown(window, { key: "Escape" });
    await waitFor(() => {
      expect(screen.queryByRole("heading", { name: ALPHA.title })).not.toBeInTheDocument();
    });

    fireEvent.keyDown(window, { key: "/" });
    const searchInput = screen.getByPlaceholderText("Search tasks…");
    expect(document.activeElement).toBe(searchInput);
    searchInput.blur();

    fireEvent.keyDown(window, { key: "a" });
    await waitFor(() => {
      const calls = server.callsTo("GET", `${BASE}/board`);
      expect(calls[calls.length - 1].search.get("include_archived")).toBe("true");
    });

    const boardCallsBeforeRefresh = server.callsTo("GET", `${BASE}/board`).length;
    fireEvent.keyDown(window, { key: "r" });
    await waitFor(() => {
      expect(server.callsTo("GET", `${BASE}/board`).length).toBeGreaterThan(boardCallsBeforeRefresh);
    });

    expect(document.documentElement.dataset.theme).toBe("auto");
    fireEvent.keyDown(window, { key: "t" });
    expect(document.documentElement.dataset.theme).toBe("light");
    fireEvent.keyDown(window, { key: "t" });
    expect(document.documentElement.dataset.theme).toBe("dark");
    fireEvent.keyDown(window, { key: "t" });
    expect(document.documentElement.dataset.theme).toBe("auto");

    fireEvent.keyDown(window, { key: "?", shiftKey: true });
    expect(await screen.findByRole("dialog", { name: "Keyboard Shortcuts" })).toBeInTheDocument();
    fireEvent.keyDown(window, { key: "Escape" });
    expect(screen.queryByRole("dialog", { name: "Keyboard Shortcuts" })).not.toBeInTheDocument();

    fireEvent.keyDown(window, { key: "c" });
    expect(await screen.findByRole("dialog", { name: "Chat with an agent" })).toBeInTheDocument();
    fireEvent.keyDown(window, { key: "Escape" });
    expect(screen.queryByRole("dialog", { name: "Chat with an agent" })).not.toBeInTheDocument();

    fireEvent.keyDown(window, { key: "g" });
    expect(await screen.findByRole("heading", { name: "GitHub Issues" })).toBeInTheDocument();
    fireEvent.keyDown(window, { key: "Escape" });
    expect(await screen.findByRole("group", { name: "Board" })).toBeInTheDocument();

    fireEvent.keyDown(window, { key: "o" });
    expect(await screen.findByRole("heading", { level: 1, name: "Settings" })).toBeInTheDocument();
    expect(window.location.hash).toBe("#/settings/general");
  });

  it("never intercepts single-key shortcuts inside input, textarea, select, contenteditable, or during IME composition", async () => {
    const server = shortcutServer();
    await renderApp(server);

    const searchInput = screen.getByPlaceholderText("Search tasks…");
    searchInput.focus();
    fireEvent.keyDown(searchInput, { key: "g" });
    fireEvent.keyDown(searchInput, { key: "?" });
    expect(screen.queryByRole("dialog", { name: "Keyboard Shortcuts" })).not.toBeInTheDocument();
    expect(screen.getByRole("group", { name: "Board" })).toBeInTheDocument();

    const selectEl = document.createElement("select");
    document.body.appendChild(selectEl);
    selectEl.focus();
    fireEvent.keyDown(selectEl, { key: "o" });
    expect(screen.getByRole("group", { name: "Board" })).toBeInTheDocument();
    selectEl.remove();

    const textarea = document.createElement("textarea");
    document.body.appendChild(textarea);
    textarea.focus();
    fireEvent.keyDown(textarea, { key: "c" });
    expect(screen.queryByRole("dialog", { name: "Chat with an agent" })).not.toBeInTheDocument();
    textarea.remove();

    const editable = document.createElement("div");
    editable.setAttribute("contenteditable", "true");
    document.body.appendChild(editable);
    fireEvent.keyDown(editable, { key: "?" });
    expect(screen.queryByRole("dialog", { name: "Keyboard Shortcuts" })).not.toBeInTheDocument();
    editable.remove();

    fireEvent.keyDown(window, { key: "?", isComposing: true });
    fireEvent.keyDown(window, { key: "g", isComposing: true });
    expect(screen.queryByRole("dialog", { name: "Keyboard Shortcuts" })).not.toBeInTheDocument();
    expect(screen.getByRole("group", { name: "Board" })).toBeInTheDocument();
  });

  it("switches columns with h/l and left/right arrows on narrow viewports", async () => {
    setViewportWidth(390);
    await renderApp(shortcutServer());

    const chips = screen.getByRole("group", { name: "Board columns" });
    expect(within(chips).getByRole("button", { name: /Working/ })).toHaveAttribute("aria-pressed", "true");

    fireEvent.keyDown(window, { key: "h" });
    expect(within(chips).getByRole("button", { name: /To do/ })).toHaveAttribute("aria-pressed", "true");
    expect(screen.getByRole("region", { name: /^To do/ })).toBeInTheDocument();
    expect(document.querySelector(`[data-task-id="${BETA.task_id}"][data-selected="true"]`)).not.toBeNull();

    fireEvent.keyDown(window, { key: "ArrowDown" });
    expect(document.querySelector(`[data-task-id="${GAMMA.task_id}"][data-selected="true"]`)).not.toBeNull();

    fireEvent.keyDown(window, { key: "ArrowRight" });
    expect(within(chips).getByRole("button", { name: /Working/ })).toHaveAttribute("aria-pressed", "true");

    fireEvent.keyDown(window, { key: "l" });
    expect(within(chips).getByRole("button", { name: /Review/ })).toHaveAttribute("aria-pressed", "true");

    fireEvent.keyDown(window, { key: "ArrowLeft" });
    expect(within(chips).getByRole("button", { name: /Working/ })).toHaveAttribute("aria-pressed", "true");
  });

  it("opens a Tab-focused card on Enter, syncs focus on ArrowDown after detail close, and ignores ArrowRight handled by detail tabs (PMQA-001)", async () => {
    setViewportWidth(1440);
    await renderApp(shortcutServer());

    const betaLink = document.querySelector<HTMLElement>(`.board [data-task-id="${BETA.task_id}"]`);
    expect(betaLink).not.toBeNull();
    betaLink?.focus();
    fireEvent.keyDown(betaLink!, { key: "Enter" });

    const panel = await screen.findByRole("complementary", { name: "Task details" });
    expect(await within(panel).findByRole("heading", { level: 2, name: BETA.title })).toBeInTheDocument();

    const overviewTab = within(panel).getByRole("tab", { name: "Overview" });
    overviewTab.focus();
    fireEvent.keyDown(overviewTab, { key: "ArrowRight" });
    expect(document.querySelector(`[data-task-id="${BETA.task_id}"][data-selected="true"]`)).not.toBeNull();

    fireEvent.keyDown(window, { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("complementary", { name: "Task details" })).not.toBeInTheDocument());
    await waitFor(() => expect(document.querySelector(`.board [data-task-id="${BETA.task_id}"]`)).toHaveFocus());

    fireEvent.keyDown(document.activeElement!, { key: "ArrowDown" });
    await waitFor(() => expect(document.querySelector(`.board [data-task-id="${GAMMA.task_id}"]`)).toHaveFocus());

    fireEvent.keyDown(document.activeElement!, { key: "Enter" });
    const panel2 = await screen.findByRole("complementary", { name: "Task details" });
    expect(await within(panel2).findByRole("heading", { level: 2, name: GAMMA.title })).toBeInTheDocument();
  });
});

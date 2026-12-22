import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ALPHA, PROJECT } from "../test/fixtures";
import { CSRF_HEADER, defaultServer, failure } from "../test/mocks";
import { renderApp } from "../test/render";
import { setViewportWidth } from "../test/viewport";
import type { IssueDetailResponse, IssuesListResponse } from "../typesIssues";

const BASE = `/api/projects/${PROJECT}`;

const REPO = {
  host: "github.com",
  owner: "dualface",
  name: "kander",
  url: "https://github.com/dualface/kander",
  private: false,
};

function makeListResponse(overrides: Partial<IssuesListResponse> = {}): IssuesListResponse {
  return {
    repository: REPO,
    state: "open",
    query: "",
    labels: [],
    more: false,
    issues: [
      {
        number: 42,
        title: "Fix crash on startup",
        state: "open",
        url: "https://github.com/dualface/kander/issues/42",
        labels: ["bug", "p1"],
        updated_at: "2026-12-17T10:00:00Z",
        bound_card: {
          task_id: ALPHA.task_id,
          state: "backlog",
          work_done: 1,
          work_total: 2,
          work_excluded: 0,
          work_ready: false,
          result_pending: false,
        },
      },
      {
        number: 43,
        title: "Unbound enhancement request",
        state: "open",
        url: "https://github.com/dualface/kander/issues/43",
        labels: ["enhancement"],
        updated_at: "2026-12-17T11:00:00Z",
        bound_card: null,
      },
    ],
    ...overrides,
  };
}

function makeDetailResponse(overrides: Partial<IssueDetailResponse> = {}): IssueDetailResponse {
  return {
    repository: REPO,
    number: 43,
    title: "Unbound enhancement request",
    state: "open",
    author: "alice",
    url: "https://github.com/dualface/kander/issues/43",
    labels: ["enhancement"],
    assignees: ["bob"],
    body: "Body markdown",
    html: "<p>Sanitized <strong>issue</strong> body</p>",
    created_at: "2026-12-17T09:00:00Z",
    updated_at: "2026-12-17T11:00:00Z",
    fetched_at: "2026-12-17T11:05:00Z",
    from_cache: false,
    comments_loaded: true,
    comments: [
      {
        author: "carol",
        body: "Looks good",
        html: "<p>Sanitized comment text</p>",
        created_at: "2026-12-17T11:02:00Z",
        url: "https://github.com/dualface/kander/issues/43#issuecomment-1",
      },
      {
        author: "mallory",
        body: "Bad link",
        html: "<p>Comment with bad url</p>",
        created_at: "2026-12-17T11:03:00Z",
        url: "javascript:alert(1)",
      },
    ],
    bound_card: null,
    available_actions: ["import", "takeover"],
    ...overrides,
  };
}

afterEach(() => {
  vi.useRealTimers();
  setViewportWidth(1440);
});

describe("GitHub Issues panel", () => {
  it("filters by state, multi-select label menu with removable chips, and debounced search, preserving filters across narrow detail back", async () => {
    setViewportWidth(390);
    const server = defaultServer();
    server.on("GET", `${BASE}/issues`, (call) => ({
      body: makeListResponse({
        state: (call.search.get("state") as "open" | "closed" | "all") ?? "open",
        query: call.search.get("q") ?? "",
        labels: call.search.getAll("label"),
      }),
    }));
    server.on("GET", `${BASE}/issues/42`, {
      body: makeDetailResponse({
        number: 42,
        title: "Fix crash on startup",
        bound_card: {
          task_id: ALPHA.task_id,
          state: "backlog",
          work_done: 1,
          work_total: 2,
          work_excluded: 0,
          work_ready: false,
          result_pending: false,
        },
        available_actions: ["refine"],
      }),
    });

    const user = userEvent.setup();
    await renderApp(server, "#/issues", false);

    const row42 = await screen.findByRole("button", { name: /Fix crash on startup/ });
    expect(within(row42).getByText("#42")).toBeInTheDocument();
    expect(within(row42).getByText("Backlog")).toBeInTheDocument();
    expect(within(row42).queryByText("backlog")).not.toBeInTheDocument();

    await user.click(screen.getByRole("tab", { name: "Closed" }));
    await waitFor(() => {
      const calls = server.callsTo("GET", `${BASE}/issues`);
      expect(calls[calls.length - 1].search.get("state")).toBe("closed");
    });

    await user.click(screen.getByRole("combobox", { name: "Filter by label" }));
    const listbox = screen.getByRole("listbox", { name: "Filter by label" });
    await user.click(within(listbox).getByRole("option", { name: "bug" }));
    await user.click(within(listbox).getByRole("option", { name: "p1" }));
    await user.keyboard("{Escape}");

    await user.type(screen.getByPlaceholderText("Search issues…"), "crash");
    await waitFor(() => {
      const calls = server.callsTo("GET", `${BASE}/issues`);
      const last = calls[calls.length - 1];
      expect(last.search.getAll("label")).toEqual(["bug", "p1"]);
      expect(last.search.get("q")).toBe("crash");
    });

    expect(screen.getByRole("button", { name: "Remove label bug" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Remove label p1" })).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: /Fix crash on startup/ }));
    await waitFor(() => expect(window.location.hash).toBe("#/issues/42"));
    expect(await screen.findByRole("heading", { level: 2, name: "Fix crash on startup" })).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Back to issues" }));
    await waitFor(() => expect(window.location.hash).toBe("#/issues"));
    expect(screen.getByRole("tab", { name: "Closed" })).toHaveAttribute("aria-selected", "true");
    expect(screen.getByRole("button", { name: "Remove label bug" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Remove label p1" })).toBeInTheDocument();
    expect(screen.getByPlaceholderText("Search issues…")).toHaveValue("crash");

    await user.click(screen.getByRole("button", { name: "Remove label p1" }));
    await waitFor(() => {
      const calls = server.callsTo("GET", `${BASE}/issues`);
      expect(calls[calls.length - 1].search.getAll("label")).toEqual(["bug"]);
    });
  });

  it("deep-links #/issues/<number>, syncs selection to hash, supports back navigation, and normalizes invalid numbers", async () => {
    const server = defaultServer();
    server.on("GET", `${BASE}/issues`, { body: makeListResponse() });
    server.on("GET", `${BASE}/issues/42`, { body: makeDetailResponse({ number: 42, title: "Fix crash on startup" }) });
    server.on("GET", `${BASE}/issues/43`, { body: makeDetailResponse({ number: 43, title: "Unbound enhancement request" }) });

    const user = userEvent.setup();
    const first = await renderApp(server, "#/issues/43", false);

    expect(await screen.findByRole("heading", { level: 2, name: "Unbound enhancement request" })).toBeInTheDocument();

    await user.click(await screen.findByRole("button", { name: /Fix crash on startup/ }));
    expect(window.location.hash).toBe("#/issues/42");
    expect(await screen.findByRole("heading", { level: 2, name: "Fix crash on startup" })).toBeInTheDocument();

    window.history.back();
    await waitFor(() => expect(window.location.hash).toBe("#/issues/43"));
    expect(await screen.findByRole("heading", { level: 2, name: "Unbound enhancement request" })).toBeInTheDocument();

    first.unmount();

    const serverInvalid = defaultServer();
    serverInvalid.on("GET", `${BASE}/issues`, { body: makeListResponse() });
    await renderApp(serverInvalid, "#/issues/not-a-number", false);

    await waitFor(() => expect(window.location.hash).toBe("#/issues"));
    expect(await screen.findByText("Select an issue to view details and available actions.")).toBeInTheDocument();
    expect(serverInvalid.callsTo("GET", new RegExp(`^${BASE}/issues/`))).toHaveLength(0);
  });

  it("closes an open issue action dialog when navigating back to a different issue", async () => {
    const server = defaultServer();
    server.on("GET", `${BASE}/issues`, { body: makeListResponse() });
    server.on("GET", `${BASE}/issues/42`, {
      body: makeDetailResponse({
        number: 42,
        title: "Fix crash on startup",
        bound_card: null,
        available_actions: ["import", "takeover"],
      }),
    });
    server.on("GET", `${BASE}/issues/43`, { body: makeDetailResponse({ number: 43, title: "Unbound enhancement request" }) });

    const user = userEvent.setup();
    await renderApp(server, "#/issues/42", false);
    expect(await screen.findByRole("heading", { level: 2, name: "Fix crash on startup" })).toBeInTheDocument();

    await user.click(await screen.findByRole("button", { name: /Unbound enhancement request/ }));
    await waitFor(() => expect(window.location.hash).toBe("#/issues/43"));
    const detail43 = await screen.findByRole("article", { name: "Issue details" });
    await user.click(within(detail43).getByRole("button", { name: "Import as task card" }));
    const dialog = await screen.findByRole("dialog", { name: "Import issue #43" });
    await user.click(within(dialog).getByRole("combobox", { name: "Type" }));
    await user.click(within(screen.getByRole("listbox", { name: "Type" })).getByRole("option", { name: "Feature" }));

    window.history.back();
    await waitFor(() => expect(window.location.hash).toBe("#/issues/42"));
    expect(await screen.findByRole("heading", { level: 2, name: "Fix crash on startup" })).toBeInTheDocument();
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
  });

  it("shows distinct error states with Retry on narrow direct detail loads", async () => {
    setViewportWidth(390);
    const cases = [
      {
        reply: failure(409, "issues_unavailable", "gh missing"),
        title: "GitHub Issues unavailable",
        body: /GitHub Issues are unavailable for this repository/,
      },
      {
        reply: failure(409, "issues_unauthenticated", "gh auth failed"),
        title: "GitHub CLI not signed in",
        body: /GitHub CLI is not authenticated/,
      },
      {
        reply: failure(502, "issues_provider_error", "upstream detail failure"),
        title: "Could not load issue",
        body: /Could not load issue details: upstream detail failure/,
      },
    ];

    for (const testCase of cases) {
      const server = defaultServer();
      server.on("GET", `${BASE}/issues`, { body: makeListResponse() });
      let detailAttempts = 0;
      server.on("GET", `${BASE}/issues/42`, () => {
        detailAttempts += 1;
        if (detailAttempts === 1) {
          return testCase.reply;
        }
        return { body: makeDetailResponse({ number: 42, title: "Fix crash on startup" }) };
      });

      const user = userEvent.setup();
      const view = await renderApp(server, "#/issues/42", false);
      expect(await screen.findByRole("heading", { name: testCase.title })).toBeInTheDocument();
      expect(screen.getByText(testCase.body)).toBeInTheDocument();

      await user.click(screen.getByRole("button", { name: "Retry" }));
      expect(await screen.findByRole("heading", { level: 2, name: "Fix crash on startup" })).toBeInTheDocument();
      expect(server.callsTo("GET", `${BASE}/issues/42`).length).toBeGreaterThanOrEqual(2);
      view.unmount();
    }
  });

  it("renders sanitized HTML, safe external links, cached/warning/comments-not-loaded notices, and bound card links", async () => {
    const server = defaultServer();
    server.on("GET", `${BASE}/issues`, { body: makeListResponse({ warnings: ["index warning"] }) });
    server.on("GET", `${BASE}/issues/43`, {
      body: makeDetailResponse({
        from_cache: true,
        comments_loaded: false,
        comments: [
          {
            author: "carol",
            body: "Looks good",
            html: "<p>Sanitized comment text</p>",
            created_at: "2026-12-17T11:02:00Z",
            url: "https://github.com/dualface/kander/issues/43#issuecomment-1",
          },
          {
            author: "mallory",
            body: "Bad link",
            html: "<p>Comment with bad url</p>",
            created_at: "2026-12-17T11:03:00Z",
            url: "javascript:alert(1)",
          },
        ],
        warnings: ["stale cache warning"],
      }),
    });

    await renderApp(server, "#/issues/43", false);

    expect(await screen.findByText("Sanitized comment text")).toBeInTheDocument();
    expect(screen.getByText("issue", { selector: "strong" })).toBeInTheDocument();
    expect(screen.getByText("index warning")).toBeInTheDocument();
    expect(screen.getByText("stale cache warning")).toBeInTheDocument();
    expect(screen.getByText("Showing cached issue snapshot because live refresh failed.")).toBeInTheDocument();
    expect(screen.getByText("Comments were not loaded for this snapshot.")).toBeInTheDocument();

    const ghLinks = screen.getAllByRole("link", { name: "Open on GitHub" });
    expect(ghLinks.length).toBeGreaterThanOrEqual(2);
    for (const link of ghLinks) {
      expect(link).toHaveAttribute("target", "_blank");
      expect(link).toHaveAttribute("rel", "noopener noreferrer");
    }

    const commentLinks = screen.getAllByRole("link", { name: "View comment" });
    expect(commentLinks).toHaveLength(1);
    expect(commentLinks[0]).toHaveAttribute("href", "https://github.com/dualface/kander/issues/43#issuecomment-1");
    expect(commentLinks[0]).toHaveAttribute("rel", "noopener noreferrer");
  });

  it("uses backend-matched import options, hides large when size is derived, shows View task card toast, and distinguishes existing bindings", async () => {
    const server = defaultServer();
    server.on("GET", `${BASE}/issues`, { body: makeListResponse() });
    server.on("GET", `${BASE}/issues/43`, { body: makeDetailResponse() });
    let importCount = 0;
    server.on("POST", `${BASE}/issues/43/import`, () => {
      importCount += 1;
      return {
        body: {
          task_id: ALPHA.task_id,
          state: "backlog",
          path: `kanban/backlog/${ALPHA.task_id}`,
          existing: importCount > 1,
          source_key: "github://github.com/dualface/kander/issues/43",
          source_url: "https://github.com/dualface/kander/issues/43",
          comments_loaded: true,
        },
      };
    });

    const user = userEvent.setup();
    await renderApp(server, "#/issues/43", false);

    const detail = await screen.findByRole("article", { name: "Issue details" });
    await user.click(within(detail).getByRole("button", { name: "Import as task card" }));

    const dialog = await screen.findByRole("dialog", { name: "Import issue #43" });
    expect(within(dialog).getByRole("switch", { name: "Mark as large task" })).toBeInTheDocument();

    await user.click(within(dialog).getByRole("combobox", { name: "Type" }));
    const typeListbox = screen.getByRole("listbox", { name: "Type" });
    const typeOptions = within(typeListbox).getAllByRole("option").map((el) => el.textContent);
    expect(typeOptions).toEqual(["Decided by backend", "Bug", "Chore", "Feature", "Research"]);
    await user.click(within(typeListbox).getByRole("option", { name: "Feature" }));

    await user.click(within(dialog).getByRole("combobox", { name: "Difficulty" }));
    const diffListbox = screen.getByRole("listbox", { name: "Difficulty" });
    const diffOptions = within(diffListbox).getAllByRole("option").map((el) => el.textContent);
    expect(diffOptions).toEqual(["Decided by backend", "Routine", "Standard", "Hard", "Frontier"]);
    await user.click(within(diffListbox).getByRole("option", { name: "Hard" }));

    expect(within(dialog).queryByRole("switch", { name: "Mark as large task" })).not.toBeInTheDocument();

    await user.click(within(dialog).getByRole("combobox", { name: "Scale" }));
    const scaleListbox = screen.getByRole("listbox", { name: "Scale" });
    const scaleOptions = within(scaleListbox).getAllByRole("option").map((el) => el.textContent);
    expect(scaleOptions).toEqual(["Decided by backend", "S", "M", "L"]);
    await user.click(within(scaleListbox).getByRole("option", { name: "M" }));

    await user.click(within(dialog).getByRole("button", { name: "Import as task card" }));

    expect(await screen.findByText(`Imported issue #43 as ${ALPHA.task_id}.`)).toBeInTheDocument();
    const importCalls = server.callsTo("POST", `${BASE}/issues/43/import`);
    expect(importCalls).toHaveLength(1);
    expect(importCalls[0].headers).toMatchObject(CSRF_HEADER);
    expect(importCalls[0].body).toMatchObject({ type: "feature", difficulty: "hard", scale: "M", large: false, comments: true });

    const viewCardBtn = screen.getByRole("button", { name: "View task card" });
    await user.click(viewCardBtn);
    await waitFor(() => expect(window.location.hash).toBe(`#/task/${ALPHA.task_id}`));

    act(() => {
      window.location.hash = "#/issues/43";
      window.dispatchEvent(new HashChangeEvent("hashchange"));
    });
    const detail2 = await screen.findByRole("article", { name: "Issue details" });
    await user.click(within(detail2).getByRole("button", { name: "Import as task card" }));
    const dialog2 = await screen.findByRole("dialog", { name: "Import issue #43" });
    await user.click(within(dialog2).getByRole("button", { name: "Import as task card" }));
    expect(await screen.findByText(`Issue #43 was already imported as ${ALPHA.task_id}.`)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "View task card" })).toBeInTheDocument();
  });

  it("places secondary actions in More menu, uses start-options menus with fallback on failure, and links bound cards by title", async () => {
    const server = defaultServer();
    server.on("GET", `${BASE}/issues`, { body: makeListResponse() });
    server.on("GET", `${BASE}/issues/43`, { body: makeDetailResponse() });
    server.on("POST", `${BASE}/issues/43/takeover`, failure(409, "launcher_not_supported", "not container"));

    const user = userEvent.setup();
    await renderApp(server, "#/issues/43", false);

    const detail = await screen.findByRole("article", { name: "Issue details" });
    expect(within(detail).getByRole("button", { name: "Import as task card" })).toBeInTheDocument();
    expect(within(detail).queryByRole("button", { name: "Takeover" })).not.toBeInTheDocument();

    await user.click(within(detail).getByRole("button", { name: "More actions" }));
    const moreMenu = screen.getByRole("menu", { name: "More actions" });
    await user.click(within(moreMenu).getByRole("menuitem", { name: "Takeover" }));

    const takeoverDialog = await screen.findByRole("dialog", { name: "Take over issue #43" });
    await user.click(within(takeoverDialog).getByRole("combobox", { name: "Agent" }));
    await user.click(within(screen.getByRole("listbox", { name: "Agent" })).getByRole("option", { name: "codex" }));
    await user.click(within(takeoverDialog).getByRole("combobox", { name: "Launcher" }));
    await user.click(within(screen.getByRole("listbox", { name: "Launcher" })).getByRole("option", { name: "tmux" }));
    await user.click(within(takeoverDialog).getByRole("button", { name: "Takeover" }));

    expect(await screen.findByText("The target launcher does not support container sessions required for this action.")).toBeInTheDocument();
    expect(server.callsTo("POST", `${BASE}/issues/43/takeover`)[0].body).toMatchObject({ agent: "codex", launcher: "tmux" });
    await user.click(within(takeoverDialog).getByRole("button", { name: "Cancel" }));

    server.on("GET", `${BASE}/start-options`, failure(500, "internal", "options unavailable"));
    server.on("GET", `${BASE}/issues/42`, {
      body: makeDetailResponse({
        number: 42,
        title: "Fix crash on startup",
        bound_card: {
          task_id: ALPHA.task_id,
          state: "backlog",
          work_done: 1,
          work_total: 1,
          work_excluded: 0,
          work_ready: true,
          result_pending: false,
        },
        available_actions: ["refine", "result"],
      }),
    });
    server.on("POST", `${BASE}/issues/42/refine`, {
      body: { number: 42, task_id: ALPHA.task_id, agent: "claude", launcher: "tmux", address: "tmux:$1", warnings: [] },
    });
    server.on("POST", `${BASE}/issues/42/result`, failure(409, "result_unavailable", "no result provider"));

    await user.click(screen.getByRole("button", { name: /Fix crash on startup/ }));
    const boundDetail = await screen.findByRole("article", { name: "Issue details" });
    const boundLink = within(boundDetail).getByRole("link", { name: new RegExp(ALPHA.title) });
    expect(boundLink).toHaveAttribute("href", `#/task/${ALPHA.task_id}`);
    expect(within(boundLink).getByText("Backlog")).toBeInTheDocument();

    await user.click(within(boundDetail).getByRole("button", { name: "Refine" }));
    const refineDialog = await screen.findByRole("dialog", { name: "Refine issue #42" });
    expect(await within(refineDialog).findByText(/options unavailable/)).toBeInTheDocument();
    await user.click(within(refineDialog).getByRole("button", { name: "Refine" }));
    expect(await screen.findByText(/Started Refine for issue #42/)).toBeInTheDocument();

    await user.click(within(boundDetail).getByRole("button", { name: "More actions" }));
    await user.click(within(screen.getByRole("menu", { name: "More actions" })).getByRole("menuitem", { name: "Result" }));
    const resultDialog = await screen.findByRole("dialog", { name: "Send result for issue #42" });
    await user.click(within(resultDialog).getByRole("button", { name: "Result" }));
    expect(await screen.findByText("The current issue provider does not support reporting results.")).toBeInTheDocument();
  });

  it("shows skeleton placeholders on initial load and announces waiting for GitHub CLI after 5 seconds", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true });
    let resolveList!: (value: { body: IssuesListResponse }) => void;
    const server = defaultServer();
    server.on(
      "GET",
      `${BASE}/issues`,
      () =>
        new Promise((resolve) => {
          resolveList = resolve;
        }),
    );

    await renderApp(server, "#/issues", false);
    await waitFor(() => {
      expect(document.querySelectorAll(".issue-skeleton-row").length).toBeGreaterThan(0);
    });
    expect(screen.queryByText("Still waiting for GitHub CLI (gh) to respond…")).not.toBeInTheDocument();

    await act(async () => {
      await vi.advanceTimersByTimeAsync(5000);
    });
    expect(screen.getAllByText("Still waiting for GitHub CLI (gh) to respond…").length).toBeGreaterThan(0);

    resolveList({ body: makeListResponse() });
    expect(await screen.findByText("Fix crash on startup")).toBeInTheDocument();
    expect(document.querySelectorAll(".issue-skeleton-row")).toHaveLength(0);
  });

  it("shows distinct error states with Retry for unavailable, unauthenticated, and request failure", async () => {
    const cases = [
      {
        reply: failure(409, "issues_unavailable", "no github remote configured"),
        title: "GitHub Issues unavailable",
        body: /GitHub Issues are unavailable for this repository/,
      },
      {
        reply: failure(409, "issues_unauthenticated", "gh auth status failed"),
        title: "GitHub CLI not signed in",
        body: /GitHub CLI is not authenticated/,
      },
      {
        reply: failure(502, "issues_provider_error", "upstream rate failure"),
        title: "Could not load issues",
        body: /Could not load issues: upstream rate failure/,
      },
    ];

    for (const testCase of cases) {
      const server = defaultServer();
      let attempts = 0;
      server.on("GET", `${BASE}/issues`, () => {
        attempts += 1;
        if (attempts === 1) {
          return testCase.reply;
        }
        return { body: makeListResponse() };
      });

      const user = userEvent.setup();
      const view = await renderApp(server, "#/issues", false);
      expect(await screen.findByRole("heading", { name: testCase.title })).toBeInTheDocument();
      expect(screen.getByText(testCase.body)).toBeInTheDocument();

      await user.click(screen.getByRole("button", { name: "Retry" }));
      expect(await screen.findByText("Fix crash on startup")).toBeInTheDocument();
      view.unmount();
    }
  });
});

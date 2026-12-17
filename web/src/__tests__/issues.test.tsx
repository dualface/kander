import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { PROJECT } from "../test/fixtures";
import { CSRF_HEADER, defaultServer, failure } from "../test/mocks";
import { renderApp } from "../test/render";
import type { IssueDetailResponse, IssuesListResponse } from "../typesM3";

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
    warnings: [],
    issues: [
      {
        number: 42,
        title: "Fix crash on startup",
        state: "open",
        url: "https://github.com/dualface/kander/issues/42",
        labels: ["bug", "p1"],
        updated_at: "2026-12-17T10:00:00Z",
        bound_card: {
          task_id: "20261215-alpha-task",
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
    warnings: [],
    ...overrides,
  };
}

describe("GitHub Issues panel", () => {
  it("filters by state, labels, and debounced search, and renders bound card links", async () => {
    const server = defaultServer();
    server.on("GET", `${BASE}/issues`, (call) => ({
      body: makeListResponse({
        state: (call.search.get("state") as "open" | "closed" | "all") ?? "open",
        query: call.search.get("q") ?? "",
        labels: call.search.getAll("label"),
      }),
    }));

    const user = userEvent.setup();
    await renderApp(server, "#/issues", false);

    expect(await screen.findByText("Fix crash on startup")).toBeInTheDocument();
    const boundLink = screen.getByRole("link", { name: "20261215-alpha-task" });
    expect(boundLink).toHaveAttribute("href", "#/task/20261215-alpha-task");

    await user.click(screen.getByRole("tab", { name: "Closed" }));
    await waitFor(() => {
      const calls = server.callsTo("GET", `${BASE}/issues`);
      expect(calls[calls.length - 1].search.get("state")).toBe("closed");
    });

    await user.type(screen.getByPlaceholderText("Labels (comma-separated)…"), "bug, p1");
    await user.type(screen.getByPlaceholderText("Search issues…"), "crash");
    await waitFor(() => {
      const calls = server.callsTo("GET", `${BASE}/issues`);
      const last = calls[calls.length - 1];
      expect(last.search.getAll("label")).toEqual(["bug", "p1"]);
      expect(last.search.get("q")).toBe("crash");
    });
  });

  it("renders sanitized HTML and safe external links with rel=noopener noreferrer while dropping javascript: URLs", async () => {
    const server = defaultServer();
    server.on("GET", `${BASE}/issues`, { body: makeListResponse() });
    server.on("GET", `${BASE}/issues/43`, { body: makeDetailResponse() });

    const user = userEvent.setup();
    await renderApp(server, "#/issues", false);

    await user.click(await screen.findByRole("button", { name: /Unbound enhancement request/ }));
    expect(await screen.findByText("Sanitized comment text")).toBeInTheDocument();
    expect(screen.getByText("issue", { selector: "strong" })).toBeInTheDocument();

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

  it("executes import with options and CSRF header, and handles takeover/refine/result and 409 errors", async () => {
    const server = defaultServer();
    server.on("GET", `${BASE}/issues`, { body: makeListResponse() });
    server.on("GET", `${BASE}/issues/43`, { body: makeDetailResponse() });
    server.on("POST", `${BASE}/issues/43/import`, {
      body: {
        task_id: "20261217-imported-task",
        state: "backlog",
        path: "kanban/backlog/20261217-imported-task",
        existing: false,
        source_key: "github://github.com/dualface/kander/issues/43",
        source_url: "https://github.com/dualface/kander/issues/43",
        comments_loaded: true,
      },
    });
    server.on("POST", `${BASE}/issues/43/takeover`, failure(409, "launcher_not_supported", "not container"));

    const user = userEvent.setup();
    await renderApp(server, "#/issues", false);

    await user.click(await screen.findByRole("button", { name: /Unbound enhancement request/ }));
    await user.click(await screen.findByRole("button", { name: "Import" }));

    const dialog = await screen.findByRole("dialog", { name: "Import issue #43" });
    expect(dialog).toBeInTheDocument();
    await user.selectOptions(within(dialog).getByLabelText("Type"), "Feature");
    await user.selectOptions(within(dialog).getByLabelText("Difficulty"), "hard");
    await user.click(within(dialog).getByRole("button", { name: "Import" }));

    expect(await screen.findByText("Imported issue #43 as 20261217-imported-task.")).toBeInTheDocument();
    const importCalls = server.callsTo("POST", `${BASE}/issues/43/import`);
    expect(importCalls).toHaveLength(1);
    expect(importCalls[0].headers).toMatchObject(CSRF_HEADER);
    expect(importCalls[0].body).toMatchObject({ type: "Feature", difficulty: "hard", comments: true });

    await user.click(screen.getByRole("button", { name: "Takeover" }));
    const takeoverDialog = await screen.findByRole("dialog", { name: "Take over issue #43" });
    await user.click(within(takeoverDialog).getByRole("button", { name: "Takeover" }));
    expect(await screen.findByText("The target launcher does not support container sessions required for this action.")).toBeInTheDocument();
    await user.click(within(takeoverDialog).getByRole("button", { name: "Cancel" }));

    server.on("GET", `${BASE}/issues/42`, {
      body: makeDetailResponse({
        number: 42,
        title: "Fix crash on startup",
        bound_card: {
          task_id: "20261215-alpha-task",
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
      body: { number: 42, task_id: "20261215-alpha-task", agent: "claude", launcher: "tmux", address: "tmux:$1", warnings: [] },
    });
    server.on("POST", `${BASE}/issues/42/result`, failure(409, "result_unavailable", "no result provider"));

    await user.click(screen.getByRole("button", { name: /Fix crash on startup/ }));
    await user.click(await screen.findByRole("button", { name: "Refine" }));
    const refineDialog = await screen.findByRole("dialog", { name: "Refine issue #42" });
    await user.click(within(refineDialog).getByRole("button", { name: "Refine" }));
    expect(await screen.findByText(/Started Refine for issue #42/)).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Result" }));
    const resultDialog = await screen.findByRole("dialog", { name: "Send result for issue #42" });
    await user.click(within(resultDialog).getByRole("button", { name: "Result" }));
    expect(await screen.findByText("The current issue provider does not support reporting results.")).toBeInTheDocument();
  });

  it("shows a graceful fallback when issues_unavailable is returned", async () => {
    const server = defaultServer();
    server.on("GET", `${BASE}/issues`, failure(409, "issues_unavailable", "no github remote configured"));

    await renderApp(server, "#/issues", false);
    expect(await screen.findByText(/GitHub Issues are unavailable for this repository/)).toBeInTheDocument();
    expect(screen.getByText("no github remote configured")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Retry" })).toBeInTheDocument();
  });
});

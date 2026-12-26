import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ALPHA, DELTA, EPSILON, makeBoard, makeCard, makeDetail, makeFullOptionsCatalog, makeMeta, PROJECT } from "../test/fixtures";
import { defaultServer, failure, FakeEventSource } from "../test/mocks";
import { renderApp } from "../test/render";
import type { OverviewResponse } from "../types";

const ALPHA_WORK = makeCard({
  task_id: "20261223-alpha-work-task",
  title: "Alpha working task",
  state: "working",
  owner: "claude",
  execution_label: "claude@lab5900",
  claim: { status: "active", client_id: "c-a", host: "lab5900", owner: "claude", generation: 1 },
  agent_status: { class: "working", status: "alive", runtime_state: "working", reason: "coding", valid: true },
  local: false,
});

const ALPHA_REVIEW = makeCard({
  task_id: "20261223-alpha-review-task",
  title: "Alpha blocked review",
  state: "review",
  owner: "codex",
  execution_label: "codex@lab470",
  claim: { status: "active", client_id: "c-b", host: "lab470", owner: "codex", generation: 1 },
  agent_status: { class: "blocked", status: "alive", runtime_state: "blocked", reason: "needs answer", valid: true },
  local: false,
});

const NEW_PROJECT_TASK = makeCard({
  task_id: "20261223-fresh-proj-task",
  title: "Fresh project task",
  state: "working",
  owner: "agy",
  execution_label: "agy@lab3",
  claim: { status: "active", client_id: "c-f", host: "lab3", owner: "agy", generation: 1 },
  agent_status: { class: "working", status: "alive", runtime_state: "working", reason: "running", valid: true },
  local: false,
});

const ZETA_WORK = makeCard({
  task_id: "20261223-zeta-work-task",
  title: "Zeta working task",
  state: "working",
  owner: "codex",
  execution_label: "codex@lab9",
  claim: { status: "active", client_id: "c-z", host: "lab9", owner: "codex", generation: 1 },
  agent_status: { class: "working", status: "alive", runtime_state: "working", reason: "building", valid: true },
  local: false,
});

afterEach(() => {
  vi.useRealTimers();
});

function makeOverview(overrides: Partial<OverviewResponse> = {}): OverviewResponse {
  return {
    cursor: "e1:10",
    observed_at: "2026-12-23T12:00:00Z",
    projects: [
      {
        id: "p-zeta",
        name: "zeta",
        is_local_cwd: false,
        counts: { backlog: 0, todo: 2, working: 0, review: 0 },
        inflight: [],
      },
      {
        id: "p-1",
        name: PROJECT,
        is_local_cwd: true,
        counts: { backlog: 1, todo: 3, working: 1, review: 1 },
        inflight: [EPSILON, DELTA],
      },
      {
        id: "p-alpha",
        name: "alpha",
        is_local_cwd: false,
        counts: { backlog: 2, todo: 1, working: 1, review: 1 },
        inflight: [ALPHA_REVIEW, ALPHA_WORK],
      },
    ],
    ...overrides,
  };
}

function overviewServer(overview: OverviewResponse = makeOverview(), language = "en") {
  const server = defaultServer([ALPHA, DELTA, EPSILON]);
  server.on("GET", "/api/meta", (call) => ({
    body: makeMeta(call.search.get("lang") ?? language, {
      projects: [
        { id: "p-1", name: PROJECT, is_local_cwd: true },
        { id: "p-alpha", name: "alpha", is_local_cwd: false },
        { id: "p-zeta", name: "zeta", is_local_cwd: false },
      ],
    }),
  }));
  server.on("GET", "/api/overview", { body: overview });
  server.on("GET", "/api/projects/alpha/board", {
    body: makeBoard([ALPHA_WORK, ALPHA_REVIEW], { project: "alpha", cursor: "c-alpha" }),
  });
  server.on("GET", `/api/projects/alpha/tasks/${ALPHA_WORK.task_id}`, {
    body: makeDetail(ALPHA_WORK, { available_actions: [] }),
  });
  server.on("GET", `/api/projects/alpha/tasks/${ALPHA_REVIEW.task_id}`, {
    body: makeDetail(ALPHA_REVIEW, { available_actions: [] }),
  });
  server.on("GET", "/api/projects/alpha/events/history", {
    body: { epoch: "e2", pruned_through_seq: 0, head_seq: 1, has_more: false, events: [] },
  });
  server.on("GET", "/api/projects/fresh-repo/board", {
    body: makeBoard([NEW_PROJECT_TASK], { project: "fresh-repo", cursor: "c-fresh" }),
  });
  server.on("GET", `/api/projects/fresh-repo/tasks/${NEW_PROJECT_TASK.task_id}`, {
    body: makeDetail(NEW_PROJECT_TASK, { available_actions: [] }),
  });
  server.on("GET", "/api/projects/fresh-repo/events/history", {
    body: { epoch: "e3", pruned_through_seq: 0, head_seq: 1, has_more: false, events: [] },
  });
  server.on("GET", "/api/projects/zeta/board", {
    body: makeBoard([ZETA_WORK], { project: "zeta", cursor: "c-zeta" }),
  });
  server.on("GET", `/api/projects/zeta/tasks/${ZETA_WORK.task_id}`, {
    body: makeDetail(ZETA_WORK, { available_actions: [] }),
  });
  server.on("GET", "/api/projects/zeta/events/history", {
    body: { epoch: "e4", pruned_through_seq: 0, head_seq: 1, has_more: false, events: [] },
  });
  server.on("GET", "/api/options", (call) => ({
    body: makeFullOptionsCatalog((call.search.get("scope") as "project" | "global") ?? "project"),
  }));
  server.on("GET", "/api/workflow/flow", { body: { charts: [] } });
  return server;
}

describe("cross-project overview views", () => {
  it("routes #/projects and #/inflight directly, via sidebar navigation, and via hashchange back/forward", async () => {
    const server = overviewServer();
    const user = userEvent.setup();
    await renderApp(server, "#/projects", false);

    const sidebar = await screen.findByRole("complementary", { name: "Sidebar" });
    const navButtons = within(within(sidebar).getByRole("navigation")).getAllByRole("button");
    expect(navButtons.map((btn) => btn.textContent?.replace(/\d+$/, "").trim())).toEqual(["Projects", "In flight", "Board", "Issues"]);

    const projectsNav = within(sidebar).getByRole("button", { name: "Projects" });
    const inflightNav = within(sidebar).getByRole("button", { name: "In flight" });
    expect(projectsNav).toHaveAttribute("aria-current", "page");
    expect(await screen.findByRole("heading", { level: 1, name: "Projects" })).toBeInTheDocument();
    expect(await screen.findByText("3 projects · 9 not started · 4 in flight")).toBeInTheDocument();

    await user.click(inflightNav);
    expect(window.location.hash).toBe("#/inflight");
    expect(inflightNav).toHaveAttribute("aria-current", "page");
    expect(await screen.findByRole("heading", { level: 1, name: "In flight" })).toBeInTheDocument();
    expect(await screen.findByText("2 active projects · 2 working · 2 in review")).toBeInTheDocument();

    act(() => {
      window.location.hash = "#/projects/";
      window.dispatchEvent(new HashChangeEvent("hashchange"));
    });
    await waitFor(() => expect(window.location.hash).toBe("#/projects"));
    expect(projectsNav).toHaveAttribute("aria-current", "page");
  });

  it("sorts project cards with current first then name, exposes backlog/todo breakdown, keeps attention button non-nested, and opens project board or inflight", async () => {
    const server = overviewServer();
    const user = userEvent.setup();
    await renderApp(server, "#/projects", false);

    const cards = await screen.findAllByRole("article");
    expect(cards.map((card) => within(card).getByRole("heading", { level: 2 }).textContent)).toEqual([PROJECT, "alpha", "zeta"]);

    const currentCard = cards[0];
    expect(within(currentCard).getByText("Current")).toBeInTheDocument();
    expect(within(currentCard).getByText("Backlog 1 · To do 3")).toBeInTheDocument();
    const primaryBtn = within(currentCard).getByRole("button", { name: `Open ${PROJECT} board` });
    expect(primaryBtn).toHaveAccessibleDescription(/Backlog 1 · To do 3/);

    const attentionBtn = within(currentCard).getByRole("button", { name: new RegExp(`1 need attention.*${PROJECT}`) });
    expect(attentionBtn.parentElement?.closest("button")).toBeNull();
    expect(within(cards[2]).queryByRole("button", { name: /need attention/ })).not.toBeInTheDocument();

    await user.click(attentionBtn);
    expect(window.location.hash).toBe("#/inflight");
    expect(await screen.findByRole("heading", { level: 1, name: "In flight" })).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Projects" }));
    const alphaCard = (await screen.findAllByRole("article"))[1];
    expect(within(alphaCard).getByText("Read-only")).toBeInTheDocument();
    await user.click(within(alphaCard).getByRole("button", { name: "Open alpha board" }));

    expect(window.location.hash).toBe("#/");
    expect(await screen.findByText(ALPHA_WORK.title)).toBeInTheDocument();
    expect(screen.getByText(/Viewing “alpha” in read-only mode/)).toBeInTheDocument();
  });

  it("filters out zero-inflight projects including current, orders working before review, highlights attention rows, and navigates to task detail with back returning to inflight", async () => {
    const overview = makeOverview({
      projects: [
        {
          id: "p-1",
          name: PROJECT,
          is_local_cwd: true,
          counts: { backlog: 2, todo: 1, working: 0, review: 0 },
          inflight: [],
        },
        {
          id: "p-fresh",
          name: "fresh-repo",
          is_local_cwd: false,
          counts: { backlog: 0, todo: 0, working: 1, review: 0 },
          inflight: [NEW_PROJECT_TASK],
        },
        {
          id: "p-alpha",
          name: "alpha",
          is_local_cwd: false,
          counts: { backlog: 1, todo: 0, working: 1, review: 1 },
          inflight: [ALPHA_REVIEW, ALPHA_WORK],
        },
      ],
    });
    const server = overviewServer(overview);
    const user = userEvent.setup();
    await renderApp(server, "#/inflight", false);

    expect(await screen.findByText("2 active projects · 2 working · 1 in review")).toBeInTheDocument();
    const headings = screen.getAllByRole("heading", { level: 2 });
    expect(headings.map((h) => within(h).getByRole("button").getAttribute("aria-label"))).toEqual([
      "Open alpha board",
      "Open fresh-repo board",
    ]);

    const alphaList = within(screen.getByRole("region", { name: "alpha" })).getByRole("list");
    const alphaButtons = within(alphaList).getAllByRole("button");
    expect(alphaButtons[0]).toHaveTextContent(ALPHA_WORK.title);
    expect(alphaButtons[0]).toHaveTextContent("claude · lab5900");
    expect(alphaButtons[0]).not.toHaveClass("inflight-task-row-attention");
    expect(alphaButtons[1]).toHaveTextContent(ALPHA_REVIEW.title);
    expect(alphaButtons[1]).toHaveTextContent("codex · lab470");
    expect(alphaButtons[1]).toHaveClass("inflight-task-row-attention");

    const freshList = within(screen.getByRole("region", { name: "fresh-repo" })).getByRole("list");
    await user.click(within(freshList).getByRole("button", { name: new RegExp(NEW_PROJECT_TASK.title) }));
    expect(window.location.hash).toBe(`#/task/${NEW_PROJECT_TASK.task_id}`);
    const detailPanel = await screen.findByRole("complementary", { name: "Task details" });
    expect(await within(detailPanel).findByRole("heading", { name: NEW_PROJECT_TASK.title })).toBeInTheDocument();
    expect(screen.getByText(/Viewing “fresh-repo” in read-only mode/)).toBeInTheDocument();

    act(() => {
      window.location.hash = "#/inflight";
      window.dispatchEvent(new HashChangeEvent("hashchange"));
    });
    expect(await screen.findByRole("heading", { level: 1, name: "In flight" })).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "alpha" })).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Open alpha board" }));
    expect(window.location.hash).toBe("#/");
    expect(await screen.findByText(ALPHA_WORK.title)).toBeInTheDocument();
  });

  it("shows failed project cards without zero counts, lists failed projects at bottom of inflight with retry, and renders empty state when all succeed with zero inflight", async () => {
    const partialOverview = makeOverview({
      projects: [
        {
          id: "p-1",
          name: PROJECT,
          is_local_cwd: true,
          counts: { backlog: 1, todo: 0, working: 0, review: 0 },
          inflight: [],
        },
        {
          id: "p-broken",
          name: "broken-repo",
          is_local_cwd: false,
          error: "project opening",
        },
      ],
    });
    const server = overviewServer(partialOverview);
    const user = userEvent.setup();
    await renderApp(server, "#/projects", false);

    expect(await screen.findByText("Incomplete (1 failed)")).toBeInTheDocument();
    const cards = screen.getAllByRole("article");
    const brokenCard = cards[1];
    expect(within(brokenCard).getByText(/Failed to load: project opening/)).toBeInTheDocument();
    expect(within(brokenCard).queryByText("0")).not.toBeInTheDocument();
    expect(within(brokenCard).getByRole("button", { name: "Retry" })).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "In flight" }));
    expect(await screen.findByText("Incomplete (1 failed)")).toBeInTheDocument();
    expect(screen.getByText(/Failed to load the following projects: broken-repo/)).toBeInTheDocument();
    expect(screen.queryByText("No in-flight tasks across any project.")).not.toBeInTheDocument();

    const emptyOverview = makeOverview({
      projects: [
        {
          id: "p-1",
          name: PROJECT,
          is_local_cwd: true,
          counts: { backlog: 1, todo: 0, working: 0, review: 0 },
          inflight: [],
        },
      ],
    });
    server.on("GET", "/api/overview", { body: emptyOverview });
    await user.click(screen.getByRole("button", { name: "Retry" }));
    expect(await screen.findByText("No in-flight tasks across any project.")).toBeInTheDocument();
  });

  it("subscribes to /api/overview/events, coalesces bursts, preserves content/scroll/focus on refresh error, and closes stream on leave", async () => {
    const server = overviewServer();
    const user = userEvent.setup();
    await renderApp(server, "#/projects", false);

    await screen.findByText("3 projects · 9 not started · 4 in flight");
    const overviewStream = await waitFor(() => {
      const found = FakeEventSource.instances.find((es) => es.url.startsWith("/api/overview/events"));
      expect(found).toBeDefined();
      return found!;
    });
    expect(overviewStream.url).toBe("/api/overview/events?cursor=e1%3A10");
    expect(FakeEventSource.instances.filter((es) => es.url.includes(`/api/projects/${PROJECT}/events`) && !es.closed)).toHaveLength(0);

    const pageEl = document.querySelector<HTMLElement>(".overview-page")!;
    pageEl.scrollTop = 180;
    const focusTarget = screen.getByRole("button", { name: `Open ${PROJECT} board` });
    focusTarget.focus();
    expect(document.activeElement).toBe(focusTarget);

    const callsBefore = server.callsTo("GET", "/api/overview").length;
    const updatedOverview = makeOverview({
      cursor: "e1:15",
      projects: [
        {
          id: "p-1",
          name: PROJECT,
          is_local_cwd: true,
          counts: { backlog: 1, todo: 2, working: 2, review: 1 },
          inflight: [DELTA, ALPHA_WORK, EPSILON],
        },
        {
          id: "p-alpha",
          name: "alpha",
          is_local_cwd: false,
          counts: { backlog: 2, todo: 1, working: 1, review: 1 },
          inflight: [ALPHA_WORK, ALPHA_REVIEW],
        },
        {
          id: "p-zeta",
          name: "zeta",
          is_local_cwd: false,
          counts: { backlog: 0, todo: 2, working: 0, review: 0 },
          inflight: [],
        },
      ],
    });
    server.on("GET", "/api/overview", { body: updatedOverview });

    act(() => {
      overviewStream.emit("events", { cursor: "e1:12", events: [{ seq: 12, type: "task.moved", task_id: DELTA.task_id }] });
      overviewStream.emit("events", { cursor: "e1:15", events: [{ seq: 15, type: "task.moved", task_id: ALPHA_WORK.task_id }] });
    });

    await waitFor(() => expect(screen.getByText("3 projects · 8 not started · 5 in flight")).toBeInTheDocument());
    expect(server.callsTo("GET", "/api/overview")).toHaveLength(callsBefore + 1);
    expect(pageEl.scrollTop).toBe(180);
    expect(document.activeElement).toBe(focusTarget);

    const cardsAfter = screen.getAllByRole("article");
    expect(cardsAfter.map((card) => within(card).getByRole("heading", { level: 2 }).textContent)).toEqual([PROJECT, "alpha", "zeta"]);

    server.on("GET", "/api/overview", failure(502, "unreachable", "server offline"));
    act(() => {
      overviewStream.emit("events", { cursor: "e1:16", events: [{ seq: 16, type: "task.moved", task_id: DELTA.task_id }] });
    });
    expect(await screen.findByText(/Could not load overview: server offline/)).toBeInTheDocument();
    expect(screen.getByText("3 projects · 8 not started · 5 in flight")).toBeInTheDocument();

    server.on("GET", "/api/overview", { body: makeOverview({ cursor: "" }) });
    const streamCountBeforeReset = FakeEventSource.instances.length;
    act(() => {
      overviewStream.emit("reset", { cursor: "e2:42", reset: true, events: [] });
    });
    expect(overviewStream.closed).toBe(true);
    const resumedStream = await waitFor(() => {
      expect(FakeEventSource.instances.length).toBeGreaterThan(streamCountBeforeReset);
      return FakeEventSource.latest();
    });
    expect(resumedStream.url).toBe("/api/overview/events?cursor=e2%3A42");

    await user.click(screen.getByRole("button", { name: /^Board/ }));
    expect(resumedStream.closed).toBe(true);
  });

  it("guards unsaved settings changes before switching to Projects or In flight and renders Chinese labels cleanly", async () => {
    const server = overviewServer(makeOverview(), "cn");
    const user = userEvent.setup();
    await renderApp(server, "#/settings/general", false);

    const langCombo = await screen.findByRole("combobox", { name: "终端与命令行语言" });
    await user.click(langCombo);
    await user.click(within(screen.getByRole("listbox", { name: "终端与命令行语言" })).getByRole("option", { name: "简体中文" }));

    const sidebar = screen.getByRole("complementary", { name: "侧栏" });
    await user.click(within(sidebar).getByRole("button", { name: "项目" }));
    const leaveDialog = await screen.findByRole("alertdialog", { name: "有未保存的改动" });
    await user.click(within(leaveDialog).getByRole("button", { name: "放弃改动" }));

    expect(window.location.hash).toBe("#/projects");
    expect(await screen.findByRole("heading", { level: 1, name: "项目" })).toBeInTheDocument();
    expect(screen.getByText("3 个项目 · 9 个未启动 · 4 个在途")).toBeInTheDocument();

    fireEvent.keyDown(window, { key: "r" });
    await waitFor(() => expect(server.callsTo("GET", "/api/overview").length).toBeGreaterThanOrEqual(2));
  });

  it("bounds overview refresh latency under continuous 200ms SSE frames while coalescing initial burst (PMQA-001)", async () => {
    const server = overviewServer();
    await renderApp(server, "#/inflight", false);
    await screen.findByText(ALPHA_WORK.title);

    const stream = await waitFor(() => {
      const found = FakeEventSource.instances.find((es) => es.url.startsWith("/api/overview/events"));
      expect(found).toBeDefined();
      return found!;
    });

    const alphaMovedToReview = {
      ...ALPHA_WORK,
      state: "review",
      agent_status: { class: "working", status: "alive", runtime_state: "working", reason: "reviewing", valid: true },
    };
    server.on("GET", "/api/overview", {
      body: makeOverview({
        cursor: "e1:99",
        projects: [
          {
            id: "p-alpha",
            name: "alpha",
            is_local_cwd: false,
            counts: { backlog: 2, todo: 1, working: 0, review: 2 },
            inflight: [alphaMovedToReview, ALPHA_REVIEW],
          },
        ],
      }),
    });

    vi.useFakeTimers();
    const callsBefore = server.callsTo("GET", "/api/overview").length;

    act(() => {
      stream.emit("events", { cursor: "e1:11", events: [{ seq: 11, type: "task.moved", task_id: ALPHA_WORK.task_id }] });
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(200);
    });
    act(() => {
      stream.emit("events", { cursor: "e1:12", events: [{ seq: 12, type: "task.moved", task_id: ALPHA_WORK.task_id }] });
    });
    expect(server.callsTo("GET", "/api/overview")).toHaveLength(callsBefore);

    for (let t = 400; t <= 1000; t += 200) {
      await act(async () => {
        await vi.advanceTimersByTimeAsync(200);
      });
      if (t < 1000) {
        act(() => {
          stream.emit("events", { cursor: `e1:${12 + t / 200}`, events: [{ seq: 12 + t / 200, type: "task.moved", task_id: ALPHA_WORK.task_id }] });
        });
      }
    }
    expect(server.callsTo("GET", "/api/overview")).toHaveLength(callsBefore + 1);

    for (let t = 1200; t <= 6000; t += 200) {
      act(() => {
        stream.emit("events", { cursor: `e1:${20 + t / 200}`, events: [{ seq: 20 + t / 200, type: "task.moved", task_id: ALPHA_WORK.task_id }] });
      });
      await act(async () => {
        await vi.advanceTimersByTimeAsync(200);
      });
      if (t === 5000) {
        const alphaRegion = screen.getByRole("region", { name: "alpha" });
        const row = within(alphaRegion).getByRole("button", { name: new RegExp(ALPHA_WORK.title) });
        expect(row).toHaveTextContent("Review");
      }
    }
    vi.useRealTimers();
  });

  it("preserves keyboard focus inside overview view when retrying from the refresh error banner succeeds (PMQA-002)", async () => {
    for (const hash of ["#/projects", "#/inflight"] as const) {
      const server = overviewServer();
      const user = userEvent.setup();
      const rendered = await renderApp(server, hash, false);
      if (hash === "#/projects") {
        await screen.findByText("3 projects · 9 not started · 4 in flight");
      } else {
        await screen.findByText("2 active projects · 2 working · 2 in review");
      }

      const stream = await waitFor(() => {
        const found = FakeEventSource.instances.find((es) => es.url.startsWith("/api/overview/events") && !es.closed);
        expect(found).toBeDefined();
        return found!;
      });

      server.on("GET", "/api/overview", failure(502, "unreachable", "bad gateway"));
      act(() => {
        stream.emit("events", { cursor: "e1:20", events: [{ seq: 20, type: "task.moved", task_id: DELTA.task_id }] });
      });

      const alertBanner = await screen.findByRole("alert");
      const retryBtn = within(alertBanner).getByRole("button", { name: "Retry" });
      retryBtn.focus();
      expect(document.activeElement).toBe(retryBtn);

      server.on("GET", "/api/overview", { body: makeOverview() });
      await user.keyboard("{Enter}");

      await waitFor(() => expect(screen.queryByRole("alert")).not.toBeInTheDocument());
      const pageEl = document.querySelector<HTMLElement>(".overview-page")!;
      expect(document.activeElement).not.toBe(document.body);
      expect(pageEl.contains(document.activeElement)).toBe(true);
      expect(document.activeElement?.tagName).toBe("BUTTON");
      rendered.unmount();
    }
  });

  it("restores the bound project when traversing browser history across cross-project task details (PMQA-003)", async () => {
    const overview = makeOverview({
      projects: [
        {
          id: "p-1",
          name: PROJECT,
          is_local_cwd: true,
          counts: { backlog: 1, todo: 0, working: 0, review: 0 },
          inflight: [],
        },
        {
          id: "p-alpha",
          name: "alpha",
          is_local_cwd: false,
          counts: { backlog: 0, todo: 0, working: 1, review: 0 },
          inflight: [ALPHA_WORK],
        },
        {
          id: "p-zeta",
          name: "zeta",
          is_local_cwd: false,
          counts: { backlog: 0, todo: 0, working: 1, review: 0 },
          inflight: [ZETA_WORK],
        },
      ],
    });
    const server = overviewServer(overview);
    const user = userEvent.setup();
    await renderApp(server, "#/inflight", false);

    const alphaRegion = await screen.findByRole("region", { name: "alpha" });
    await user.click(within(alphaRegion).getByRole("button", { name: new RegExp(ALPHA_WORK.title) }));
    const detail1 = await screen.findByRole("complementary", { name: "Task details" });
    expect(await within(detail1).findByRole("heading", { name: ALPHA_WORK.title })).toBeInTheDocument();

    const sidebar = screen.getByRole("complementary", { name: "Sidebar" });
    await user.click(within(sidebar).getByRole("button", { name: "In flight" }));
    const zetaRegion = await screen.findByRole("region", { name: "zeta" });
    await user.click(within(zetaRegion).getByRole("button", { name: new RegExp(ZETA_WORK.title) }));
    const detail2 = await screen.findByRole("complementary", { name: "Task details" });
    expect(await within(detail2).findByRole("heading", { name: ZETA_WORK.title })).toBeInTheDocument();

    act(() => {
      window.history.back();
    });
    expect(await screen.findByRole("heading", { level: 1, name: "In flight" })).toBeInTheDocument();

    act(() => {
      window.history.back();
    });
    const detailBack = await screen.findByRole("complementary", { name: "Task details" });
    expect(await within(detailBack).findByRole("heading", { name: ALPHA_WORK.title })).toBeInTheDocument();

    act(() => {
      window.history.forward();
    });
    expect(await screen.findByRole("heading", { level: 1, name: "In flight" })).toBeInTheDocument();

    act(() => {
      window.history.forward();
    });
    const detailFwd = await screen.findByRole("complementary", { name: "Task details" });
    expect(await within(detailFwd).findByRole("heading", { name: ZETA_WORK.title })).toBeInTheDocument();
  });

  it("lets an in-flight 1300ms overview fetch finish under continuous 200ms SSE frames and updates within 5s (PMQA-005)", async () => {
    const server = overviewServer();
    await renderApp(server, "#/inflight", false);
    await screen.findByText(ALPHA_WORK.title);

    const stream = await waitFor(() => {
      const found = FakeEventSource.instances.find((es) => es.url.startsWith("/api/overview/events"));
      expect(found).toBeDefined();
      return found!;
    });

    const alphaMovedToReview = {
      ...ALPHA_WORK,
      state: "review",
      agent_status: { class: "working", status: "alive", runtime_state: "working", reason: "reviewing", valid: true },
    };
    const nextPayload = makeOverview({
      cursor: "e1:99",
      projects: [
        {
          id: "p-alpha",
          name: "alpha",
          is_local_cwd: false,
          counts: { backlog: 2, todo: 1, working: 0, review: 2 },
          inflight: [alphaMovedToReview, ALPHA_REVIEW],
        },
      ],
    });

    vi.useFakeTimers();
    let overviewCalls = 0;
    server.on("GET", "/api/overview", (call) => {
      overviewCalls += 1;
      return new Promise((resolve, reject) => {
        const timer = setTimeout(() => resolve({ body: nextPayload }), 1300);
        call.signal?.addEventListener("abort", () => {
          clearTimeout(timer);
          const abortErr = new Error("Aborted");
          abortErr.name = "AbortError";
          reject(abortErr);
        });
      });
    });

    for (let t = 0; t <= 6000; t += 200) {
      if (t !== 1000) {
        act(() => {
          stream.emit("events", { cursor: `e1:${30 + t / 200}`, events: [{ seq: 30 + t / 200, type: "task.moved", task_id: ALPHA_WORK.task_id }] });
        });
      }
      if (t === 200) {
        expect(overviewCalls).toBe(0);
      }
      if (t === 1000) {
        expect(overviewCalls).toBe(1);
      }
      if (t === 5000) {
        const alphaRegion = screen.getByRole("region", { name: "alpha" });
        const row = within(alphaRegion).getByRole("button", { name: new RegExp(ALPHA_WORK.title) });
        expect(row).toHaveTextContent("Review");
      }
      await act(async () => {
        await vi.advanceTimersByTimeAsync(200);
      });
    }
    vi.useRealTimers();
  });

  it("keeps focus on the nearest same-card/adjacent control with preventScroll when a mid-list item disappears on refresh (PMQA-006)", async () => {
    const server = overviewServer();
    await renderApp(server, "#/projects", false);
    const cards = await screen.findAllByRole("article");
    const alphaCard = cards[1];
    const alphaAttention = within(alphaCard).getByRole("button", { name: /1 need attention.*alpha/ });
    alphaAttention.focus();
    expect(document.activeElement).toBe(alphaAttention);

    const stream = await waitFor(() => {
      const found = FakeEventSource.instances.find((es) => es.url.startsWith("/api/overview/events") && !es.closed);
      expect(found).toBeDefined();
      return found!;
    });

    server.on("GET", "/api/overview", {
      body: makeOverview({
        cursor: "e1:40",
        projects: [
          {
            id: "p-1",
            name: PROJECT,
            is_local_cwd: true,
            counts: { backlog: 1, todo: 3, working: 1, review: 1 },
            inflight: [EPSILON, DELTA],
          },
          {
            id: "p-alpha",
            name: "alpha",
            is_local_cwd: false,
            counts: { backlog: 2, todo: 1, working: 1, review: 0 },
            inflight: [ALPHA_WORK],
          },
          {
            id: "p-zeta",
            name: "zeta",
            is_local_cwd: false,
            counts: { backlog: 0, todo: 2, working: 0, review: 0 },
            inflight: [],
          },
        ],
      }),
    });

    act(() => {
      stream.emit("events", { cursor: "e1:40", events: [{ seq: 40, type: "task.moved", task_id: ALPHA_REVIEW.task_id }] });
    });

    await waitFor(() => expect(within(screen.getAllByRole("article")[1]).queryByRole("button", { name: /need attention/ })).not.toBeInTheDocument());
    expect(document.activeElement).toBe(within(screen.getAllByRole("article")[1]).getByRole("button", { name: "Open alpha board" }));
  });

  it("issues a follow-up read during a slow 2700ms fetch so a fresh state change displays within 5s without stale overwrite (PMQA-007)", async () => {
    const server = overviewServer();
    await renderApp(server, "#/inflight", false);
    await screen.findByText(ALPHA_WORK.title);

    const stream = await waitFor(() => {
      const found = FakeEventSource.instances.find((es) => es.url.startsWith("/api/overview/events"));
      expect(found).toBeDefined();
      return found!;
    });

    const workingSnapshot = makeOverview({
      cursor: "e1:50",
      projects: [
        {
          id: "p-alpha",
          name: "alpha",
          is_local_cwd: false,
          counts: { backlog: 2, todo: 1, working: 1, review: 1 },
          inflight: [ALPHA_WORK, ALPHA_REVIEW],
        },
      ],
    });
    const reviewSnapshot = makeOverview({
      cursor: "e1:51",
      projects: [
        {
          id: "p-alpha",
          name: "alpha",
          is_local_cwd: false,
          counts: { backlog: 2, todo: 1, working: 0, review: 2 },
          inflight: [{ ...ALPHA_WORK, state: "review" }, ALPHA_REVIEW],
        },
      ],
    });

    vi.useFakeTimers();
    let currentServerSnapshot = workingSnapshot;
    server.on("GET", "/api/overview", (call) => {
      const captured = currentServerSnapshot;
      return new Promise((resolve, reject) => {
        const timer = setTimeout(() => resolve({ body: captured }), 2700);
        call.signal?.addEventListener("abort", () => {
          clearTimeout(timer);
          const abortErr = new Error("Aborted");
          abortErr.name = "AbortError";
          reject(abortErr);
        });
      });
    });

    act(() => {
      stream.emit("events", { cursor: "e1:50", events: [{ seq: 50, type: "task.moved", task_id: ALPHA_WORK.task_id }] });
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(400);
    });

    currentServerSnapshot = reviewSnapshot;
    act(() => {
      stream.emit("events", { cursor: "e1:51", events: [{ seq: 51, type: "task.moved", task_id: ALPHA_WORK.task_id }] });
    });
    await act(async () => {
      await vi.advanceTimersByTimeAsync(5000);
    });

    const alphaRegion = screen.getByRole("region", { name: "alpha" });
    const row = within(alphaRegion).getByRole("button", { name: new RegExp(ALPHA_WORK.title) });
    expect(row).toHaveTextContent("Review");
    vi.useRealTimers();
  });
});

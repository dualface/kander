import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { ACTIVE_CARDS, ALPHA, BETA, DELTA, EPSILON, PROJECT, ZETA, makeBoard, makeCard, makeDetail } from "../test/fixtures";
import { defaultServer, failure } from "../test/mocks";
import { renderApp } from "../test/render";
import { setViewportWidth } from "../test/viewport";

const BOARD = `/api/projects/${PROJECT}/board`;

function column(name: string): HTMLElement {
  return screen.getByRole("region", { name: new RegExp(`^${name}`) });
}

describe("board", () => {
  it("shows handed_off column only when occupied with readable status and hides it when empty", async () => {
    const handed = makeCard({
      ...DELTA,
      state: "handed_off",
      flow: { role: "head", next: ALPHA.task_id, status: "active", action: "kander start status", reason: "stop_write_required" },
    });
    const view = await renderApp(defaultServer([handed], []));
    const col = column("Handed off");
    expect(within(col).getByText("Handed off, waiting for follow-up tasks")).toBeInTheDocument();
    expect(col.textContent).not.toContain("stop_write_required");
    expect(col.textContent).not.toContain("standalone");
    view.unmount();

    await renderApp(defaultServer([ALPHA], []));
    expect(screen.queryByRole("region", { name: /^Handed off/ })).not.toBeInTheDocument();
  });

  it("renders columns in order with uniform column classes and puts each card in its column", async () => {
    await renderApp(defaultServer([BETA, DELTA, ZETA], []));
    const boardGroup = screen.getByRole("group", { name: "Board" });
    const headings = within(boardGroup).getAllByRole("heading", { level: 2 }).map((heading) => heading.textContent);
    expect(headings).toEqual(["Backlog0", "To do1", "Working1", "Review0", "Done1"]);
    for (const name of ["Backlog", "To do", "Working", "Review", "Done"]) {
      const col = column(name);
      expect(col).toHaveClass("column");
      expect(col).not.toHaveClass("column-is-empty");
      expect(col).not.toHaveClass("column-has-cards");
    }
    expect(column("Backlog")).toHaveAttribute("data-empty", "true");
    expect(column("To do")).toHaveAttribute("data-empty", "false");
    expect(column("Review")).toHaveAttribute("data-empty", "true");
    expect(within(column("To do")).getByText(BETA.title)).toBeInTheDocument();
    expect(within(column("Working")).getByText(DELTA.title)).toBeInTheDocument();
    expect(within(column("Done")).getByText(ZETA.title)).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: /^Archived/ })).not.toBeInTheDocument();
    expect(screen.queryByRole("region", { name: /^Trash/ })).not.toBeInTheDocument();
  });

  it("toggles archived and trash columns and sends include_archived", async () => {
    const server = defaultServer();
    await renderApp(server);
    expect(server.callsTo("GET", BOARD)[0].search.get("include_archived")).toBe("false");
    await userEvent.click(screen.getByRole("button", { name: "More actions" }));
    const menu = screen.getByRole("menu", { name: "More actions" });
    expect(within(menu).getByText("7 archived · 1 in trash")).toBeInTheDocument();
    await userEvent.click(within(menu).getByRole("menuitem", { name: /Show archived and trash/ }));
    await waitFor(() => expect(screen.getByRole("region", { name: /^Archived/ })).toBeInTheDocument());
    expect(screen.getByRole("region", { name: /^Trash/ })).toBeInTheDocument();
    expect(within(screen.getByRole("region", { name: /^Archived/ })).getByText("Eta archived")).toBeInTheDocument();
    expect(within(screen.getByRole("region", { name: /^Trash/ })).getByText("Theta trashed")).toBeInTheDocument();
    const last = server.callsTo("GET", BOARD).at(-1);
    expect(last?.search.get("include_archived")).toBe("true");
    await userEvent.click(screen.getByRole("button", { name: "More actions" }));
    await userEvent.click(within(screen.getByRole("menu", { name: "More actions" })).getByRole("menuitem", { name: /Show archived and trash/ }));
    await waitFor(() => expect(screen.queryByRole("region", { name: /^Archived/ })).not.toBeInTheDocument());
  });

  it("shows tasks in server order and hides raw enum values and done claim status", async () => {
    const queued = makeCard({
      task_id: "20261215-queued-task",
      title: "Queued work",
      state: "todo",
      type: "Feature",
      difficulty: "hard",
      risk: "high",
      scale: "M",
      flow: { role: "standalone", status: "active", start: { state: "waiting", attempt: 1, reason: "awaiting_completion" }, action: "kander start status" },
    });
    const mediumRisk = makeCard({
      task_id: "20261215-med-task",
      title: "Medium risk work",
      state: "todo",
      type: "Bug",
      difficulty: "routine",
      risk: "medium",
      scale: "S",
    });
    const doneReleased = makeCard({
      task_id: "20261215-done-rel-task",
      title: "Finished chore work",
      state: "done",
      type: "Chore",
      result: "completed",
      completed_at: "2026-12-13T10:00:00Z",
      claim: { status: "released", client_id: "c1", host: "center5900", owner: "claude", generation: 1 },
    });

    await renderApp(defaultServer([queued, mediumRisk, DELTA, doneReleased], []));
    const boardGroup = screen.getByRole("group", { name: "Board" });
    const text = boardGroup.textContent ?? "";
    expect(text).not.toContain("standalone");
    expect(text).not.toContain("awaiting_completion");
    expect(text).not.toContain("frontier");
    expect(text).not.toContain("critical");
    expect(text).not.toContain("hard");
    expect(text).not.toContain("Claim released");

    const todoLinks = within(column("To do")).getAllByRole("link");
    expect(todoLinks.map((item) => item.dataset.taskId)).toEqual([queued.task_id, mediumRisk.task_id]);
    expect(within(todoLinks[0]).getByText("Queued · Waiting for prerequisite")).toBeInTheDocument();
    expect(within(todoLinks[0]).getByText("Feature · M")).toBeInTheDocument();
    expect(within(todoLinks[0]).getByText("High risk")).toBeInTheDocument();
    expect(todoLinks[0]).toHaveAccessibleDescription(queued.task_id);
    expect(within(todoLinks[0]).queryByText(queued.task_id)).not.toBeInTheDocument();

    expect(within(todoLinks[1]).getByText("Bug · S")).toBeInTheDocument();
    expect(todoLinks[1].querySelector(".card-risk-badge")).toBeNull();

    const workingLink = within(column("Working")).getByRole("link");
    expect(within(workingLink).getByText("agy · center5900")).toBeInTheDocument();
    expect(within(workingLink).getByText("Critical risk")).toBeInTheDocument();
    expect(within(workingLink).getByText("Running")).toBeInTheDocument();
    expect(workingLink.querySelector('[data-icon="spinner"]')).toHaveAttribute("aria-hidden", "true");
    expect(workingLink).toHaveAccessibleDescription(DELTA.task_id);

    const doneLink = within(column("Done")).getByRole("link");
    expect(within(doneLink).getByText(/Chore · 2 days ago/)).toBeInTheDocument();
    expect(doneLink.textContent).not.toContain("claude");
    expect(doneLink.textContent).not.toContain("released");
  });

  it("renders the attention list, sidebar count badge, row cap/expand, and focus/view buttons", async () => {
    const localBlocked = makeCard({
      task_id: "att-1",
      title: "Local blocked card",
      state: "working",
      local: true,
      claim: { status: "active", client_id: "c1", host: "center5900", owner: "claude", generation: 1 },
      agent_status: { class: "blocked", status: "alive", runtime_state: "blocked", reason: "", valid: true },
    });
    const remoteLapsed = makeCard({
      task_id: "att-2",
      title: "Remote lapsed card",
      state: "review",
      local: false,
      claim: { status: "lapsed", client_id: "c2", host: "lab470", owner: "codex", generation: 1 },
    });
    const waitingInput = makeCard({
      task_id: "att-3",
      title: "Waiting input card",
      state: "working",
      local: false,
      agent_status: { class: "waiting", status: "alive", runtime_state: "idle", reason: "", valid: true },
    });
    const blockedStart = makeCard({
      task_id: "att-4",
      title: "Blocked auto start card",
      state: "todo",
      local: false,
      flow: { role: "standalone", status: "active", start: { state: "blocked", attempt: 1, reason: "contract_drift" }, action: "" },
    });

    const server = defaultServer([localBlocked, remoteLapsed, waitingInput, blockedStart, ALPHA], []);
    server.on("POST", `/api/projects/${PROJECT}/tasks/att-1/focus`, failure(409, "not_local", "focus failed"));
    await renderApp(server);

    const sidebar = screen.getByRole("complementary", { name: "Sidebar" });
    const boardNav = within(sidebar).getByRole("button", { name: "Board" });
    expect(within(boardNav).getByText("4")).toBeInTheDocument();

    const attention = screen.getByRole("region", { name: "Needs your attention · 4" });
    expect(within(attention).getByText("Local blocked card")).toBeInTheDocument();
    expect(within(attention).getByText("Remote lapsed card")).toBeInTheDocument();
    expect(within(attention).getByText("Waiting input card")).toBeInTheDocument();
    expect(within(attention).queryByText("Blocked auto start card")).not.toBeInTheDocument();

    await userEvent.click(within(attention).getByRole("button", { name: "Open window" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("The executing agent for this task does not run on this host.");
    expect(within(attention).getByText("Local blocked card")).toBeInTheDocument();

    await userEvent.click(within(attention).getByRole("button", { name: "1 more" }));
    expect(within(attention).getByText("Blocked auto start card")).toBeInTheDocument();
    expect(within(attention).getByText("Cannot auto-start · Card changed after authorization")).toBeInTheDocument();

    const viewButtons = within(attention).getAllByRole("button", { name: "View" });
    await userEvent.click(viewButtons[0]);
    expect(window.location.hash).toBe("#/task/att-2");
  });

  it("hides the attention list and sidebar count badge when no cards need attention", async () => {
    await renderApp(defaultServer([ALPHA, BETA, DELTA, ZETA], []));
    expect(screen.queryByRole("region", { name: /Needs your attention/ })).not.toBeInTheDocument();
    const sidebar = screen.getByRole("complementary", { name: "Sidebar" });
    const boardNav = within(sidebar).getByRole("button", { name: "Board" });
    expect(boardNav.querySelector(".sidebar-attention-pill")).toBeNull();
  });

  it("caps initial column rendering to 50 cards for a 1000-card column, loads 50 more on click, and auto-expands on keyboard navigation to card 51", async () => {
    const manyDone = Array.from({ length: 1000 }, (_, i) =>
      makeCard({
        task_id: `20261215-done-${String(i + 1).padStart(4, "0")}`,
        title: `Done card #${i + 1}`,
        state: "done",
        result: "completed",
      }),
    );
    await renderApp(defaultServer(manyDone, []));

    const doneCol = column("Done");
    expect(within(doneCol).getAllByRole("link")).toHaveLength(50);

    for (let step = 0; step < 51; step += 1) {
      fireEvent.keyDown(window, { key: "j" });
    }
    const card51 = within(doneCol).getByRole("link", { name: /Done card #51/ });
    expect(card51).toHaveAttribute("data-selected", "true");
    expect(card51).toHaveClass("is-highlighted");
    expect(within(doneCol).getAllByRole("link")).toHaveLength(100);

    await userEvent.click(within(doneCol).getByRole("button", { name: "Show 50 more" }));
    expect(within(doneCol).getAllByRole("link")).toHaveLength(150);
  }, 15_000);

  it("shows column filter chips and one column at a time on narrow viewports with Spec 5 default priority", async () => {
    setViewportWidth(390);
    let boardCalls = 0;
    const server = defaultServer([ALPHA, BETA, DELTA, EPSILON, ZETA], []);
    server.on("GET", BOARD, () => {
      boardCalls += 1;
      const beta = boardCalls >= 2 ? { ...BETA, title: "Beta one refreshed" } : BETA;
      return { body: makeBoard([ALPHA, beta, DELTA, EPSILON, ZETA]) };
    });
    await renderApp(server);

    const chips = screen.getByRole("group", { name: "Board columns" });
    expect(within(chips).getByRole("button", { name: /Working/ })).toHaveAttribute("aria-pressed", "true");
    expect(screen.getByRole("region", { name: /^Working/ })).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: /^To do/ })).not.toBeInTheDocument();

    await userEvent.click(within(chips).getByRole("button", { name: /To do/ }));
    expect(within(chips).getByRole("button", { name: /To do/ })).toHaveAttribute("aria-pressed", "true");
    expect(screen.getByRole("region", { name: /^To do/ })).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: /^Working/ })).not.toBeInTheDocument();

    const scrollSpy = vi.fn();
    const origScrollIntoView = Element.prototype.scrollIntoView;
    Element.prototype.scrollIntoView = scrollSpy;
    try {
      scrollSpy.mockClear();
      fireEvent.keyDown(window, { key: "ArrowRight" });
      await waitFor(() => expect(within(chips).getByRole("button", { name: /Working/ })).toHaveAttribute("aria-pressed", "true"));
      expect(scrollSpy).toHaveBeenCalledWith({ block: "nearest", inline: "nearest" });
      const rightTarget = scrollSpy.mock.contexts.at(-1) as HTMLElement | undefined;
      expect(rightTarget).toBe(within(chips).getByRole("button", { name: /Working/ }));

      scrollSpy.mockClear();
      fireEvent.keyDown(window, { key: "ArrowLeft" });
      await waitFor(() => expect(within(chips).getByRole("button", { name: /To do/ })).toHaveAttribute("aria-pressed", "true"));
      expect(scrollSpy).toHaveBeenCalledWith({ block: "nearest", inline: "nearest" });
      const leftTarget = scrollSpy.mock.contexts.at(-1) as HTMLElement | undefined;
      expect(leftTarget).toBe(within(chips).getByRole("button", { name: /To do/ }));

      scrollSpy.mockClear();
      fireEvent.keyDown(window, { key: "r" });
      expect(await screen.findByText("Beta one refreshed")).toBeInTheDocument();
      expect(scrollSpy).not.toHaveBeenCalled();
    } finally {
      Element.prototype.scrollIntoView = origScrollIntoView;
    }
  });

  it("shows skeleton placeholder cards on initial load and preserves rendered board on refresh", async () => {
    const server = defaultServer([ALPHA, DELTA], []);
    let releaseInitial: () => void = () => undefined;
    let releaseRefresh: () => void = () => undefined;
    let callCount = 0;
    server.on("GET", BOARD, async () => {
      callCount += 1;
      if (callCount === 1) {
        await new Promise<void>((resolve) => {
          releaseInitial = resolve;
        });
        return { body: makeBoard([ALPHA, DELTA]) };
      }
      await new Promise<void>((resolve) => {
        releaseRefresh = resolve;
      });
      return { body: makeBoard([ALPHA, DELTA, BETA]) };
    });

    await renderApp(server, "", false);
    expect(await screen.findByRole("status", { name: "Loading the board…" })).toBeInTheDocument();
    expect(document.querySelectorAll(".skeleton-card").length).toBeGreaterThan(0);

    act(() => releaseInitial());
    expect(await screen.findByText(ALPHA.title)).toBeInTheDocument();
    expect(document.querySelectorAll(".skeleton-card")).toHaveLength(0);

    fireEvent.keyDown(window, { key: "r" });
    await waitFor(() => expect(callCount).toBe(2));
    expect(screen.getByText(ALPHA.title)).toBeInTheDocument();
    expect(document.querySelectorAll(".skeleton-card")).toHaveLength(0);

    act(() => releaseRefresh());
    expect(await screen.findByText(BETA.title)).toBeInTheDocument();
  });

  it("keeps column scroll position unchanged when refreshing while a card is selected", async () => {
    const manyDone = Array.from({ length: 100 }, (_, i) =>
      makeCard({
        task_id: `20261215-scroll-${String(i + 1).padStart(3, "0")}`,
        title: `Scroll card #${i + 1}`,
        state: "done",
        result: "completed",
      }),
    );
    const server = defaultServer(manyDone, []);
    await renderApp(server);

    const scrollSpy = vi.fn();
    const firstCard = column("Done").querySelector('[data-task-id="20261215-scroll-001"]') as HTMLElement;
    expect(firstCard).not.toBeNull();
    firstCard.scrollIntoView = scrollSpy;

    fireEvent.keyDown(window, { key: "j" });
    expect(firstCard).toHaveAttribute("data-selected", "true");
    expect(scrollSpy).toHaveBeenCalledTimes(1);

    const colBody = column("Done").querySelector(".column-body") as HTMLElement;
    colBody.scrollTop = 640;

    const beforeCalls = server.callsTo("GET", BOARD).length;
    fireEvent.keyDown(window, { key: "r" });
    await waitFor(() => expect(server.callsTo("GET", BOARD).length).toBeGreaterThan(beforeCalls));
    expect(scrollSpy).toHaveBeenCalledTimes(1);
    expect(colBody.scrollTop).toBe(640);
  });

  it("caps initial column render to 50 cards in a window containing the deep-linked 1000th card and exposes earlier cards", async () => {
    setViewportWidth(1440);
    const manyDone = Array.from({ length: 1000 }, (_, i) =>
      makeCard({
        task_id: `20261215-deep-${String(i + 1).padStart(4, "0")}`,
        title: `Deep card #${i + 1}`,
        state: "done",
        result: "completed",
      }),
    );
    const lastCard = manyDone[999];
    const server = defaultServer(manyDone, []);
    server.on("GET", `/api/projects/${PROJECT}/tasks/${lastCard.task_id}`, { body: makeDetail(lastCard) });

    await renderApp(server, `#/task/${lastCard.task_id}`);
    expect(await screen.findByRole("heading", { level: 2, name: lastCard.title })).toBeInTheDocument();
    const doneCol = column("Done");
    expect(within(doneCol).getAllByRole("link")).toHaveLength(50);
    const targetLink = doneCol.querySelector(`[data-task-id="${lastCard.task_id}"]`);
    expect(targetLink).not.toBeNull();
    expect(targetLink).toHaveClass("is-highlighted");
    expect(targetLink).toHaveAttribute("aria-current", "true");

    await userEvent.click(within(doneCol).getByRole("button", { name: "Show 50 earlier" }));
    expect(within(doneCol).getAllByRole("link")).toHaveLength(100);
  });

  it("highlights and scrolls into view a deep-linked 51st card within a 50-card initial window and allows loading earlier cards", async () => {
    setViewportWidth(1440);
    const scrollProtoSpy = vi.fn();
    const origScrollIntoView = Element.prototype.scrollIntoView;
    Element.prototype.scrollIntoView = scrollProtoSpy;
    try {
      const done51 = Array.from({ length: 51 }, (_, i) =>
        makeCard({
          task_id: `20261215-d51-${String(i + 1).padStart(3, "0")}`,
          title: `Fifty-one card #${i + 1}`,
          state: "done",
          result: "completed",
        }),
      );
      const card51 = done51[50];
      const server = defaultServer(done51, []);
      server.on("GET", `/api/projects/${PROJECT}/tasks/${card51.task_id}`, { body: makeDetail(card51) });

      await renderApp(server, `#/task/${card51.task_id}`);
      expect(await screen.findByRole("heading", { level: 2, name: card51.title })).toBeInTheDocument();
      const doneCol = column("Done");
      expect(within(doneCol).getAllByRole("link")).toHaveLength(50);
      const targetLink = doneCol.querySelector(`[data-task-id="${card51.task_id}"]`);
      expect(targetLink).not.toBeNull();
      expect(targetLink).toHaveClass("is-highlighted");
      expect(targetLink).toHaveAttribute("aria-current", "true");
      expect(scrollProtoSpy).toHaveBeenCalled();

      await userEvent.click(within(doneCol).getByRole("button", { name: "Show 1 earlier" }));
      expect(within(doneCol).getAllByRole("link")).toHaveLength(51);
      expect(doneCol.querySelector(`[data-task-id="${done51[0].task_id}"]`)).not.toBeNull();
    } finally {
      Element.prototype.scrollIntoView = origScrollIntoView;
    }
  });

  it("preserves manual Show more and Show earlier expansions after cross-column keyboard navigation while deep-link detail stays open", async () => {
    setViewportWidth(1440);
    const todo75 = Array.from({ length: 75 }, (_, i) =>
      makeCard({
        task_id: `20261215-todo-${String(i + 1).padStart(4, "0")}`,
        title: `Todo card #${i + 1}`,
        state: "todo",
      }),
    );
    const done1000 = Array.from({ length: 1000 }, (_, i) =>
      makeCard({
        task_id: `20261215-done-${String(i + 1).padStart(4, "0")}`,
        title: `Done card #${i + 1}`,
        state: "done",
        result: "completed",
      }),
    );
    const allCards = [...todo75, ...done1000];
    const card1000 = done1000[999];

    const setup = async () => {
      const server = defaultServer(allCards, []);
      server.on("GET", `/api/projects/${PROJECT}/tasks/${card1000.task_id}`, { body: makeDetail(card1000) });
      const rendered = await renderApp(server, `#/task/${card1000.task_id}`);
      expect(await screen.findByRole("heading", { level: 2, name: card1000.title })).toBeInTheDocument();
      fireEvent.keyDown(window, { key: "h" });
      fireEvent.keyDown(window, { key: "l" });
      const doneCol = column("Done");
      await waitFor(() => {
        const ids = within(doneCol)
          .getAllByRole("link")
          .map((el) => el.getAttribute("data-task-id"));
        expect(ids).toHaveLength(50);
        expect(ids[0]).toBe(done1000[50].task_id);
        expect(ids[49]).toBe(done1000[99].task_id);
      });
      return { rendered, doneCol };
    };

    const first = await setup();
    await userEvent.click(within(first.doneCol).getByRole("button", { name: "Show 50 more" }));
    await waitFor(() => {
      const ids = within(first.doneCol)
        .getAllByRole("link")
        .map((el) => el.getAttribute("data-task-id"));
      expect(ids).toHaveLength(100);
      expect(ids[0]).toBe(done1000[50].task_id);
      expect(ids[99]).toBe(done1000[149].task_id);
    });
    first.rendered.unmount();

    const second = await setup();
    await userEvent.click(within(second.doneCol).getByRole("button", { name: "Show 50 earlier" }));
    await waitFor(() => {
      const ids = within(second.doneCol)
        .getAllByRole("link")
        .map((el) => el.getAttribute("data-task-id"));
      expect(ids).toHaveLength(100);
      expect(ids[0]).toBe(done1000[0].task_id);
      expect(ids[99]).toBe(done1000[99].task_id);
    });
  }, 15_000);

  it("keeps deep-linked card mounted and highlighted after filtered search results arrive (PMQA-008 scenario 1)", async () => {
    setViewportWidth(1440);
    const done1000 = Array.from({ length: 1000 }, (_, i) =>
      makeCard({
        task_id: `20261215-s1-${String(i + 1).padStart(4, "0")}`,
        title: i >= 100 ? `Done alpha #${i + 1}` : `Done other #${i + 1}`,
        state: "done",
        result: "completed",
      }),
    );
    const card500 = done1000[499];
    let releaseSearch: () => void = () => undefined;
    const searchGate = new Promise<void>((resolve) => {
      releaseSearch = resolve;
    });

    const server = defaultServer(done1000, []);
    server.on("GET", `/api/projects/${PROJECT}/tasks/${card500.task_id}`, { body: makeDetail(card500) });
    server.on("GET", BOARD, async (call) => {
      const q = (call.search.get("q") ?? "").toLowerCase();
      if (q === "alpha") {
        await searchGate;
        const matched = done1000.filter((c) => c.title.toLowerCase().includes(q));
        return { body: makeBoard(matched, { query: q }) };
      }
      return { body: makeBoard(done1000, { query: "" }) };
    });

    await renderApp(server, `#/task/${card500.task_id}`);
    expect(await screen.findByRole("heading", { level: 2, name: card500.title })).toBeInTheDocument();
    expect(column("Done").querySelector(`[data-task-id="${card500.task_id}"][aria-current="true"]`)).not.toBeNull();

    fireEvent.change(screen.getByRole("searchbox", { name: "Search tasks" }), { target: { value: "alpha" } });
    await waitFor(() => expect(server.callsTo("GET", BOARD).some((c) => c.search.get("q") === "alpha")).toBe(true));

    releaseSearch();
    await waitFor(() => {
      const doneCol = column("Done");
      expect(within(doneCol).getByText("900")).toBeInTheDocument();
      const target = doneCol.querySelector(`[data-task-id="${card500.task_id}"]`);
      expect(target).not.toBeNull();
      expect(target).toHaveAttribute("aria-current", "true");
      expect(target).toHaveClass("is-highlighted");
      expect(within(doneCol).getAllByRole("link").length).toBeLessThanOrEqual(50);
    });
    expect(window.location.hash).toBe(`#/task/${card500.task_id}`);
  }, 15_000);

  it("remounts and highlights open detail card when moved past index 50 in another column (PMQA-008 scenario 2)", async () => {
    setViewportWidth(1440);
    const backlog50 = Array.from({ length: 50 }, (_, i) =>
      makeCard({
        task_id: `20261215-bl-${String(i + 1).padStart(3, "0")}`,
        title: `Newer backlog #${i + 1}`,
        state: "backlog",
      }),
    );
    const todoCard = makeCard({
      task_id: "20261215-moved-todo-task",
      title: "Todo card moved to backlog",
      state: "todo",
      revision: 4,
    });
    let moved = false;
    const server = defaultServer([...backlog50, todoCard], []);
    server.on("GET", BOARD, () => {
      const tasks = moved
        ? [...backlog50, { ...todoCard, state: "backlog", revision: 5 }]
        : [...backlog50, todoCard];
      return { body: makeBoard(tasks, { query: "" }) };
    });
    server.on("GET", `/api/projects/${PROJECT}/tasks/${todoCard.task_id}`, () => {
      const current = moved ? { ...todoCard, state: "backlog", revision: 5 } : todoCard;
      return { body: makeDetail(current, { available_actions: moved ? ["pick"] : ["backlog"] }) };
    });
    server.on("POST", `/api/projects/${PROJECT}/tasks/${todoCard.task_id}/move`, () => {
      moved = true;
      return { body: { task_id: todoCard.task_id, state: "backlog", revision: 5 } };
    });

    await renderApp(server, `#/task/${todoCard.task_id}`);
    expect(await screen.findByRole("heading", { level: 2, name: todoCard.title })).toBeInTheDocument();
    expect(column("To do").querySelector(`[data-task-id="${todoCard.task_id}"][aria-current="true"]`)).not.toBeNull();

    const panel = screen.getByRole("complementary", { name: "Task details" });
    await userEvent.click(within(panel).getByRole("button", { name: "More actions" }));
    await userEvent.click(within(screen.getByRole("menu", { name: "More actions" })).getByRole("menuitem", { name: "Return to Backlog" }));

    await waitFor(() => {
      const backlogCol = column("Backlog");
      expect(within(backlogCol).getByText("51")).toBeInTheDocument();
      const target = backlogCol.querySelector(`[data-task-id="${todoCard.task_id}"]`);
      expect(target).not.toBeNull();
      expect(target).toHaveAttribute("aria-current", "true");
      expect(target).toHaveClass("is-highlighted");
      expect(within(backlogCol).getAllByRole("link").length).toBeLessThanOrEqual(50);
    });
    expect(window.location.hash).toBe(`#/task/${todoCard.task_id}`);
  }, 15_000);

  it("clears stale keyboard selection from hidden columns when shrinking to narrow viewport", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });

    setViewportWidth(900);
    await renderApp(defaultServer([BETA, DELTA], []));

    fireEvent.keyDown(window, { key: "j" });
    expect(document.querySelector(`[data-task-id="${BETA.task_id}"][data-selected="true"]`)).not.toBeNull();

    setViewportWidth(390);
    await waitFor(() => expect(screen.getByRole("region", { name: /^Working/ })).toBeInTheDocument());
    expect(screen.queryByRole("region", { name: /^To do/ })).not.toBeInTheDocument();

    fireEvent.keyDown(window, { key: "y" });
    expect(writeText).not.toHaveBeenCalled();

    fireEvent.keyDown(window, { key: "Enter" });
    expect(window.location.hash).not.toBe(`#/task/${BETA.task_id}`);
    expect(screen.queryByRole("heading", { level: 2, name: BETA.title })).not.toBeInTheDocument();
  });

  it("debounces the search box by 300 ms and sends it as q", async () => {
    const server = defaultServer();
    await renderApp(server);
    const initial = server.callsTo("GET", BOARD).length;
    fireEvent.change(screen.getByRole("searchbox", { name: "Search tasks" }), { target: { value: "del" } });
    await new Promise((resolve) => setTimeout(resolve, 150));
    expect(server.callsTo("GET", BOARD)).toHaveLength(initial);
    await waitFor(() => expect(server.callsTo("GET", BOARD)).toHaveLength(initial + 1));
    expect(server.callsTo("GET", BOARD).at(-1)?.search.get("q")).toBe("del");
    await waitFor(() => expect(screen.queryByText(ALPHA.title)).not.toBeInTheDocument());
    expect(screen.getByText(DELTA.title)).toBeInTheDocument();
  });

  it("explains an empty search result", async () => {
    await renderApp(defaultServer());
    fireEvent.change(screen.getByRole("searchbox", { name: "Search tasks" }), { target: { value: "nothing-matches" } });
    expect(await screen.findByText("No tasks match “nothing-matches”.")).toBeInTheDocument();
  });

  it("shows an error state with retry and recovers", async () => {
    const server = defaultServer();
    let fail = true;
    server.on("GET", BOARD, () => (fail ? failure(500, "internal", "boom") : { body: makeBoard(ACTIVE_CARDS) }));
    await renderApp(server, "", false);
    expect(await screen.findByText("Could not load the board: boom")).toBeInTheDocument();
    fail = false;
    await userEvent.click(screen.getByRole("button", { name: "Retry" }));
    expect(await screen.findByRole("group", { name: "Board" })).toBeInTheDocument();
    expect(screen.queryByText(/Could not load the board/)).not.toBeInTheDocument();
  });

  it("ignores a stale board response that arrives after a newer one", async () => {
    const server = defaultServer();
    let releaseFirst: () => void = () => undefined;
    const gate = new Promise<void>((resolve) => {
      releaseFirst = resolve;
    });
    await renderApp(server);
    server.on("GET", BOARD, async (call) => {
      const q = call.search.get("q") ?? "";
      if (q === "alp") {
        await gate;
        return { body: makeBoard([ALPHA]) };
      }
      return { body: makeBoard([DELTA]) };
    });
    fireEvent.change(screen.getByRole("searchbox", { name: "Search tasks" }), { target: { value: "alp" } });
    await waitFor(() => expect(server.callsTo("GET", BOARD).at(-1)?.search.get("q")).toBe("alp"));
    fireEvent.change(screen.getByRole("searchbox", { name: "Search tasks" }), { target: { value: "del" } });
    await waitFor(() => expect(screen.queryByText(ALPHA.title)).not.toBeInTheDocument());
    expect(screen.getByText(DELTA.title)).toBeInTheDocument();
    releaseFirst();
    await new Promise((resolve) => setTimeout(resolve, 50));
    expect(screen.queryByText(ALPHA.title)).not.toBeInTheDocument();
    expect(screen.getByText(DELTA.title)).toBeInTheDocument();
  });

  it("shows an empty-board message when the project has no tasks", async () => {
    await renderApp(defaultServer([], []));
    expect(screen.getByText("There are no tasks in this project yet.")).toBeInTheDocument();
    expect(screen.getAllByText("No tasks")).toHaveLength(5);
  });
});

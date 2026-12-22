import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it, vi } from "vitest";
import { splitActions } from "../components/ActionBar";
import { ALPHA, BETA, DELTA, PROJECT, ZETA, makeBoard, makeCard, makeDetail, makeMeta } from "../test/fixtures";
import { defaultServer, failure } from "../test/mocks";
import { renderApp } from "../test/render";
import { setViewportWidth } from "../test/viewport";

const BASE = `/api/projects/${PROJECT}`;

describe("splitActions", () => {
  it("picks start then talk for backlog and todo, focus for other states, and sorts secondary actions", () => {
    expect(splitActions("backlog", ["trash", "pick", "start", "archive"])).toEqual({
      primary: "start",
      secondary: ["pick", "archive", "trash"],
    });
    expect(splitActions("backlog", ["archive", "talk", "pick", "trash"])).toEqual({
      primary: "talk",
      secondary: ["pick", "archive", "trash"],
    });
    expect(splitActions("todo", ["backlog", "start", "trash"])).toEqual({
      primary: "start",
      secondary: ["backlog", "trash"],
    });
    expect(splitActions("todo", ["focus", "backlog", "archive"])).toEqual({
      primary: null,
      secondary: ["backlog", "focus", "archive"],
    });
    expect(splitActions("working", ["archive", "focus", "trash"])).toEqual({
      primary: "focus",
      secondary: ["archive", "trash"],
    });
    expect(splitActions("review", ["focus", "archive"])).toEqual({
      primary: "focus",
      secondary: ["archive"],
    });
    expect(splitActions("done", ["archive", "trash"])).toEqual({
      primary: null,
      secondary: ["archive", "trash"],
    });
    expect(splitActions("archived", [])).toEqual({ primary: null, secondary: [] });
  });
});

describe("card detail", () => {
  it("renders layout in Spec 7 order with status card, sections, acceptance progress, and Details at bottom", async () => {
    const server = defaultServer();
    server.on("GET", `${BASE}/tasks/${DELTA.task_id}`, {
      body: makeDetail(DELTA, {
        submitter: "dualface",
        assignee: "alice",
        created_at: "2026-12-14T08:00:00Z",
        started_at: "2026-12-15T09:00:00Z",
        acceptance: { done: 2, total: 5 },
        sections: [
          { key: "GOAL", title: "GOAL", html: "<p>Goal details</p>" },
          { key: "EXPECTED_OUTCOME", title: "EXPECTED_OUTCOME", html: "<p>Expected result</p>" },
          { key: "ACCEPTANCE_CRITERIA", title: "ACCEPTANCE_CRITERIA", html: "<ul><li>One</li></ul>" },
          { key: "USER_DECISIONS", title: "USER_DECISIONS", html: "<p>Approved</p>" },
          { key: "SUMMARY", title: "SUMMARY", html: "<p>Done summary</p>" },
          { key: "THREAT_MODEL", title: "THREAT_MODEL", html: "<p>Threat body</p>" },
          { key: "OUT_OF_SCOPE", title: "OUT_OF_SCOPE", html: "<p>Not in scope</p>" },
          { key: "DISCUSSION", title: "DISCUSSION", html: "<p>Discussion notes</p>" },
          { key: "IMPLEMENTATION", title: "IMPLEMENTATION", html: "<p>Impl notes</p>" },
          { key: "REVIEWS", title: "REVIEWS", html: "<p>Review notes</p>" },
          { key: "DECISIONS", title: "DECISIONS", html: "<p>Decision index</p>" },
          { key: "CONTRACT_DECISIONS", title: "CONTRACT_DECISIONS", html: "<p>Contract diff</p>" },
          { key: "CONFIRMATIONS", title: "CONFIRMATIONS", html: "<p>Confirm note</p>" },
          { key: "", title: "Custom Appendix", html: "<p>Extra info</p>" },
        ],
        available_actions: ["focus", "archive", "trash"],
      }),
    });

    await renderApp(server);
    await userEvent.click(screen.getByRole("link", { name: /Delta running work/ }));
    expect(window.location.hash).toBe(`#/task/${DELTA.task_id}`);
    const panel = await screen.findByRole("complementary", { name: "Task details" });

    expect(await within(panel).findByRole("heading", { level: 2, name: DELTA.title })).toBeInTheDocument();
    expect(within(panel).getByText(DELTA.task_id)).toBeInTheDocument();

    const statusSection = within(panel).getByRole("region", { name: "Task status" });
    expect(within(statusSection).getByText(/Running/)).toBeInTheDocument();
    expect(within(statusSection).getByText("agy · center5900")).toBeInTheDocument();
    expect(within(statusSection).getByRole("button", { name: "Open agent window" })).toBeInTheDocument();

    const progress = within(panel).getByRole("progressbar", { name: /2 of 5/ });
    expect(progress).toHaveAttribute("aria-valuenow", "2");
    expect(progress).toHaveAttribute("aria-valuemax", "5");
    expect(within(panel).getByText("2 / 5")).toBeInTheDocument();

    expect(within(panel).getByRole("heading", { level: 3, name: "Goal" })).toBeInTheDocument();
    expect(within(panel).getByText("Goal details")).toBeVisible();
    expect(within(panel).getByRole("heading", { level: 3, name: "Expected outcome" })).toBeInTheDocument();
    expect(within(panel).getByRole("heading", { level: 3, name: "Acceptance criteria" })).toBeInTheDocument();
    expect(within(panel).getByRole("heading", { level: 3, name: "User decisions" })).toBeInTheDocument();
    expect(within(panel).getByRole("heading", { level: 3, name: "Summary" })).toBeInTheDocument();

    const collapsedLabels = [
      "Threat model",
      "Out of scope",
      "Discussion",
      "Implementation",
      "Reviews",
      "Decisions",
      "Contract decisions",
      "Confirmations",
      "Custom Appendix",
    ];
    for (const label of collapsedLabels) {
      const btn = within(panel).getByRole("button", { name: label });
      expect(btn).toHaveAttribute("aria-expanded", "false");
    }
    expect(within(panel).getByText("Extra info")).not.toBeVisible();
    await userEvent.click(within(panel).getByRole("button", { name: "Custom Appendix" }));
    expect(within(panel).getByText("Extra info")).toBeVisible();

    const infoSection = within(panel).getByRole("region", { name: "Details" });
    expect(within(infoSection).getByText("Feature")).toBeInTheDocument();
    expect(within(infoSection).getByText("Frontier")).toBeInTheDocument();
    expect(within(infoSection).getByText("Critical")).toBeInTheDocument();
    expect(within(infoSection).getByText("M")).toBeInTheDocument();
    expect(within(infoSection).getByText("dualface")).toBeInTheDocument();
    expect(within(infoSection).getByText("alice")).toBeInTheDocument();
    expect(within(infoSection).getByText("agy · center5900")).toBeInTheDocument();
    expect(within(infoSection).queryByText("Completed")).not.toBeInTheDocument();

    const tablist = within(panel).getByRole("tablist", { name: "Task sections" });
    expect(statusSection.compareDocumentPosition(tablist) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(tablist.compareDocumentPosition(infoSection) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();

    expect(server.callsTo("GET", `${BASE}/tasks/${DELTA.task_id}`)[0].search.get("lang")).toBe("en");
  });

  it("hides acceptance progress when there are no acceptance items", async () => {
    const server = defaultServer();
    server.on("GET", `${BASE}/tasks/${ALPHA.task_id}`, { body: makeDetail(ALPHA, { acceptance: { done: 0, total: 0 } }) });
    await renderApp(server, `#/task/${ALPHA.task_id}`);
    const panel = await screen.findByRole("complementary", { name: "Task details" });
    await within(panel).findByText("Spec body text");
    expect(within(panel).queryByRole("progressbar")).not.toBeInTheDocument();
  });

  it("restores focus to the card link in the board when detail closes across wide, medium, and narrow tiers", async () => {
    setViewportWidth(1440);
    const first = await renderApp(defaultServer(), `#/task/${ALPHA.task_id}`);
    await screen.findByRole("heading", { level: 2, name: ALPHA.title });
    await userEvent.click(screen.getByRole("button", { name: "Close" }));
    expect(window.location.hash).toBe("#/");
    await waitFor(() => expect(screen.queryByRole("complementary", { name: "Task details" })).not.toBeInTheDocument());
    expect(document.querySelector(`[data-task-id="${ALPHA.task_id}"]`)).toHaveFocus();
    first.unmount();

    setViewportWidth(900);
    const second = await renderApp(defaultServer(), `#/task/${ALPHA.task_id}`);
    const overlay = await screen.findByRole("dialog", { name: "Task details" });
    expect(overlay).toHaveAttribute("aria-modal", "true");
    await userEvent.tab();
    expect(overlay.contains(document.activeElement)).toBe(true);
    const scrim = document.querySelector(".detail-scrim");
    expect(scrim).not.toBeNull();
    fireEvent.mouseDown(scrim!);
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Task details" })).not.toBeInTheDocument());
    expect(document.querySelector(`[data-task-id="${ALPHA.task_id}"]`)).toHaveFocus();
    second.unmount();

    setViewportWidth(390);
    await renderApp(defaultServer(), `#/task/${ALPHA.task_id}`);
    await screen.findByRole("heading", { level: 2, name: ALPHA.title });
    const backBtn = screen.getByRole("button", { name: "Back to board" });
    expect(screen.queryByRole("button", { name: "Close" })).not.toBeInTheDocument();
    await userEvent.click(backBtn);
    await waitFor(() => expect(window.location.hash).toBe("#/"));
    expect(document.querySelector(`[data-task-id="${ALPHA.task_id}"]`)).toHaveFocus();
  });

  it("shows unsatisfied prerequisites with title and state and opens the clicked prerequisite", async () => {
    const server = defaultServer();
    server.on("GET", `${BASE}/tasks/${ALPHA.task_id}`, {
      body: makeDetail(ALPHA, {
        flow: { role: "standalone", status: "active", host: "center5900", start: { state: "waiting", attempt: 1, reason: "awaiting_completion" }, action: "kander start status" },
        prerequisites: [
          { task_id: ZETA.task_id, title: ZETA.title, state: "done", satisfied: true },
          { task_id: BETA.task_id, title: BETA.title, state: "todo", satisfied: false },
        ],
      }),
    });
    await renderApp(server, `#/task/${ALPHA.task_id}`);
    const panel = await screen.findByRole("complementary", { name: "Task details" });
    const statusSection = await within(panel).findByRole("region", { name: "Task status" });
    expect(within(statusSection).getByText("Queued · Waiting for prerequisite")).toBeInTheDocument();
    expect(within(statusSection).getByText("Authorized to auto-start on center5900")).toBeInTheDocument();
    expect(within(statusSection).queryByText(ZETA.title)).not.toBeInTheDocument();

    const prereqLink = within(statusSection).getByRole("link", { name: /Beta one/ });
    expect(within(prereqLink).getByText("To do")).toBeInTheDocument();
    await userEvent.click(prereqLink);
    expect(window.location.hash).toBe(`#/task/${BETA.task_id}`);
    expect(await within(panel).findByRole("heading", { level: 2, name: BETA.title })).toBeInTheDocument();
  });

  it("orders More menu items per Spec 7, hides Copy command without flow.action, and opens source/github-issue.json from More menu", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });

    const server = defaultServer();
    server.on("GET", `${BASE}/tasks/${ALPHA.task_id}`, {
      body: makeDetail(ALPHA, {
        available_actions: ["start", "pick", "backlog", "archive", "trash"],
        flow: undefined,
      }),
    });
    const first = await renderApp(server, `#/task/${ALPHA.task_id}`);
    const panel = await screen.findByRole("complementary", { name: "Task details" });
    await within(panel).findByRole("heading", { level: 2, name: ALPHA.title });

    await userEvent.click(within(panel).getByRole("button", { name: "More actions" }));
    const menu1 = screen.getByRole("menu", { name: "More actions" });
    expect(within(menu1).getAllByRole("menuitem").map((item) => item.textContent)).toEqual([
      "Move to To do",
      "Return to Backlog",
      "Copy task ID",
      "Source Issue JSON",
      "Archive",
      "Move to Trash",
    ]);
    expect(within(menu1).getByRole("separator")).toBeInTheDocument();
    expect(within(menu1).getByRole("menuitem", { name: "Move to Trash" })).toHaveClass("ui-menu-item-danger");

    await userEvent.click(within(menu1).getByRole("menuitem", { name: "Source Issue JSON" }));
    const sheet = await screen.findByRole("dialog", { name: "Source Issue JSON" });
    const rawJson = await within(sheet).findByText('{"number":42}');
    expect(rawJson.tagName).toBe("PRE");
    expect(server.callsTo("GET", `${BASE}/tasks/${ALPHA.task_id}/documents/source/github-issue.json`)).toHaveLength(1);
    await userEvent.keyboard("{Escape}");
    first.unmount();

    server.on("GET", `${BASE}/tasks/${ALPHA.task_id}`, {
      body: makeDetail(ALPHA, {
        available_actions: ["start", "pick", "archive", "trash"],
        flow: { role: "standalone", status: "active", action: "kander next 20261215-alpha-task" },
      }),
    });
    await renderApp(server, `#/task/${ALPHA.task_id}`);
    const panel2 = await screen.findByRole("complementary", { name: "Task details" });
    await within(panel2).findByRole("heading", { level: 2, name: ALPHA.title });
    await userEvent.click(within(panel2).getByRole("button", { name: "More actions" }));
    const menu2 = screen.getByRole("menu", { name: "More actions" });
    expect(within(menu2).getAllByRole("menuitem").map((item) => item.textContent)).toEqual([
      "Move to To do",
      "Copy task ID",
      "Copy command",
      "Source Issue JSON",
      "Archive",
      "Move to Trash",
    ]);
    await userEvent.click(within(menu2).getByRole("menuitem", { name: "Copy command" }));
    expect(writeText).toHaveBeenCalledWith("kander next 20261215-alpha-task");
    expect(await screen.findByText("Copied command.")).toBeInTheDocument();
  });

  it("uses readable document segment labels, excludes source/github-issue.json from tabs, and supports Arrow/Home/End keys", async () => {
    const server = defaultServer();
    server.on("GET", `${BASE}/tasks/${ALPHA.task_id}`, {
      body: makeDetail(ALPHA, {
        documents: [
          { path: "spec.md", label: "spec.md" },
          { path: "plan.md", label: "plan.md" },
          { path: "report.md", label: "report.md" },
          { path: "request.md", label: "request.md" },
          { path: "source/github-issue.md", label: "source/github-issue.md" },
          { path: "source/github-issue.json", label: "source/github-issue.json" },
        ],
      }),
    });
    await renderApp(server, `#/task/${ALPHA.task_id}`);
    const tabs = await screen.findByRole("tablist", { name: "Task sections" });
    expect(within(tabs).getAllByRole("tab").map((tab) => tab.textContent)).toEqual([
      "Overview",
      "Plan",
      "Report",
      "Request",
      "Source Issue",
      "Decisions2",
      "Activity",
    ]);
    const overview = within(tabs).getByRole("tab", { name: "Overview" });
    expect(overview).toHaveAttribute("aria-selected", "true");
    overview.focus();
    fireEvent.keyDown(overview, { key: "ArrowRight" });
    const plan = within(tabs).getByRole("tab", { name: "Plan" });
    expect(plan).toHaveAttribute("aria-selected", "true");
    expect(plan).toHaveFocus();
    expect(await screen.findByRole("heading", { level: 1, name: "Document plan.md" })).toBeInTheDocument();

    fireEvent.keyDown(plan, { key: "End" });
    const activity = within(tabs).getByRole("tab", { name: "Activity" });
    expect(activity).toHaveAttribute("aria-selected", "true");
    expect(activity).toHaveFocus();

    fireEvent.keyDown(activity, { key: "Home" });
    expect(overview).toHaveAttribute("aria-selected", "true");
    expect(overview).toHaveFocus();
  });

  it("never renders raw text as html when the server sends no sections", async () => {
    const server = defaultServer();
    server.on("GET", `${BASE}/tasks/${ALPHA.task_id}`, { body: makeDetail(ALPHA, { sections: [], text: "<b>literal</b> text" }) });
    await renderApp(server, `#/task/${ALPHA.task_id}`);
    const literal = await screen.findByText("<b>literal</b> text");
    expect(literal.tagName).toBe("PRE");
    expect(document.querySelector("b")).toBeNull();
  });

  it("shows readable labels for decisions and activity events, keeps unknown fallbacks, and loads older events", async () => {
    const server = defaultServer();
    server.on("GET", `${BASE}/tasks/${ALPHA.task_id}`, {
      body: makeDetail(ALPHA, {
        decisions: [
          {
            id: "d1",
            kind: "human",
            created_at: "2026-12-14T08:00:00Z",
            question: "Ship it?",
            answer: "Yes, ship",
            recorded_by: "dualface",
            channel: "pane",
            schema: 1,
            task_id: ALPHA.task_id,
          },
          {
            kind: "leader",
            reason: "Scope trimmed",
            authorization: { granted_by: "dualface", date: "2026-12-22", wording: "Proceed" },
            nested: { a: 1 },
          },
          {},
        ],
      }),
    });
    server.on("GET", `${BASE}/events/history`, (call) => {
      if (call.search.get("before") === "41") {
        return {
          body: {
            has_more: false,
            events: [
              { seq: 40, type: "task.created", task_id: ALPHA.task_id, actor: "older-actor", at: "2026-12-10T00:00:00Z" },
              { seq: 39, type: "custom.unknown_event", task_id: ALPHA.task_id, at: "2026-12-09T00:00:00Z" },
            ],
          },
        };
      }
      return {
        body: {
          has_more: true,
          next_before_seq: 41,
          events: [{ seq: 50, type: "task.moved", task_id: ALPHA.task_id, state: "todo", revision: 9, actor: "newer-actor", at: "2026-12-15T00:00:00Z" }],
        },
      };
    });

    await renderApp(server, `#/task/${ALPHA.task_id}`);
    await userEvent.click(await screen.findByRole("tab", { name: /Decisions/ }));
    const first = screen.getByTestId("decision-0");
    expect(within(first).getByText("User decision")).toBeInTheDocument();
    expect(within(first).getByText("Question")).toBeInTheDocument();
    expect(within(first).getByText("Yes, ship")).toBeInTheDocument();
    expect(within(first).getByText("Recorded by")).toBeInTheDocument();
    expect(within(first).getByText("Terminal pane")).toBeInTheDocument();
    expect(within(first).queryByText("schema")).not.toBeInTheDocument();
    const second = screen.getByTestId("decision-1");
    expect(within(second).getByText("Leader decision")).toBeInTheDocument();
    expect(within(second).getByText("Authorization")).toBeInTheDocument();
    expect(within(second).getByText(/dualface · 2026-12-22/)).toBeInTheDocument();
    expect(within(second).getByText('{"a":1}')).toBeInTheDocument();
    expect(within(screen.getByTestId("decision-2")).getByText("This decision record has no details.")).toBeInTheDocument();

    await userEvent.click(screen.getByRole("tab", { name: "Activity" }));
    expect(await screen.findByText("Status changed")).toBeInTheDocument();
    expect(screen.getByText("newer-actor")).toBeInTheDocument();
    expect(screen.getByText("r9")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Load older activity" }));
    expect(await screen.findByText("Task created")).toBeInTheDocument();
    expect(screen.getByText("custom.unknown_event")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Load older activity" })).not.toBeInTheDocument();
  });

  it("displays handoff chain links, ordered members, authorization ID, summary, and collapsible report", async () => {
    const server = defaultServer();
    server.on("GET", `${BASE}/tasks/${ALPHA.task_id}`, {
      body: makeDetail(ALPHA, {
        flow: {
          role: "head",
          members: [ALPHA.task_id, BETA.task_id, DELTA.task_id, ZETA.task_id],
          next: BETA.task_id,
          tail: ZETA.task_id,
          authorization: "sa-chain-001",
          summary: "stage 2 of 4",
          host: "center5900",
          status: "active",
          action: "kander start status",
        },
        handoff_report: "Completed stage 1 successfully.",
      }),
    });
    await renderApp(server, `#/task/${ALPHA.task_id}`);
    const panel = await screen.findByRole("complementary", { name: "Task details" });
    const handoff = await within(panel).findByRole("region", { name: "Handoff" });
    expect(within(handoff).getByText("sa-chain-001")).toBeInTheDocument();
    expect(within(handoff).getByText("stage 2 of 4")).toBeInTheDocument();
    const membersEl = handoff.querySelector(".detail-handoff-members");
    expect(membersEl).not.toBeNull();
    const memberOrder = Array.from(membersEl!.querySelectorAll(".detail-handoff-member-item")).map((el) =>
      el.textContent?.replace(/^\s*→\s*/, "").trim(),
    );
    expect(memberOrder).toEqual([ALPHA.task_id, BETA.task_id, DELTA.task_id, ZETA.task_id]);

    const reportToggle = within(panel).getByRole("button", { name: "Handoff report" });
    expect(reportToggle).toHaveAttribute("aria-expanded", "false");
    await userEvent.click(reportToggle);
    expect(within(panel).getByText("Completed stage 1 successfully.")).toBeVisible();

    await userEvent.click(within(membersEl as HTMLElement).getByRole("button", { name: DELTA.task_id }));
    expect(window.location.hash).toBe(`#/task/${DELTA.task_id}`);
  });

  it("wraps Tab and Shift+Tab at the selected tab in medium overlay without escaping to tabindex=-1 tabs (PMQA-001)", async () => {
    setViewportWidth(900);
    const server = defaultServer();
    server.on("GET", `${BASE}/tasks/${BETA.task_id}`, {
      body: makeDetail(BETA, {
        available_actions: ["backlog"],
        documents: [{ path: "spec.md", label: "spec.md" }],
        decisions: [],
      }),
    });
    await renderApp(server, `#/task/${BETA.task_id}`);
    const overlay = await screen.findByRole("dialog", { name: "Task details" });
    const decisionsTab = await within(overlay).findByRole("tab", { name: /Decisions/ });
    await userEvent.click(decisionsTab);
    expect(decisionsTab).toHaveAttribute("aria-selected", "true");
    decisionsTab.focus();
    expect(decisionsTab).toHaveFocus();

    const moreBtn = within(overlay).getByRole("button", { name: "More actions" });
    fireEvent.keyDown(decisionsTab, { key: "Tab" });
    expect(moreBtn).toHaveFocus();

    fireEvent.keyDown(moreBtn, { key: "Tab", shiftKey: true });
    expect(decisionsTab).toHaveFocus();
  });

  it("dismisses medium detail overlay and focuses board search on / (PMQA-002)", async () => {
    setViewportWidth(900);
    await renderApp(defaultServer(), `#/task/${ALPHA.task_id}`);
    const overlay = await screen.findByRole("dialog", { name: "Task details" });
    const closeBtn = within(overlay).getByRole("button", { name: "Close" });
    closeBtn.focus();

    fireEvent.keyDown(closeBtn, { key: "/" });
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Task details" })).not.toBeInTheDocument());
    const searchInput = screen.getByRole("searchbox", { name: "Search tasks" });
    await waitFor(() => expect(searchInput).toHaveFocus());
    await userEvent.type(searchInput, "beta");
    expect(searchInput).toHaveValue("beta");
  });

  it("scrolls the routed card into view when navigating back from another selected card (PMQA-003)", async () => {
    setViewportWidth(1440);
    const scrolledIds: string[] = [];
    const origScrollIntoView = Element.prototype.scrollIntoView;
    Element.prototype.scrollIntoView = function () {
      const id = (this as HTMLElement).dataset?.taskId;
      if (id) {
        scrolledIds.push(id);
      }
    };
    try {
      await renderApp(defaultServer());
      await userEvent.click(screen.getByRole("link", { name: /Zeta finished/ }));
      await screen.findByRole("heading", { level: 2, name: ZETA.title });

      await userEvent.click(screen.getByRole("link", { name: /Alpha backlog item/ }));
      await screen.findByRole("heading", { level: 2, name: ALPHA.title });

      scrolledIds.length = 0;
      act(() => {
        window.location.hash = `#/task/${ZETA.task_id}`;
        window.dispatchEvent(new HashChangeEvent("hashchange"));
      });
      await screen.findByRole("heading", { level: 2, name: ZETA.title });
      await waitFor(() => expect(scrolledIds).toContain(ZETA.task_id));
    } finally {
      Element.prototype.scrollIntoView = origScrollIntoView;
    }
  });

  it("renders, scrolls, and restores focus to card 120 after prerequisite jump and browser back (PMQA-006 scenario 1)", async () => {
    setViewportWidth(1440);
    const todo120 = Array.from({ length: 120 }, (_, i) =>
      makeCard({
        task_id: `20261222-todo-${String(i + 1).padStart(3, "0")}`,
        title: `Todo card #${i + 1}`,
        state: "todo",
      }),
    );
    const cardB = todo120[0];
    const cardA = todo120[119];
    const server = defaultServer(todo120, []);
    server.on("GET", `${BASE}/tasks/${cardA.task_id}`, {
      body: makeDetail(cardA, {
        prerequisites: [{ task_id: cardB.task_id, title: cardB.title, state: "todo", satisfied: false }],
      }),
    });
    server.on("GET", `${BASE}/tasks/${cardB.task_id}`, { body: makeDetail(cardB) });

    const scrolledIds: string[] = [];
    const origScrollIntoView = Element.prototype.scrollIntoView;
    Element.prototype.scrollIntoView = function () {
      const id = (this as HTMLElement).dataset?.taskId;
      if (id) {
        scrolledIds.push(id);
      }
    };
    try {
      await renderApp(server, `#/task/${cardA.task_id}`);
      const panel = await screen.findByRole("complementary", { name: "Task details" });
      await within(panel).findByRole("heading", { level: 2, name: cardA.title });
      expect(document.querySelector(`.board [data-task-id="${cardA.task_id}"]`)).not.toBeNull();

      await userEvent.click(within(panel).getByRole("link", { name: new RegExp(cardB.title) }));
      await within(panel).findByRole("heading", { level: 2, name: cardB.title });
      expect(document.querySelector(`.board [data-task-id="${cardB.task_id}"]`)).not.toBeNull();

      scrolledIds.length = 0;
      act(() => {
        window.location.hash = `#/task/${cardA.task_id}`;
        window.dispatchEvent(new HashChangeEvent("hashchange"));
      });
      await within(panel).findByRole("heading", { level: 2, name: cardA.title });
      const linkA = document.querySelector(`.board [data-task-id="${cardA.task_id}"]`) as HTMLElement | null;
      expect(linkA).not.toBeNull();
      await waitFor(() => expect(scrolledIds.at(-1)).toBe(cardA.task_id));

      await userEvent.click(within(panel).getByRole("button", { name: "Close" }));
      await waitFor(() => expect(screen.queryByRole("complementary", { name: "Task details" })).not.toBeInTheDocument());
      expect(document.querySelector(`.board [data-task-id="${cardA.task_id}"]`)).toHaveFocus();
    } finally {
      Element.prototype.scrollIntoView = origScrollIntoView;
    }
  });

  it("keeps routed card as final scroll target on archive toggle and shared search after browser back (PMQA-006 scenario 2)", async () => {
    setViewportWidth(1440);
    const doneA = makeCard({ ...ZETA, title: "Shared keyword done A" });
    const backlogB = makeCard({ ...ALPHA, title: "Shared keyword backlog B" });
    const archivedCard = makeCard({ task_id: "20261222-arch-1", title: "Archived item", state: "archived" });
    const server = defaultServer([backlogB, BETA, DELTA, doneA], [archivedCard]);
    server.on("GET", `${BASE}/board`, (call) => {
      const q = (call.search.get("q") ?? "").toLowerCase();
      const inc = call.search.get("include_archived") === "true";
      const pool = inc ? [backlogB, BETA, DELTA, doneA, archivedCard] : [backlogB, BETA, DELTA, doneA];
      const filtered = q ? pool.filter((c) => c.title.toLowerCase().includes(q)) : pool;
      return { body: makeBoard(filtered, { include_archived: inc, query: q }) };
    });
    server.on("GET", `${BASE}/tasks/${doneA.task_id}`, { body: makeDetail(doneA) });
    server.on("GET", `${BASE}/tasks/${backlogB.task_id}`, { body: makeDetail(backlogB) });

    const scrolledIds: string[] = [];
    const origScrollIntoView = Element.prototype.scrollIntoView;
    Element.prototype.scrollIntoView = function () {
      const id = (this as HTMLElement).dataset?.taskId;
      if (id) {
        scrolledIds.push(id);
      }
    };
    try {
      await renderApp(server);
      await userEvent.click(screen.getByRole("link", { name: /Shared keyword done A/ }));
      await screen.findByRole("heading", { level: 2, name: doneA.title });

      await userEvent.click(screen.getByRole("link", { name: /Shared keyword backlog B/ }));
      await screen.findByRole("heading", { level: 2, name: backlogB.title });

      act(() => {
        window.location.hash = `#/task/${doneA.task_id}`;
        window.dispatchEvent(new HashChangeEvent("hashchange"));
      });
      await screen.findByRole("heading", { level: 2, name: doneA.title });

      scrolledIds.length = 0;
      fireEvent.keyDown(window, { key: "a" });
      await screen.findByRole("region", { name: /^Archived/ });
      await waitFor(() => expect(scrolledIds.at(-1)).toBe(doneA.task_id));

      scrolledIds.length = 0;
      fireEvent.change(screen.getByRole("searchbox", { name: "Search tasks" }), { target: { value: "shared keyword" } });
      await waitFor(() => expect(server.callsTo("GET", `${BASE}/board`).some((c) => c.search.get("q") === "shared keyword")).toBe(true));
      await waitFor(() => expect(scrolledIds.at(-1)).toBe(doneA.task_id));
    } finally {
      Element.prototype.scrollIntoView = origScrollIntoView;
    }
  });

  it("scrolls keyboard-selected search results when open detail card is filtered out (PMQA-009)", async () => {
    setViewportWidth(1440);
    const backlogA = makeCard({ ...ALPHA, title: "Backlog only A" });
    const todoB = makeCard({ ...BETA, title: "Shared result B" });
    const doneC = makeCard({ ...ZETA, title: "Shared result C" });
    const server = defaultServer([backlogA, todoB, doneC], []);
    server.on("GET", `${BASE}/board`, (call) => {
      const q = (call.search.get("q") ?? "").toLowerCase();
      const pool = [backlogA, todoB, doneC];
      const filtered = q ? pool.filter((c) => c.title.toLowerCase().includes(q)) : pool;
      return { body: makeBoard(filtered, { query: q }) };
    });
    server.on("GET", `${BASE}/tasks/${backlogA.task_id}`, { body: makeDetail(backlogA) });

    const scrolledIds: string[] = [];
    const origScrollIntoView = Element.prototype.scrollIntoView;
    Element.prototype.scrollIntoView = function () {
      const id = (this as HTMLElement).dataset?.taskId;
      if (id) {
        scrolledIds.push(id);
      }
    };
    try {
      await renderApp(server, `#/task/${backlogA.task_id}`);
      const panel = await screen.findByRole("complementary", { name: "Task details" });
      await within(panel).findByRole("heading", { level: 2, name: backlogA.title });

      const searchBox = screen.getByRole("searchbox", { name: "Search tasks" });
      fireEvent.change(searchBox, { target: { value: "shared" } });
      await waitFor(() => expect(document.querySelector(`.board [data-task-id="${backlogA.task_id}"]`)).toBeNull());
      expect(document.querySelector(`.board [data-task-id="${todoB.task_id}"]`)).not.toBeNull();
      expect(document.querySelector(`.board [data-task-id="${doneC.task_id}"]`)).not.toBeNull();

      searchBox.blur();
      scrolledIds.length = 0;
      fireEvent.keyDown(window, { key: "j" });
      await waitFor(() => expect(scrolledIds.at(-1)).toBe(todoB.task_id));

      fireEvent.keyDown(window, { key: "l" });
      await waitFor(() => expect(scrolledIds.at(-1)).toBe(doneC.task_id));
      expect(within(panel).getByRole("heading", { level: 2, name: backlogA.title })).toBeInTheDocument();
    } finally {
      Element.prototype.scrollIntoView = origScrollIntoView;
    }
  });

  it("remounts, scrolls, and focuses card 1000 on detail close after h/l shifted column window (PMQA-010)", async () => {
    setViewportWidth(1440);
    const todo75 = Array.from({ length: 75 }, (_, i) =>
      makeCard({
        task_id: `20261222-p10-todo-${String(i + 1).padStart(4, "0")}`,
        title: `Todo card #${i + 1}`,
        state: "todo",
      }),
    );
    const done1000 = Array.from({ length: 1000 }, (_, i) =>
      makeCard({
        task_id: `20261222-p10-done-${String(i + 1).padStart(4, "0")}`,
        title: `Done card #${i + 1}`,
        state: "done",
        result: "completed",
      }),
    );
    const cardA = done1000[999];
    const server = defaultServer([...todo75, ...done1000], []);
    server.on("GET", `${BASE}/tasks/${cardA.task_id}`, { body: makeDetail(cardA) });

    const scrolledIds: string[] = [];
    const origScrollIntoView = Element.prototype.scrollIntoView;
    Element.prototype.scrollIntoView = function () {
      const id = (this as HTMLElement).dataset?.taskId;
      if (id) {
        scrolledIds.push(id);
      }
    };
    try {
      await renderApp(server, `#/task/${cardA.task_id}`);
      const panel = await screen.findByRole("complementary", { name: "Task details" });
      await within(panel).findByRole("heading", { level: 2, name: cardA.title });

      fireEvent.keyDown(window, { key: "h" });
      fireEvent.keyDown(window, { key: "l" });
      await waitFor(() => expect(document.querySelector(`.board [data-task-id="${cardA.task_id}"]`)).toBeNull());
      expect(document.querySelector(`.board [data-task-id="${done1000[74].task_id}"][data-selected="true"]`)).not.toBeNull();

      scrolledIds.length = 0;
      await userEvent.click(within(panel).getByRole("button", { name: "Close" }));
      await waitFor(() => expect(screen.queryByRole("complementary", { name: "Task details" })).not.toBeInTheDocument());
      await waitFor(() => {
        const linkA = document.querySelector(`.board [data-task-id="${cardA.task_id}"]`);
        expect(linkA).not.toBeNull();
        expect(linkA).toHaveFocus();
      });
      expect(scrolledIds).toContain(cardA.task_id);
    } finally {
      Element.prototype.scrollIntoView = origScrollIntoView;
    }
  }, 15_000);

  it("shows error with retry and never displays previous task content while switching", async () => {
    const server = defaultServer();
    let fail = true;
    let releaseDelta: () => void = () => undefined;
    const deltaGate = new Promise<void>((resolve) => {
      releaseDelta = resolve;
    });
    server.on("GET", `${BASE}/tasks/${ALPHA.task_id}`, () => (fail ? failure(404, "not_found", "task not found") : { body: makeDetail(ALPHA) }));
    server.on("GET", `${BASE}/tasks/${DELTA.task_id}`, async () => {
      await deltaGate;
      return { body: makeDetail(DELTA, { sections: [{ key: "GOAL", title: "GOAL", html: "<p>Delta unique body</p>" }] }) };
    });

    await renderApp(server, `#/task/${ALPHA.task_id}`);
    expect(await screen.findByText("Could not load the task: task not found")).toBeInTheDocument();
    fail = false;
    const panel = screen.getByRole("complementary", { name: "Task details" });
    await userEvent.click(within(panel).getByRole("button", { name: "Retry" }));
    expect(await within(panel).findByText("Spec body text")).toBeInTheDocument();

    act(() => {
      window.location.hash = `#/task/${DELTA.task_id}`;
    });
    await waitFor(() => expect(within(panel).getByText("Loading the task…")).toBeInTheDocument());
    expect(within(panel).queryByText("Spec body text")).not.toBeInTheDocument();
    expect(within(panel).queryByRole("heading", { level: 2, name: ALPHA.title })).not.toBeInTheDocument();

    releaseDelta();
    expect(await within(panel).findByText("Delta unique body")).toBeInTheDocument();
  });

  it("shows start_problem and talk as primary action when backlog card cannot start, and respects capabilities", async () => {
    const server = defaultServer();
    server.on("GET", `${BASE}/tasks/${ALPHA.task_id}`, {
      body: makeDetail(ALPHA, {
        available_actions: ["talk", "pick", "trash"],
        start_problem: "plan.md is missing",
        talk_prompt: "Why?",
      }),
    });
    const first = await renderApp(server, `#/task/${ALPHA.task_id}`);
    const panel = await screen.findByRole("complementary", { name: "Task details" });
    expect(await within(panel).findByRole("note")).toHaveTextContent("plan.md is missing");
    expect(within(panel).getByRole("button", { name: "Talk to agent" })).toBeInTheDocument();
    first.unmount();

    const server2 = defaultServer();
    server2.on("GET", `${BASE}/tasks/${ALPHA.task_id}`, { body: makeDetail(ALPHA, { available_actions: ["start", "focus", "unknown_action"] }) });
    server2.on("GET", "/api/meta", { body: { ...makeMeta("en"), capabilities: { events: false, focus: false } } });
    await renderApp(server2, `#/task/${ALPHA.task_id}`);
    const panel2 = await screen.findByRole("complementary", { name: "Task details" });
    expect(await within(panel2).findByRole("button", { name: "Start" })).toBeInTheDocument();
    await userEvent.click(within(panel2).getByRole("button", { name: "More actions" }));
    const menu = screen.getByRole("menu", { name: "More actions" });
    expect(within(menu).queryByRole("menuitem", { name: "Open agent window" })).not.toBeInTheDocument();
  });

  it("falls back focus to the first visible card or search box without clearing search when detail card is filtered out (L-1222-38)", async () => {
    setViewportWidth(1440);
    const cardA = makeCard({ task_id: "20261222-filter-a-task", title: "Alpha detail card", state: "backlog" });
    const cardB = makeCard({ task_id: "20261222-filter-b-task", title: "Beta visible card", state: "todo" });
    const server = defaultServer([cardA, cardB], []);
    server.on("GET", `${BASE}/board`, (req) => {
      const q = req.search.get("q") ?? "";
      const tasks = q === "Beta" ? [cardB] : q === "nomatch" ? [] : [cardA, cardB];
      return { body: makeBoard(tasks, { query: q }) };
    });
    server.on("GET", `${BASE}/tasks/${cardA.task_id}`, { body: makeDetail(cardA) });

    await renderApp(server, `#/task/${cardA.task_id}`);
    const panel = await screen.findByRole("complementary", { name: "Task details" });
    await within(panel).findByRole("heading", { level: 2, name: cardA.title });

    const searchBox = screen.getByRole("searchbox", { name: "Search tasks" });
    fireEvent.change(searchBox, { target: { value: "Beta" } });
    await waitFor(() => expect(document.querySelector(`.board [data-task-id="${cardA.task_id}"]`)).toBeNull());

    await userEvent.click(within(panel).getByRole("button", { name: "Close" }));
    await waitFor(() => expect(screen.queryByRole("complementary", { name: "Task details" })).not.toBeInTheDocument());
    expect(searchBox).toHaveValue("Beta");
    await waitFor(() => {
      const linkB = document.querySelector(`.board [data-task-id="${cardB.task_id}"]`);
      expect(linkB).not.toBeNull();
      expect(linkB).toHaveFocus();
    });

    act(() => {
      window.location.hash = `#/task/${cardA.task_id}`;
    });
    const panel2 = await screen.findByRole("complementary", { name: "Task details" });
    await within(panel2).findByRole("heading", { level: 2, name: cardA.title });

    fireEvent.change(searchBox, { target: { value: "nomatch" } });
    await waitFor(() => expect(document.querySelector(".board [data-task-id]")).toBeNull());

    await userEvent.click(within(panel2).getByRole("button", { name: "Close" }));
    await waitFor(() => expect(screen.queryByRole("complementary", { name: "Task details" })).not.toBeInTheDocument());
    expect(searchBox).toHaveValue("nomatch");
    await waitFor(() => expect(searchBox).toHaveFocus());
  });

  it("falls back focus without re-showing archived columns when an open archived card is hidden via a (L-1222-38)", async () => {
    setViewportWidth(1440);
    const activeCard = makeCard({ task_id: "20261222-active-todo-task", title: "Visible todo card", state: "todo" });
    const archivedCard = makeCard({ task_id: "20261222-arch-a-task", title: "Archived detail card", state: "archived", result: "completed" });
    const server = defaultServer([activeCard], []);
    server.on("GET", `${BASE}/board`, (req) => {
      const inc = req.search.get("include_archived") === "true";
      return {
        body: makeBoard(inc ? [activeCard, archivedCard] : [activeCard], {
          include_archived: inc,
          archived_count: 1,
        }),
      };
    });
    server.on("GET", `${BASE}/tasks/${archivedCard.task_id}`, { body: makeDetail(archivedCard) });

    await renderApp(server, "#/");
    await screen.findByText(activeCard.title);

    fireEvent.keyDown(window, { key: "a" });
    const archivedLink = await screen.findByRole("link", { name: /Archived detail card/ });
    await userEvent.click(archivedLink);
    const panel = await screen.findByRole("complementary", { name: "Task details" });
    await within(panel).findByRole("heading", { level: 2, name: archivedCard.title });

    fireEvent.keyDown(window, { key: "a" });
    await waitFor(() => expect(document.querySelector(`.board [data-task-id="${archivedCard.task_id}"]`)).toBeNull());

    await userEvent.click(within(panel).getByRole("button", { name: "Close" }));
    await waitFor(() => expect(screen.queryByRole("complementary", { name: "Task details" })).not.toBeInTheDocument());
    expect(screen.queryByRole("region", { name: /^Archived/ })).not.toBeInTheDocument();
    await waitFor(() => {
      const linkActive = document.querySelector(`.board [data-task-id="${activeCard.task_id}"]`);
      expect(linkActive).not.toBeNull();
      expect(linkActive).toHaveFocus();
    });
  });
});

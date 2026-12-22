import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { ALPHA, DELTA, PROJECT, makeDetail, makeMeta } from "../test/fixtures";
import { defaultServer, failure } from "../test/mocks";
import { renderApp } from "../test/render";

const BASE = `/api/projects/${PROJECT}`;

describe("card detail", () => {
  it("opens from a board card and shows metadata and sanitized markdown html", async () => {
    const server = defaultServer();
    await renderApp(server);
    await userEvent.click(screen.getByRole("link", { name: /Delta running work/ }));
    expect(window.location.hash).toBe(`#/task/${DELTA.task_id}`);
    const panel = await screen.findByRole("complementary", { name: "Task details" });
    expect(await within(panel).findByRole("heading", { level: 2, name: "Spec heading" })).toBeInTheDocument();
    expect(within(panel).getByText("Spec body text")).toBeInTheDocument();
    expect(within(panel).getByRole("heading", { level: 2, name: DELTA.title })).toBeInTheDocument();
    expect(within(panel).getByText("agy@center5900")).toBeInTheDocument();
    expect(within(panel).getByText("Working", { selector: "dd" })).toBeInTheDocument();
    expect(server.callsTo("GET", `${BASE}/tasks/${DELTA.task_id}`)[0].search.get("lang")).toBe("en");
  });

  it("restores the detail from the hash on load and closes back to the board", async () => {
    await renderApp(defaultServer(), `#/task/${ALPHA.task_id}`);
    expect(await screen.findByRole("heading", { level: 2, name: ALPHA.title })).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Close" }));
    expect(window.location.hash).toBe("#/");
    await waitFor(() => expect(screen.queryByRole("complementary", { name: "Task details" })).not.toBeInTheDocument());
  });

  it("follows hashchange to another card", async () => {
    await renderApp(defaultServer(), `#/task/${ALPHA.task_id}`);
    await screen.findByRole("heading", { level: 2, name: ALPHA.title });
    act(() => {
      window.location.hash = `#/task/${DELTA.task_id}`;
    });
    expect(await screen.findByRole("heading", { level: 2, name: DELTA.title })).toBeInTheDocument();
    expect(screen.queryByRole("heading", { level: 2, name: ALPHA.title })).not.toBeInTheDocument();
  });

  it("never renders raw text as html when the server sends no html", async () => {
    const server = defaultServer();
    server.on("GET", `${BASE}/tasks/${ALPHA.task_id}`, { body: makeDetail(ALPHA, { html: "", text: "<b>literal</b> text" }) });
    await renderApp(server, `#/task/${ALPHA.task_id}`);
    const literal = await screen.findByText("<b>literal</b> text");
    expect(literal.tagName).toBe("PRE");
    expect(document.querySelector("b")).toBeNull();
  });

  it("switches document tabs and encodes the document path", async () => {
    const server = defaultServer();
    await renderApp(server, `#/task/${ALPHA.task_id}`);
    const tabs = await screen.findByRole("tablist", { name: "Task sections" });
    expect(within(tabs).getAllByRole("tab").map((tab) => tab.textContent)).toEqual(["spec.md", "plan.md", "source/github-issue.json", "Decisions (2)", "Activity"]);
    expect(within(tabs).getByRole("tab", { name: "spec.md" })).toHaveAttribute("aria-selected", "true");
    await userEvent.click(within(tabs).getByRole("tab", { name: "plan.md" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Document plan.md" })).toBeInTheDocument();
    expect(screen.queryByText("Spec body text")).not.toBeInTheDocument();
    expect(server.callsTo("GET", `${BASE}/tasks/${ALPHA.task_id}/documents/plan.md`)).toHaveLength(1);
    await userEvent.click(within(tabs).getByRole("tab", { name: "source/github-issue.json" }));
    const raw = await screen.findByText('{"number":42}');
    expect(raw.tagName).toBe("PRE");
    expect(server.callsTo("GET", `${BASE}/tasks/${ALPHA.task_id}/documents/source/github-issue.json`)).toHaveLength(1);
    await userEvent.click(within(tabs).getByRole("tab", { name: "spec.md" }));
    expect(screen.getByText("Spec body text")).toBeInTheDocument();
  });

  it("supports arrow keys on the tab list", async () => {
    await renderApp(defaultServer(), `#/task/${ALPHA.task_id}`);
    const first = await screen.findByRole("tab", { name: "spec.md" });
    first.focus();
    fireEvent.keyDown(first, { key: "ArrowRight" });
    const second = screen.getByRole("tab", { name: "plan.md" });
    expect(second).toHaveAttribute("aria-selected", "true");
    expect(second).toHaveFocus();
    fireEvent.keyDown(second, { key: "ArrowLeft" });
    expect(screen.getByRole("tab", { name: "spec.md" })).toHaveAttribute("aria-selected", "true");
  });

  it("lists decisions with every free-form field and tolerates missing ones", async () => {
    const server = defaultServer();
    server.on("GET", `${BASE}/tasks/${ALPHA.task_id}`, {
      body: makeDetail(ALPHA, {
        decisions: [
          { id: "d1", kind: "human", created_at: "2026-12-14T08:00:00Z", question: "Ship it?", answer: "Yes, ship", recorded_by: "dualface" },
          { kind: "leader", reason: "Scope trimmed", nested: { a: 1 } },
          {},
        ],
      }),
    });
    await renderApp(server, `#/task/${ALPHA.task_id}`);
    await userEvent.click(await screen.findByRole("tab", { name: "Decisions (3)" }));
    const first = screen.getByTestId("decision-0");
    expect(within(first).getByText("d1")).toBeInTheDocument();
    expect(within(first).getByText("human")).toBeInTheDocument();
    expect(within(first).getByText("question")).toBeInTheDocument();
    expect(within(first).getByText("Yes, ship")).toBeInTheDocument();
    expect(within(first).getByText("recorded_by")).toBeInTheDocument();
    expect(within(first).getByText("dualface")).toBeInTheDocument();
    const second = screen.getByTestId("decision-1");
    expect(within(second).getByText("Scope trimmed")).toBeInTheDocument();
    expect(within(second).getByText('{"a":1}')).toBeInTheDocument();
    expect(within(screen.getByTestId("decision-2")).getByText("This decision record has no details.")).toBeInTheDocument();
  });

  it("shows an empty decisions message", async () => {
    const server = defaultServer();
    server.on("GET", `${BASE}/tasks/${ALPHA.task_id}`, { body: makeDetail(ALPHA, { decisions: [] }) });
    await renderApp(server, `#/task/${ALPHA.task_id}`);
    await userEvent.click(await screen.findByRole("tab", { name: "Decisions (0)" }));
    expect(screen.getByText("No decisions recorded.")).toBeInTheDocument();
  });

  it("shows the activity timeline and loads older events with before", async () => {
    const server = defaultServer();
    server.on("GET", `${BASE}/events/history`, (call) => {
      if (call.search.get("before") === "41") {
        return { body: { has_more: false, events: [{ seq: 40, type: "task.created", task_id: ALPHA.task_id, actor: "older-actor", at: "2026-12-10T00:00:00Z" }] } };
      }
      return { body: { has_more: true, next_before_seq: 41, events: [{ seq: 50, type: "task.moved", task_id: ALPHA.task_id, state: "todo", revision: 9, actor: "newer-actor", at: "2026-12-15T00:00:00Z" }] } };
    });
    await renderApp(server, `#/task/${ALPHA.task_id}`);
    await userEvent.click(await screen.findByRole("tab", { name: "Activity" }));
    expect(await screen.findByText("task.moved")).toBeInTheDocument();
    expect(screen.getByText("newer-actor")).toBeInTheDocument();
    expect(screen.getByText("r9")).toBeInTheDocument();
    const first = server.callsTo("GET", `${BASE}/events/history`)[0];
    expect(first.search.get("task")).toBe(ALPHA.task_id);
    expect(first.search.get("limit")).toBe("50");
    expect(first.search.has("before")).toBe(false);
    await userEvent.click(screen.getByRole("button", { name: "Load older activity" }));
    expect(await screen.findByText("task.created")).toBeInTheDocument();
    expect(server.callsTo("GET", `${BASE}/events/history`).at(-1)?.search.get("before")).toBe("41");
    const items = screen.getAllByRole("listitem").filter((item) => item.className === "timeline-item");
    expect(items.map((item) => item.querySelector(".timeline-type")?.textContent)).toEqual(["task.moved", "task.created"]);
    expect(screen.queryByRole("button", { name: "Load older activity" })).not.toBeInTheDocument();
  });

  it("shows an empty activity message", async () => {
    const server = defaultServer();
    server.on("GET", `${BASE}/events/history`, { body: { has_more: false, events: [] } });
    await renderApp(server, `#/task/${ALPHA.task_id}`);
    await userEvent.click(await screen.findByRole("tab", { name: "Activity" }));
    expect(await screen.findByText("No activity yet.")).toBeInTheDocument();
  });

  it("shows a detail error with retry", async () => {
    const server = defaultServer();
    let fail = true;
    server.on("GET", `${BASE}/tasks/${ALPHA.task_id}`, () => (fail ? failure(404, "not_found", "task not found") : { body: makeDetail(ALPHA) }));
    await renderApp(server, `#/task/${ALPHA.task_id}`);
    expect(await screen.findByText("Could not load the task: task not found")).toBeInTheDocument();
    fail = false;
    const retry = within(screen.getByRole("complementary", { name: "Task details" })).getByRole("button", { name: "Retry" });
    await userEvent.click(retry);
    expect(await screen.findByText("Spec body text")).toBeInTheDocument();
    expect(screen.queryByText(/Could not load the task/)).not.toBeInTheDocument();
  });

  it("shows the loading state before the detail arrives", async () => {
    const server = defaultServer();
    let release: () => void = () => undefined;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    server.on("GET", `${BASE}/tasks/${ALPHA.task_id}`, async () => {
      await gate;
      return { body: makeDetail(ALPHA) };
    });
    await renderApp(server, `#/task/${ALPHA.task_id}`);
    expect(screen.getByText("Loading the task…")).toBeInTheDocument();
    release();
    expect(await screen.findByText("Spec body text")).toBeInTheDocument();
    expect(screen.queryByText("Loading the task…")).not.toBeInTheDocument();
  });

  it("shows the start problem note and talk first when the card cannot start", async () => {
    const server = defaultServer();
    server.on("GET", `${BASE}/tasks/${ALPHA.task_id}`, { body: makeDetail(ALPHA, { available_actions: ["talk", "pick", "trash"], start_problem: "plan.md is missing", talk_prompt: "Why?" }) });
    await renderApp(server, `#/task/${ALPHA.task_id}`);
    expect(await screen.findByRole("note")).toHaveTextContent("Cannot start yet. plan.md is missing");
    const group = screen.getByRole("group", { name: "Task actions" });
    expect(within(group).getAllByRole("button").map((button) => button.textContent)).toEqual(["Talk to an agent", "Pick to todo", "Move task to trash"]);
  });

  it("hides actions the server does not allow", async () => {
    const server = defaultServer();
    server.on("GET", `${BASE}/tasks/${ALPHA.task_id}`, { body: makeDetail(ALPHA, { available_actions: ["start", "focus", "unknown_action"] }) });
    server.on("GET", "/api/meta", { body: { ...makeMeta("en"), capabilities: { events: false, focus: false } } });
    await renderApp(server, `#/task/${ALPHA.task_id}`);
    const group = await screen.findByRole("group", { name: "Task actions" });
    expect(within(group).getAllByRole("button").map((button) => button.textContent)).toEqual(["Start task"]);
  });
});

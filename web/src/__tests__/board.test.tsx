import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { ACTIVE_CARDS, ALPHA, BETA, DELTA, EPSILON, GAMMA, PROJECT, makeBoard } from "../test/fixtures";
import { defaultServer, failure } from "../test/mocks";
import { renderApp } from "../test/render";

const BOARD = `/api/projects/${PROJECT}/board`;

function column(name: string): HTMLElement {
  return screen.getByRole("region", { name: new RegExp(`^${name}`) });
}

describe("board", () => {
  it("keeps a handed-off predecessor visible with its successor and recovery reason", async () => {
    const card = { ...DELTA, state: "handed_off", flow: { role: "head", next: ALPHA.task_id, status: "active", action: "kander start status", reason: "stop_write_required" } };
    await renderApp(defaultServer([card], []));
    expect(within(column("Handed off")).getByText(/stop_write_required/)).toHaveTextContent(ALPHA.task_id);
  });

  it("renders the five columns in order and puts each card in its column", async () => {
    await renderApp(defaultServer());
    const headings = screen.getAllByRole("heading", { level: 2 }).map((heading) => heading.textContent);
    expect(headings).toEqual(["Backlog1", "To do2", "Working1", "Review1", "Done1"]);
    expect(within(column("Backlog")).getByText(ALPHA.title)).toBeInTheDocument();
    expect(within(column("To do")).getByText(BETA.title)).toBeInTheDocument();
    expect(within(column("Working")).getByText(DELTA.title)).toBeInTheDocument();
    expect(within(column("Review")).getByText(EPSILON.title)).toBeInTheDocument();
    expect(within(column("Done")).getByText("Zeta finished")).toBeInTheDocument();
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

  it("shows every task in server order without folding controls", async () => {
    await renderApp(defaultServer());
    const todo = within(column("To do"));
    expect(todo.getAllByRole("link").map((item) => item.dataset.taskId)).toEqual([BETA.task_id, GAMMA.task_id]);
    expect(todo.queryByRole("button")).not.toBeInTheDocument();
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

  it("shows assessment badges, the execution label and agent status as text", async () => {
    await renderApp(defaultServer());
    const working = within(column("Working")).getByRole("link");
    expect(within(working).getByText("frontier")).toBeInTheDocument();
    expect(within(working).getByText("critical")).toBeInTheDocument();
    expect(within(working).getByText("M")).toBeInTheDocument();
    expect(within(working).getByText("agy@center5900")).toBeInTheDocument();
    expect(within(working).getByText("Working")).toBeInTheDocument();
    expect(working.querySelector('[data-icon="spinner"]')).toHaveAttribute("aria-hidden", "true");
    expect(within(working).getByText("Difficulty:", { exact: false })).toHaveClass("visually-hidden");
    const review = within(column("Review")).getByRole("link");
    expect(within(review).getByText("codex@lab470")).toBeInTheDocument();
    expect(within(review).getByText("Lost")).toBeInTheDocument();
    expect(review.querySelector('[data-icon="error"]')).toHaveAttribute("aria-hidden", "true");
    expect(within(review).getByText("Claim lapsed")).toBeInTheDocument();
  });

  it("uses an icon and a text label for every agent status class", async () => {
    const classes = ["working", "blocked", "waiting", "lost", "unreported", "unknown"];
    const icons = ["spinner", "warning", "clock", "error", "circle-dashed", "question"];
    const labels = ["Working", "Blocked", "Waiting", "Lost", "Unreported", "Unknown"];
    const cards = classes.map((name) => ({
      ...ALPHA,
      task_id: `20261215-status-${name}`,
      title: `Status ${name}`,
      state: "working",
      agent_status: { class: name, status: "alive", runtime_state: name, reason: "", valid: true },
    }));
    await renderApp(defaultServer(cards, []));
    for (const [index, name] of classes.entries()) {
      const link = screen.getByRole("link", { name: new RegExp(`Status ${name}`) });
      expect(link.querySelector(`[data-icon="${icons[index]}"]`)).toHaveAttribute("aria-hidden", "true");
      expect(within(link).getByText(labels[index])).toBeInTheDocument();
    }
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

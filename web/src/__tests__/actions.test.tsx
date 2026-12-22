import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { ALPHA, CSRF, DELTA, ZETA, PROJECT, makeBoard, makeCard, makeDetail, makeMeta } from "../test/fixtures";
import { CSRF_HEADER, defaultServer, failure, type MockServer } from "../test/mocks";
import { renderApp } from "../test/render";

const BASE = `/api/projects/${PROJECT}`;
const TASK_URL = `${BASE}/tasks/${ALPHA.task_id}`;

async function open(server: MockServer, actions: string[], extra: Record<string, unknown> = {}, card = ALPHA) {
  server.on("GET", `${BASE}/tasks/${card.task_id}`, { body: makeDetail(card, { available_actions: actions, ...extra }) });
  await renderApp(server, `#/task/${card.task_id}`);
  const panel = await screen.findByRole("complementary", { name: "Task details" });
  await within(panel).findByRole("heading", { level: 2, name: card.title });
  return panel;
}

async function openMenuAction(panel: HTMLElement, label: string) {
  await userEvent.click(within(panel).getByRole("button", { name: "More actions" }));
  const menu = screen.getByRole("menu", { name: "More actions" });
  await userEvent.click(within(menu).getByRole("menuitem", { name: label }));
}

function dialog(): HTMLElement {
  return screen.getByRole("dialog");
}

function alertDialog(): HTMLElement {
  return screen.getByRole("alertdialog");
}

describe("start action", () => {
  it("previews, confirms with expected_revision and the CSRF header, then refreshes", async () => {
    const server = defaultServer();
    server.on("POST", `${TASK_URL}/start`, { body: { task_id: ALPHA.task_id, agent: "agy", launcher: "tmux", address: "w1", superseded: false, warnings: ["slow disk"] } });
    const panel = await open(server, ["start", "trash"]);
    const boardCalls = server.callsTo("GET", `${BASE}/board`).length;
    await userEvent.click(within(panel).getByRole("button", { name: "Start" }));
    const box = dialog();
    expect(await within(box).findByText("standard")).toBeInTheDocument();
    expect(within(box).getByText("M")).toBeInTheDocument();
    expect(server.callsTo("GET", `${TASK_URL}/start-preview`)).toHaveLength(1);
    await userEvent.click(within(box).getByRole("button", { name: "Start" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    const post = server.callsTo("POST", `${TASK_URL}/start`);
    expect(post).toHaveLength(1);
    expect(post[0].body).toEqual({ expected_revision: ALPHA.revision });
    expect(post[0].headers).toMatchObject(CSRF_HEADER);
    expect(post[0].headers["X-Kander-CSRF"]).toBe(CSRF);
    expect(screen.getByText("Task 20261215-alpha-task started with agent agy and launcher tmux. slow disk")).toBeInTheDocument();
    await waitFor(() => expect(server.callsTo("GET", `${BASE}/board`).length).toBeGreaterThan(boardCalls));
  });

  it("disables confirm and says why when the launcher has no container support", async () => {
    const server = defaultServer();
    server.on("GET", `${TASK_URL}/start-preview`, { body: { task_id: ALPHA.task_id, state: "backlog", agent: "agy", launcher: "plain", container_supported: false, startable: true } });
    const panel = await open(server, ["start"]);
    await userEvent.click(within(panel).getByRole("button", { name: "Start" }));
    expect(await within(dialog()).findByText("This launcher cannot run the task in a container.")).toBeInTheDocument();
    expect(within(dialog()).getByRole("button", { name: "Start" })).toBeDisabled();
  });

  it("disables confirm when the task is not startable and shows the warnings", async () => {
    const server = defaultServer();
    server.on("GET", `${TASK_URL}/start-preview`, { body: { task_id: ALPHA.task_id, state: "backlog", agent: "agy", launcher: "tmux", container_supported: true, startable: false, warnings: ["needs plan"] } });
    const panel = await open(server, ["start"]);
    await userEvent.click(within(panel).getByRole("button", { name: "Start" }));
    expect(await within(dialog()).findByText("The task cannot be started right now.")).toBeInTheDocument();
    expect(within(dialog()).getByText("needs plan")).toBeInTheDocument();
    expect(within(dialog()).getByRole("button", { name: "Start" })).toBeDisabled();
  });

  it("requires a refreshed preview after an override changes and sends the overrides", async () => {
    const server = defaultServer();
    server.on("POST", `${TASK_URL}/start`, { body: { task_id: ALPHA.task_id, agent: "codex", launcher: "tmux" } });
    const panel = await open(server, ["start"]);
    await userEvent.click(within(panel).getByRole("button", { name: "Start" }));
    const box = dialog();
    await within(box).findByText("standard");
    await userEvent.type(within(box).getByLabelText("Agent"), "codex");
    expect(within(box).getByRole("button", { name: "Start" })).toBeDisabled();
    await userEvent.click(within(box).getByRole("button", { name: "Update preview" }));
    await waitFor(() => expect(server.callsTo("GET", `${TASK_URL}/start-preview`)).toHaveLength(2));
    expect(server.callsTo("GET", `${TASK_URL}/start-preview`)[1].search.get("agent")).toBe("codex");
    await waitFor(() => expect(within(box).getByRole("button", { name: "Start" })).toBeEnabled());
    await userEvent.click(within(box).getByRole("button", { name: "Start" }));
    await waitFor(() => expect(server.callsTo("POST", `${TASK_URL}/start`)).toHaveLength(1));
    expect(server.callsTo("POST", `${TASK_URL}/start`)[0].body).toEqual({ agent: "codex", expected_revision: ALPHA.revision });
  });

  it("keeps the dialog open and shows the server error when start fails", async () => {
    const server = defaultServer();
    server.on("POST", `${TASK_URL}/start`, failure(409, "launch_unresolved", "no launcher resolved"));
    const panel = await open(server, ["start"]);
    await userEvent.click(within(panel).getByRole("button", { name: "Start" }));
    await within(dialog()).findByText("standard");
    await userEvent.click(within(dialog()).getByRole("button", { name: "Start" }));
    expect(await within(dialog()).findByRole("alert")).toHaveTextContent("no launcher resolved");
    expect(within(dialog()).getByRole("button", { name: "Start" })).toBeEnabled();
  });
});

describe("talk and chat actions", () => {
  const detailExtra = { start_problem: "plan.md is missing", talk_prompt: "Task card X cannot start because plan.md is missing." };

  it("opens the chat dialog prefilled with talk_prompt and sends the message", async () => {
    const server = defaultServer();
    server.on("POST", `${BASE}/chat/start`, { body: { agent: "agy", launcher: "tmux", address: "w2" } });
    const panel = await open(server, ["talk", "pick"], detailExtra);
    await userEvent.click(within(panel).getByRole("button", { name: "Talk to agent" }));
    const box = dialog();
    const message = within(box).getByLabelText("Message");
    expect(message).toHaveValue(detailExtra.talk_prompt);
    expect(await within(box).findByText(/Agent: agy/)).toBeInTheDocument();
    await userEvent.click(within(box).getByRole("button", { name: "Start chat" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    const post = server.callsTo("POST", `${BASE}/chat/start`);
    expect(post).toHaveLength(1);
    expect(post[0].body).toEqual({ message: detailExtra.talk_prompt });
    expect(post[0].headers["X-Kander-CSRF"]).toBe(CSRF);
    expect(screen.getByText("Chat started with agent agy and launcher tmux.")).toBeInTheDocument();
  });

  it("keeps the draft after a failed chat start", async () => {
    const server = defaultServer();
    server.on("POST", `${BASE}/chat/start`, failure(500, "internal", "launcher crashed"));
    await renderApp(server);
    await userEvent.click(screen.getByRole("button", { name: "New chat" }));
    const message = within(dialog()).getByLabelText("Message");
    expect(message).toHaveValue("");
    await userEvent.type(message, "hello agent");
    await userEvent.click(within(dialog()).getByRole("button", { name: "Start chat" }));
    expect(await within(dialog()).findByText("launcher crashed")).toBeInTheDocument();
    expect(within(dialog()).getByLabelText("Message")).toHaveValue("hello agent");
    expect(within(dialog()).getByRole("button", { name: "Start chat" })).toBeEnabled();
  });

  it("requires a non-blank message and does not post an empty chat", async () => {
    const server = defaultServer();
    await renderApp(server);
    await userEvent.click(screen.getByRole("button", { name: "New chat" }));
    await within(dialog()).findByText(/Agent: agy/);
    await userEvent.type(within(dialog()).getByLabelText("Message"), "   ");
    await userEvent.click(within(dialog()).getByRole("button", { name: "Start chat" }));
    expect(within(dialog()).getByText("Required; enter a non-blank value")).toBeInTheDocument();
    expect(within(dialog()).getByLabelText("Message")).toHaveAttribute("aria-invalid", "true");
    expect(server.callsTo("POST", `${BASE}/chat/start`)).toHaveLength(0);
  });

  it("blocks chat when the launcher has no container support", async () => {
    const server = defaultServer();
    server.on("GET", `${BASE}/chat/preview`, { body: { agent: "agy", launcher: "plain", container_supported: false } });
    await renderApp(server);
    await userEvent.click(screen.getByRole("button", { name: "New chat" }));
    expect(await within(dialog()).findByText("The chat launcher cannot run in a container.")).toBeInTheDocument();
    expect(within(dialog()).getByRole("button", { name: "Start chat" })).toBeDisabled();
  });

  it("does not show the chat button when chat is not a capability", async () => {
    const server = defaultServer();
    server.on("GET", "/api/meta", { body: makeMeta("en", { capabilities: { events: true, chat: false } }) });
    await renderApp(server);
    expect(screen.queryByRole("button", { name: "New chat" })).not.toBeInTheDocument();
  });
});

describe("focus action", () => {
  const DELTA_URL = `${BASE}/tasks/${DELTA.task_id}`;

  it("posts focus with the CSRF header and shows the message", async () => {
    const server = defaultServer();
    server.on("POST", `${DELTA_URL}/focus`, { body: { message: "Focused window @3" } });
    const panel = await open(server, ["focus"], {}, DELTA);
    await userEvent.click(within(panel).getByRole("button", { name: "Open agent window" }));
    expect(await screen.findByText("Focused window @3")).toBeInTheDocument();
    const post = server.callsTo("POST", `${DELTA_URL}/focus`);
    expect(post).toHaveLength(1);
    expect(post[0].body).toEqual({});
    expect(post[0].headers["X-Kander-CSRF"]).toBe(CSRF);
  });

  it("shows focus errors in an alert", async () => {
    const server = defaultServer();
    server.on("POST", `${DELTA_URL}/focus`, failure(409, "not_local", "the agent runs on another host"));
    const panel = await open(server, ["focus"], {}, DELTA);
    await userEvent.click(within(panel).getByRole("button", { name: "Open agent window" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("the agent runs on another host");
  });
});

describe("move actions", () => {
  it("confirms pick and posts action with expected_revision only", async () => {
    const server = defaultServer();
    server.on("POST", `${TASK_URL}/move`, { body: { task_id: ALPHA.task_id, state: "todo", revision: 5 } });
    const panel = await open(server, ["pick"]);
    await openMenuAction(panel, "Move to To do");
    expect(within(alertDialog()).getByText("Move “Alpha backlog item” to to-do?")).toBeInTheDocument();
    await userEvent.click(within(alertDialog()).getByRole("button", { name: "Confirm" }));
    await waitFor(() => expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument());
    expect(server.callsTo("POST", `${TASK_URL}/move`)[0].body).toEqual({ action: "pick", expected_revision: ALPHA.revision });
    expect(server.callsTo("POST", `${TASK_URL}/move`)[0].headers["X-Kander-CSRF"]).toBe(CSRF);
    expect(screen.getByText("20261215-alpha-task moved to todo")).toBeInTheDocument();
  });

  it("confirms backlog", async () => {
    const server = defaultServer();
    server.on("POST", `${TASK_URL}/move`, { body: { task_id: ALPHA.task_id, state: "backlog", revision: 5 } });
    const panel = await open(server, ["backlog"]);
    await openMenuAction(panel, "Return to Backlog");
    await userEvent.click(within(alertDialog()).getByRole("button", { name: "Confirm" }));
    await waitFor(() => expect(server.callsTo("POST", `${TASK_URL}/move`)).toHaveLength(1));
    expect(server.callsTo("POST", `${TASK_URL}/move`)[0].body).toEqual({ action: "backlog", expected_revision: ALPHA.revision });
  });

  it("archives a done card with reason and decision only, after validating both", async () => {
    const server = defaultServer();
    const url = `${BASE}/tasks/${ZETA.task_id}/move`;
    server.on("POST", url, { body: { task_id: ZETA.task_id, state: "archived", revision: 9 } });
    const panel = await open(server, ["archive"], {}, ZETA);
    await openMenuAction(panel, "Archive");
    const box = dialog();
    expect(within(box).getByText(/Archiving is final and cannot be undone/)).toBeInTheDocument();
    expect(within(box).queryByLabelText("Archive result")).not.toBeInTheDocument();
    expect(within(box).queryByLabelText("Replacement task ID")).not.toBeInTheDocument();
    await userEvent.click(within(box).getByRole("button", { name: "Archive task" }));
    expect(within(box).getAllByText("Required; enter a non-blank value")).toHaveLength(2);
    expect(within(box).getByLabelText("Reason")).toHaveAttribute("aria-invalid", "true");
    expect(within(box).getByLabelText("Decision reference")).toHaveAttribute("aria-invalid", "true");
    expect(server.callsTo("POST", url)).toHaveLength(0);
    await userEvent.type(within(box).getByLabelText("Reason"), "  shipped  ");
    await userEvent.type(within(box).getByLabelText("Decision reference"), "   ");
    await userEvent.click(within(box).getByRole("button", { name: "Archive task" }));
    expect(within(box).getAllByText("Required; enter a non-blank value")).toHaveLength(1);
    expect(server.callsTo("POST", url)).toHaveLength(0);
    await userEvent.type(within(box).getByLabelText("Decision reference"), "20261215-decision");
    await userEvent.click(within(box).getByRole("button", { name: "Archive task" }));
    await waitFor(() => expect(server.callsTo("POST", url)).toHaveLength(1));
    expect(server.callsTo("POST", url)[0].body).toEqual({ action: "archive", expected_revision: ZETA.revision, reason: "shipped", decision: "20261215-decision" });
  });

  it("archives an unfinished card with a result and requires duplicate_of for duplicates", async () => {
    const server = defaultServer();
    server.on("POST", `${TASK_URL}/move`, { body: { task_id: ALPHA.task_id, state: "archived", revision: 9 } });
    const panel = await open(server, ["archive"]);
    await openMenuAction(panel, "Archive");
    const box = dialog();
    const result = within(box).getByRole("combobox", { name: "Archive result" });
    await userEvent.click(result);
    const listbox = screen.getByRole("listbox", { name: "Archive result" });
    expect(within(listbox).getAllByRole("option").map((option) => option.textContent)).toEqual(["Cancelled", "Duplicate", "Will not fix"]);
    expect(within(box).queryByLabelText("Replacement task ID")).not.toBeInTheDocument();
    await userEvent.click(within(listbox).getByRole("option", { name: "Duplicate" }));
    expect(within(box).getByLabelText("Replacement task ID")).toBeInTheDocument();
    await userEvent.type(within(box).getByLabelText("Reason"), "superseded");
    await userEvent.type(within(box).getByLabelText("Decision reference"), "dec-1");
    await userEvent.click(within(box).getByRole("button", { name: "Archive task" }));
    expect(within(box).getByText("Required; enter a non-blank value")).toBeInTheDocument();
    expect(within(box).getByLabelText("Replacement task ID")).toHaveAttribute("aria-invalid", "true");
    expect(server.callsTo("POST", `${TASK_URL}/move`)).toHaveLength(0);
    await userEvent.type(within(box).getByLabelText("Replacement task ID"), "20261215-new-task");
    await userEvent.click(within(box).getByRole("button", { name: "Archive task" }));
    await waitFor(() => expect(server.callsTo("POST", `${TASK_URL}/move`)).toHaveLength(1));
    expect(server.callsTo("POST", `${TASK_URL}/move`)[0].body).toEqual({
      action: "archive",
      expected_revision: ALPHA.revision,
      result: "duplicate",
      reason: "superseded",
      decision: "dec-1",
      duplicate_of: "20261215-new-task",
    });
  });

  it("sends a plain cancelled result and no duplicate_of for other results", async () => {
    const server = defaultServer();
    server.on("POST", `${TASK_URL}/move`, { body: { task_id: ALPHA.task_id, state: "archived", revision: 9 } });
    const panel = await open(server, ["archive"]);
    await openMenuAction(panel, "Archive");
    const box = dialog();
    await userEvent.click(within(box).getByRole("combobox", { name: "Archive result" }));
    await userEvent.click(within(screen.getByRole("listbox", { name: "Archive result" })).getByRole("option", { name: "Duplicate" }));
    await userEvent.click(within(box).getByRole("combobox", { name: "Archive result" }));
    await userEvent.click(within(screen.getByRole("listbox", { name: "Archive result" })).getByRole("option", { name: "Will not fix" }));
    await userEvent.keyboard("{ArrowDown}");
    expect(screen.getByRole("listbox", { name: "Archive result" })).toBeInTheDocument();
    const reasonBox = within(box).getByLabelText("Reason");
    await userEvent.click(reasonBox);
    expect(screen.queryByRole("listbox")).not.toBeInTheDocument();
    expect(reasonBox).toHaveFocus();
    await userEvent.type(reasonBox, "ship");
    expect(reasonBox).toHaveValue("ship");
    await userEvent.type(within(box).getByLabelText("Decision reference"), "d");
    await userEvent.click(within(box).getByRole("button", { name: "Archive task" }));
    await waitFor(() => expect(server.callsTo("POST", `${TASK_URL}/move`)).toHaveLength(1));
    expect(server.callsTo("POST", `${TASK_URL}/move`)[0].body).toEqual({ action: "archive", expected_revision: ALPHA.revision, result: "wontfix", reason: "ship", decision: "d" });
  });

  it("trashes with reason and decision, without a result or the archive warning", async () => {
    const server = defaultServer();
    server.on("POST", `${TASK_URL}/move`, { body: { task_id: ALPHA.task_id, state: "trash", revision: 9 } });
    const panel = await open(server, ["trash"]);
    await openMenuAction(panel, "Move to Trash");
    const box = dialog();
    expect(within(box).queryByLabelText("Archive result")).not.toBeInTheDocument();
    expect(within(box).queryByText(/Archiving is final/)).not.toBeInTheDocument();
    await userEvent.click(within(box).getByRole("button", { name: "Move task to trash" }));
    expect(within(box).getAllByText("Required; enter a non-blank value")).toHaveLength(2);
    await userEvent.type(within(box).getByLabelText("Reason"), "junk");
    await userEvent.type(within(box).getByLabelText("Decision reference"), "dec-2");
    await userEvent.click(within(box).getByRole("button", { name: "Move task to trash" }));
    await waitFor(() => expect(server.callsTo("POST", `${TASK_URL}/move`)).toHaveLength(1));
    expect(server.callsTo("POST", `${TASK_URL}/move`)[0].body).toEqual({ action: "trash", expected_revision: ALPHA.revision, reason: "junk", decision: "dec-2" });
  });

  it("keeps the form input, shows the conflict and reloads on revision_conflict", async () => {
    const server = defaultServer();
    server.on("POST", `${TASK_URL}/move`, failure(409, "revision_conflict", "the card changed to revision 8"));
    const panel = await open(server, ["trash"]);
    const boardCalls = server.callsTo("GET", `${BASE}/board`).length;
    await openMenuAction(panel, "Move to Trash");
    const box = dialog();
    await userEvent.type(within(box).getByLabelText("Reason"), "junk");
    await userEvent.type(within(box).getByLabelText("Decision reference"), "dec-2");
    await userEvent.click(within(box).getByRole("button", { name: "Move task to trash" }));
    expect(await within(box).findByRole("alert")).toHaveTextContent("the card changed to revision 8");
    expect(within(box).getByLabelText("Reason")).toHaveValue("junk");
    expect(within(box).getByLabelText("Decision reference")).toHaveValue("dec-2");
    await waitFor(() => expect(server.callsTo("GET", `${BASE}/board`).length).toBeGreaterThan(boardCalls));
  });

  it("submits only once when the button is activated twice", async () => {
    const server = defaultServer();
    let release: () => void = () => undefined;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    server.on("POST", `${TASK_URL}/move`, async () => {
      await gate;
      return { body: { task_id: ALPHA.task_id, state: "todo", revision: 5 } };
    });
    const panel = await open(server, ["pick"]);
    await openMenuAction(panel, "Move to To do");
    const confirm = within(alertDialog()).getByRole("button", { name: "Confirm" });
    fireEvent.submit(alertDialog());
    fireEvent.submit(alertDialog());
    fireEvent.click(confirm);
    await waitFor(() => expect(within(alertDialog()).getByRole("button", { name: "Applying task action…" })).toBeDisabled());
    await userEvent.tab();
    expect(alertDialog().contains(document.activeElement)).toBe(true);
    await userEvent.tab({ shift: true });
    expect(alertDialog().contains(document.activeElement)).toBe(true);
    await userEvent.keyboard("{Escape}");
    expect(screen.getByRole("alertdialog")).toBeInTheDocument();
    release();
    await waitFor(() => expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument());
    expect(server.callsTo("POST", `${TASK_URL}/move`)).toHaveLength(1);
  });

  it("keeps focus trapped and blocks Escape while chat submission is pending", async () => {
    const server = defaultServer();
    let release: () => void = () => undefined;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    server.on("POST", `${BASE}/chat/start`, async () => {
      await gate;
      return { body: { agent: "agy", launcher: "tmux", address: "w2" } };
    });
    await renderApp(server);
    await userEvent.click(screen.getByRole("button", { name: "New chat" }));
    await within(dialog()).findByText(/Agent: agy/);
    await userEvent.type(within(dialog()).getByLabelText("Message"), "hello");
    const sendBtn = within(dialog()).getByRole("button", { name: "Start chat" });
    sendBtn.focus();
    await userEvent.click(sendBtn);
    await waitFor(() => expect(within(dialog()).getByRole("button", { name: "Applying task action…" })).toBeDisabled());
    await userEvent.tab();
    expect(dialog().contains(document.activeElement)).toBe(true);
    await userEvent.tab({ shift: true });
    expect(dialog().contains(document.activeElement)).toBe(true);
    await userEvent.keyboard("{Escape}");
    expect(screen.getByRole("dialog")).toBeInTheDocument();
    release();
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  });

  it("refreshes the card and board after a successful move", async () => {
    const server = defaultServer();
    server.on("POST", `${TASK_URL}/move`, { body: { task_id: ALPHA.task_id, state: "todo", revision: 5 } });
    const panel = await open(server, ["pick"]);
    const board = server.callsTo("GET", `${BASE}/board`).length;
    const detail = server.callsTo("GET", TASK_URL).length;
    server.on("GET", `${BASE}/board`, { body: makeBoard([makeCard({ ...ALPHA, state: "todo", revision: 5 })]) });
    await openMenuAction(panel, "Move to To do");
    await userEvent.click(within(alertDialog()).getByRole("button", { name: "Confirm" }));
    await waitFor(() => expect(server.callsTo("GET", `${BASE}/board`).length).toBeGreaterThan(board));
    await waitFor(() => expect(server.callsTo("GET", TASK_URL).length).toBeGreaterThan(detail));
    await waitFor(() => expect(within(screen.getByRole("region", { name: /^To do/ })).getByText(ALPHA.title)).toBeInTheDocument());
  });
});

describe("dialog accessibility", () => {
  it("labels the dialog, focuses inside, traps Tab, closes on Esc and restores focus", async () => {
    const server = defaultServer();
    const panel = await open(server, ["trash"]);
    const moreBtn = within(panel).getByRole("button", { name: "More actions" });
    await openMenuAction(panel, "Move to Trash");
    const box = screen.getByRole("dialog", { name: "Move task to trash: Alpha backlog item" });
    expect(box).toHaveAttribute("aria-modal", "true");
    expect(within(box).getByLabelText("Reason")).toHaveFocus();
    const submit = within(box).getByRole("button", { name: "Move task to trash" });
    submit.focus();
    await userEvent.tab();
    expect(box.contains(document.activeElement)).toBe(true);
    expect(document.activeElement).toBe(within(box).getByLabelText("Reason"));
    await userEvent.tab({ shift: true });
    expect(document.activeElement).toBe(submit);
    await userEvent.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(moreBtn).toHaveFocus();
  });

  it("closes on the Cancel button without posting", async () => {
    const server = defaultServer();
    const panel = await open(server, ["pick"]);
    await openMenuAction(panel, "Move to To do");
    await userEvent.click(within(alertDialog()).getByRole("button", { name: "Cancel" }));
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    expect(server.callsTo("POST", `${TASK_URL}/move`)).toHaveLength(0);
  });
});

describe("session loss", () => {
  it("shows a restart notice when the API answers 401", async () => {
    const server = defaultServer();
    server.on("POST", `${TASK_URL}/move`, failure(401, "unauthorized", "session expired"));
    const panel = await open(server, ["pick"]);
    await openMenuAction(panel, "Move to To do");
    await userEvent.click(within(alertDialog()).getByRole("button", { name: "Confirm" }));
    expect(await screen.findByText("The session ended. Restart kander web and open the new URL.")).toBeInTheDocument();
  });
});

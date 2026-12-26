import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { ALPHA, BETA, CSRF, DELTA, ZETA, PROJECT, makeBoard, makeCard, makeDetail, makeMeta } from "../test/fixtures";
import { CSRF_HEADER, defaultServer, failure, type MockServer } from "../test/mocks";
import { renderApp } from "../test/render";
import { setViewportWidth } from "../test/viewport";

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
  it("loads start-options and start-preview automatically, shows default actual values and backlog notice, submits with CSRF, and shows warnings", async () => {
    const server = defaultServer();
    server.on("POST", `${TASK_URL}/start`, {
      body: { task_id: ALPHA.task_id, agent: "agy", launcher: "tmux", address: "w1", superseded: false, warnings: ["slow disk"] },
    });
    const panel = await open(server, ["start", "trash"]);
    const boardCalls = server.callsTo("GET", `${BASE}/board`).length;
    await userEvent.click(within(panel).getByRole("button", { name: "Start" }));
    const box = dialog();
    expect(await within(box).findByText("Standard")).toBeInTheDocument();
    expect(within(box).getByText("M")).toBeInTheDocument();
    expect(within(box).getByText(/in Backlog.*move it to To do first/i)).toBeInTheDocument();
    expect(within(box).queryByRole("button", { name: /Update preview/i })).not.toBeInTheDocument();
    expect(within(box).getByRole("combobox", { name: "Agent" })).toHaveTextContent("Default (agy)");
    expect(within(box).getByRole("combobox", { name: "Launcher" })).toHaveTextContent("Default (tmux)");
    expect(server.callsTo("GET", `${BASE}/start-options`)).toHaveLength(1);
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

  it("auto-previews on menu and custom selection, disables Start while loading, and keeps only the latest preview result", async () => {
    const server = defaultServer();
    let releaseFirst: () => void = () => undefined;
    const firstGate = new Promise<void>((resolve) => {
      releaseFirst = resolve;
    });
    let callCount = 0;
    server.on("GET", `${TASK_URL}/start-preview`, async (call) => {
      callCount += 1;
      const agent = call.search.get("agent") ?? "";
      const launcher = call.search.get("launcher") ?? "";
      if (agent === "codex" && callCount === 2) {
        await firstGate;
        return {
          body: { task_id: ALPHA.task_id, state: "todo", size: "M", tier: "hard", agent: "codex", launcher: "tmux", container_supported: true, startable: true },
        };
      }
      return {
        body: {
          task_id: ALPHA.task_id,
          state: "todo",
          size: "M",
          tier: "standard",
          agent: agent || "agy",
          launcher: launcher || "tmux",
          container_supported: true,
          startable: true,
        },
      };
    });
    server.on("POST", `${TASK_URL}/start`, { body: { task_id: ALPHA.task_id, agent: "custom-agent", launcher: "custom-mux" } });

    const panel = await open(server, ["start"], {}, BETA);
    const betaUrl = `${BASE}/tasks/${BETA.task_id}`;
    server.on("GET", `${betaUrl}/start-preview`, async (call) => {
      const agent = call.search.get("agent") ?? "";
      const launcher = call.search.get("launcher") ?? "";
      if (agent === "codex") {
        await firstGate;
        return {
          body: { task_id: BETA.task_id, state: "todo", size: "M", tier: "hard", agent: "codex", launcher: "tmux", container_supported: true, startable: true },
        };
      }
      return {
        body: {
          task_id: BETA.task_id,
          state: "todo",
          size: "M",
          tier: "standard",
          agent: agent || "agy",
          launcher: launcher || "tmux",
          container_supported: true,
          startable: true,
        },
      };
    });
    server.on("POST", `${betaUrl}/start`, { body: { task_id: BETA.task_id, agent: "custom-agent", launcher: "custom-mux" } });

    await userEvent.click(within(panel).getByRole("button", { name: "Start" }));
    const box = dialog();
    await within(box).findByText("Standard");
    expect(within(box).queryByText(/in Backlog/i)).not.toBeInTheDocument();

    const agentCombo = within(box).getByRole("combobox", { name: "Agent" });
    await userEvent.click(agentCombo);
    await userEvent.click(within(screen.getByRole("listbox", { name: "Agent" })).getByRole("option", { name: "codex" }));
    expect(within(box).getByRole("button", { name: "Start" })).toBeDisabled();

    await userEvent.click(agentCombo);
    const customAgentInput = screen.getByPlaceholderText("Type a custom agent name and press Enter…");
    await userEvent.type(customAgentInput, "custom-agent{Enter}");
    await waitFor(() => expect(within(box).getByRole("button", { name: "Start" })).toBeEnabled());

    releaseFirst();
    await Promise.resolve();
    await waitFor(() => expect(within(box).getByText("custom-agent", { selector: "dd" })).toBeInTheDocument());
    expect(within(box).queryByText("Hard")).not.toBeInTheDocument();

    const launcherCombo = within(box).getByRole("combobox", { name: "Launcher" });
    await userEvent.click(launcherCombo);
    const customLauncherInput = screen.getByPlaceholderText("Type a custom launcher name and press Enter…");
    await userEvent.type(customLauncherInput, "custom-mux{Enter}");
    await waitFor(() => expect(within(box).getByText("custom-mux", { selector: "dd" })).toBeInTheDocument());

    await userEvent.click(within(box).getByRole("button", { name: "Start" }));
    await waitFor(() => expect(server.callsTo("POST", `${betaUrl}/start`)).toHaveLength(1));
    expect(server.callsTo("POST", `${betaUrl}/start`)[0].body).toEqual({
      agent: "custom-agent",
      launcher: "custom-mux",
      expected_revision: BETA.revision,
    });
  });

  it("shows preview failure with Retry and enables Start after retry succeeds", async () => {
    const server = defaultServer();
    let attempts = 0;
    server.on("GET", `${TASK_URL}/start-preview`, () => {
      attempts += 1;
      if (attempts === 1) {
        return failure(500, "internal", "preview server timed out");
      }
      return {
        body: { task_id: ALPHA.task_id, state: "todo", size: "M", tier: "standard", agent: "agy", launcher: "tmux", container_supported: true, startable: true },
      };
    });
    const panel = await open(server, ["start"]);
    await userEvent.click(within(panel).getByRole("button", { name: "Start" }));
    const box = dialog();
    expect(await within(box).findByText("preview server timed out")).toBeInTheDocument();
    expect(within(box).getByRole("button", { name: "Start" })).toBeDisabled();
    await userEvent.click(within(box).getByRole("button", { name: "Retry" }));
    expect(await within(box).findByText("Standard")).toBeInTheDocument();
    expect(within(box).getByRole("button", { name: "Start" })).toBeEnabled();
  });

  it("still starts with defaults and shows error reason when start-options fails", async () => {
    const server = defaultServer();
    server.on("GET", `${BASE}/start-options`, failure(500, "internal", "options file unreadable"));
    server.on("POST", `${TASK_URL}/start`, { body: { task_id: ALPHA.task_id, agent: "agy", launcher: "tmux" } });
    const panel = await open(server, ["start"]);
    await userEvent.click(within(panel).getByRole("button", { name: "Start" }));
    const box = dialog();
    expect(await within(box).findByText(/options file unreadable/)).toBeInTheDocument();
    await waitFor(() => expect(within(box).getByRole("button", { name: "Start" })).toBeEnabled());
    await userEvent.click(within(box).getByRole("button", { name: "Start" }));
    await waitFor(() => expect(server.callsTo("POST", `${TASK_URL}/start`)).toHaveLength(1));
    expect(server.callsTo("POST", `${TASK_URL}/start`)[0].body).toEqual({ expected_revision: ALPHA.revision });
  });

  it("lets keyboard users reach custom Agent and Launcher inputs via Enter then Tab inside StartDialog", async () => {
    const server = defaultServer();
    const panel = await open(server, ["start"]);
    await userEvent.click(within(panel).getByRole("button", { name: "Start" }));
    const box = dialog();
    await within(box).findByText("Standard");

    const agentCombo = within(box).getByRole("combobox", { name: "Agent" });
    agentCombo.focus();
    await userEvent.keyboard("{Enter}");
    expect(screen.getByRole("listbox", { name: "Agent" })).toBeInTheDocument();
    await userEvent.tab();
    const customAgentInput = screen.getByPlaceholderText("Type a custom agent name and press Enter…");
    expect(customAgentInput).toHaveFocus();
    await userEvent.type(customAgentInput, "custom-agent{Enter}");
    await waitFor(() => {
      const previews = server.callsTo("GET", `${TASK_URL}/start-preview`);
      expect(previews[previews.length - 1].search.get("agent")).toBe("custom-agent");
    });

    const launcherCombo = within(box).getByRole("combobox", { name: "Launcher" });
    launcherCombo.focus();
    await userEvent.keyboard("{Enter}");
    expect(screen.getByRole("listbox", { name: "Launcher" })).toBeInTheDocument();
    await userEvent.tab();
    const customLauncherInput = screen.getByPlaceholderText("Type a custom launcher name and press Enter…");
    expect(customLauncherInput).toHaveFocus();
    await userEvent.type(customLauncherInput, "custom-mux{Enter}");
    await waitFor(() => {
      const previews = server.callsTo("GET", `${TASK_URL}/start-preview`);
      expect(previews[previews.length - 1].search.get("launcher")).toBe("custom-mux");
    });
  });

  it("displays scheduled plan together with backlog move notice and submits with confirm digest", async () => {
    const server = defaultServer();
    server.on("GET", `${TASK_URL}/start-preview`, {
      body: {
        task_id: ALPHA.task_id,
        state: "backlog",
        agent: "agy",
        launcher: "tmux",
        plan: "Stage 1: alpha\nStage 2: beta",
        digest: "sha256:plan-digest-1",
        container_supported: true,
        startable: true,
      },
    });
    server.on("POST", `${TASK_URL}/start`, { body: { task_id: ALPHA.task_id, agent: "agy", launcher: "tmux", authorization: "sa-123" } });
    const panel = await open(server, ["start"]);
    await userEvent.click(within(panel).getByRole("button", { name: "Start" }));
    const box = dialog();
    expect(await within(box).findByText(/Stage 1: alpha/)).toBeInTheDocument();
    expect(within(box).getByText(/in Backlog.*move it to To do first/i)).toBeInTheDocument();
    await userEvent.click(within(box).getByRole("button", { name: "Authorize all listed stages" }));
    await waitFor(() => expect(server.callsTo("POST", `${TASK_URL}/start`)).toHaveLength(1));
    expect(server.callsTo("POST", `${TASK_URL}/start`)[0].body).toEqual({
      confirm: "sha256:plan-digest-1",
      expected_revision: ALPHA.revision,
    });
    expect(screen.getByText("Start authorized · sa-123")).toBeInTheDocument();
  });

  it("disables Start and explains why when the launcher cannot start without a terminal", async () => {
    const server = defaultServer();
    server.on("GET", `${TASK_URL}/start-preview`, {
      body: { task_id: ALPHA.task_id, state: "backlog", agent: "agy", launcher: "plain", container_supported: false, startable: true },
    });
    const panel = await open(server, ["start"]);
    await userEvent.click(within(panel).getByRole("button", { name: "Start" }));
    expect(await within(dialog()).findByText(/cannot start an agent without a terminal/i)).toBeInTheDocument();
    expect(within(dialog()).getByRole("button", { name: "Start" })).toBeDisabled();
  });

  it("disables Start when the task is not startable and shows preview warnings", async () => {
    const server = defaultServer();
    server.on("GET", `${TASK_URL}/start-preview`, {
      body: { task_id: ALPHA.task_id, state: "backlog", agent: "agy", launcher: "tmux", container_supported: true, startable: false, warnings: ["needs plan"] },
    });
    const panel = await open(server, ["start"]);
    await userEvent.click(within(panel).getByRole("button", { name: "Start" }));
    expect(await within(dialog()).findByText("The task cannot be started right now.")).toBeInTheDocument();
    expect(within(dialog()).getByText("needs plan")).toBeInTheDocument();
    expect(within(dialog()).getByRole("button", { name: "Start" })).toBeDisabled();
  });

  it("keeps the dialog open and shows the server error when start fails", async () => {
    const server = defaultServer();
    server.on("POST", `${TASK_URL}/start`, failure(409, "launch_unresolved", "no launcher resolved"));
    const panel = await open(server, ["start"]);
    await userEvent.click(within(panel).getByRole("button", { name: "Start" }));
    await within(dialog()).findByText("Standard");
    await userEvent.click(within(dialog()).getByRole("button", { name: "Start" }));
    expect(await within(dialog()).findByRole("alert")).toHaveTextContent("no launcher resolved");
    expect(within(dialog()).getByRole("button", { name: "Start" })).toBeEnabled();
  });

  it("keeps selection, explains card update, and refreshes detail on start revision_conflict", async () => {
    const server = defaultServer();
    server.on("POST", `${TASK_URL}/start`, failure(409, "revision_conflict", "stale revision"));
    const panel = await open(server, ["start"]);
    const detailCalls = server.callsTo("GET", TASK_URL).length;
    await userEvent.click(within(panel).getByRole("button", { name: "Start" }));
    const box = dialog();
    await within(box).findByText("Standard");
    await userEvent.click(within(box).getByRole("combobox", { name: "Agent" }));
    await userEvent.click(within(screen.getByRole("listbox", { name: "Agent" })).getByRole("option", { name: "codex" }));
    await waitFor(() => expect(within(box).getByRole("button", { name: "Start" })).toBeEnabled());
    await userEvent.click(within(box).getByRole("button", { name: "Start" }));
    expect(await within(box).findByRole("alert")).toHaveTextContent(/This task has been updated/i);
    expect(within(box).getByRole("combobox", { name: "Agent" })).toHaveTextContent("codex");
    await waitFor(() => expect(server.callsTo("GET", TASK_URL).length).toBeGreaterThan(detailCalls));
  });
});

describe("talk and chat actions", () => {
  const detailExtra = { start_problem: "plan.md is missing", talk_prompt: "Task card X cannot start because plan.md is missing." };

  it("opens chat prefilled with talk_prompt, supports Ctrl+Enter and Cmd+Enter, keeps Enter as newline, ignores IME composing, and clears draft on success", async () => {
    const server = defaultServer();
    server.on("POST", `${BASE}/chat/start`, { body: { agent: "agy", launcher: "tmux", address: "w2", warnings: ["slow tty"] } });
    const panel = await open(server, ["talk", "pick"], detailExtra);
    await userEvent.click(within(panel).getByRole("button", { name: "Talk to agent" }));
    const box = dialog();
    const message = within(box).getByLabelText("Message");
    expect(message).toHaveValue(detailExtra.talk_prompt);
    expect(await within(box).findByText(/Agent: agy/)).toBeInTheDocument();

    fireEvent.keyDown(message, { key: "Enter", ctrlKey: true, isComposing: true });
    expect(server.callsTo("POST", `${BASE}/chat/start`)).toHaveLength(0);

    await userEvent.type(message, "{Enter}extra line");
    expect(message).toHaveValue(`${detailExtra.talk_prompt}\nextra line`);
    expect(server.callsTo("POST", `${BASE}/chat/start`)).toHaveLength(0);

    fireEvent.keyDown(message, { key: "Enter", ctrlKey: true });
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    const post = server.callsTo("POST", `${BASE}/chat/start`);
    expect(post).toHaveLength(1);
    expect(post[0].body).toEqual({ message: `${detailExtra.talk_prompt}\nextra line` });
    expect(post[0].headers["X-Kander-CSRF"]).toBe(CSRF);
    expect(screen.getByText("Chat started with agent agy and launcher tmux. slow tty")).toBeInTheDocument();

    await userEvent.click(screen.getByRole("button", { name: "New chat" }));
    expect(within(dialog()).getByLabelText("Message")).toHaveValue("");
    await userEvent.type(within(dialog()).getByLabelText("Message"), "meta send");
    await within(dialog()).findByText(/Agent: agy/);
    fireEvent.keyDown(within(dialog()).getByLabelText("Message"), { key: "Enter", metaKey: true });
    await waitFor(() => expect(server.callsTo("POST", `${BASE}/chat/start`)).toHaveLength(2));
  });

  it("preserves draft across close/reopen, isolates per project without browser storage, and asks before overwriting on talk", async () => {
    const server = defaultServer();
    server.on("GET", "/api/meta", {
      body: makeMeta("en", {
        projects: [
          { id: "p-1", name: PROJECT, is_local_cwd: true },
          { id: "p-2", name: "other-proj", is_local_cwd: true },
        ],
      }),
    });
    server.on("GET", "/api/projects/other-proj/board", { body: makeBoard([], { project: "other-proj" }) });
    server.on("GET", "/api/projects/other-proj/chat/preview", { body: { agent: "agy", launcher: "tmux", container_supported: true } });

    await open(server, ["talk"], detailExtra);
    await userEvent.click(screen.getByRole("button", { name: "New chat" }));
    await userEvent.type(within(dialog()).getByLabelText("Message"), "project one draft");
    await userEvent.keyboard("{Escape}");
    expect(screen.queryByRole("dialog")).not.toBeInTheDocument();
    expect(window.localStorage.getItem("kander.web.chat.draft")).toBeNull();
    expect(window.sessionStorage.length).toBe(0);

    await userEvent.click(screen.getByRole("button", { name: "New chat" }));
    expect(within(dialog()).getByLabelText("Message")).toHaveValue("project one draft");
    await userEvent.keyboard("{Escape}");

    await userEvent.click(screen.getByRole("button", { name: "other-proj" }));
    await userEvent.click(screen.getByRole("button", { name: "New chat" }));
    expect(within(dialog()).getByLabelText("Message")).toHaveValue("");
    await userEvent.type(within(dialog()).getByLabelText("Message"), "project two draft");
    await userEvent.keyboard("{Escape}");

    await userEvent.click(screen.getByRole("button", { name: PROJECT }));
    const reloadedPanel = await screen.findByRole("button", { name: "New chat" });
    expect(reloadedPanel).toBeInTheDocument();

    await userEvent.click(screen.getByRole("button", { name: "New chat" }));
    expect(within(dialog()).getByLabelText("Message")).toHaveValue("project one draft");
    await userEvent.keyboard("{Escape}");

    const card = await screen.findByRole("link", { name: new RegExp(ALPHA.title) });
    await userEvent.click(card);
    const taskPanel = await screen.findByRole("complementary", { name: "Task details" });
    await userEvent.click(within(taskPanel).getByRole("button", { name: "Talk to agent" }));

    const conflictBox = dialog();
    expect(within(conflictBox).getByLabelText("Message")).toHaveValue("project one draft");
    expect(within(conflictBox).getByText(detailExtra.talk_prompt)).toBeInTheDocument();
    await userEvent.click(within(conflictBox).getByRole("button", { name: "Keep existing draft" }));
    expect(within(conflictBox).getByLabelText("Message")).toHaveValue("project one draft");
    await userEvent.keyboard("{Escape}");

    await userEvent.click(within(taskPanel).getByRole("button", { name: "Talk to agent" }));
    const conflictBox2 = dialog();
    await userEvent.click(within(conflictBox2).getByRole("button", { name: "Use task prompt" }));
    expect(within(conflictBox2).getByLabelText("Message")).toHaveValue(detailExtra.talk_prompt);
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

  it("requires a non-blank message and focuses the textarea without posting", async () => {
    const server = defaultServer();
    await renderApp(server);
    await userEvent.click(screen.getByRole("button", { name: "New chat" }));
    await within(dialog()).findByText(/Agent: agy/);
    await userEvent.type(within(dialog()).getByLabelText("Message"), "   ");
    await userEvent.click(within(dialog()).getByRole("button", { name: "Start chat" }));
    expect(within(dialog()).getByText("Required; enter a non-blank value")).toBeInTheDocument();
    const textarea = within(dialog()).getByLabelText("Message");
    expect(textarea).toHaveAttribute("aria-invalid", "true");
    expect(textarea).toHaveFocus();
    expect(server.callsTo("POST", `${BASE}/chat/start`)).toHaveLength(0);
  });

  it("blocks chat when the launcher has no container support", async () => {
    const server = defaultServer();
    server.on("GET", `${BASE}/chat/preview`, { body: { agent: "agy", launcher: "plain", container_supported: false } });
    await renderApp(server);
    await userEvent.click(screen.getByRole("button", { name: "New chat" }));
    expect(await within(dialog()).findByText(/cannot start a session without a terminal/i)).toBeInTheDocument();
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

  it("posts focus with the CSRF header and shows the message in a toast", async () => {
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

  it("shows localized focus errors in an alert", async () => {
    const server = defaultServer();
    server.on("POST", `${DELTA_URL}/focus`, failure(409, "not_local", "the agent runs on another host"));
    const panel = await open(server, ["focus"], {}, DELTA);
    await userEvent.click(within(panel).getByRole("button", { name: "Open agent window" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("The executing agent for this task does not run on this host.");
  });
});

describe("move actions", () => {
  it("executes pick directly without confirmation, shows Undo toast, and undoes using returned revision", async () => {
    const server = defaultServer();
    server.on("POST", `${TASK_URL}/move`, (call) => {
      if (call.body?.action === "pick") {
        return { body: { task_id: ALPHA.task_id, state: "todo", revision: 5 } };
      }
      return { body: { task_id: ALPHA.task_id, state: "backlog", revision: 6 } };
    });
    const panel = await open(server, ["pick"]);
    const boardBefore = server.callsTo("GET", `${BASE}/board`).length;
    await openMenuAction(panel, "Move to To do");

    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    await waitFor(() => expect(server.callsTo("POST", `${TASK_URL}/move`)).toHaveLength(1));
    expect(server.callsTo("POST", `${TASK_URL}/move`)[0].body).toEqual({ action: "pick", expected_revision: ALPHA.revision });
    expect(server.callsTo("POST", `${TASK_URL}/move`)[0].headers["X-Kander-CSRF"]).toBe(CSRF);
    expect(screen.getByText("Moved to To do.")).toBeInTheDocument();
    await waitFor(() => expect(server.callsTo("GET", `${BASE}/board`).length).toBeGreaterThan(boardBefore));

    await userEvent.click(screen.getByRole("button", { name: "Undo" }));
    await waitFor(() => expect(server.callsTo("POST", `${TASK_URL}/move`)).toHaveLength(2));
    expect(server.callsTo("POST", `${TASK_URL}/move`)[1].body).toEqual({ action: "backlog", expected_revision: 5 });
    expect(await screen.findByText("Undone. Returned to Backlog.")).toBeInTheDocument();
  });

  it("executes backlog directly when flow is not active and shows backend error without retrying when undo fails", async () => {
    const server = defaultServer();
    server.on("POST", `${TASK_URL}/move`, (call) => {
      if (call.body?.action === "backlog") {
        return { body: { task_id: ALPHA.task_id, state: "backlog", revision: 11 } };
      }
      return failure(409, "revision_conflict", "server says revision moved to 12");
    });
    const panel = await open(server, ["backlog"]);
    await openMenuAction(panel, "Return to Backlog");

    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    await waitFor(() => expect(server.callsTo("POST", `${TASK_URL}/move`)).toHaveLength(1));
    expect(server.callsTo("POST", `${TASK_URL}/move`)[0].body).toEqual({ action: "backlog", expected_revision: ALPHA.revision });
    expect(screen.getByText("Returned to Backlog.")).toBeInTheDocument();

    await userEvent.click(screen.getByRole("button", { name: "Undo" }));
    await waitFor(() => expect(server.callsTo("POST", `${TASK_URL}/move`)).toHaveLength(2));
    expect(server.callsTo("POST", `${TASK_URL}/move`)[1].body).toEqual({ action: "pick", expected_revision: 11 });
    expect(await screen.findByRole("alert")).toHaveTextContent("server says revision moved to 12");
    expect(server.callsTo("POST", `${TASK_URL}/move`)).toHaveLength(2);
  });

  it("confirms backlog with Return and Cancel when flow.status is active, prevents double submit, and offers Undo", async () => {
    const server = defaultServer();
    let release: () => void = () => undefined;
    const gate = new Promise<void>((resolve) => {
      release = resolve;
    });
    server.on("POST", `${TASK_URL}/move`, async () => {
      await gate;
      return { body: { task_id: ALPHA.task_id, state: "backlog", revision: 7 } };
    });
    const activeCard = makeCard({
      ...ALPHA,
      state: "todo",
      flow: { role: "standalone", status: "active", host: "lab-host", action: "kander start status alpha" },
    });
    const panel = await open(server, ["backlog"], {}, activeCard);
    await openMenuAction(panel, "Return to Backlog");

    const box = alertDialog();
    expect(within(box).getByText(/authorized to auto-start on lab-host/i)).toBeInTheDocument();
    await userEvent.click(within(box).getByRole("button", { name: "Cancel" }));
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    expect(server.callsTo("POST", `${TASK_URL}/move`)).toHaveLength(0);

    await openMenuAction(panel, "Return to Backlog");
    const confirm = within(alertDialog()).getByRole("button", { name: "Return" });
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
    expect(screen.getByText("Returned to Backlog.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Undo" })).toBeInTheDocument();
  });

  it("archives a done card with consequence warning, decision hint, and focuses first invalid field", async () => {
    const server = defaultServer();
    const url = `${BASE}/tasks/${ZETA.task_id}/move`;
    server.on("POST", url, { body: { task_id: ZETA.task_id, state: "archived", revision: 9 } });
    const panel = await open(server, ["archive"], {}, ZETA);
    await openMenuAction(panel, "Archive");
    const box = dialog();
    expect(within(box).getByText(/Archiving is final and cannot be undone/)).toBeInTheDocument();
    expect(within(box).getByText(/who made this decision and when/i)).toBeInTheDocument();
    expect(within(box).queryByLabelText("Archive result")).not.toBeInTheDocument();
    expect(within(box).queryByLabelText("Replacement task ID")).not.toBeInTheDocument();

    const submitBtn = within(box).getByRole("button", { name: "Archive" });
    submitBtn.focus();
    await userEvent.click(submitBtn);
    expect(within(box).getAllByText("Required; enter a non-blank value")).toHaveLength(2);
    expect(within(box).getByLabelText("Reason")).toHaveAttribute("aria-invalid", "true");
    expect(within(box).getByLabelText("Reason")).toHaveFocus();
    expect(within(box).getByLabelText("Decision reference")).toHaveAttribute("aria-invalid", "true");
    expect(server.callsTo("POST", url)).toHaveLength(0);

    await userEvent.type(within(box).getByLabelText("Reason"), "  shipped  ");
    await userEvent.type(within(box).getByLabelText("Decision reference"), "   ");
    await userEvent.click(submitBtn);
    expect(within(box).getAllByText("Required; enter a non-blank value")).toHaveLength(1);
    expect(within(box).getByLabelText("Decision reference")).toHaveFocus();
    expect(server.callsTo("POST", url)).toHaveLength(0);

    await userEvent.type(within(box).getByLabelText("Decision reference"), "20261215-decision");
    await userEvent.click(submitBtn);
    await waitFor(() => expect(server.callsTo("POST", url)).toHaveLength(1));
    expect(server.callsTo("POST", url)[0].body).toEqual({ action: "archive", expected_revision: ZETA.revision, reason: "shipped", decision: "20261215-decision" });
  });

  it("archives an unfinished card with a result, requires duplicate_of for duplicates, and focuses duplicate_of first", async () => {
    const server = defaultServer();
    server.on("POST", `${TASK_URL}/move`, { body: { task_id: ALPHA.task_id, state: "archived", revision: 9 } });
    const panel = await open(server, ["archive"]);
    await openMenuAction(panel, "Archive");
    const box = dialog();
    const result = within(box).getByRole("combobox", { name: "Archive result" });
    await userEvent.click(result);
    const listbox = screen.getByRole("listbox", { name: "Archive result" });
    expect(within(listbox).getAllByRole("option").map((option) => option.textContent)).toEqual(["Cancelled", "Duplicate", "Won't fix"]);
    expect(within(box).queryByLabelText("Replacement task ID")).not.toBeInTheDocument();
    await userEvent.click(within(listbox).getByRole("option", { name: "Duplicate" }));
    expect(within(box).getByLabelText("Replacement task ID")).toBeInTheDocument();
    await userEvent.type(within(box).getByLabelText("Reason"), "superseded");
    await userEvent.type(within(box).getByLabelText("Decision reference"), "dec-1");
    await userEvent.click(within(box).getByRole("button", { name: "Archive" }));
    expect(within(box).getByText("Required; enter a non-blank value")).toBeInTheDocument();
    expect(within(box).getByLabelText("Replacement task ID")).toHaveAttribute("aria-invalid", "true");
    expect(within(box).getByLabelText("Replacement task ID")).toHaveFocus();
    expect(server.callsTo("POST", `${TASK_URL}/move`)).toHaveLength(0);
    await userEvent.type(within(box).getByLabelText("Replacement task ID"), "20261215-new-task");
    await userEvent.click(within(box).getByRole("button", { name: "Archive" }));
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

  it("sends a plain wontfix result and no duplicate_of for other results", async () => {
    const server = defaultServer();
    server.on("POST", `${TASK_URL}/move`, { body: { task_id: ALPHA.task_id, state: "archived", revision: 9 } });
    const panel = await open(server, ["archive"]);
    await openMenuAction(panel, "Archive");
    const box = dialog();
    await userEvent.click(within(box).getByRole("combobox", { name: "Archive result" }));
    await userEvent.click(within(screen.getByRole("listbox", { name: "Archive result" })).getByRole("option", { name: "Duplicate" }));
    await userEvent.click(within(box).getByRole("combobox", { name: "Archive result" }));
    await userEvent.click(within(screen.getByRole("listbox", { name: "Archive result" })).getByRole("option", { name: "Won't fix" }));
    await userEvent.keyboard("{ArrowDown}");
    expect(screen.getByRole("listbox", { name: "Archive result" })).toBeInTheDocument();
    const reasonBox = within(box).getByLabelText("Reason");
    await userEvent.click(reasonBox);
    expect(screen.queryByRole("listbox")).not.toBeInTheDocument();
    expect(reasonBox).toHaveFocus();
    await userEvent.type(reasonBox, "ship");
    expect(reasonBox).toHaveValue("ship");
    await userEvent.type(within(box).getByLabelText("Decision reference"), "d");
    await userEvent.click(within(box).getByRole("button", { name: "Archive" }));
    await waitFor(() => expect(server.callsTo("POST", `${TASK_URL}/move`)).toHaveLength(1));
    expect(server.callsTo("POST", `${TASK_URL}/move`)[0].body).toEqual({ action: "archive", expected_revision: ALPHA.revision, result: "wontfix", reason: "ship", decision: "d" });
  });

  it("closes non-custom Archive result menu on Tab and Shift+Tab while keeping focus inside the archive sheet", async () => {
    const server = defaultServer();
    const panel = await open(server, ["archive"]);
    await openMenuAction(panel, "Archive");
    const box = dialog();
    const resultCombo = within(box).getByRole("combobox", { name: "Archive result" });

    resultCombo.focus();
    await userEvent.keyboard("{Enter}");
    expect(screen.getByRole("listbox", { name: "Archive result" })).toBeInTheDocument();
    await userEvent.tab();
    expect(screen.queryByRole("listbox")).not.toBeInTheDocument();
    expect(box.contains(document.activeElement)).toBe(true);
    expect(within(box).getByLabelText("Reason")).toHaveFocus();

    resultCombo.focus();
    await userEvent.keyboard("{Enter}");
    expect(screen.getByRole("listbox", { name: "Archive result" })).toBeInTheDocument();
    await userEvent.tab({ shift: true });
    expect(screen.queryByRole("listbox")).not.toBeInTheDocument();
    expect(box.contains(document.activeElement)).toBe(true);
    expect(document.activeElement).not.toBe(document.body);
  });

  it("trashes with consequence warning, decision hint, reason and decision", async () => {
    const server = defaultServer();
    server.on("POST", `${TASK_URL}/move`, { body: { task_id: ALPHA.task_id, state: "trash", revision: 9 } });
    const panel = await open(server, ["trash"]);
    await openMenuAction(panel, "Move to Trash");
    const box = dialog();
    expect(within(box).queryByLabelText("Archive result")).not.toBeInTheDocument();
    expect(within(box).getByText(/Moving a task to Trash cannot be undone/i)).toBeInTheDocument();
    expect(within(box).getByText(/who made this decision and when/i)).toBeInTheDocument();
    await userEvent.click(within(box).getByRole("button", { name: "Move to Trash" }));
    expect(within(box).getAllByText("Required; enter a non-blank value")).toHaveLength(2);
    expect(within(box).getByLabelText("Reason")).toHaveFocus();
    await userEvent.type(within(box).getByLabelText("Reason"), "junk");
    await userEvent.type(within(box).getByLabelText("Decision reference"), "dec-2");
    await userEvent.click(within(box).getByRole("button", { name: "Move to Trash" }));
    await waitFor(() => expect(server.callsTo("POST", `${TASK_URL}/move`)).toHaveLength(1));
    expect(server.callsTo("POST", `${TASK_URL}/move`)[0].body).toEqual({ action: "trash", expected_revision: ALPHA.revision, reason: "junk", decision: "dec-2" });
  });

  it("keeps form input, explains card update, and reloads detail and board on revision_conflict", async () => {
    const server = defaultServer();
    server.on("POST", `${TASK_URL}/move`, failure(409, "revision_conflict", "the card changed to revision 8"));
    const panel = await open(server, ["trash"]);
    const boardCalls = server.callsTo("GET", `${BASE}/board`).length;
    const detailCalls = server.callsTo("GET", TASK_URL).length;
    await openMenuAction(panel, "Move to Trash");
    const box = dialog();
    await userEvent.type(within(box).getByLabelText("Reason"), "junk");
    await userEvent.type(within(box).getByLabelText("Decision reference"), "dec-2");
    await userEvent.click(within(box).getByRole("button", { name: "Move to Trash" }));
    expect(await within(box).findByRole("alert")).toHaveTextContent(/This task has been updated/i);
    expect(within(box).getByLabelText("Reason")).toHaveValue("junk");
    expect(within(box).getByLabelText("Decision reference")).toHaveValue("dec-2");
    await waitFor(() => expect(server.callsTo("GET", `${BASE}/board`).length).toBeGreaterThan(boardCalls));
    await waitFor(() => expect(server.callsTo("GET", TASK_URL).length).toBeGreaterThan(detailCalls));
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

  it("lets keyboard users focus and activate Undo while medium (900px) detail overlay stays open", async () => {
    setViewportWidth(900);
    const server = defaultServer();
    let rev = ALPHA.revision;
    let currentState = "backlog";
    server.on("GET", TASK_URL, () => ({
      body: makeDetail(makeCard({ ...ALPHA, state: currentState, revision: rev }), {
        available_actions: ["pick", "backlog"],
      }),
    }));
    server.on("POST", `${TASK_URL}/move`, (call) => {
      rev += 1;
      currentState = call.body?.action === "pick" ? "todo" : "backlog";
      return { body: { task_id: ALPHA.task_id, state: currentState, revision: rev } };
    });

    await renderApp(server, `#/task/${ALPHA.task_id}`);
    const panel = await screen.findByRole("dialog", { name: "Task details" });
    await within(panel).findByRole("heading", { level: 2, name: ALPHA.title });

    await openMenuAction(panel, "Move to To do");
    await waitFor(() => expect(screen.getByRole("button", { name: "Undo" })).toBeInTheDocument());
    expect(screen.getByRole("dialog", { name: "Task details" })).toBeInTheDocument();

    const undoPickBtn = screen.getByRole("button", { name: "Undo" });
    for (let step = 0; step < 20 && document.activeElement !== undoPickBtn; step += 1) {
      await userEvent.tab({ shift: true });
    }
    expect(undoPickBtn).toHaveFocus();
    await userEvent.keyboard("{Enter}");
    await waitFor(() => expect(server.callsTo("POST", `${TASK_URL}/move`)).toHaveLength(2));
    expect(server.callsTo("POST", `${TASK_URL}/move`)[1].body).toEqual({ action: "backlog", expected_revision: ALPHA.revision + 1 });
    await waitFor(() => expect(screen.getByText("Undone. Returned to Backlog.")).toBeInTheDocument());

    await openMenuAction(panel, "Return to Backlog");
    await waitFor(() => expect(screen.getByRole("button", { name: "Undo" })).toBeInTheDocument());

    const undoBacklogBtn = screen.getByRole("button", { name: "Undo" });
    for (let step = 0; step < 20 && document.activeElement !== undoBacklogBtn; step += 1) {
      await userEvent.tab({ shift: true });
    }
    expect(undoBacklogBtn).toHaveFocus();
    await userEvent.keyboard("{Enter}");
    await waitFor(() => expect(server.callsTo("POST", `${TASK_URL}/move`)).toHaveLength(4));
    expect(server.callsTo("POST", `${TASK_URL}/move`)[3].body).toEqual({ action: "pick", expected_revision: ALPHA.revision + 3 });
  });

  it("refreshes the card and board after a successful direct move", async () => {
    const server = defaultServer();
    server.on("POST", `${TASK_URL}/move`, { body: { task_id: ALPHA.task_id, state: "todo", revision: 5 } });
    const panel = await open(server, ["pick"]);
    const board = server.callsTo("GET", `${BASE}/board`).length;
    const detail = server.callsTo("GET", TASK_URL).length;
    server.on("GET", `${BASE}/board`, { body: makeBoard([makeCard({ ...ALPHA, state: "todo", revision: 5 })]) });
    await openMenuAction(panel, "Move to To do");
    await waitFor(() => expect(server.callsTo("GET", `${BASE}/board`).length).toBeGreaterThan(board));
    await waitFor(() => expect(server.callsTo("GET", TASK_URL).length).toBeGreaterThan(detail));
    await waitFor(() => expect(within(screen.getByRole("region", { name: /^To do/ })).getByText(ALPHA.title)).toBeInTheDocument());
  });

  it("explains submitter re-confirmation before returning a request card to backlog and omits Undo (L-1222-39)", async () => {
    const server = defaultServer();
    server.on("POST", `${TASK_URL}/move`, { body: { task_id: ALPHA.task_id, state: "backlog", revision: 6 } });
    const panel = await open(server, ["backlog"], { state: "todo", request: true });

    await openMenuAction(panel, "Return to Backlog");
    const confirmBox = await screen.findByRole("alertdialog", { name: "Return request card to Backlog?" });
    expect(confirmBox).toHaveTextContent("submitter must confirm this request card again before it can return to To do");
    await userEvent.click(within(confirmBox).getByRole("button", { name: "Cancel" }));
    expect(server.callsTo("POST", `${TASK_URL}/move`)).toHaveLength(0);

    await openMenuAction(panel, "Return to Backlog");
    const confirmBox2 = await screen.findByRole("alertdialog", { name: "Return request card to Backlog?" });
    await userEvent.click(within(confirmBox2).getByRole("button", { name: "Return" }));

    await waitFor(() => expect(server.callsTo("POST", `${TASK_URL}/move`)).toHaveLength(1));
    expect(server.callsTo("POST", `${TASK_URL}/move`)[0].body).toEqual({
      action: "backlog",
      expected_revision: ALPHA.revision,
    });
    const toastText = await screen.findByText("Returned to Backlog.");
    const toast = toastText.closest(".ui-toast") as HTMLElement;
    expect(toast).not.toBeNull();
    expect(within(toast).queryByRole("button", { name: "Undo" })).not.toBeInTheDocument();
  });

  it("explains both auto-start stop and submitter re-confirmation for an active request card and omits Undo (L-1222-39)", async () => {
    const server = defaultServer();
    server.on("POST", `${TASK_URL}/move`, { body: { task_id: ALPHA.task_id, state: "backlog", revision: 6 } });
    const panel = await open(server, ["backlog"], {
      state: "todo",
      request: true,
      flow: { role: "standalone", status: "active", host: "lab-host", action: "kander start status alpha" },
    });

    await openMenuAction(panel, "Return to Backlog");
    const confirmBox = await screen.findByRole("alertdialog", { name: "Return to Backlog?" });
    expect(confirmBox).toHaveTextContent("lab-host");
    expect(confirmBox).toHaveTextContent("submitter must also confirm this request card again");
    await userEvent.click(within(confirmBox).getByRole("button", { name: "Return" }));

    await waitFor(() => expect(server.callsTo("POST", `${TASK_URL}/move`)).toHaveLength(1));
    const toastText = await screen.findByText("Returned to Backlog.");
    const toast = toastText.closest(".ui-toast") as HTMLElement;
    expect(toast).not.toBeNull();
    expect(within(toast).queryByRole("button", { name: "Undo" })).not.toBeInTheDocument();
  });

  it("keeps direct backlog return with Undo for ordinary non-request cards (L-1222-39)", async () => {
    const server = defaultServer();
    server.on("POST", `${TASK_URL}/move`, { body: { task_id: ALPHA.task_id, state: "backlog", revision: 6 } });
    const panel = await open(server, ["backlog"], { state: "todo", request: false });

    await openMenuAction(panel, "Return to Backlog");
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();
    await waitFor(() => expect(server.callsTo("POST", `${TASK_URL}/move`)).toHaveLength(1));
    const toastText = await screen.findByText("Returned to Backlog.");
    const toast = toastText.closest(".ui-toast") as HTMLElement;
    expect(toast).not.toBeNull();
    expect(within(toast).getByRole("button", { name: "Undo" })).toBeInTheDocument();
  });
});

describe("dialog accessibility", () => {
  it("labels the dialog, focuses inside, traps Tab, closes on Esc and restores focus", async () => {
    const server = defaultServer();
    const panel = await open(server, ["trash"]);
    const moreBtn = within(panel).getByRole("button", { name: "More actions" });
    await openMenuAction(panel, "Move to Trash");
    const box = screen.getByRole("dialog", { name: "Move to Trash: Alpha backlog item" });
    expect(box).toHaveAttribute("aria-modal", "true");
    expect(within(box).getByLabelText("Reason")).toHaveFocus();
    const submit = within(box).getByRole("button", { name: "Move to Trash" });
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
});

describe("session loss", () => {
  it("shows a restart notice when the API answers 401", async () => {
    const server = defaultServer();
    server.on("POST", `${TASK_URL}/move`, failure(401, "unauthorized", "session expired"));
    const panel = await open(server, ["pick"]);
    await openMenuAction(panel, "Move to To do");
    expect(await screen.findByText("The session ended. Restart kander web and open the new URL.")).toBeInTheDocument();
  });
});

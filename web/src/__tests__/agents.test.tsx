import { act, fireEvent, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import type { AgentDetailResponse, AgentsListResponse } from "../typesSettings";
import { CSRF_HEADER, defaultServer } from "../test/mocks";
import { renderApp } from "../test/render";
import { setViewportWidth } from "../test/viewport";

const AGENTS_LIST: AgentsListResponse = {
  user_dir: "/home/u/.local/share/kander/agents",
  agents: [
    {
      name: "claude",
      display_name: "Claude Code",
      source: "embedded",
      builtin: true,
      overridden: false,
      path: "agents/claude.json",
      executable: "claude",
      session_mode: "generated",
      supports_review: true,
      supports_effort: true,
      has_rules: true,
    },
    {
      name: "codex",
      display_name: "Codex Custom",
      source: "global-overrides-embedded",
      builtin: true,
      overridden: true,
      path: "/home/u/.local/share/kander/agents/codex.json",
      executable: "codex",
      session_mode: "discovered",
      supports_review: true,
      supports_effort: true,
      has_rules: true,
    },
    {
      name: "my-agent",
      display_name: "My Agent",
      source: "global",
      builtin: false,
      overridden: false,
      path: "/home/u/.local/share/kander/agents/my-agent.json",
      executable: "my-agent",
      session_mode: "generated",
      supports_review: false,
      supports_effort: false,
      has_rules: false,
    },
  ],
  invalid: [{ name: "broken", path: "/home/u/.local/share/kander/agents/broken.json", error: "invalid JSON" }],
};

function agentDetail(
  name: string,
  source: AgentDetailResponse["source"],
  builtin: boolean,
  overridden: boolean,
  definitionOverride?: Record<string, unknown>,
): AgentDetailResponse {
  const definition = definitionOverride ?? {
    schema_version: 2,
    name,
    path: name,
    args: { start: ["--run", "{prompt}"] },
    session: { mode: "generated" },
  };
  return {
    name,
    source,
    builtin,
    overridden,
    path: source === "embedded" ? `agents/${name}.json` : `/home/u/.local/share/kander/agents/${name}.json`,
    raw: JSON.stringify(definition, null, 2),
    definition,
  };
}

describe("agents view", () => {
  it("lists agents by source in grouped list, shows summary, disables delete for embedded, and locates validation errors while preserving text", async () => {
    const server = defaultServer();
    server.on("GET", "/api/agents", { body: AGENTS_LIST });
    server.on("GET", "/api/agents/claude", { body: agentDetail("claude", "embedded", true, false) });
    server.on("GET", "/api/agents/my-agent", {
      body: agentDetail("my-agent", "global", false, false, {
        schema_version: 2,
        name: "my-agent",
        args: { start: ["--run", "{prompt}"] },
      }),
    });
    server.on("PUT", "/api/agents/my-agent", {
      status: 400,
      body: {
        error: {
          code: "invalid_definition",
          message: "agent definition is invalid",
          errors: [{ field: "args.start", message: "missing required placeholder" }],
        },
      },
    });

    await renderApp(server, "#/agents", false);
    expect(await screen.findByText(/invalid JSON/)).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Agent Definitions" })).toBeInTheDocument();

    const listPane = screen.getByRole("complementary", { name: "Agent list" });
    expect(within(listPane).getByText("Built-in")).toBeInTheDocument();
    expect(within(listPane).getByText("Overrides built-in")).toBeInTheDocument();
    expect(within(listPane).getByText("Global")).toBeInTheDocument();

    const summary = await screen.findByRole("region", { name: "Summary" });
    expect(within(summary).getByText("agents/claude.json")).toBeInTheDocument();
    expect(within(summary).getByText("Executable")).toBeInTheDocument();
    expect(within(summary).getByText("Session mode")).toBeInTheDocument();
    expect(within(summary).getByText("generated")).toBeInTheDocument();

    expect(await screen.findByRole("button", { name: "Customize / Create Override" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Delete" })).toBeDisabled();

    await userEvent.click(screen.getByRole("button", { name: /My Agent/ }));
    const mySummary = await screen.findByRole("region", { name: "Summary" });
    expect(within(mySummary).getByText("/home/u/.local/share/kander/agents/my-agent.json")).toBeInTheDocument();
    expect(within(mySummary).queryByText("Executable")).not.toBeInTheDocument();
    expect(within(mySummary).queryByText("Session mode")).not.toBeInTheDocument();

    const editor = await screen.findByLabelText("Schema v2 JSON");
    const badJson = '{\n  "schema_version": 2,\n  "name": "my-agent",\n  "args": {\n    "start": []\n  }\n}';
    fireEvent.change(editor, { target: { value: badJson } });
    await userEvent.click(screen.getByRole("button", { name: "Save" }));

    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("args.start");
    expect(alert).toHaveTextContent("missing required placeholder");
    expect(editor).toHaveValue(badJson);

    const locateBtn = within(alert).getByRole("button", { name: /args\.start/ });
    expect(locateBtn).toHaveTextContent("Line 5");
    await userEvent.click(locateBtn);
    expect(editor).toHaveFocus();
  });

  it("supports viewing builtin for overridden agent, restoring builtin with impact text, and running check probe with icon and readable status", async () => {
    const server = defaultServer();
    server.on("GET", "/api/agents", { body: AGENTS_LIST });
    server.on("GET", "/api/agents/claude", { body: agentDetail("claude", "embedded", true, false) });
    server.on("GET", "/api/agents/codex", (call) => ({
      body: agentDetail("codex", call.search.get("builtin") === "true" ? "embedded" : "global-overrides-embedded", true, true),
    }));
    server.on("POST", "/api/agents/codex/check", {
      body: {
        agent: "codex",
        passed: true,
        steps: [
          { name: "definition", status: "pass", detail: "schema v2 valid" },
          { name: "executables", status: "warn", detail: "using fallback PATH" },
        ],
        preview: { start: ["--model", "example-model"] },
      },
    });
    server.on("DELETE", "/api/agents/codex", { body: { name: "codex", deleted: true, restored_builtin: true } });

    await renderApp(server, "#/agents", false);
    await userEvent.click(await screen.findByRole("button", { name: /Codex Custom/ }));

    await userEvent.click(await screen.findByRole("button", { name: "View built-in" }));
    expect(server.callsTo("GET", "/api/agents/codex").at(-1)?.search.get("builtin")).toBe("true");

    await userEvent.click(screen.getByLabelText("Probe session discovery"));
    await userEvent.click(screen.getByRole("button", { name: "Run check" }));
    expect(await screen.findByText("Check passed for codex")).toBeInTheDocument();
    expect(screen.getByText("schema v2 valid")).toBeInTheDocument();
    expect(screen.getByText("Passed")).toBeInTheDocument();
    expect(screen.getByText("Warning")).toBeInTheDocument();
    expect(document.querySelector('.admin-probe-step [data-icon="check"]')).not.toBeNull();
    expect(document.querySelector('.admin-probe-step [data-icon="warning"]')).not.toBeNull();

    const checkCall = server.callsTo("POST", "/api/agents/codex/check")[0];
    expect(checkCall.search.get("probe_discovery")).toBe("true");
    expect(checkCall.headers).toMatchObject(CSRF_HEADER);

    await userEvent.click(screen.getByRole("button", { name: "Restore built-in" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Restore built-in" });
    expect(dialog).toHaveTextContent(/permanently removed/i);
    await userEvent.click(within(dialog).getByRole("button", { name: "Restore built-in" }));
    await screen.findByText("Restored built-in agent “codex”.");
    expect(server.callsTo("DELETE", "/api/agents/codex")[0].headers).toMatchObject(CSRF_HEADER);
  });

  it("prompts Discard changes / Keep editing when leaving an item or page with unsaved JSON edits", async () => {
    const server = defaultServer();
    server.on("GET", "/api/agents", { body: AGENTS_LIST });
    server.on("GET", "/api/agents/claude", { body: agentDetail("claude", "embedded", true, false) });
    server.on("GET", "/api/agents/codex", { body: agentDetail("codex", "global-overrides-embedded", true, true) });
    server.on("GET", "/api/agents/my-agent", { body: agentDetail("my-agent", "global", false, false) });

    await renderApp(server, "#/settings/agents", false);
    await userEvent.click(await screen.findByRole("button", { name: /My Agent/ }));
    const editor = await screen.findByLabelText("Schema v2 JSON");
    fireEvent.change(editor, { target: { value: '{"schema_version":2,"name":"my-agent","edited":true}' } });

    await userEvent.click(screen.getByRole("button", { name: /Codex Custom/ }));
    const itemDialog = await screen.findByRole("alertdialog", { name: "Unsaved JSON changes" });
    await userEvent.click(within(itemDialog).getByRole("button", { name: "Keep editing" }));
    expect(screen.getByLabelText("Schema v2 JSON")).toHaveValue('{"schema_version":2,"name":"my-agent","edited":true}');

    const nav = screen.getByRole("navigation", { name: "Settings sections" });
    await userEvent.click(within(nav).getByRole("button", { name: "Diagnostics" }));
    const pageDialog = await screen.findByRole("alertdialog", { name: "Unsaved JSON changes" });
    await userEvent.click(within(pageDialog).getByRole("button", { name: "Discard changes" }));
    expect(await screen.findByRole("heading", { name: "Diagnostics" })).toBeInTheDocument();
  });

  it("shows list first and detail with Back on narrow viewports", async () => {
    setViewportWidth(390);
    const server = defaultServer();
    server.on("GET", "/api/agents", { body: AGENTS_LIST });
    server.on("GET", "/api/agents/my-agent", { body: agentDetail("my-agent", "global", false, false) });

    await renderApp(server, "#/settings/agents", false);
    expect(await screen.findByRole("complementary", { name: "Agent list" })).toBeInTheDocument();
    expect(screen.queryByLabelText("Schema v2 JSON")).not.toBeInTheDocument();

    await userEvent.click(screen.getByRole("button", { name: /My Agent/ }));
    expect(await screen.findByLabelText("Schema v2 JSON")).toBeInTheDocument();
    expect(screen.queryByRole("complementary", { name: "Agent list" })).not.toBeInTheDocument();

    await userEvent.click(screen.getByRole("button", { name: "Back to agents" }));
    expect(await screen.findByRole("complementary", { name: "Agent list" })).toBeInTheDocument();
  });

  it("keeps detail and unsaved JSON draft intact when shrinking from 900px to 390px", async () => {
    setViewportWidth(900);
    const server = defaultServer();
    server.on("GET", "/api/agents", {
      body: { ...AGENTS_LIST, agents: [AGENTS_LIST.agents[2], AGENTS_LIST.agents[0]] },
    });
    server.on("GET", "/api/agents/my-agent", { body: agentDetail("my-agent", "global", false, false) });

    await renderApp(server, "#/settings/agents", false);
    const editor = await screen.findByLabelText("Schema v2 JSON");
    const edited = '{"schema_version":2,"name":"my-agent","draft":"keep-me"}';
    fireEvent.change(editor, { target: { value: edited } });

    act(() => {
      setViewportWidth(390);
    });

    expect(screen.getByLabelText("Schema v2 JSON")).toHaveValue(edited);
    expect(screen.getByRole("button", { name: "Back to agents" })).toBeInTheDocument();
  });
});

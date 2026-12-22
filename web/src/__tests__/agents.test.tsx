import { fireEvent, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import type { AgentDetailResponse, AgentsListResponse } from "../typesM2";
import { CSRF_HEADER, defaultServer } from "../test/mocks";
import { renderApp } from "../test/render";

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

function agentDetail(name: string, source: AgentDetailResponse["source"], builtin: boolean, overridden: boolean): AgentDetailResponse {
  const definition = { schema_version: 2, name, path: name, args: { start: ["--run", "{prompt}"] }, session: { mode: "generated" } };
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
  it("lists agents by source, disables delete for embedded, and shows structured validation errors while preserving text", async () => {
    const server = defaultServer();
    server.on("GET", "/api/agents", { body: AGENTS_LIST });
    server.on("GET", "/api/agents/claude", { body: agentDetail("claude", "embedded", true, false) });
    server.on("GET", "/api/agents/my-agent", { body: agentDetail("my-agent", "global", false, false) });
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

    expect(await screen.findByRole("button", { name: "Customize / Create Override" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Delete" })).toBeDisabled();

    await userEvent.click(screen.getByRole("button", { name: /My Agent/ }));
    const editor = await screen.findByLabelText("Schema v2 JSON");
    fireEvent.change(editor, { target: { value: '{"schema_version":2,"name":"my-agent","args":{"start":[]}}' } });
    await userEvent.click(screen.getByRole("button", { name: "Save" }));

    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("args.start");
    expect(alert).toHaveTextContent("missing required placeholder");
    expect(editor).toHaveValue('{"schema_version":2,"name":"my-agent","args":{"start":[]}}');
  });

  it("supports viewing builtin for overridden agent, restoring builtin, and running check probe", async () => {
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
          { name: "executables", status: "pass", detail: "/usr/bin/codex" },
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
    const checkCall = server.callsTo("POST", "/api/agents/codex/check")[0];
    expect(checkCall.search.get("probe_discovery")).toBe("true");
    expect(checkCall.headers).toMatchObject(CSRF_HEADER);

    await userEvent.click(screen.getByRole("button", { name: "Restore built-in" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Restore built-in" });
    await userEvent.click(within(dialog).getByRole("button", { name: "Restore built-in" }));
    await screen.findByText("Restored built-in agent “codex”.");
    expect(server.callsTo("DELETE", "/api/agents/codex")[0].headers).toMatchObject(CSRF_HEADER);
  });
});

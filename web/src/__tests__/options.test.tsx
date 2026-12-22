import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import type { FlowChart, OptionsCatalog } from "../typesM2";
import { PROJECT } from "../test/fixtures";
import { CSRF_HEADER, defaultServer, failure, type Reply } from "../test/mocks";
import { renderApp } from "../test/render";

function makeCatalog(overrides: Partial<OptionsCatalog> = {}): OptionsCatalog {
  return {
    scope: "project",
    project: PROJECT,
    policy_backed: true,
    policy_revision: 3,
    policy: { bound: true, backed: true, revision: 3 },
    files: { global: "/home/u/.config/kander/config.json", project: "/work/kander/.kander-config.json", project_exists: true },
    sections: [
      {
        id: "interface",
        has_overrides: false,
        fields: [
          {
            id: "language",
            section: "interface",
            type: "enum",
            value: "en",
            choices: [
              { value: "en", label: "English" },
              { value: "cn", label: "中文" },
            ],
            source: "inherited",
            policy_backed: false,
            overridden: false,
          },
          {
            id: "agent_language",
            section: "interface",
            type: "enum",
            value: "en",
            choices: [
              { value: "en", label: "English" },
              { value: "ja", label: "日本語" },
            ],
            source: "policy",
            policy_backed: true,
            overridden: false,
          },
        ],
      },
      {
        id: "execution",
        has_overrides: true,
        fields: [
          {
            id: "extended_launch_timeouts",
            section: "execution",
            type: "bool",
            value: false,
            source: "project",
            policy_backed: false,
            overridden: true,
          },
        ],
      },
    ],
    warnings: [],
    ignored: [{ path: "future_key", kind: "unknown_key" }],
    ...overrides,
  };
}

function makeFlow(scale: "large" | "small"): FlowChart {
  return {
    scale,
    executions:
      scale === "large"
        ? [
            { tier: "frontier", agent: "claude", model: "opus", effort: "high" },
            { tier: "standard", agent: "codex", model: "gpt-5.4", effort: "medium" },
          ]
        : [{ tier: "standard", agent: "codex", model: "gpt-5.4", effort: "medium" }],
    stages: [{ name: "primary", nodes: [{ role: "PMQA", mode: "required", agent: "codex", model: "gpt-5.4", effort: "high" }] }],
    steps: [
      { kind: "plan" },
      { kind: "execute" },
      { kind: "review", stage: "primary", role: "PMQA", mode: "required", agent: "codex", model: "gpt-5.4", effort: "high", loop: { condition: "needs_fix", fix: "fix" } },
      { kind: "integrate" },
      { kind: "done" },
    ],
  };
}

describe("options and workflow flow view", () => {
  it("loads options, shows ignored keys, saves with expected_policy_revision and refreshes flow", async () => {
    const server = defaultServer();
    server.on("GET", "/api/options", (call) => ({ body: makeCatalog({ scope: (call.search.get("scope") as "global" | "project") ?? "project" }) }));
    server.on("GET", "/api/workflow/flow", (call) => ({ body: { charts: [makeFlow((call.search.get("scale") as "large" | "small") ?? "large")] } }));
    server.on("PUT", "/api/options", () => ({
      body: { ...makeCatalog({ policy_revision: 4 }), saved_files: [], policy_written: true },
    }));

    await renderApp(server, "#/options", false);
    expect(await screen.findByText(/future_key/)).toBeInTheDocument();
    expect(screen.getByText("Options & Workflow")).toBeInTheDocument();
    expect(screen.getByText("Server Policy (rev 3)")).toBeInTheDocument();

    const select = screen.getByLabelText("agent_language");
    await userEvent.selectOptions(select, "ja");
    expect(screen.getByText("1 unsaved change(s).")).toBeInTheDocument();

    await userEvent.click(screen.getByRole("button", { name: "Save changes" }));
    await screen.findByText("Options and server project policy saved.");

    const putCall = server.callsTo("PUT", "/api/options")[0];
    expect(putCall.headers).toMatchObject(CSRF_HEADER);
    expect(putCall.body).toEqual({
      scope: "project",
      project: PROJECT,
      expected_policy_revision: 3,
      changes: [{ id: "agent_language", value: "ja" }],
    });
    expect(server.callsTo("GET", "/api/workflow/flow").length).toBeGreaterThanOrEqual(2);
  });

  it("warns on unsaved changes before switching scope tab", async () => {
    const server = defaultServer();
    server.on("GET", "/api/options", (call) => ({ body: makeCatalog({ scope: (call.search.get("scope") as "global" | "project") ?? "project" }) }));
    server.on("GET", "/api/workflow/flow", { body: { charts: [makeFlow("large")] } });

    await renderApp(server, "#/options", false);
    await screen.findByLabelText("language");
    await userEvent.selectOptions(screen.getByLabelText("language"), "cn");

    await userEvent.click(screen.getByRole("tab", { name: "Global" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Discard unsaved changes?" });
    await userEvent.click(within(dialog).getByRole("button", { name: "Discard & continue" }));

    await waitFor(() => expect(server.callsTo("GET", "/api/options").at(-1)?.search.get("scope")).toBe("global"));
  });

  it("displays 409 policy_revision_conflict with reload button", async () => {
    const server = defaultServer();
    server.on("GET", "/api/options", { body: makeCatalog() });
    server.on("GET", "/api/workflow/flow", { body: { charts: [makeFlow("large")] } });
    server.on("PUT", "/api/options", failure(409, "policy_revision_conflict", "revision mismatch"));

    await renderApp(server, "#/options", false);
    await screen.findByLabelText("agent_language");
    await userEvent.selectOptions(screen.getByLabelText("agent_language"), "ja");
    await userEvent.click(screen.getByRole("button", { name: "Save changes" }));

    expect(await screen.findByRole("alert")).toHaveTextContent(/server project policy changed/i);
    expect(screen.getByLabelText("agent_language")).toHaveValue("ja");
    expect(screen.getByText("1 unsaved change(s).")).toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Reload options" }));
    await waitFor(() => expect(server.callsTo("GET", "/api/options").length).toBeGreaterThanOrEqual(2));
  });

  it("preserves unsaved drafts across section switches and submits them in one PUT", async () => {
    const server = defaultServer();
    server.on("GET", "/api/options", { body: makeCatalog() });
    server.on("GET", "/api/workflow/flow", { body: { charts: [makeFlow("large")] } });
    server.on("PUT", "/api/options", () => ({
      body: { ...makeCatalog(), saved_files: ["project"], policy_written: false },
    }));

    await renderApp(server, "#/options", false);
    const languageSelect = await screen.findByLabelText("language");
    await userEvent.selectOptions(languageSelect, "cn");
    expect(screen.getByText("1 unsaved change(s).")).toBeInTheDocument();

    const nav = screen.getByRole("navigation", { name: "Settings sections" });
    await userEvent.click(within(nav).getByRole("button", { name: /Execution & Models/ }));

    const timeoutToggle = await screen.findByLabelText("extended_launch_timeouts");
    await userEvent.click(timeoutToggle);
    expect(screen.getByText("2 unsaved change(s).")).toBeInTheDocument();

    await userEvent.click(within(nav).getByRole("button", { name: /Appearance & Language/ }));
    expect(await screen.findByLabelText("language")).toHaveValue("cn");
    expect(screen.getByText("2 unsaved change(s).")).toBeInTheDocument();
    expect(server.callsTo("GET", "/api/options")).toHaveLength(1);

    await userEvent.click(screen.getByRole("button", { name: "Save changes" }));
    await screen.findByText("Options saved.");

    const putCalls = server.callsTo("PUT", "/api/options");
    expect(putCalls).toHaveLength(1);
    expect(putCalls[0].headers).toMatchObject(CSRF_HEADER);
    expect(putCalls[0].body).toEqual({
      scope: "project",
      project: PROJECT,
      changes: [
        { id: "language", value: "cn" },
        { id: "extended_launch_timeouts", value: true },
      ],
    });
  });

  it("resets project overrides and switches workflow flow chart between large and small", async () => {
    const server = defaultServer();
    server.on("GET", "/api/options", { body: makeCatalog() });
    server.on("GET", "/api/workflow/flow", (call) => ({ body: { charts: [makeFlow((call.search.get("scale") as "large" | "small") ?? "large")] } }));
    server.on("POST", "/api/options/reset-project", { body: { ...makeCatalog(), saved_files: ["project"], policy_written: false } });

    await renderApp(server, "#/options", false);
    expect(await screen.findByRole("img", { name: "Workflow diagram for large scale" })).toBeInTheDocument();
    expect(screen.getByText("frontier")).toBeInTheDocument();

    await userEvent.click(screen.getByRole("button", { name: "Small" }));
    expect(await screen.findByRole("img", { name: "Workflow diagram for small scale" })).toBeInTheDocument();
    expect(screen.queryByText("frontier")).not.toBeInTheDocument();

    await userEvent.click(screen.getByRole("button", { name: "Reset project overrides" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Reset project overrides?" });
    await userEvent.click(within(dialog).getByRole("button", { name: "Reset overrides" }));
    await screen.findByText("Project overrides cleared.");

    const resetCall = server.callsTo("POST", "/api/options/reset-project")[0];
    expect(resetCall.headers).toMatchObject(CSRF_HEADER);
    expect(resetCall.body).toEqual({ project: PROJECT });
  });

  it("updates confirmed policy state and keeps only local drafts after a partial save failure", async () => {
    const server = defaultServer();
    server.on("GET", "/api/options", { body: makeCatalog() });
    server.on("GET", "/api/workflow/flow", { body: { charts: [makeFlow("large")] } });
    let putCount = 0;
    server.on("PUT", "/api/options", () => {
      putCount += 1;
      if (putCount === 1) {
        return {
          status: 409,
          body: {
            error: {
              code: "config_changed",
              message: "server project policy was saved, but saving local option files failed: changed",
              policy_written: true,
              policy_revision: 4,
              policy_values: { agent_language: "ja" },
            },
          },
        };
      }
      return {
        body: {
          ...makeCatalog({ policy_revision: 4 }),
          saved_files: ["project"],
          policy_written: false,
        },
      };
    });

    await renderApp(server, "#/options", false);
    const langSelect = await screen.findByLabelText("language");
    await userEvent.selectOptions(langSelect, "cn");
    const agentLangSelect = await screen.findByLabelText("agent_language");
    await userEvent.selectOptions(agentLangSelect, "ja");
    expect(screen.getByText("2 unsaved change(s).")).toBeInTheDocument();

    await userEvent.click(screen.getByRole("button", { name: "Save changes" }));
    expect(await screen.findByText(/server project policy was saved/)).toBeInTheDocument();
    expect(screen.getByText("1 unsaved change(s).")).toBeInTheDocument();
    expect(screen.getByText("Server Policy (rev 4)")).toBeInTheDocument();
    expect(await screen.findByLabelText("agent_language")).toHaveValue("ja");
    expect(await screen.findByLabelText("language")).toHaveValue("cn");

    await userEvent.click(screen.getByRole("button", { name: "Save changes" }));
    await screen.findByText("Options saved.");

    const putCalls = server.callsTo("PUT", "/api/options");
    expect(putCalls).toHaveLength(2);
    expect(putCalls[1].body).toEqual({
      scope: "project",
      project: PROJECT,
      changes: [{ id: "language", value: "cn" }],
    });
  });

  it("preserves in-flight policy edits to the same and other policy fields after a partial save failure", async () => {
    const multiPolicyCatalog = (overrides: Partial<OptionsCatalog> = {}): OptionsCatalog => {
      const base = makeCatalog(overrides);
      const iface = base.sections[0];
      return {
        ...base,
        sections: [
          {
            ...iface,
            fields: [
              iface.fields[0],
              {
                ...iface.fields[1],
                choices: [
                  { value: "en", label: "English" },
                  { value: "ja", label: "日本語" },
                  { value: "zh-CN", label: "简体中文" },
                ],
              },
              {
                id: "git.branch_mode",
                section: "interface",
                type: "enum",
                value: "main-develop",
                choices: [
                  { value: "main-develop", label: "main-develop" },
                  { value: "main-only", label: "main-only" },
                ],
                source: "policy",
                policy_backed: true,
                overridden: false,
              },
            ],
          },
          ...base.sections.slice(1),
        ],
      };
    };

    const server = defaultServer();
    server.on("GET", "/api/options", { body: multiPolicyCatalog() });
    server.on("GET", "/api/workflow/flow", { body: { charts: [makeFlow("large")] } });

    let resolveFirstPut!: (reply: Reply) => void;
    const firstPutPromise = new Promise<Reply>((resolve) => {
      resolveFirstPut = resolve;
    });
    let putCount = 0;
    server.on("PUT", "/api/options", () => {
      putCount += 1;
      if (putCount === 1) {
        return firstPutPromise;
      }
      return {
        body: {
          ...multiPolicyCatalog({ policy_revision: 5 }),
          saved_files: ["project"],
          policy_written: true,
        },
      };
    });

    await renderApp(server, "#/options", false);
    const langSelect = await screen.findByLabelText("language");
    const agentLangSelect = screen.getByLabelText("agent_language");
    const branchModeSelect = screen.getByLabelText("git.branch_mode");

    await userEvent.selectOptions(langSelect, "cn");
    await userEvent.selectOptions(agentLangSelect, "ja");
    expect(screen.getByText("2 unsaved change(s).")).toBeInTheDocument();

    await userEvent.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(server.callsTo("PUT", "/api/options")).toHaveLength(1));

    await userEvent.selectOptions(agentLangSelect, "zh-CN");
    await userEvent.selectOptions(branchModeSelect, "main-only");

    resolveFirstPut({
      status: 409,
      body: {
        error: {
          code: "config_changed",
          message: "server project policy was saved, but saving local option files failed: changed",
          policy_written: true,
          policy_revision: 4,
          policy_values: { agent_language: "ja", "git.branch_mode": "main-develop" },
        },
      },
    });

    expect(await screen.findByText(/server project policy was saved/)).toBeInTheDocument();
    expect(screen.getAllByText("Server Policy (rev 4)")).toHaveLength(2);
    expect(screen.getByLabelText("agent_language")).toHaveValue("zh-CN");
    expect(screen.getByLabelText("git.branch_mode")).toHaveValue("main-only");
    expect(screen.getByLabelText("language")).toHaveValue("cn");
    expect(screen.getByText("3 unsaved change(s).")).toBeInTheDocument();

    await userEvent.click(screen.getByRole("button", { name: "Save changes" }));
    await screen.findByText("Options and server project policy saved.");

    const putCalls = server.callsTo("PUT", "/api/options");
    expect(putCalls).toHaveLength(2);
    expect(putCalls[0].body).toEqual({
      scope: "project",
      project: PROJECT,
      expected_policy_revision: 3,
      changes: [
        { id: "language", value: "cn" },
        { id: "agent_language", value: "ja" },
      ],
    });
    expect(putCalls[1].body).toEqual({
      scope: "project",
      project: PROJECT,
      expected_policy_revision: 4,
      changes: [
        { id: "language", value: "cn" },
        { id: "agent_language", value: "zh-CN" },
        { id: "git.branch_mode", value: "main-only" },
      ],
    });
  });

  it("clears confirmed policy drafts while keeping an in-flight revert to the pre-save baseline", async () => {
    const multiPolicyCatalog = (overrides: Partial<OptionsCatalog> = {}): OptionsCatalog => {
      const base = makeCatalog(overrides);
      const iface = base.sections[0];
      return {
        ...base,
        sections: [
          {
            ...iface,
            fields: [
              ...iface.fields,
              {
                id: "git.branch_mode",
                section: "interface",
                type: "enum",
                value: "main-develop",
                choices: [
                  { value: "main-develop", label: "main-develop" },
                  { value: "main-only", label: "main-only" },
                ],
                source: "policy",
                policy_backed: true,
                overridden: false,
              },
            ],
          },
          ...base.sections.slice(1),
        ],
      };
    };

    const server = defaultServer();
    server.on("GET", "/api/options", { body: multiPolicyCatalog() });
    server.on("GET", "/api/workflow/flow", { body: { charts: [makeFlow("large")] } });

    let resolveFirstPut!: (reply: Reply) => void;
    const firstPutPromise = new Promise<Reply>((resolve) => {
      resolveFirstPut = resolve;
    });
    let putCount = 0;
    server.on("PUT", "/api/options", () => {
      putCount += 1;
      if (putCount === 1) {
        return firstPutPromise;
      }
      return {
        body: {
          ...multiPolicyCatalog({ policy_revision: 5 }),
          saved_files: ["project"],
          policy_written: true,
        },
      };
    });

    await renderApp(server, "#/options", false);
    const langSelect = await screen.findByLabelText("language");
    const agentLangSelect = screen.getByLabelText("agent_language");
    const branchModeSelect = screen.getByLabelText("git.branch_mode");

    await userEvent.selectOptions(langSelect, "cn");
    await userEvent.selectOptions(agentLangSelect, "ja");
    await userEvent.selectOptions(branchModeSelect, "main-only");

    await userEvent.click(screen.getByRole("button", { name: "Save changes" }));
    await waitFor(() => expect(server.callsTo("PUT", "/api/options")).toHaveLength(1));

    await userEvent.selectOptions(agentLangSelect, "en");

    resolveFirstPut({
      status: 409,
      body: {
        error: {
          code: "config_changed",
          message: "server project policy was saved, but saving local option files failed: changed",
          policy_written: true,
          policy_revision: 4,
          policy_values: { agent_language: "ja", "git.branch_mode": "main-only" },
        },
      },
    });

    expect(await screen.findByText(/server project policy was saved/)).toBeInTheDocument();
    expect(screen.getAllByText("Server Policy (rev 4)")).toHaveLength(2);
    expect(screen.getByLabelText("git.branch_mode")).toHaveValue("main-only");
    expect(screen.getByLabelText("agent_language")).toHaveValue("en");
    expect(screen.getByLabelText("language")).toHaveValue("cn");
    expect(screen.getByText("2 unsaved change(s).")).toBeInTheDocument();

    await userEvent.click(screen.getByRole("button", { name: "Save changes" }));
    await screen.findByText("Options and server project policy saved.");

    const putCalls = server.callsTo("PUT", "/api/options");
    expect(putCalls).toHaveLength(2);
    expect(putCalls[1].body).toEqual({
      scope: "project",
      project: PROJECT,
      expected_policy_revision: 4,
      changes: [
        { id: "language", value: "cn" },
        { id: "agent_language", value: "en" },
      ],
    });
  });
});

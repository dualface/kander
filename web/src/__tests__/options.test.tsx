import { act, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { groupOptionFields } from "../components/options/fieldGroups";
import { formatChoiceLabel, formatFieldText, type Translate } from "../components/options/fieldLabels";
import { LOCALE_BUNDLES, makeFullOptionsCatalog, makeMeta, PROJECT } from "../test/fixtures";
import { CSRF_HEADER, defaultServer, failure, type Reply } from "../test/mocks";
import { renderApp } from "../test/render";
import type { FlowChart, OptionField, OptionsCatalog } from "../typesSettings";

function makeTranslator(lang: "en" | "cn" | "tw" | "ja" | "ko"): Translate {
  const bundle = LOCALE_BUNDLES[lang];
  return (key, ...args) => {
    let text = bundle[key] ?? key;
    args.forEach((arg, index) => {
      text = text.replace(`{{.V${index}}}`, String(arg));
    });
    return text;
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

async function selectOption(user: ReturnType<typeof userEvent.setup>, comboboxName: string | RegExp, optionName: string | RegExp) {
  const combo = await screen.findByRole("combobox", { name: comboboxName });
  await user.click(combo);
  const listbox = screen.getByRole("listbox", { name: comboboxName });
  await user.click(within(listbox).getByRole("option", { name: optionName }));
}

describe("field labels, enum labels, and field groups", () => {
  it("resolves every catalog field kind in en, cn, tw, ja, and ko without falling back to raw IDs, while unknown fields keep their ID", () => {
    const globalCatalog = makeFullOptionsCatalog("global");
    const projectCatalog = makeFullOptionsCatalog("project");
    const globalFields = globalCatalog.sections.flatMap((sec) => sec.fields);
    const projectFields = projectCatalog.sections.flatMap((sec) => sec.fields);

    expect(globalFields.some((f) => f.id === "executor_code_mode")).toBe(true);
    expect(projectFields.some((f) => f.id === "executor_code_mode")).toBe(false);

    for (const lang of ["en", "cn", "tw", "ja", "ko"] as const) {
      const t = makeTranslator(lang);
      for (const field of globalFields) {
        const resolved = formatFieldText(field, t);
        expect(resolved.known, `${lang}:${field.id}`).toBe(true);
        expect(resolved.title.trim(), `${lang}:${field.id}`).not.toBe("");
        expect(resolved.title, `${lang}:${field.id}`).not.toBe(field.id);
        expect(resolved.title, `${lang}:${field.id}`).not.toMatch(/^web\./);
      }

      const unknown: OptionField = {
        id: "future.experimental_flag",
        section: "workflow",
        type: "bool",
        value: false,
        source: "global",
        policy_backed: false,
        overridden: false,
      };
      const unknownResolved = formatFieldText(unknown, t);
      expect(unknownResolved.known).toBe(false);
      expect(unknownResolved.title).toBe("future.experimental_flag");

      expect(formatChoiceLabel("review.mode.large", { value: "separate", label: "separate" }, t)).not.toBe("separate");
      expect(formatChoiceLabel("review.mode.large", { value: "combined", label: "combined" }, t)).not.toBe("combined");
      expect(formatChoiceLabel("review_stages.large.PMQA", { value: "auto", label: "auto" }, t)).not.toBe("auto");
      expect(formatChoiceLabel("review_stages.large.PMQA", { value: "required", label: "required" }, t)).not.toBe("required");
      expect(formatChoiceLabel("review_stages.large.PMQA", { value: "self", label: "self" }, t)).not.toBe("self");
      expect(formatChoiceLabel("review_stages.large.PMQA", { value: "skip", label: "skip" }, t)).not.toBe("skip");
      expect(formatChoiceLabel("launcher", { value: "auto", label: "auto" }, t)).not.toBe("auto");
      expect(formatChoiceLabel("issue.result_on_done", { value: "off", label: "off" }, t)).not.toBe("off");
    }
  });

  it("groups fields per Spec 8 and places unrecognized fields into Other", () => {
    const t = makeTranslator("en");
    const catalog = makeFullOptionsCatalog("global");
    const execFields = [
      ...catalog.sections.find((s) => s.id === "execution")!.fields,
      {
        id: "unknown.exec_knob",
        section: "execution",
        type: "string" as const,
        value: "x",
        source: "global" as const,
        policy_backed: false,
        overridden: false,
      },
    ];
    const execGroups = groupOptionFields(["execution"], execFields, t);
    expect(execGroups.map((g) => g.id)).toEqual([
      "tier:frontier",
      "tier:hard",
      "tier:standard",
      "tier:routine",
      "chat",
      "launch",
      "other",
    ]);
    expect(execGroups.at(-1)?.fields.map((f) => f.id)).toEqual(["unknown.exec_knob"]);

    const reviewFields = catalog.sections
      .filter((s) => s.id === "review" || s.id === "review_stages")
      .flatMap((s) => s.fields);
    const reviewGroups = groupOptionFields(["review", "review_stages"], reviewFields, t);
    expect(reviewGroups.map((g) => g.id)).toEqual(["scale:large", "scale:small"]);
    expect(reviewGroups[0].fields[0].id).toBe("review.mode.large");
    expect(reviewGroups[0].fields[1].id).toBe("review_stages.large.PMQA");
  });
});

describe("options and workflow flow view", () => {
  it("loads options, collapses ignored keys until expanded, saves with expected_policy_revision and refreshes flow", async () => {
    const user = userEvent.setup();
    const server = defaultServer();
    server.on("GET", "/api/options", (call) => ({
      body: makeFullOptionsCatalog((call.search.get("scope") as "global" | "project") ?? "project"),
    }));
    server.on("GET", "/api/workflow/flow", (call) => ({
      body: { charts: [makeFlow((call.search.get("scale") as "large" | "small") ?? "large")] },
    }));
    server.on("PUT", "/api/options", () => ({
      body: { ...makeFullOptionsCatalog("project", { policy_revision: 4 }), saved_files: [], policy_written: true },
    }));

    await renderApp(server, "#/settings/review", false);
    expect((await screen.findAllByText("Project policy (rev 3)")).length).toBeGreaterThan(0);

    const ignoredTrigger = screen.getByRole("button", { name: "1 inactive config item(s)" });
    expect(ignoredTrigger).toHaveAttribute("aria-expanded", "false");
    expect(screen.queryByText("future_key")).not.toBeVisible();
    await user.click(ignoredTrigger);
    expect(ignoredTrigger).toHaveAttribute("aria-expanded", "true");
    expect(screen.getByText("future_key")).toBeVisible();
    expect(screen.getByText(/Not defined in this version/)).toBeVisible();

    await selectOption(user, "PMQA stage policy (Large tasks (large))", "Auto");
    expect(screen.getByText("1 unsaved")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Save" }));
    await screen.findByText("Options and server project policy saved.");

    const putCall = server.callsTo("PUT", "/api/options")[0];
    expect(putCall.headers).toMatchObject(CSRF_HEADER);
    expect(putCall.body).toEqual({
      scope: "project",
      project: PROJECT,
      expected_policy_revision: 3,
      changes: [{ id: "review_stages.large.PMQA", value: "auto" }],
    });
    expect(server.callsTo("GET", "/api/workflow/flow").length).toBeGreaterThanOrEqual(2);
    expect(server.callsTo("GET", "/api/workflow/flow").at(-1)?.search.get("scope")).toBe("project");
    await user.click(screen.getByRole("tab", { name: "Small" }));
    await screen.findByRole("figure", { name: "Workflow diagram for Small scale" });
    await user.click(screen.getByRole("tab", { name: "Global default" }));
    await waitFor(() => expect(server.callsTo("GET", "/api/workflow/flow").at(-1)?.search.get("scope")).toBe("global"));
    expect(server.callsTo("GET", "/api/workflow/flow").at(-1)?.search.get("scale")).toBe("small");
    await screen.findByRole("combobox", { name: "PMQA stage policy (Large tasks (large))" });
    expect(screen.queryByText("Project policy (rev 3)")).not.toBeInTheDocument();
  });

  it("hides ignored disclosure when there are no ignored keys and supports custom model input and switch controls", async () => {
    const user = userEvent.setup();
    const server = defaultServer();
    server.on("GET", "/api/options", { body: makeFullOptionsCatalog("project", { ignored: [] }) });
    server.on("PUT", "/api/options", () => ({
      body: { ...makeFullOptionsCatalog("project", { ignored: [] }), saved_files: ["project"], policy_written: false },
    }));

    await renderApp(server, "#/settings/execution", false);
    const modelCombo = await screen.findByRole("combobox", { name: "Model (Highest difficulty (frontier))" });
    expect(screen.queryByText(/inactive config item/)).not.toBeInTheDocument();

    await user.click(modelCombo);
    const customInput = screen.getByPlaceholderText("Default or custom value…");
    await user.type(customInput, "custom-model-v2{Enter}");
    expect(modelCombo).toHaveTextContent("custom-model-v2");

    const timeoutSwitch = screen.getByRole("switch", { name: "Extended launch timeouts" });
    expect(timeoutSwitch).toHaveAttribute("aria-checked", "false");
    await user.click(timeoutSwitch);
    expect(timeoutSwitch).toHaveAttribute("aria-checked", "true");
    expect(screen.getByText("2 unsaved")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Discard" }));
    expect(screen.queryByText("2 unsaved")).not.toBeInTheDocument();
    expect(modelCombo).toHaveTextContent("opus");
    expect(timeoutSwitch).toHaveAttribute("aria-checked", "false");
  });

  it("shows Updated on save on model and effort when agent or reviewer changes without drafting them", async () => {
    const user = userEvent.setup();
    const server = defaultServer();
    server.on("GET", "/api/options", { body: makeFullOptionsCatalog("project") });

    await renderApp(server, "#/settings/execution", false);
    const hardModel = await screen.findByRole("combobox", { name: "Model (Hard (hard))" });
    const hardEffort = screen.getByRole("combobox", { name: "Reasoning effort (Hard (hard))" });
    expect(hardModel).toHaveTextContent("opus");
    expect(hardEffort).toHaveTextContent("high");

    await selectOption(user, "Agent (Hard (hard))", "Codex");
    expect(hardModel).toHaveTextContent("Updated on save");
    expect(hardModel).not.toHaveTextContent("opus");
    expect(hardEffort).toHaveTextContent("Updated on save");
    expect(hardEffort).not.toHaveTextContent("high");

    await user.click(hardModel);
    await user.type(screen.getByPlaceholderText("Default or custom value…"), "gpt-6{Enter}");
    expect(hardModel).toHaveTextContent("gpt-6");
    expect(hardEffort).toHaveTextContent("Updated on save");

    await user.click(screen.getByRole("button", { name: "Discard" }));
    expect(hardModel).toHaveTextContent("opus");
    expect(hardEffort).toHaveTextContent("high");

    const nav = screen.getByRole("navigation", { name: "Settings sections" });
    await user.click(within(nav).getByRole("button", { name: "Review" }));
    const pmqaModel = await screen.findByRole("combobox", { name: "PMQA model (Large tasks (large))" });
    const pmqaEffort = screen.getByRole("combobox", { name: "PMQA reasoning effort (Large tasks (large))" });
    await selectOption(user, "PMQA reviewer (Large tasks (large))", "Claude");
    expect(pmqaModel).toHaveTextContent("Updated on save");
    expect(pmqaEffort).toHaveTextContent("Updated on save");
  });

  it("prompts Save / Discard changes / Keep editing on scope switch, view leave, project switch, and hashchange back, continuing on save success and staying on save failure", async () => {
    const user = userEvent.setup();
    const server = defaultServer();
    server.on("GET", "/api/meta", {
      body: makeMeta("en", {
        projects: [
          { id: "p-1", name: PROJECT, is_local_cwd: true },
          { id: "p-2", name: "other-proj", is_local_cwd: false },
        ],
      }),
    });
    server.on("GET", "/api/projects/other-proj/board", {
      body: { project: "other-proj", cursor: "c-2", observed_at: "2026-12-22T00:00:00Z", include_archived: false, trash_count: 0, archived_count: 0, tasks: [] },
    });
    server.on("GET", "/api/options", (call) => ({
      body: makeFullOptionsCatalog((call.search.get("scope") as "global" | "project") ?? "project"),
    }));
    server.on("GET", "/api/workflow/flow", { body: { charts: [makeFlow("large")] } });

    let shouldFailSave = false;
    server.on("PUT", "/api/options", () => {
      if (shouldFailSave) {
        return failure(409, "policy_revision_conflict", "revision mismatch");
      }
      return { body: { ...makeFullOptionsCatalog("project", { policy_revision: 4 }), saved_files: ["project"], policy_written: false } };
    });

    await renderApp(server, "#/settings/general", false);
    await selectOption(user, "CLI & terminal language", "简体中文");

    await user.click(screen.getByRole("tab", { name: "Global default" }));
    const scopeDialog = await screen.findByRole("alertdialog", { name: "Unsaved changes" });
    expect(within(scopeDialog).getByRole("button", { name: "Save" })).toBeInTheDocument();
    expect(within(scopeDialog).getByRole("button", { name: "Discard changes" })).toBeInTheDocument();
    expect(within(scopeDialog).getByRole("button", { name: "Keep editing" })).toBeInTheDocument();
    await user.click(within(scopeDialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(server.callsTo("GET", "/api/options").at(-1)?.search.get("scope")).toBe("global"));
    expect(server.callsTo("PUT", "/api/options")).toHaveLength(1);

    await selectOption(user, "CLI & terminal language", "日本語");
    shouldFailSave = true;
    const nav = screen.getByRole("navigation", { name: "Settings sections" });
    await user.click(within(nav).getByRole("button", { name: "Diagnostics" }));
    const failDialog = await screen.findByRole("alertdialog", { name: "Unsaved changes" });
    await user.click(within(failDialog).getByRole("button", { name: "Save" }));

    expect(await screen.findByRole("alert")).toHaveTextContent(/server project policy changed/i);
    expect(window.location.hash).toBe("#/settings/general");
    expect(screen.getByRole("combobox", { name: "CLI & terminal language" })).toHaveTextContent("日本語");

    act(() => {
      window.location.hash = "#/";
      window.dispatchEvent(new HashChangeEvent("hashchange"));
    });
    const backDialog = await screen.findByRole("alertdialog", { name: "Unsaved changes" });
    expect(window.location.hash).toBe("#/settings/general");
    await user.click(within(backDialog).getByRole("button", { name: "Keep editing" }));
    expect(window.location.hash).toBe("#/settings/general");
    expect(screen.getByRole("combobox", { name: "CLI & terminal language" })).toHaveTextContent("日本語");

    shouldFailSave = false;
    act(() => {
      window.location.hash = "#/";
      window.dispatchEvent(new HashChangeEvent("hashchange"));
    });
    const backSaveDialog = await screen.findByRole("alertdialog", { name: "Unsaved changes" });
    await user.click(within(backSaveDialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(window.location.hash).toBe("#/"));

    act(() => {
      window.location.hash = "#/settings/general";
      window.dispatchEvent(new HashChangeEvent("hashchange"));
    });
    await selectOption(user, "CLI & terminal language", "日本語");

    const projectList = screen.getByRole("list", { name: "Projects" });
    await user.click(within(projectList).getByRole("button", { name: /other-proj/ }));
    const projDialog = await screen.findByRole("alertdialog", { name: "Unsaved changes" });
    await user.click(within(projDialog).getByRole("button", { name: "Discard changes" }));
    await waitFor(() => expect(screen.getByText(/Viewing “other-proj” in read-only mode/)).toBeInTheDocument());
  });

  it("preserves unsaved drafts across the four option sections without prompting and prevents duplicate submissions", async () => {
    const user = userEvent.setup();
    const server = defaultServer();
    server.on("GET", "/api/options", { body: makeFullOptionsCatalog("project") });
    let resolvePut!: (reply: Reply) => void;
    server.on("PUT", "/api/options", () => new Promise<Reply>((resolve) => { resolvePut = resolve; }));

    await renderApp(server, "#/settings/general", false);
    await selectOption(user, "CLI & terminal language", "简体中文");
    expect(screen.getByText("1 unsaved")).toBeInTheDocument();

    const nav = screen.getByRole("navigation", { name: "Settings sections" });
    await user.click(within(nav).getByRole("button", { name: "Execution & Models" }));
    expect(screen.queryByRole("alertdialog")).not.toBeInTheDocument();

    const autoDismiss = await screen.findByRole("switch", { name: "Auto-dismiss task agents on completion" });
    expect(autoDismiss).toHaveAttribute("aria-checked", "true");
    await user.click(autoDismiss);
    await user.click(screen.getByRole("switch", { name: "Extended launch timeouts" }));
    expect(screen.getByText("3 unsaved")).toBeInTheDocument();

    await user.click(within(nav).getByRole("button", { name: "Appearance & Language" }));
    expect(await screen.findByRole("combobox", { name: "CLI & terminal language" })).toHaveTextContent("简体中文");
    expect(server.callsTo("GET", "/api/options")).toHaveLength(1);

    const saveBtn = screen.getByRole("button", { name: "Save" });
    await user.click(saveBtn);
    await waitFor(() => expect(server.callsTo("PUT", "/api/options")).toHaveLength(1));
    expect(screen.getByRole("button", { name: "Saving…" })).toBeDisabled();

    resolvePut({ body: { ...makeFullOptionsCatalog("project"), saved_files: ["project"], policy_written: false } });
    await screen.findByText("Options saved.");

    const putCalls = server.callsTo("PUT", "/api/options");
    expect(putCalls).toHaveLength(1);
    expect(putCalls[0].headers).toMatchObject(CSRF_HEADER);
    expect(putCalls[0].body).toEqual({
      scope: "project",
      project: PROJECT,
      changes: [
        { id: "language", value: "cn" },
        { id: "auto_dismiss", value: false },
        { id: "extended_launch_timeouts", value: true },
      ],
    });
  });

  it("resets project overrides after listing them in confirmation dialog and renders accessible HTML workflow flow chart", async () => {
    const user = userEvent.setup();
    const server = defaultServer();
    server.on("GET", "/api/options", { body: makeFullOptionsCatalog("project") });
    server.on("GET", "/api/workflow/flow", (call) => ({
      body: { charts: [makeFlow((call.search.get("scale") as "large" | "small") ?? "large")] },
    }));
    server.on("POST", "/api/options/reset-project", {
      body: { ...makeFullOptionsCatalog("project"), saved_files: ["project"], policy_written: false },
    });

    await renderApp(server, "#/settings/review", false);
    const diagram = await screen.findByRole("figure", { name: "Workflow diagram for Large scale" });
    expect(diagram.querySelector("svg text")).toBeNull();
    expect(within(diagram).getByText("Plan")).toBeInTheDocument();
    expect(within(diagram).getByText("Required")).toBeInTheDocument();
    expect(within(diagram).getByText("codex · gpt-5.4 · high")).toBeInTheDocument();
    expect(within(diagram).getByText("Needs fix → Fix & re-review")).toBeInTheDocument();
    expect(diagram.getAttribute("aria-describedby")).toBeTruthy();
    const descEl = document.getElementById(diagram.getAttribute("aria-describedby")!);
    expect(descEl?.textContent).toContain("PMQA");
    expect(descEl?.textContent).toContain("Required");
    expect(screen.getByText("Highest difficulty (frontier)")).toBeInTheDocument();

    await user.click(screen.getByRole("tab", { name: "Small" }));
    expect(await screen.findByRole("figure", { name: "Workflow diagram for Small scale" })).toBeInTheDocument();
    expect(screen.queryByText("Highest difficulty (frontier)")).not.toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Reset all project overrides" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Reset project overrides?" });
    expect(within(dialog).getByText("extended_launch_timeouts")).toBeInTheDocument();
    expect(within(dialog).getByText("execution.agent.hard")).toBeInTheDocument();
    await user.click(within(dialog).getByRole("button", { name: "Reset overrides" }));
    await screen.findByText("Project overrides cleared.");

    const resetCall = server.callsTo("POST", "/api/options/reset-project")[0];
    expect(resetCall.headers).toMatchObject(CSRF_HEADER);
    expect(resetCall.body).toEqual({ project: PROJECT });

    const nav = screen.getByRole("navigation", { name: "Settings sections" });
    await user.click(within(nav).getByRole("button", { name: "Execution & Models" }));
    await user.click(await screen.findByRole("button", { name: "Reset section overrides" }));
    const secDialog = await screen.findByRole("alertdialog", { name: "Reset project overrides?" });
    expect(within(secDialog).getByText("execution.agent.hard")).toBeInTheDocument();
    expect(within(secDialog).getByText("extended_launch_timeouts")).toBeInTheDocument();
    await user.click(within(secDialog).getByRole("button", { name: "Reset overrides" }));
    await waitFor(() => expect(server.callsTo("POST", "/api/options/reset-project")).toHaveLength(2));
    expect(server.callsTo("POST", "/api/options/reset-project")[1].body).toEqual({ project: PROJECT, section: "execution" });
  });

  it("displays 409 policy_revision_conflict with reload button", async () => {
    const user = userEvent.setup();
    const server = defaultServer();
    server.on("GET", "/api/options", { body: makeFullOptionsCatalog("project") });
    server.on("PUT", "/api/options", failure(409, "policy_revision_conflict", "revision mismatch"));

    await renderApp(server, "#/settings/general", false);
    await selectOption(user, "Agent communication language", "日本語");
    await user.click(screen.getByRole("button", { name: "Save" }));

    expect(await screen.findByRole("alert")).toHaveTextContent(/server project policy changed/i);
    expect(screen.getByRole("combobox", { name: "Agent communication language" })).toHaveTextContent("日本語");
    expect(screen.getByText("1 unsaved")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Reload options" }));
    await waitFor(() => expect(server.callsTo("GET", "/api/options").length).toBeGreaterThanOrEqual(2));
  });

  it("updates confirmed policy state and keeps only local drafts after a partial save failure", async () => {
    const user = userEvent.setup();
    const server = defaultServer();
    server.on("GET", "/api/options", { body: makeFullOptionsCatalog("project") });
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
          ...makeFullOptionsCatalog("project", { policy_revision: 4 }),
          saved_files: ["project"],
          policy_written: false,
        },
      };
    });

    await renderApp(server, "#/settings/general", false);
    await selectOption(user, "CLI & terminal language", "简体中文");
    await selectOption(user, "Agent communication language", "日本語");
    expect(screen.getByText("2 unsaved")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByText(/server project policy was saved/)).toBeInTheDocument();
    expect(screen.getByText("1 unsaved")).toBeInTheDocument();
    expect(screen.getByText("Project policy (rev 4)")).toBeInTheDocument();
    expect(screen.getByRole("combobox", { name: "Agent communication language" })).toHaveTextContent("日本語");
    expect(screen.getByRole("combobox", { name: "CLI & terminal language" })).toHaveTextContent("简体中文");

    await user.click(screen.getByRole("button", { name: "Save" }));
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
    const user = userEvent.setup();
    const multiPolicyCatalog = (overrides: Partial<OptionsCatalog> = {}): OptionsCatalog => {
      const base = makeFullOptionsCatalog("project", overrides);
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

    await renderApp(server, "#/settings/general", false);
    await selectOption(user, "CLI & terminal language", "简体中文");
    await selectOption(user, "Agent communication language", "日本語");
    expect(screen.getByText("2 unsaved")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(server.callsTo("PUT", "/api/options")).toHaveLength(1));

    await selectOption(user, "Agent communication language", "简体中文");
    await selectOption(user, "Git branch mode", "main only (main-only)");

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
    expect(screen.getAllByText("Project policy (rev 4)")).toHaveLength(2);
    expect(screen.getByRole("combobox", { name: "Agent communication language" })).toHaveTextContent("简体中文");
    expect(screen.getByRole("combobox", { name: "Git branch mode" })).toHaveTextContent("main only (main-only)");
    expect(screen.getByRole("combobox", { name: "CLI & terminal language" })).toHaveTextContent("简体中文");
    expect(screen.getByText("3 unsaved")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Save" }));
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
    const user = userEvent.setup();
    const multiPolicyCatalog = (overrides: Partial<OptionsCatalog> = {}): OptionsCatalog => {
      const base = makeFullOptionsCatalog("project", overrides);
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

    await renderApp(server, "#/settings/general", false);
    await selectOption(user, "CLI & terminal language", "简体中文");
    await selectOption(user, "Agent communication language", "日本語");
    await selectOption(user, "Git branch mode", "main only (main-only)");

    await user.click(screen.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(server.callsTo("PUT", "/api/options")).toHaveLength(1));

    await selectOption(user, "Agent communication language", "English");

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
    expect(screen.getAllByText("Project policy (rev 4)")).toHaveLength(2);
    expect(screen.getByRole("combobox", { name: "Git branch mode" })).toHaveTextContent("main only (main-only)");
    expect(screen.getByRole("combobox", { name: "Agent communication language" })).toHaveTextContent("English");
    expect(screen.getByRole("combobox", { name: "CLI & terminal language" })).toHaveTextContent("简体中文");
    expect(screen.getByText("2 unsaved")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Save" }));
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

  it("allows clearing a custom-only model value back to empty string and submits value '' on save", async () => {
    const user = userEvent.setup();
    const base = makeFullOptionsCatalog("project");
    const reviewSec = base.sections.find((s) => s.id === "review")!;
    const droidCatalog: OptionsCatalog = {
      ...base,
      sections: base.sections.map((sec) =>
        sec.id === "review"
          ? {
              ...reviewSec,
              fields: reviewSec.fields.map((f) =>
                f.id === "review.model.large.PMQA"
                  ? { ...f, value: "custom-model", choices: [], allow_custom: true, target: { scale: "large", role: "PMQA", agent: "droid" } }
                  : f.id === "review.reviewer.large.PMQA"
                    ? { ...f, value: "droid", choices: [{ value: "droid", label: "Droid" }] }
                    : f,
              ),
            }
          : sec,
      ),
    };
    const server = defaultServer();
    server.on("GET", "/api/options", { body: droidCatalog });
    server.on("GET", "/api/workflow/flow", { body: { charts: [makeFlow("large")] } });
    server.on("PUT", "/api/options", () => ({
      body: { ...droidCatalog, saved_files: ["project"], policy_written: false },
    }));

    await renderApp(server, "#/settings/review", false);
    const modelCombo = await screen.findByRole("combobox", { name: "PMQA model (Large tasks (large))" });
    expect(modelCombo).toHaveTextContent("custom-model");

    await selectOption(user, "PMQA model (Large tasks (large))", "Default");
    expect(modelCombo).toHaveTextContent("Default");
    expect(screen.getByText("1 unsaved")).toBeInTheDocument();

    await user.click(screen.getByRole("button", { name: "Save" }));
    await screen.findByText("Options saved.");

    const putCall = server.callsTo("PUT", "/api/options")[0];
    expect(putCall.body).toEqual({
      scope: "project",
      project: PROJECT,
      changes: [{ id: "review.model.large.PMQA", value: "" }],
    });
  });

  it("discloses project TUI override removal in both interface section reset and full project reset dialogs", async () => {
    const user = userEvent.setup();
    const base = makeFullOptionsCatalog("project");
    const withTuiOverride: OptionsCatalog = {
      ...base,
      sections: base.sections.map((sec) => (sec.id === "interface" ? { ...sec, has_overrides: true } : sec)),
    };
    const server = defaultServer();
    server.on("GET", "/api/options", { body: withTuiOverride });

    await renderApp(server, "#/settings/general", false);
    await user.click(await screen.findByRole("button", { name: "Reset section overrides" }));
    const secDialog = await screen.findByRole("alertdialog", { name: "Reset project overrides?" });
    expect(within(secDialog).getByText(/TUI theme/i)).toBeInTheDocument();
    await user.click(within(secDialog).getByRole("button", { name: "Cancel" }));

    await user.click(screen.getByRole("button", { name: "Reset all project overrides" }));
    const allDialog = await screen.findByRole("alertdialog", { name: "Reset project overrides?" });
    expect(within(allDialog).getByText(/TUI theme/i)).toBeInTheDocument();
    expect(within(allDialog).getByText("Web-visible overrides to remove:")).toBeInTheDocument();
  });

  it("preserves prior history entry on canceled history back traversal and continues history traversal after save", async () => {
    const user = userEvent.setup();
    const server = defaultServer();
    server.on("GET", "/api/options", { body: makeFullOptionsCatalog("project") });
    server.on("PUT", "/api/options", () => ({
      body: { ...makeFullOptionsCatalog("project"), saved_files: ["project"], policy_written: false },
    }));

    const stack: Array<{ hash: string; state: unknown }> = [
      { hash: "#/issues", state: { kanderHistoryIdx: 101 } },
      { hash: "#/", state: { kanderHistoryIdx: 102 } },
      { hash: "#/settings/general", state: { kanderHistoryIdx: 103 } },
    ];
    let idx = 2;
    const origGo = window.history.go.bind(window.history);
    const origReplace = window.history.replaceState.bind(window.history);
    window.history.replaceState = ((data: unknown, _unused: string, url?: string | URL | null) => {
      stack[idx] = { hash: typeof url === "string" && url.includes("#") ? url.slice(url.indexOf("#")) : stack[idx].hash, state: data };
      origReplace(data, "", stack[idx].hash);
    }) as typeof window.history.replaceState;
    window.history.go = ((delta = 0) => {
      idx += delta;
      origReplace(stack[idx].state, "", stack[idx].hash);
      window.dispatchEvent(new HashChangeEvent("hashchange"));
    }) as typeof window.history.go;

    try {
      origReplace(stack[2].state, "", stack[2].hash);
      await renderApp(server, "#/settings/general", false);
      await selectOption(user, "CLI & terminal language", "简体中文");

      act(() => {
        window.history.go(-1);
      });
      const firstDialog = await screen.findByRole("alertdialog", { name: "Unsaved changes" });
      expect(idx).toBe(2);
      expect(stack[1].hash).toBe("#/");
      await user.click(within(firstDialog).getByRole("button", { name: "Keep editing" }));
      expect(window.location.hash).toBe("#/settings/general");
      expect(stack[1].hash).toBe("#/");

      act(() => {
        window.history.go(-1);
      });
      const secondDialog = await screen.findByRole("alertdialog", { name: "Unsaved changes" });
      await user.click(within(secondDialog).getByRole("button", { name: "Save" }));
      await waitFor(() => expect(window.location.hash).toBe("#/"));
      expect(idx).toBe(1);
      expect(server.callsTo("PUT", "/api/options")).toHaveLength(1);

      act(() => {
        window.history.go(-1);
      });
      await waitFor(() => expect(window.location.hash).toBe("#/issues"));
      expect(idx).toBe(0);
    } finally {
      window.history.go = origGo;
      window.history.replaceState = origReplace;
    }
  });

  it("assigns adjacent history index after branching from a back entry so save and keep editing still work", async () => {
    const user = userEvent.setup();
    const server = defaultServer();
    server.on("GET", "/api/options", { body: makeFullOptionsCatalog("project") });
    server.on("GET", "/api/workflow/flow", { body: { charts: [makeFlow("large")] } });
    server.on("PUT", "/api/options", () => ({
      body: { ...makeFullOptionsCatalog("project"), saved_files: ["project"], policy_written: false },
    }));

    const stack: Array<{ hash: string; state: unknown }> = [{ hash: "#/issues", state: null }];
    let idx = 0;
    const origGo = window.history.go.bind(window.history);
    const origReplace = window.history.replaceState.bind(window.history);
    const pushHash = (nextHash: string) => {
      stack.splice(idx + 1);
      stack.push({ hash: nextHash, state: null });
      idx = stack.length - 1;
      origReplace(null, "", nextHash);
      window.dispatchEvent(new HashChangeEvent("hashchange"));
    };
    window.history.replaceState = ((data: unknown, _unused: string, url?: string | URL | null) => {
      stack[idx] = { hash: typeof url === "string" && url.includes("#") ? url.slice(url.indexOf("#")) : stack[idx].hash, state: data };
      origReplace(data, "", stack[idx].hash);
    }) as typeof window.history.replaceState;
    window.history.go = ((delta = 0) => {
      const target = idx + delta;
      if (target < 0 || target >= stack.length) {
        return;
      }
      idx = target;
      origReplace(stack[idx].state, "", stack[idx].hash);
      window.dispatchEvent(new HashChangeEvent("hashchange"));
    }) as typeof window.history.go;

    try {
      origReplace(null, "", "#/issues");
      await renderApp(server, "#/issues", false);
      act(() => pushHash("#/"));
      await screen.findByRole("group", { name: "Board" });
      act(() => pushHash("#/settings/review"));
      await screen.findByRole("figure", { name: "Workflow diagram for Large scale" });

      act(() => window.history.go(-1));
      await screen.findByRole("group", { name: "Board" });
      expect(idx).toBe(1);

      act(() => pushHash("#/settings/general"));
      await selectOption(user, "CLI & terminal language", "简体中文");

      act(() => window.history.go(-1));
      const keepDialog = await screen.findByRole("alertdialog", { name: "Unsaved changes" });
      expect(idx).toBe(2);
      expect(window.location.hash).toBe("#/settings/general");
      await user.click(within(keepDialog).getByRole("button", { name: "Keep editing" }));
      expect(window.location.hash).toBe("#/settings/general");
      expect(screen.getByRole("combobox", { name: "CLI & terminal language" })).toHaveTextContent("简体中文");

      act(() => window.history.go(-1));
      const saveDialog = await screen.findByRole("alertdialog", { name: "Unsaved changes" });
      await user.click(within(saveDialog).getByRole("button", { name: "Save" }));
      await waitFor(() => expect(window.location.hash).toBe("#/"));
      expect(idx).toBe(1);
      expect(server.callsTo("PUT", "/api/options")).toHaveLength(1);

      act(() => window.history.go(-1));
      await waitFor(() => expect(window.location.hash).toBe("#/issues"));
      expect(idx).toBe(0);
    } finally {
      window.history.go = origGo;
      window.history.replaceState = origReplace;
    }
  });

  it("syncs history index on same-hash popstate jumps so subsequent branched settings back traversal works", async () => {
    const user = userEvent.setup();
    const server = defaultServer();
    server.on("GET", "/api/options", { body: makeFullOptionsCatalog("project") });
    server.on("PUT", "/api/options", () => ({
      body: { ...makeFullOptionsCatalog("project"), saved_files: ["project"], policy_written: false },
    }));

    const stack: Array<{ hash: string; state: unknown }> = [{ hash: "#/", state: null }];
    let idx = 0;
    const origGo = window.history.go.bind(window.history);
    const origReplace = window.history.replaceState.bind(window.history);
    const pushHash = (nextHash: string) => {
      stack.splice(idx + 1);
      stack.push({ hash: nextHash, state: null });
      idx = stack.length - 1;
      origReplace(null, "", nextHash);
      window.dispatchEvent(new HashChangeEvent("hashchange"));
    };
    window.history.replaceState = ((data: unknown, _unused: string, url?: string | URL | null) => {
      stack[idx] = { hash: typeof url === "string" && url.includes("#") ? url.slice(url.indexOf("#")) : stack[idx].hash, state: data };
      origReplace(data, "", stack[idx].hash);
    }) as typeof window.history.replaceState;
    window.history.go = ((delta = 0) => {
      const target = idx + delta;
      if (target < 0 || target >= stack.length) {
        return;
      }
      const prevHash = stack[idx].hash;
      idx = target;
      origReplace(stack[idx].state, "", stack[idx].hash);
      window.dispatchEvent(new PopStateEvent("popstate", { state: stack[idx].state }));
      if (stack[idx].hash !== prevHash) {
        window.dispatchEvent(new HashChangeEvent("hashchange"));
      }
    }) as typeof window.history.go;

    try {
      origReplace(null, "", "#/");
      await renderApp(server, "#/");
      act(() => pushHash("#/settings/general"));
      await screen.findByRole("combobox", { name: "CLI & terminal language" });
      act(() => pushHash("#/"));
      await screen.findByRole("group", { name: "Board" });
      expect(idx).toBe(2);

      act(() => window.history.go(-2));
      expect(idx).toBe(0);
      expect(window.location.hash).toBe("#/");

      act(() => pushHash("#/settings/general"));
      await selectOption(user, "CLI & terminal language", "简体中文");

      act(() => window.history.go(-1));
      const keepDialog = await screen.findByRole("alertdialog", { name: "Unsaved changes" });
      expect(idx).toBe(1);
      expect(window.location.hash).toBe("#/settings/general");
      await user.click(within(keepDialog).getByRole("button", { name: "Keep editing" }));
      expect(window.location.hash).toBe("#/settings/general");
      expect(screen.getByRole("combobox", { name: "CLI & terminal language" })).toHaveTextContent("简体中文");

      act(() => window.history.go(-1));
      const saveDialog = await screen.findByRole("alertdialog", { name: "Unsaved changes" });
      await user.click(within(saveDialog).getByRole("button", { name: "Save" }));
      await waitFor(() => expect(window.location.hash).toBe("#/"));
      expect(idx).toBe(0);
      expect(server.callsTo("PUT", "/api/options")).toHaveLength(1);
    } finally {
      window.history.go = origGo;
      window.history.replaceState = origReplace;
    }
  });
});

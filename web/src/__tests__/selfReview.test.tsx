import { screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { describe, expect, it } from "vitest";
import { makeFullOptionsCatalog } from "../test/fixtures";
import { defaultServer } from "../test/mocks";
import { renderApp } from "../test/render";
import type { FlowChart } from "../typesSettings";

const selfReviewFlow: FlowChart = {
  scale: "large",
  executions: [{ tier: "standard", agent: "codex", model: "gpt-5.4", effort: "medium" }],
  stages: [{ name: "primary", nodes: [{ role: "PMQA", mode: "self", agent: "", model: "", effort: "" }] }],
  steps: [
    { kind: "plan" },
    { kind: "execute" },
    { kind: "review", stage: "primary", role: "PMQA", mode: "self", loop: { condition: "needs_fix", fix: "fix" } },
    { kind: "integrate" },
    { kind: "done" },
  ],
};

describe("self-review stage mode", () => {
  it("shows the self-review step without a reviewer and saves the choice", async () => {
    const user = userEvent.setup();
    const server = defaultServer();
    server.on("GET", "/api/options", { body: makeFullOptionsCatalog("project") });
    server.on("GET", "/api/workflow/flow", { body: { charts: [selfReviewFlow] } });
    server.on("PUT", "/api/options", {
      body: { ...makeFullOptionsCatalog("project", { policy_revision: 4 }), saved_files: [], policy_written: true },
    });

    await renderApp(server, "#/settings/review", false);
    const diagram = await screen.findByRole("figure", { name: "Workflow diagram for Large scale" });
    expect(within(diagram).getByText("Self-review")).toBeInTheDocument();
    expect(diagram.querySelector(".flow-node-details")).toBeNull();

    await user.click(await screen.findByRole("combobox", { name: "PMQA stage policy (Large tasks (large))" }));
    await user.click(await screen.findByRole("option", { name: "Self-review" }));
    await user.click(screen.getByRole("button", { name: "Save" }));
    await screen.findByText("Options and server project policy saved.");
    expect(server.callsTo("PUT", "/api/options")[0].body).toMatchObject({
      changes: [{ id: "review_stages.large.PMQA", value: "self" }],
    });
  });
});
